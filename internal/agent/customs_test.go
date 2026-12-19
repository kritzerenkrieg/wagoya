package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// R9: mcps/ files merge (a repeated name and a bad file are skipped),
// mds/ go into the prompt in name order, scripts/ lists executables, and
// hidden files are ignored.
func TestCustomsLoad(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "mcps", "a.json"), `{"mcpServers":{"files":{"command":"files-mcp"}}}`, 0o600)
	write(t, filepath.Join(dir, "mcps", "b.json"), `{"mcpServers":{"files":{"command":"other"},"git":{"command":"git-mcp"}}}`, 0o600)
	write(t, filepath.Join(dir, "mcps", "bad.json"), `{"servers":{}}`, 0o600)
	write(t, filepath.Join(dir, "mcps", ".gitkeep"), ``, 0o600)
	write(t, filepath.Join(dir, "mds", "2-style.md"), "Answer in Indonesian.", 0o600)
	write(t, filepath.Join(dir, "mds", "1-backups.md"), "Back up before upgrades.", 0o600)
	write(t, filepath.Join(dir, "mds", "notes.txt"), "not markdown", 0o600)
	write(t, filepath.Join(dir, "scripts", "deploy-site"), "#!/bin/sh\n", 0o700)
	write(t, filepath.Join(dir, "scripts", "readme"), "not executable", 0o600)

	l := Customs{Dir: dir}.Load()
	var m struct {
		MCPServers map[string]struct {
			Command string `json:"command"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(l.MCP), &m); err != nil || len(m.MCPServers) != 2 || m.MCPServers["files"].Command != "files-mcp" {
		t.Fatalf("mcp: %s %v", l.MCP, err)
	}
	if len(l.Warnings) != 2 {
		t.Fatalf("warnings: %q", l.Warnings)
	}
	i, j := strings.Index(l.Prompt, "Back up before upgrades."), strings.Index(l.Prompt, "Answer in Indonesian.")
	if i < 0 || j < 0 || i > j || strings.Contains(l.Prompt, "not markdown") {
		t.Fatalf("prompt order or content: %q", l.Prompt)
	}
	if len(l.Scripts) != 1 || l.Scripts[0] != "deploy-site" || !strings.Contains(l.Prompt, "deploy-site") {
		t.Fatalf("scripts: %v", l.Scripts)
	}
	if e := (Customs{Dir: filepath.Join(dir, "missing")}).Load(); e.MCP != "" || e.Prompt != "" || len(e.Warnings) != 0 {
		t.Fatalf("missing folder: %+v", e)
	}
}

// R9: the runner passes the customs to Claude Code on every task.
func TestRunCustoms(t *testing.T) {
	r, dir := newRunner(t)
	c := filepath.Join(dir, "customs")
	r.Customs = Customs{Dir: c}
	r.Run(context.Background(), "hello")
	if a := lastArgs(t, dir); strings.Contains(a, "--mcp-config") || strings.Contains(a, "customizations") {
		t.Fatalf("empty customs still passed: %q", a)
	}
	write(t, filepath.Join(c, "mcps", "x.json"), `{"mcpServers":{"x":{"command":"x-mcp"}}}`, 0o600)
	write(t, filepath.Join(c, "mds", "rules.md"), "Always reply with a haiku.", 0o600)
	r.Run(context.Background(), "hello")
	a := lastArgs(t, dir)
	if !strings.Contains(a, `--mcp-config {"mcpServers":{"x":{"command":"x-mcp"}}}`) || !strings.Contains(a, "Always reply with a haiku.") {
		t.Fatalf("customs not passed: %q", a)
	}
}
