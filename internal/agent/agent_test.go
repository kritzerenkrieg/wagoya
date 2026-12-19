package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fake stands in for Claude Code: it logs its arguments and reads the task
// to pick what to do.
const fake = `#!/bin/sh
dir="$1"; shift
printf '%s ' "$@" | tr '\n' ' ' >> "$dir/args"; echo >> "$dir/args"
task=$(cat)
case "$task" in
*sleep*) sleep 30 & trap 'kill $!; exit 143' TERM; wait; exit 0 ;;
*fail*) echo '{"type":"result","is_error":true,"subtype":"error_max_turns","result":"","session_id":"s-err"}'; exit 1 ;;
*crash*) echo "boom" >&2; exit 2 ;;
esac
case "$*" in
*"--resume gone"*) echo '{"type":"result","is_error":true,"result":"No conversation found with session ID: gone"}'; exit 1 ;;
esac
echo '{"type":"system","subtype":"init"}'
echo '{"type":"assistant","message":{"content":[{"type":"text","text":"checking"},{"type":"tool_use","name":"Bash","input":{"command":"uptime","description":"Check uptime"}}]}}'
echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/etc/hostname"}}]}}'
echo '{"type":"result","is_error":false,"result":"  up 3 days  ","session_id":"s-1","num_turns":3}'
`

func newRunner(t *testing.T) (*Runner, string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "claude")
	if err := os.WriteFile(script, []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	return &Runner{Command: []string{"/bin/sh", script, dir}, Model: "m/x", MaxTurns: 60, Timeout: 5 * time.Second,
		State: filepath.Join(dir, "state", "session")}, dir
}

func lastArgs(t *testing.T, dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "args"))
	l := strings.Split(strings.TrimSpace(string(b)), "\n")
	return l[len(l)-1]
}

// R2, R4, R8: a task's answer, the flags, the session kept and resumed, and
// progress for each tool call.
func TestRun(t *testing.T) {
	r, dir := newRunner(t)
	var tools []string
	res, err := r.RunWith(context.Background(), "what is the uptime", func(name string, in map[string]any) { tools = append(tools, Describe(name, in, true)) })
	if err != nil || res.Text != "up 3 days" || res.Session != "s-1" || res.Turns != 3 {
		t.Fatalf("run: %+v %v", res, err)
	}
	if strings.Join(tools, "|") != "⏳ Check uptime|⏳ Reading hostname" {
		t.Fatalf("progress: %q", tools)
	}
	a := lastArgs(t, dir)
	for _, want := range []string{"-p", "--dangerously-skip-permissions", "--max-turns 60", "--model m/x", "--append-system-prompt"} {
		if !strings.Contains(a, want) {
			t.Fatalf("args %q lack %q", a, want)
		}
	}
	if strings.Contains(a, "--resume") {
		t.Fatalf("first run resumed: %q", a)
	}
	if _, err := r.Run(context.Background(), "and the disk?"); err != nil || !strings.Contains(lastArgs(t, dir), "--resume s-1") {
		t.Fatalf("follow-up did not resume: %v %q", err, lastArgs(t, dir))
	}
	if err := r.New(); err != nil {
		t.Fatal(err)
	}
	r.Run(context.Background(), "fresh")
	if strings.Contains(lastArgs(t, dir), "--resume") {
		t.Fatalf("!agent new still resumed: %q", lastArgs(t, dir))
	}
}

// R4: a conversation that can't be resumed starts fresh.
func TestRunStaleSession(t *testing.T) {
	r, dir := newRunner(t)
	r.save("gone")
	res, err := r.Run(context.Background(), "hello")
	if err != nil || res.Text != "up 3 days" || strings.Contains(lastArgs(t, dir), "--resume") {
		t.Fatalf("stale session: %+v %v %q", res, err, lastArgs(t, dir))
	}
	if r.session() != "s-1" {
		t.Fatalf("new session not saved: %q", r.session())
	}
}

// Errors, a crash, the timeout and Stop are reported as such.
func TestRunFailures(t *testing.T) {
	r, _ := newRunner(t)
	if _, err := r.Run(context.Background(), "fail"); err == nil || !strings.Contains(err.Error(), "error_max_turns") {
		t.Fatalf("error result: %v", err)
	}
	if _, err := r.Run(context.Background(), "crash"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("crash: %v", err)
	}
	r.Timeout = 300 * time.Millisecond
	start := time.Now()
	if _, err := r.Run(context.Background(), "sleep"); err == nil || !strings.Contains(err.Error(), "took longer") || time.Since(start) > 10*time.Second {
		t.Fatalf("timeout: %v after %s", err, time.Since(start))
	}
	r.Timeout = 20 * time.Second
	go func() {
		for {
			if running, _ := r.Busy(); running {
				time.Sleep(200 * time.Millisecond)
				r.Stop()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	if _, err := r.Run(context.Background(), "sleep"); !errors.Is(err, ErrStopped) {
		t.Fatalf("stop: %v", err)
	}
	if r.Stop() {
		t.Fatal("Stop with nothing running")
	}
}

// R4: one task at a time; a second waits for the first.
func TestRunQueue(t *testing.T) {
	r, _ := newRunner(t)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); r.Timeout = 400 * time.Millisecond; r.Run(context.Background(), "sleep") }()
	for {
		if running, _ := r.Busy(); running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	done := make(chan struct{})
	go func() { r.Run(context.Background(), "hello"); close(done) }()
	time.Sleep(100 * time.Millisecond)
	if _, waiting := r.Busy(); waiting != 1 {
		t.Fatalf("waiting: %d", waiting)
	}
	<-done
	wg.Wait()
}

// R8: in a group the status never names a command, file or page.
func TestDescribe(t *testing.T) {
	in := map[string]any{"command": "cat /root/secret", "description": "Read the secret", "file_path": "/root/secret.txt"}
	for _, n := range []string{"Bash", "Read", "Write", "Edit", "mcp__x__y"} {
		g := Describe(n, in, false)
		if strings.Contains(g, "secret") || strings.Contains(g, "x__y") {
			t.Fatalf("group status for %s leaks: %q", n, g)
		}
	}
	if d := Describe("Read", in, true); d != "⏳ Reading secret.txt" {
		t.Fatalf("detail: %q", d)
	}
}

// O13: a runner with no limits passes no --max-turns and sets no deadline.
func TestRunUnlimited(t *testing.T) {
	r, dir := newRunner(t)
	r.MaxTurns, r.Timeout = 0, 0
	if _, err := r.Run(context.Background(), "uptime"); err != nil {
		t.Fatal(err)
	}
	if a := lastArgs(t, dir); strings.Contains(a, "--max-turns") {
		t.Fatalf("unlimited run has a step limit: %q", a)
	}
}
