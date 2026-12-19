package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"

	"github.com/kritzerenkrieg/wagoya/internal/llm"
)

// O11: a file name can't climb out of the turn's folder or carry odd characters.
func TestCleanFileName(t *testing.T) {
	for in, want := range map[string]string{
		"cat.txt": "cat.txt", "../../etc/passwd": "passwd", "my notes (v2).md": "my_notes_v2.md",
		"..": "file", "": "file", "/": "file", "a\x00b;rm -rf.sh": "abrm_-rf.sh",
	} {
		if got := cleanFileName(in); got != want {
			t.Errorf("cleanFileName(%q) = %q, want %q", in, got, want)
		}
	}
}

// O11: files are found in the message, in a quote and in wrappers; the
// transcript shows their name.
func TestDocuments(t *testing.T) {
	doc := &waE2E.DocumentMessage{FileName: proto.String("cat.txt"), Caption: proto.String("look")}
	if documentOf(&waE2E.Message{DocumentMessage: doc}) != doc {
		t.Error("plain document")
	}
	wrapped := &waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{DocumentMessage: doc}}}
	if documentOf(wrapped) != doc {
		t.Error("document with caption")
	}
	if text, _ := messageText(wrapped); text != "look" {
		t.Errorf("caption %q", text)
	}
	reply := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("^"),
		ContextInfo: &waE2E.ContextInfo{QuotedMessage: &waE2E.Message{DocumentMessage: doc}}}}
	if quotedDocument(reply) != doc || documentOf(reply) != nil {
		t.Error("quoted document")
	}
	if fileLabel(doc) != "[file cat.txt]" {
		t.Errorf("label %q", fileLabel(doc))
	}
}

// O11: an over-limit file is never downloaded; a saved one is private to
// the role's group and lies in its folder.
func TestAttachFile(t *testing.T) {
	b := &bot{}
	var img *llm.Image
	note, path := b.attachFile(context.Background(), &waE2E.DocumentMessage{FileName: proto.String("big.bin"), FileLength: proto.Uint64(200 << 10)}, false, &img)
	if path != "" || img != nil || !strings.Contains(note, "over the 128 KB limit") {
		t.Fatalf("big file: %q %q", note, path)
	}
	dir := t.TempDir()
	saved, err := saveTurnFile(dir, "../x/cat.txt", []byte("meow"))
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(saved)
	if filepath.Dir(saved) != dir || !strings.HasSuffix(saved, "-cat.txt") || fi.Mode().Perm() != 0o640 {
		t.Fatalf("saved %s mode %v", saved, fi.Mode())
	}
}

// O11: the chat's latest file is used for ten minutes.
func TestLastFile(t *testing.T) {
	b := &bot{recentFile: map[string]recentFile{}}
	doc := &waE2E.DocumentMessage{FileName: proto.String("a.txt")}
	now := time.Now()
	b.noteFile("c", doc, now)
	if b.lastFile("c", now.Add(9*time.Minute)) != doc || b.lastFile("c", now.Add(11*time.Minute)) != nil || b.lastFile("other", now) != nil {
		t.Fatal("lastFile")
	}
}
