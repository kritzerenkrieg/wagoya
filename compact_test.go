package main

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kritzerenkrieg/wagoya/internal/config"
	"github.com/kritzerenkrieg/wagoya/internal/llm"
	"github.com/kritzerenkrieg/wagoya/internal/store"
)

// mergeClient merges every pair of "Prefers:" facts it is shown, and answers
// NONE for anyone else.
type mergeClient struct {
	calls int
}

func (c *mergeClient) SupportsTools() bool { return true }

func (c *mergeClient) Reply(_ context.Context, system, prompt string, _ *llm.Image, _ []llm.Tool) (string, error) {
	c.calls++
	var ids []string
	for _, line := range strings.Split(prompt, "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[1] == "Prefers:" {
			ids = append(ids, f[0])
		}
	}
	if len(ids) < 2 {
		return "NONE", nil
	}
	for _, id := range ids {
		if _, err := strconv.Atoi(id); err != nil {
			return "NONE", nil
		}
	}
	return `<merge ids="` + ids[0] + `,` + ids[1] + `">Prefers: short replies in Indonesian</merge>`, nil
}

// AC1: the pass runs one call per person, rewrites the repeated facts into
// one, deletes the rows it absorbed, leaves other people alone, and copies
// the database first.
func TestCompactFactsPass(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "b.db"), 16)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.AddPersonFacts(ctx, "lidA", store.Source{Tier: store.TierOwner}, []string{"Prefers: short replies"})
	db.AddPersonFacts(ctx, "lidA", store.Source{Tier: store.TierSelf}, []string{"Prefers: replies in Indonesian"})
	db.AddPersonFacts(ctx, "lidA", store.Source{Tier: store.TierSelf}, []string{"Job: nurse"})
	db.AddPersonFacts(ctx, "lidB", store.Source{Tier: store.TierSelf}, []string{"Likes: chess"})
	db.AddPersonFacts(ctx, "lidB", store.Source{Tier: store.TierSelf}, []string{"Job: teacher"})
	mc := &mergeClient{}
	b := &bot{db: db, models: &models{curator: mc}, cfg: &config.Config{DataDir: t.TempDir()}}
	rep := b.compactFacts(ctx, nil)
	if mc.calls != 2 {
		t.Fatalf("calls: %d, want one per person", mc.calls)
	}
	if rep.people != 2 || rep.rewrites != 1 || rep.deleted != 1 || rep.backup == "" || rep.stopped != "" {
		t.Fatalf("report: %+v", rep)
	}
	got, _ := db.SearchPersonFacts(ctx, []string{"lidA"}, "", 10, false)
	if len(got) != 2 {
		t.Fatalf("ann's facts: %v", got)
	}
	found := false
	for _, f := range got {
		if f.Text == "Prefers: short replies in Indonesian" && f.Tier == store.TierOwner {
			found = true
		}
	}
	if !found {
		t.Fatalf("merged fact missing or lost its tier: %+v", got)
	}
	if got, _ := db.SearchPersonFacts(ctx, []string{"lidB"}, "", 10, false); len(got) != 2 {
		t.Fatalf("other person's facts changed: %v", got)
	}
	if _, err := store.Open(rep.backup, 16); err != nil {
		t.Fatalf("backup does not open: %v", err)
	}
}

// AC1: a person with one fact is left out, and a pass with nothing to do
// says so.
func TestCompactFactsNothingToDo(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "b.db"), 16)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.AddPersonFacts(ctx, "lidA", store.Source{Tier: store.TierSelf}, []string{"Likes: chess"})
	mc := &mergeClient{}
	b := &bot{db: db, models: &models{curator: mc}, cfg: &config.Config{DataDir: t.TempDir()}}
	rep := b.compactFacts(ctx, nil)
	if mc.calls != 0 || rep.people != 0 || !strings.Contains(rep.Text(), "Nothing to compact") {
		t.Fatalf("report: %+v, calls %d", rep, mc.calls)
	}
}

// AC1: a person with more facts than one call can answer is split into
// batches, same label together and oldest first within it.
func TestCompactBatches(t *testing.T) {
	var facts []store.Fact
	for i := range 150 {
		label := "Prefers"
		if i%2 == 0 {
			label = "Work"
		}
		facts = append(facts, store.Fact{ID: int64(i + 1), Text: label + ": fact " + strconv.Itoa(i)})
	}
	batches := compactBatches(facts)
	if len(batches) != 3 {
		t.Fatalf("batches: %d", len(batches))
	}
	for _, b := range batches {
		if len(b) > compactBatch {
			t.Fatalf("batch of %d", len(b))
		}
		for i := 1; i < len(b); i++ {
			if b[i].ID < b[i-1].ID && strings.SplitN(b[i].Text, ":", 2)[0] == strings.SplitN(b[i-1].Text, ":", 2)[0] {
				t.Fatalf("same label out of order at %d", i)
			}
		}
	}
	if total := len(batches[0]) + len(batches[1]) + len(batches[2]); total != 150 {
		t.Fatalf("facts lost: %d", total)
	}
}
