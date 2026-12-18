package memtools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/router"
	"github.com/kritzerenkrieg/wagoya/internal/store"
)

// V1: the curator rewrites a profile only with a reason; replies read it.
func TestProfileTools(t *testing.T) {
	db, turn := setup(t)
	ctx := context.Background()
	cur := &Turn{DB: db, Chat: "g", Handles: map[string]string{"P1": "mary", "P2": "john"}, Names: map[string]string{"P1": "Mary", "P2": "John"}}
	var upd = cur.CuratorTools()[1]
	if upd.Name != "update_profile" {
		t.Fatalf("curator tools: %s", upd.Name)
	}
	run := func(in string) string { return upd.Run(ctx, json.RawMessage(in)) }
	if out := run(`{"subject":"P1","profile":"Mary is an engineer.","reason":""}`); !strings.Contains(out, "reason is empty") {
		t.Fatalf("no reason: %s", out)
	}
	if out := run(`{"subject":"P9","profile":"x","reason":"y"}`); !strings.HasPrefix(out, "error") {
		t.Fatalf("unknown handle: %s", out)
	}
	if out := run(`{"subject":"Mary","profile":"x","reason":"y"}`); !strings.HasPrefix(out, "error") {
		t.Fatalf("name instead of handle: %s", out)
	}
	if out := run(`{"subject":"P1","profile":"` + strings.Repeat("word ", store.MaxProfileWords+1) + `","reason":"y"}`); !strings.Contains(out, fmt.Sprintf("profile is %d words, max %d: cut at least 1 words", store.MaxProfileWords+1, store.MaxProfileWords)) {
		t.Fatalf("too long: %s", out)
	}
	if out := run(`{"subject":"P1","profile":"Mary is a civil engineer and P2's oldest friend; she teases him.","reason":"she said she started at a firm"}`); out != "updated" || cur.Saved() != 1 {
		t.Fatalf("update: %s", out)
	}
	p, _ := db.GetProfile(ctx, "mary")
	if p.Text != "Mary is a civil engineer and John's oldest friend; she teases him." || p.Reason != "she said she started at a firm" {
		t.Fatalf("stored: %+v", p)
	}

	// read_profile, by handle and by name from another chat.
	_, call := turn(router.Line{SenderID: "jim", SenderName: "Jim"})
	if out := call("read_profile", `{"person":"Mary"}`); !strings.Contains(out, "civil engineer") || !strings.Contains(out, "updated "+time.Now().Format("2006-01-02")) {
		t.Fatalf("read by name: %s", out)
	}
	if out := call("read_profile", `{"person":"John"}`); !strings.Contains(out, "no profile of John yet") {
		t.Fatalf("no profile: %s", out)
	}
	if out := call("read_profile", `{"person":"Nobody"}`); !strings.Contains(out, "no one known") {
		t.Fatalf("unknown: %s", out)
	}
}

// V2: an over-long profile is compacted by the model, at most twice, and
// still checked afterwards.
func TestProfileCompaction(t *testing.T) {
	db, _ := setup(t)
	ctx := context.Background()
	long := strings.Repeat("Mary is a civil engineer. ", (store.MaxProfileWords+100)/5) // 100 words over
	var prompts []string
	answers := []string{}
	cur := &Turn{DB: db, Chat: "g", Handles: map[string]string{"P1": "mary", "P2": "john"}, Names: map[string]string{"P1": "Mary", "P2": "John"},
		Compress: func(_ context.Context, system, prompt string) (string, error) {
			if system != router.ProfileCompressSystem {
				t.Fatalf("system: %s", system)
			}
			prompts = append(prompts, prompt)
			a := answers[0]
			answers = answers[1:]
			return a, nil
		}}
	run := func(text string) string {
		in, _ := json.Marshal(map[string]string{"subject": "P1", "profile": text, "reason": "she changed jobs"})
		return cur.CuratorTools()[1].Run(ctx, in)
	}

	answers = []string{"<profile>Mary is a civil engineer and P2's oldest friend.</profile>"}
	if out := run(long); out != "updated" || len(prompts) != 1 || !strings.Contains(prompts[0], fmt.Sprintf("Limit: %d words. This one has %d.", store.MaxProfileWords-25, len(strings.Fields(long)))) {
		t.Fatalf("compacted once: %s %q", out, prompts)
	}
	if p, _ := db.GetProfile(ctx, "mary"); p.Text != "Mary is a civil engineer and John's oldest friend." {
		t.Fatalf("stored: %q", p.Text)
	}

	prompts = nil
	answers = []string{strings.Repeat("too long ", (store.MaxProfileWords+20)/2), strings.Repeat("still long ", (store.MaxProfileWords+10)/2)}
	if out := run(long); out != fmt.Sprintf("error: profile is %d words, max %d: cut at least %d words", store.MaxProfileWords+10, store.MaxProfileWords, 10) || len(prompts) != 2 || !strings.Contains(prompts[1], fmt.Sprintf("Limit: %d words", store.MaxProfileWords-50)) {
		t.Fatalf("two tries: %s %q", out, prompts)
	}

	prompts = nil
	answers = []string{"Mary and John are the same person."}
	if out := run(long); !strings.Contains(out, "never say two people are the same person") {
		t.Fatalf("checks after compaction: %s", out)
	}

	prompts = nil
	if out := run("Mary is a civil engineer."); out != "updated" || len(prompts) != 0 {
		t.Fatalf("short profiles are not compacted: %s %q", out, prompts)
	}
}
