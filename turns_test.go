package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/agent"
	"github.com/kritzerenkrieg/wagoya/internal/claudecode"
)

// O8: send_image sends only real images that really lie in the outbox.
func TestReadOutbox(t *testing.T) {
	dir := t.TempDir()
	box := filepath.Join(dir, "outbox")
	os.Mkdir(box, 0o755)
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	good := filepath.Join(box, "cat.png")
	os.WriteFile(good, buf.Bytes(), 0o644)
	secret := filepath.Join(dir, "secret.png") // outside the outbox
	os.WriteFile(secret, buf.Bytes(), 0o644)
	os.Symlink(secret, filepath.Join(box, "link.png"))
	os.Mkdir(filepath.Join(box, "sub"), 0o755)
	os.Symlink(dir, filepath.Join(box, "up"))
	os.WriteFile(filepath.Join(box, "notes.png"), []byte("KEY=value\n"), 0o644)

	if data, mime, err := readOutbox(box, good); err != nil || mime != "image/png" || len(data) == 0 {
		t.Fatalf("good image: %v %s", err, mime)
	}
	for name, path := range map[string]string{
		"outside":      secret,
		"dot-dot":      filepath.Join(box, "..", "secret.png"),
		"final link":   filepath.Join(box, "link.png"),
		"link in path": filepath.Join(box, "up", "secret.png"),
		"relative":     "cat.png",
		"directory":    filepath.Join(box, "sub"),
		"not an image": filepath.Join(box, "notes.png"),
		"the outbox":   box,
	} {
		if _, _, err := readOutbox(box, path); err == nil {
			t.Errorf("%s: sent", name)
		}
	}
}

// O7: memory tools are not shown as steps; commands and edits open the status at once.
func TestTurnSteps(t *testing.T) {
	if agent.Describe("mcp__wagoya__save_fact", nil, true) != "" {
		t.Error("save_fact shown as a step")
	}
	if !strings.Contains(agent.Describe("mcp__wagoya__web_search", nil, false), "web") {
		t.Error("web_search not described")
	}
	if !heavyTool("Bash") || !heavyTool("Edit") || heavyTool("Read") || heavyTool("mcp__wagoya__web_search") {
		t.Error("heavyTool")
	}
}

// O13: a failure says what stopped the turn and what to do; only the
// owner sees the raw cause.
func TestTurnFailure(t *testing.T) {
	steps := &claudecode.LimitError{Kind: claudecode.ErrMaxTurns, Steps: 30}
	m := turnFailure(steps, 148*time.Second, 12, "🔎 Searching the web", false)
	for _, want := range []string{"30 steps", "2m28s", "Last step: Searching the web", "narrower"} {
		if !strings.Contains(m, want) {
			t.Errorf("step limit lacks %q: %s", want, m)
		}
	}
	slow := &claudecode.LimitError{Kind: claudecode.ErrTimeLimit, Time: 330 * time.Second}
	if m := turnFailure(slow, 330*time.Second, 7, "", false); !strings.Contains(m, "5m30s") || !strings.Contains(m, "7 steps") {
		t.Errorf("time limit: %s", m)
	}
	if m := turnFailure(errors.New("claudecode: API Error: 403 today's spending cap is reached"), time.Second, 0, "", false); !strings.Contains(m, "spending cap") {
		t.Errorf("cap: %s", m)
	}
	boom := errors.New("claudecode: exit status 1: /secret/path broke")
	if m := turnFailure(boom, time.Minute, 3, "", false); strings.Contains(m, "/secret/path") || !strings.Contains(m, "1m0s") {
		t.Errorf("guest sees the cause: %s", m)
	}
	if m := turnFailure(boom, time.Minute, 3, "", true); !strings.Contains(m, "Cause: exit status 1: /secret/path broke") || !strings.Contains(m, "3 steps") {
		t.Errorf("owner cause: %s", m)
	}
}

// O14: !stop ends only that chat's running replies, with the stop as the cause.
func TestStopTurns(t *testing.T) {
	b := &bot{}
	ctx1, stop1 := context.WithCancelCause(context.Background())
	ctx2, stop2 := context.WithCancelCause(context.Background())
	done1 := b.trackTurn("a", stop1)
	b.trackTurn("b", stop2)
	if got := b.stopCommand("a"); got != "Stopping the reply running here." {
		t.Errorf("stop: %q", got)
	}
	if !errors.Is(context.Cause(ctx1), agent.ErrStopped) || ctx2.Err() != nil {
		t.Error("stopped the wrong turn")
	}
	done1()
	if got := b.stopCommand("a"); !strings.HasPrefix(got, "Nothing is running") {
		t.Errorf("after: %q", got)
	}
	if m := turnFailure(agent.ErrStopped, 90*time.Second, 4, "", false); m != "⏹ Stopped by the owner after 1m30s, 4 steps." {
		t.Errorf("message: %q", m)
	}
}
