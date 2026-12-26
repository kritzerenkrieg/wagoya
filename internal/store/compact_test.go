package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// AC1: a rewrite lands on the kept row with the group's highest tier, and the
// rows it absorbed are gone, not invalidated.
func TestCompactFacts(t *testing.T) {
	s, now := openTest(t)
	ctx := context.Background()
	s.UpsertPerson(ctx, "lidA", "lidA", "6281", "Mary", *now)
	s.AddPersonFacts(ctx, "lidA", Source{Chat: "g", Tier: TierInferred}, []string{"Likes: chess"})
	s.AddPersonFacts(ctx, "lidA", Source{Chat: "g", Tier: TierOwner}, []string{"Prefers: short replies"})
	s.AddPersonFacts(ctx, "lidA", Source{Chat: "g", Tier: TierSelf}, []string{"Prefers: replies in Indonesian"})
	facts, err := s.SearchPersonFacts(ctx, []string{"lidA"}, "", 30, false)
	if err != nil || len(facts) != 3 {
		t.Fatalf("facts: %v %v", texts(facts), err)
	}
	SortByID(facts)
	byText := map[string]Fact{}
	for _, f := range facts {
		byText[f.Text] = f
	}
	keep := byText["Prefers: short replies"]
	other := byText["Prefers: replies in Indonesian"]
	rewritten, absorbed, err := s.CompactFacts(ctx, "lidA", []FactMerge{{
		Keep:   keep.ID,
		Absorb: []int64{other.ID},
		Text:   "Prefers: short replies in Indonesian",
	}})
	if err != nil || rewritten != 1 || absorbed != 1 {
		t.Fatalf("compact: %d %d %v", rewritten, absorbed, err)
	}
	got, err := s.SearchPersonFacts(ctx, []string{"lidA"}, "", 30, false)
	if err != nil || len(got) != 2 {
		t.Fatalf("after: %v %v", texts(got), err)
	}
	var merged Fact
	for _, f := range got {
		if f.ID == keep.ID {
			merged = f
		}
	}
	if merged.Text != "Prefers: short replies in Indonesian" || merged.Tier != TierOwner {
		t.Fatalf("merged row: %+v", merged)
	}
	// Deleted, not invalidated: the absorbed row is gone even from history.
	if _, ok, _ := s.FactByID(ctx, other.ID); ok {
		t.Fatal("absorbed row still stored")
	}
}

// AC1: rows of another person, and rows already invalid, are left alone.
func TestCompactFactsIgnoresOtherPeople(t *testing.T) {
	s, now := openTest(t)
	ctx := context.Background()
	s.UpsertPerson(ctx, "lidA", "lidA", "6281", "Mary", *now)
	s.UpsertPerson(ctx, "lidB", "lidB", "6282", "John", *now)
	s.AddPersonFacts(ctx, "lidA", Source{Chat: "g", Tier: TierSelf}, []string{"Likes: chess"})
	s.AddPersonFacts(ctx, "lidB", Source{Chat: "g", Tier: TierSelf}, []string{"Likes: chess"})
	a, _ := s.SearchPersonFacts(ctx, []string{"lidA"}, "", 10, false)
	b, _ := s.SearchPersonFacts(ctx, []string{"lidB"}, "", 10, false)
	rewritten, absorbed, err := s.CompactFacts(ctx, "lidA", []FactMerge{{
		Keep: a[0].ID, Absorb: []int64{b[0].ID}, Text: "Likes: chess and go",
	}})
	if err != nil || rewritten != 1 || absorbed != 0 {
		t.Fatalf("compact: %d %d %v", rewritten, absorbed, err)
	}
	if got, _ := s.SearchPersonFacts(ctx, []string{"lidB"}, "", 10, false); len(got) != 1 || got[0].Text != "Likes: chess" {
		t.Fatalf("other person's fact changed: %v", texts(got))
	}
}

// AC1: a rewrite whose text the person already has is absorbed into that
// fact instead of tripping the unique constraint.
func TestCompactFactsIntoExistingText(t *testing.T) {
	s, now := openTest(t)
	ctx := context.Background()
	s.UpsertPerson(ctx, "lidA", "lidA", "6281", "Mary", *now)
	s.AddPersonFacts(ctx, "lidA", Source{Chat: "g", Tier: TierSelf}, []string{"Likes: chess"})
	s.AddPersonFacts(ctx, "lidA", Source{Chat: "g", Tier: TierSelf}, []string{"Likes: go"})
	facts, _ := s.SearchPersonFacts(ctx, []string{"lidA"}, "", 10, false)
	SortByID(facts)
	rewritten, absorbed, err := s.CompactFacts(ctx, "lidA", []FactMerge{{
		Keep: facts[0].ID, Absorb: []int64{facts[1].ID}, Text: "Likes: chess and go",
	}})
	if err != nil || rewritten != 1 || absorbed != 1 {
		t.Fatalf("compact: %d %d %v", rewritten, absorbed, err)
	}
	got, _ := s.SearchPersonFacts(ctx, []string{"lidA"}, "", 10, false)
	if len(got) != 1 || got[0].Text != "Likes: chess and go" {
		t.Fatalf("after: %v", texts(got))
	}
}

// AC1: the pass lists people by how many valid facts they have.
func TestPeopleWithFacts(t *testing.T) {
	s, now := openTest(t)
	ctx := context.Background()
	s.UpsertPerson(ctx, "lidA", "lidA", "6281", "Mary", *now)
	s.UpsertPerson(ctx, "lidB", "lidB", "6282", "John", *now)
	s.AddPersonFacts(ctx, "lidA", Source{Chat: "g", Tier: TierSelf}, []string{"Likes: chess", "Likes: go", "Job: nurse"})
	s.AddPersonFacts(ctx, "lidB", Source{Chat: "g", Tier: TierSelf}, []string{"Likes: chess"})
	got, err := s.PeopleWithFacts(ctx, 2)
	if err != nil || len(got) != 1 || got[0] != "lidA" {
		t.Fatalf("people: %v %v", got, err)
	}
}

// AC1: the copy taken before a pass opens as a database with the facts in it.
func TestBackup(t *testing.T) {
	s, now := openTest(t)
	ctx := context.Background()
	s.UpsertPerson(ctx, "lidA", "lidA", "6281", "Mary", *now)
	s.AddPersonFacts(ctx, "lidA", Source{Chat: "g", Tier: TierSelf}, []string{"Likes: chess"})
	path := filepath.Join(t.TempDir(), "copy.db")
	if err := s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() == 0 {
		t.Fatalf("copy: %v %v", fi, err)
	}
	cp, err := Open(path, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	if got, _ := cp.SearchPersonFacts(ctx, []string{"lidA"}, "", 10, false); len(got) != 1 {
		t.Fatalf("facts in the copy: %v", texts(got))
	}
}
