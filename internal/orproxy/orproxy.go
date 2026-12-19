// Package orproxy is the local model proxy for Claude Code turns (O3).
// Claude Code's ANTHROPIC_BASE_URL points here and its auth token is the
// turn token, so the real OpenRouter key stays in the daemon. Each request
// is checked against the turns in flight and the daily cap (M3), gets the
// provider preferences (P3, P7) and is forwarded to OpenRouter's
// Anthropic-format API; the usage it reports is added to the turn.
package orproxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/llm"
)

// Turns is what the proxy needs from the turn registry.
type Turns interface {
	Valid(token string) bool
	Meter(token string, fn func(*llm.Stats)) bool
}

// Proxy forwards Claude Code's model requests.
type Proxy struct {
	Upstream  string // e.g. https://openrouter.ai/api
	Key       string // the OpenRouter key
	Turns     Turns
	OverLimit func() bool // M3: today's spend is at the cap
	Client    *http.Client
}

func (p *Proxy) client() *http.Client {
	if p.Client != nil {
		return p.Client
	}
	return &http.Client{Timeout: 10 * time.Minute}
}

func token(r *http.Request) string {
	if k := r.Header.Get("x-api-key"); k != "" {
		return k
	}
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func fail(w http.ResponseWriter, code int, kind, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]string{"type": kind, "message": msg}})
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	tok := token(r)
	if tok == "" || !p.Turns.Valid(tok) {
		fail(w, http.StatusUnauthorized, "authentication_error", "unknown turn")
		return
	}
	if r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/v1/messages") {
		fail(w, http.StatusNotFound, "not_found_error", "only /v1/messages is served")
		return
	}
	if p.OverLimit != nil && p.OverLimit() {
		// 403, not 429: Claude Code retries a 429 for minutes (O13).
		fail(w, http.StatusForbidden, "permission_error", "today's spending cap is reached")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request_error", "bad body")
		return
	}
	if r.URL.Path == "/v1/messages" {
		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			fail(w, http.StatusBadRequest, "invalid_request_error", "bad JSON")
			return
		}
		if _, set := req["provider"]; !set {
			req["provider"] = llm.CheapestFirst() // P3, P7
		}
		body, _ = json.Marshal(req)
	}
	up, err := http.NewRequestWithContext(r.Context(), http.MethodPost, strings.TrimRight(p.Upstream, "/")+r.URL.Path, bytes.NewReader(body))
	if err != nil {
		fail(w, http.StatusInternalServerError, "api_error", "bad upstream URL")
		return
	}
	for _, h := range []string{"Content-Type", "Accept", "anthropic-version", "anthropic-beta"} {
		if v := r.Header.Get(h); v != "" {
			up.Header.Set(h, v)
		}
	}
	up.Header.Set("Authorization", "Bearer "+p.Key)
	resp, err := p.client().Do(up)
	if err != nil {
		log.Printf("orproxy: %v", err)
		fail(w, http.StatusBadGateway, "api_error", "OpenRouter unreachable")
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Cache-Control", "request-id", "retry-after"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	meter := func(u *usage) {
		p.Turns.Meter(tok, func(st *llm.Stats) {
			st.Rounds++
			st.Cost += u.Cost
			st.PromptTokens += u.Input + u.CacheRead + u.CacheWrite
			st.CachedTokens += u.CacheRead
			st.OutputTokens += u.Output
			if u.OutputDetails != nil {
				st.ThinkingTokens += u.OutputDetails.Thinking
			}
		})
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		stream(w, resp.Body, meter)
		return
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	w.Write(data)
	var msg struct {
		Usage *usage `json:"usage"`
	}
	if json.Unmarshal(data, &msg) == nil && msg.Usage != nil && resp.StatusCode == http.StatusOK && r.URL.Path == "/v1/messages" {
		meter(msg.Usage)
	}
}

// usage is OpenRouter's Anthropic-format usage, with its cost in USD.
type usage struct {
	Input         int     `json:"input_tokens"`
	Output        int     `json:"output_tokens"`
	CacheRead     int     `json:"cache_read_input_tokens"`
	CacheWrite    int     `json:"cache_creation_input_tokens"`
	Cost          float64 `json:"cost"`
	OutputDetails *struct {
		Thinking int `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

// stream passes server-sent events through as they come and meters the
// final usage: OpenRouter puts the cost on message_delta.
func stream(w http.ResponseWriter, body io.Reader, meter func(*usage)) {
	fl, _ := w.(http.Flusher)
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		w.Write(line)
		w.Write([]byte{'\n'})
		if len(line) == 0 && fl != nil {
			fl.Flush()
		}
		if d, ok := bytes.CutPrefix(line, []byte("data: ")); ok && bytes.Contains(d, []byte(`"message_delta"`)) {
			var ev struct {
				Type  string `json:"type"`
				Usage *usage `json:"usage"`
			}
			if json.Unmarshal(d, &ev) == nil && ev.Type == "message_delta" && ev.Usage != nil {
				meter(ev.Usage)
			}
		}
	}
	if fl != nil {
		fl.Flush()
	}
}
