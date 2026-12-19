package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/agent"
	"github.com/kritzerenkrieg/wagoya/internal/control"
	"github.com/kritzerenkrieg/wagoya/internal/llm"
)

// fake is a launcher that saves its args, stdin and settings file, reports
// one tool call, then answers.
const fake = `#!/bin/sh
d=$(dirname "$0")
printf '%s\n' "$@" > "$d/args"
cat > "$d/stdin"
while [ $# -gt 0 ]; do
  [ "$1" = --settings ] && { cp "$2" "$d/settings"; stat -c %a "$2" > "$d/mode"; }
  case "$1" in --mcp-config|--append-system-prompt-file) cat "$2" >> "$d/files"; stat -c %a "$2" >> "$d/fmodes";; esac
  shift
done
echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}}'
echo '{"type":"result","subtype":"success","is_error":false,"result":"hello there","session_id":"s1","num_turns":2}'
`

func setup(t *testing.T) (*Client, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "launch")
	if err := os.WriteFile(bin, []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	cust := filepath.Join(dir, "customs")
	for _, d := range []string{"mcps", "mcps-guest"} {
		os.MkdirAll(filepath.Join(cust, d), 0o755)
	}
	os.WriteFile(filepath.Join(cust, "mcps", "own.json"), []byte(`{"mcpServers":{"ownertool":{"command":"x"}}}`), 0o644)
	os.WriteFile(filepath.Join(cust, "mcps-guest", "img.json"), []byte(`{"mcpServers":{"imagegen":{"command":"y"}}}`), 0o644)
	turns := filepath.Join(dir, "turns")
	os.Mkdir(turns, 0o750)
	c := &Client{
		Owner:    Role{Command: []string{bin}, Dir: turns, Outbox: "/owner/out"},
		Guest:    Role{Guest: true, Command: []string{bin}, Dir: turns, Outbox: "/guest/out"},
		Model:    "m1",
		MaxTurns: 9, Timeout: time.Minute,
		Turns: control.NewRegistry(), Socket: "/run/sock", ProxyURL: "http://127.0.0.1:3230",
		Binary: "/opt/wagoya", Customs: agent.Customs{Dir: cust},
	}
	return c, dir
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// O1, O3, O5: a guest turn gets the guest's tools and MCP servers, a
// private settings file with a live token, and the proxy's cost.
func TestGuestTurn(t *testing.T) {
	c, dir := setup(t)
	var st llm.Stats
	var steps []string
	ctx := llm.WithStats(context.Background(), &st)
	ctx = WithTurn(ctx, Turn{Owner: false, Progress: func(name string, _ map[string]any) {
		steps = append(steps, name)
		var s struct{ Env map[string]string }
		json.Unmarshal([]byte(read(t, filepath.Join(dir, "settings"))), &s)
		if !c.Turns.Meter(s.Env["ANTHROPIC_AUTH_TOKEN"], func(st *llm.Stats) { st.Cost += 0.01; st.Rounds++ }) {
			t.Error("the token in the settings file is not a live turn")
		}
	}})
	tool := llm.Tool{Name: "save_fact", Run: func(context.Context, json.RawMessage) string { return "" }}
	out, err := c.Reply(ctx, "SYSTEM", "the prompt", &llm.Image{MediaType: "image/png", Data: []byte{1, 2}}, []llm.Tool{tool})
	if err != nil || out != "hello there" {
		t.Fatalf("reply %q %v", out, err)
	}
	args := read(t, filepath.Join(dir, "args"))
	if strings.Contains(args, "SYSTEM") || strings.Contains(args, "imagegen") {
		t.Error("the prompt or MCP config is on the command line (O12)")
	}
	if m := strings.Fields(read(t, filepath.Join(dir, "fmodes"))); len(m) != 2 || m[0] != "640" || m[1] != "640" {
		t.Errorf("prompt and MCP file modes %v", m)
	}
	args += read(t, filepath.Join(dir, "files"))
	for _, want := range []string{"--tools\nBash,Read,Glob,Grep,TodoWrite\n", "--no-session-persistence", "--model\nm1\n", "--max-turns\n9\n", "# This turn: a guest", "/guest/out", "SYSTEM", `"imagegen"`, `"wagoya":{"args":["mcp"],"command":"/opt/wagoya"}`} {
		if !strings.Contains(args, want) {
			t.Errorf("args lack %q", want)
		}
	}
	if strings.Contains(args, "ownertool") || strings.Contains(args, "# This turn: the owner") {
		t.Error("a guest turn got the owner's servers or role")
	}
	if strings.Contains(args, "AUTH_TOKEN") || strings.Contains(args, "WAGOYA_TURN") {
		t.Error("the token is on the command line")
	}
	if m := strings.TrimSpace(read(t, filepath.Join(dir, "mode"))); m != "640" {
		t.Errorf("settings mode %s", m)
	}
	set := read(t, filepath.Join(dir, "settings"))
	if !strings.Contains(set, `"ANTHROPIC_BASE_URL":"http://127.0.0.1:3230"`) || !strings.Contains(set, `"WAGOYA_SOCKET":"/run/sock"`) {
		t.Errorf("settings %s", set)
	}
	stdin := read(t, filepath.Join(dir, "stdin"))
	if !strings.Contains(stdin, `"media_type":"image/png"`) || !strings.Contains(stdin, `"text":"the prompt"`) {
		t.Errorf("stdin %s", stdin)
	}
	if len(steps) != 1 || steps[0] != "Bash" || st.Cost != 0.01 || st.Rounds != 1 {
		t.Errorf("steps %v stats %+v", steps, st)
	}
	if ents, _ := os.ReadDir(filepath.Join(dir, "turns")); len(ents) != 0 {
		t.Errorf("settings file left behind: %v", ents)
	}
}

// O4: the owner's turn has full tools minus the web pair, and the owner's servers.
func TestOwnerTurn(t *testing.T) {
	c, dir := setup(t)
	if _, err := c.Reply(WithTurn(context.Background(), Turn{Owner: true}), "S", "p", nil, nil); err != nil {
		t.Fatal(err)
	}
	args := read(t, filepath.Join(dir, "args")) + read(t, filepath.Join(dir, "files"))
	if !strings.Contains(args, "--disallowedTools\nWebSearch\nWebFetch\n") || strings.Contains(args, "--tools\n") ||
		!strings.Contains(args, "ownertool") || strings.Contains(args, "imagegen") || !strings.Contains(args, "# This turn: the owner") {
		t.Fatalf("owner args:\n%s", args)
	}
	// A turn with no Turn in its context is a guest's: never root by default.
	if _, err := c.Reply(context.Background(), "S", "p", nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, filepath.Join(dir, "files")), "# This turn: a guest") {
		t.Fatal("an unmarked turn ran as the owner")
	}
}

