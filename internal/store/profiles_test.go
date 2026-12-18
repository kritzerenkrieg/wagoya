package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// V1: profiles are replaced whole, found for the backfill, and move with a merge.
func TestProfiles(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"), 16)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		s.AddPersonFacts(ctx, "ann", Source{Tier: TierInferred}, []string{"Likes: thing " + string(rune('a'+i))})
	}
	s.AddPersonFacts(ctx, "bob", Source{Tier: TierInferred}, []string{"Likes: chess"})
	if got, _ := s.PeopleWithoutProfile(ctx, 5); len(got) != 1 || got[0] != "ann" {
		t.Fatalf("without profile: %v", got)
	}
	if p, _ := s.GetProfile(ctx, "ann"); p.Text != "" {
		t.Fatalf("empty: %+v", p)
	}
	s.SetProfile(ctx, "ann", "Ann v1", "first")
	s.SetProfile(ctx, "ann", "Ann v2", "new job")
	p, _ := s.GetProfile(ctx, "ann")
	if p.Text != "Ann v2" || p.Reason != "new job" || p.Created.IsZero() {
		t.Fatalf("replace: %+v", p)
	}
	if got, _ := s.PeopleWithoutProfile(ctx, 5); len(got) != 0 {
		t.Fatalf("still listed: %v", got)
	}
	if h, _ := s.HasProfiles(ctx, []string{"ann", "bob"}); !h["ann"] || h["bob"] {
		t.Fatalf("has: %v", h)
	}

	// H3 merge: a name-only profile moves to the real person if they have none.
	ghost, _ := s.PersonByName(ctx, "Bill", time.Now())
	s.SetProfile(ctx, ghost.Key, "Bill from futsal", "first")
	if ok, err := s.MergePerson(ctx, ghost.Key, "bob"); !ok || err != nil {
		t.Fatalf("merge: %v %v", ok, err)
	}
	if p, _ := s.GetProfile(ctx, "bob"); p.Text != "Bill from futsal" {
		t.Fatalf("moved: %+v", p)
	}
	if p, _ := s.GetProfile(ctx, ghost.Key); p.Text != "" {
		t.Fatalf("left behind: %+v", p)
	}
}

// V3: which facts fold, who is due, and retiring keeps them as history.
func TestFoldFacts(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	words := []string{"chess", "opera", "sailing", "pottery", "jazz", "cycling", "baking", "poetry", "karate", "gardening"}
	for _, w := range words {
		s.AddPersonFacts(ctx, "ann", Source{Tier: TierInferred}, []string{"Interest: " + w})
	}
	kept := []string{"Alias: Annie", "Prefers: short replies", "Rule: no voice notes", "Birthday: in spring",
		"Plan: moving house on 12 March", "Phone: ask her", "Work: nurse since 2019"}
	s.AddPersonFacts(ctx, "ann", Source{Tier: TierOwner}, kept)
	s.AddPersonFacts(ctx, "ann", Source{Tier: TierSelf, Kind: KindState}, []string{"Mood: tired after the night shift"})
	s.AddPersonFacts(ctx, "ann", Source{Tier: TierInferred}, []string{"Opinion: the 2026 season was the best"})
	for _, w := range words[:3] {
		s.AddPersonFacts(ctx, "bob", Source{Tier: TierInferred}, []string{"Opinion: likes " + w})
	}

	f, err := s.FoldableFacts(ctx, "ann")
	if err != nil || len(f) != len(words)+1 {
		t.Fatalf("foldable: %d %v", len(f), err)
	}
	for _, x := range f {
		if !strings.HasPrefix(x.Text, "Interest: ") && !strings.HasPrefix(x.Text, "Opinion: ") {
			t.Fatalf("folds a kept fact: %q", x.Text)
		}
	}
	if f[0].Text != "Interest: chess" {
		t.Fatalf("oldest first: %q", f[0].Text)
	}
	if got, _ := s.FoldCandidates(ctx, nil, 3); len(got) != 2 || got[0] != "ann" || got[1] != "bob" {
		t.Fatalf("candidates, most first: %v", got)
	}
	if got, _ := s.FoldCandidates(ctx, nil, 4); len(got) != 1 || got[0] != "ann" {
		t.Fatalf("threshold: %v", got)
	}
	if got, _ := s.FoldCandidates(ctx, []string{"bob"}, 3); len(got) != 1 || got[0] != "bob" {
		t.Fatalf("only the given keys: %v", got)
	}

	ids := []int64{f[0].ID, f[1].ID, 999999}
	if n, err := s.RetireFacts(ctx, ids, FoldReason); err != nil || n != 2 {
		t.Fatalf("retire: %d %v", n, err)
	}
	if n, _ := s.RetireFacts(ctx, ids, FoldReason); n != 0 {
		t.Fatalf("retired twice: %d", n)
	}
	if valid, _ := s.SearchPersonFacts(ctx, []string{"ann"}, "chess", 10, false); len(valid) != 0 {
		t.Fatalf("retired fact still valid: %v", valid)
	}
	hist, _ := s.SearchPersonFacts(ctx, []string{"ann"}, "chess", 10, true)
	if len(hist) != 1 || hist[0].Valid() || hist[0].Reason != FoldReason {
		t.Fatalf("history: %+v", hist)
	}
	if f, _ := s.FoldableFacts(ctx, "ann"); len(f) != len(words)-1 {
		t.Fatalf("after retiring: %d", len(f))
	}
}
