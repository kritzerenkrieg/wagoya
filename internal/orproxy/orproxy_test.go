package orproxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/control"
)

func setup(t *testing.T, upstream http.HandlerFunc, over bool) (*httptest.Server, *control.Registry, string) {
	t.Helper()
	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)
	reg := control.NewRegistry()
	tok, _ := reg.Register(nil, time.Minute)
	p := &Proxy{Upstream: up.URL + "/api", Key: "real-key", Turns: reg, OverLimit: func() bool { return over }}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return srv, reg, tok
}

func post(t *testing.T, url, tok, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("x-api-key", tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// O3: the real key and the provider preferences are added upstream; the
// cost OpenRouter reports goes to the turn.
func TestProxyForwards(t *testing.T) {
	var got map[string]any
	var auth, path string
	srv, reg, tok := setup(t, func(w http.ResponseWriter, r *http.Request) {
		auth, path = r.Header.Get("Authorization"), r.URL.Path
		json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":30,"cache_read_input_tokens":70,"output_tokens":8,"output_tokens_details":{"thinking_tokens":3},"cost":0.002}}`)
	}, false)
	resp := post(t, srv.URL+"/v1/messages", tok, `{"model":"m","messages":[]}`)
	if resp.StatusCode != 200 || auth != "Bearer real-key" || path != "/api/v1/messages" {
		t.Fatalf("status %d auth %q path %q", resp.StatusCode, auth, path)
	}
	prov, _ := got["provider"].(map[string]any)
	if prov["sort"] != "price" || len(prov["quantizations"].([]any)) == 0 {
		t.Fatalf("provider preferences missing: %v", got["provider"])
	}
	st := reg.Stats(tok)
	if st.Cost != 0.002 || st.PromptTokens != 100 || st.CachedTokens != 70 || st.OutputTokens != 8 || st.ThinkingTokens != 3 || st.Rounds != 1 {
		t.Fatalf("stats %+v", st)
	}
}

// O3: in a stream, the cost on message_delta is metered once and every
// event is passed through.
func TestProxyStream(t *testing.T) {
	events := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":0}}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"hi\"}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"input_tokens\":32,\"output_tokens\":8,\"cost\":0.0005}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	srv, reg, tok := setup(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, events)
	}, false)
	resp := post(t, srv.URL+"/v1/messages", tok, `{"model":"m","stream":true}`)
	out, _ := io.ReadAll(resp.Body)
	if string(out) != events {
		t.Fatalf("stream changed:\n%s", out)
	}
	if st := reg.Stats(tok); st.Cost != 0.0005 || st.Rounds != 1 || st.PromptTokens != 32 {
		t.Fatalf("stats %+v", st)
	}
}

// O3, M3: unknown tokens, other paths and a reached cap never reach OpenRouter.
func TestProxyRefuses(t *testing.T) {
	called := false
	up := func(w http.ResponseWriter, r *http.Request) { called = true }
	srv, _, tok := setup(t, up, false)
	if resp := post(t, srv.URL+"/v1/messages", "stolen", `{}`); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unknown token: %d", resp.StatusCode)
	}
	if resp := post(t, srv.URL+"/v1/models", tok, `{}`); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("other path: %d", resp.StatusCode)
	}
	capped, _, tok2 := setup(t, up, true)
	if resp := post(t, capped.URL+"/v1/messages", tok2, `{}`); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("over the cap: %d", resp.StatusCode)
	}
	if called {
		t.Fatal("a refused request reached OpenRouter")
	}
}
