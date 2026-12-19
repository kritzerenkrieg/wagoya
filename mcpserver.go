package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kritzerenkrieg/wagoya/internal/control"
)

// runMCP is `wagoya mcp`, the MCP server Claude Code starts for a turn
// (O2). It holds only the turn token: the tools run in the daemon.
func runMCP() int {
	sock, token := os.Getenv("WAGOYA_SOCKET"), os.Getenv("WAGOYA_TURN")
	if sock == "" || token == "" {
		fmt.Fprintln(os.Stderr, "wagoya mcp is started by Claude Code with WAGOYA_SOCKET and WAGOYA_TURN set")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	s, err := newMCPServer(ctx, sock, token)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "wagoya mcp:", err)
		return 1
	}
	if err := s.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintln(os.Stderr, "wagoya mcp:", err)
		return 1
	}
	return 0
}

// newMCPServer offers the turn's tools, each call forwarded to the daemon.
func newMCPServer(ctx context.Context, sock, token string) (*mcp.Server, error) {
	tools, err := control.ListTools(ctx, sock, token)
	if err != nil {
		return nil, err
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "wagoya", Version: version}, nil)
	for _, t := range tools {
		name := t.Name
		s.AddTool(&mcp.Tool{Name: name, Description: t.Description, InputSchema: t.Schema},
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				out, err := control.CallTool(ctx, sock, token, name, req.Params.Arguments)
				if err != nil {
					return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
				}
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out}}}, nil
			})
	}
	return s, nil
}