// O13: the owner's turns have no step limit; a guest's turn that runs out
// of steps is a LimitError naming the limit, not a generic failure.
func TestMaxTurns(t *testing.T) {
	c, dir := setup(t)
	c.Owner.Unlimited = true
	bin := filepath.Join(dir, "launch")
	limit := strings.Replace(fake, `"subtype":"success","is_error":false,"result":"hello there"`, `"subtype":"error_max_turns","is_error":true`, 1)
	if err := os.WriteFile(bin, []byte(limit), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := WithTurn(context.Background(), Turn{Owner: true})
	_, err := c.Reply(ctx, "SYSTEM", "hi", nil, nil)
	if !errors.Is(err, ErrMaxTurns) {
		t.Fatalf("owner err = %v", err)
	}
	if args := read(t, filepath.Join(dir, "args")); strings.Contains(args, "--max-turns") {
		t.Errorf("an unlimited owner turn has a step limit:\n%s", args)
	}
	_, err = c.Reply(context.Background(), "SYSTEM", "hi", nil, nil)
	var lim *LimitError
	if !errors.As(err, &lim) || lim.Steps != 9 || !strings.Contains(read(t, filepath.Join(dir, "args")), "--max-turns\n9\n") {
		t.Errorf("guest err = %v", err)
	}
}
