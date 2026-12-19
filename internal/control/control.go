// Package control is the daemon's local socket (O2). Each Claude Code turn
// gets a one-time token; `wagoya mcp`, which Claude Code starts, lists and
// calls only that turn's tools through it. The tools run in the daemon, so
// stores, keys and the WhatsApp session never leave it.
package control

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/llm"
)

// ErrToken is returned for an unknown or expired turn token.
var ErrToken = errors.New("unknown or expired turn")

type turn struct {
	tools   map[string]llm.Tool
	order   []string
	expires time.Time
	mu      sync.Mutex
	stats   llm.Stats // O3: what the turn's model calls cost, from the proxy
}

// Registry holds the tools of the turns in flight.
type Registry struct {
	mu    sync.Mutex
	turns map[string]*turn
	now   func() time.Time
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{turns: map[string]*turn{}, now: time.Now}
}

// Register makes tools callable under a new token until release is called
// or ttl passes, whichever is first.
func (r *Registry) Register(tools []llm.Tool, ttl time.Duration) (token string, release func()) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	token = hex.EncodeToString(b)
	t := &turn{tools: map[string]llm.Tool{}, expires: r.now().Add(ttl)}
	for _, tool := range tools {
		if _, dup := t.tools[tool.Name]; !dup {
			t.order = append(t.order, tool.Name)
		}
		t.tools[tool.Name] = tool
	}
	r.mu.Lock()
	r.turns[token] = t
	for k, v := range r.turns { // drop expired turns
		if r.now().After(v.expires) {
			delete(r.turns, k)
		}
	}
	r.mu.Unlock()
	return token, func() {
		r.mu.Lock()
		delete(r.turns, token)
		r.mu.Unlock()
	}
}

func (r *Registry) get(token string) (*turn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.turns[token]
	if !ok || r.now().After(t.expires) {
		return nil, ErrToken
	}
	return t, nil
}

// Valid reports whether token belongs to a turn in flight (O3: the proxy
// accepts only these).
func (r *Registry) Valid(token string) bool {
	_, err := r.get(token)
	return err == nil
}

// Meter adds to a turn's usage (O3); false for an unknown token.
func (r *Registry) Meter(token string, fn func(*llm.Stats)) bool {
	t, err := r.get(token)
	if err != nil {
		return false
	}
	t.mu.Lock()
	fn(&t.stats)
	t.mu.Unlock()
	return true
}

// Stats is a turn's usage so far; zero for an unknown token.
func (r *Registry) Stats(token string) llm.Stats {
	t, err := r.get(token)
	if err != nil {
		return llm.Stats{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stats
}

// ToolInfo is one tool as `wagoya mcp` offers it.
type ToolInfo struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"schema"`
}

// List returns a turn's tools in their order.
func (r *Registry) List(token string) ([]ToolInfo, error) {
	t, err := r.get(token)
	if err != nil {
		return nil, err
	}
	out := make([]ToolInfo, 0, len(t.order))
	for _, n := range t.order {
		tool := t.tools[n]
		s := tool.Schema
		if s == nil {
			s = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, ToolInfo{Name: n, Description: tool.Description, Schema: s})
	}
	return out, nil
}

// Call runs one of a turn's tools.
func (r *Registry) Call(ctx context.Context, token, name string, args json.RawMessage) (string, error) {
	t, err := r.get(token)
	if err != nil {
		return "", err
	}
	tool, ok := t.tools[name]
	if !ok {
		return "", fmt.Errorf("no tool %q in this turn", name)
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	return tool.Run(ctx, args), nil
}

type request struct {
	Token string          `json:"token"`
	Name  string          `json:"name,omitempty"`
	Args  json.RawMessage `json:"args,omitempty"`
}

type reply struct {
	Tools []ToolInfo `json:"tools,omitempty"`
	Text  string     `json:"text,omitempty"`
	Error string     `json:"error,omitempty"`
}

// Handler serves POST /list and POST /call.
func (r *Registry) Handler() http.Handler {
	mux := http.NewServeMux()
	serve := func(w http.ResponseWriter, hr *http.Request, fn func(request) reply) {
		var q request
		if err := json.NewDecoder(io.LimitReader(hr.Body, 4<<20)).Decode(&q); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(reply{Error: "bad request"})
			return
		}
		out := fn(q)
		if out.Error == ErrToken.Error() {
			w.WriteHeader(http.StatusForbidden)
		}
		json.NewEncoder(w).Encode(out)
	}
	mux.HandleFunc("POST /list", func(w http.ResponseWriter, hr *http.Request) {
		serve(w, hr, func(q request) reply {
			tools, err := r.List(q.Token)
			if err != nil {
				return reply{Error: err.Error()}
			}
			return reply{Tools: tools}
		})
	})
	mux.HandleFunc("POST /call", func(w http.ResponseWriter, hr *http.Request) {
		serve(w, hr, func(q request) reply {
			ctx, cancel := context.WithTimeout(hr.Context(), 10*time.Minute)
			defer cancel()
			text, err := r.Call(ctx, q.Token, q.Name, q.Args)
			if err != nil {
				return reply{Error: err.Error()}
			}
			return reply{Text: text}
		})
	})
	return mux
}

func post(ctx context.Context, sock, path string, q request) (reply, error) {
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}}}
	body, _ := json.Marshal(q)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://wagoya"+path, bytes.NewReader(body))
	if err != nil {
		return reply{}, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer resp.Body.Close()
	var out reply
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&out); err != nil {
		return reply{}, fmt.Errorf("bad reply: %v", err)
	}
	if out.Error != "" {
		return out, errors.New(out.Error)
	}
	return out, nil
}

// ListTools asks the daemon for a turn's tools.
func ListTools(ctx context.Context, sock, token string) ([]ToolInfo, error) {
	out, err := post(ctx, sock, "/list", request{Token: token})
	return out.Tools, err
}

// CallTool runs a turn's tool in the daemon.
func CallTool(ctx context.Context, sock, token, name string, args json.RawMessage) (string, error) {
	out, err := post(ctx, sock, "/call", request{Token: token, Name: name, Args: args})
	return out.Text, err
}
