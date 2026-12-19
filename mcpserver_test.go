package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kritzerenkrieg/wagoya/internal/control"
	"github.com/kritzerenkrieg/wagoya/internal/llm"
)

// O2: `wagoya mcp` offers exactly the turn's tools and runs them in the daemon.
func TestMCPServer(t *testing.T) {
	reg := control.NewRegistry()
	sock := filepath.Join(t.TempDir(), "c.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: reg.Handler()}
	go srv.Serve(l)
	defer srv.Close()
	ran := ""
	tok, _ := reg.Register([]llm.Tool{{Name: "save_fact", Description: "save", Schema: map[string]any{"type": "object", "properties": map[string]any{"subject": map[string]any{"type": "string"}}},
		Run: func(_ context.Context, in json.RawMessage) string { ran = string(in); return "saved" }}}, time.Minute)

	ctx := context.Background()
	s, err := newMCPServer(ctx, sock, tok)
	if err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	go s.Run(ctx, st)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	lt, err := cs.ListTools(ctx, nil)
	if err != nil || len(lt.Tools) != 1 || lt.Tools[0].Name != "save_fact" {
		t.Fatalf("tools: %+v %v", lt, err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "save_fact", Arguments: map[string]any{"subject": "P1"}})
	if err != nil || res.IsError || res.Content[0].(*mcp.TextContent).Text != "saved" || ran != `{"subject":"P1"}` {
		t.Fatalf("call: %+v %v ran=%q", res, err, ran)
	}
	if _, err := newMCPServer(ctx, sock, "bad-token"); err == nil {
		t.Fatal("a bad token got a server")
	}
}
