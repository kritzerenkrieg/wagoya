package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kritzerenkrieg/wagoya/internal/agent"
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
