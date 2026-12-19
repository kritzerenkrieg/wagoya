package control

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/llm"
)

func tool(name string) llm.Tool {
	return llm.Tool{Name: name, Description: name + " tool", Schema: map[string]any{"type": "object"},
		Run: func(_ context.Context, in json.RawMessage) string { return name + ":" + string(in) }}
}

func serve(t *testing.T, r *Registry) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "c.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: r.Handler()}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return sock
}

// O2: a turn's token reaches only that turn's tools, over the socket.
func TestTurnScoping(t *testing.T) {
	r := NewRegistry()
	sock := serve(t, r)
	ctx := context.Background()
	owner, releaseOwner := r.Register([]llm.Tool{tool("save_fact"), tool("http_request")}, time.Minute)
	guest, _ := r.Register([]llm.Tool{tool("save_fact")}, time.Minute)

	ts, err := ListTools(ctx, sock, guest)
	if err != nil || len(ts) != 1 || ts[0].Name != "save_fact" {
		t.Fatalf("guest list: %v %v", ts, err)
	}
	if _, err := CallTool(ctx, sock, guest, "http_request", nil); err == nil {
		t.Fatal("guest called an owner tool")
	}
	if out, err := CallTool(ctx, sock, owner, "http_request", json.RawMessage(`{"url":"x"}`)); err != nil || out != `http_request:{"url":"x"}` {
		t.Fatalf("owner call: %q %v", out, err)
	}
	if !r.Valid(owner) || r.Valid("nope") {
		t.Fatal("Valid")
	}
	releaseOwner()
	if _, err := ListTools(ctx, sock, owner); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("released token still works: %v", err)
	}
	if _, err := CallTool(ctx, sock, "", "save_fact", nil); err == nil {
		t.Fatal("empty token accepted")
	}
}

// O2: a token stops working when its time is up.
func TestTurnExpiry(t *testing.T) {
	r := NewRegistry()
	now := time.Now()
	r.now = func() time.Time { return now }
	tok, _ := r.Register([]llm.Tool{tool("a")}, time.Minute)
	if !r.Valid(tok) {
		t.Fatal("fresh token invalid")
	}
	now = now.Add(2 * time.Minute)
	if r.Valid(tok) {
		t.Fatal("expired token valid")
	}
	if _, err := r.Call(context.Background(), tok, "a", nil); err != ErrToken {
		t.Fatalf("expired call: %v", err)
	}
}
