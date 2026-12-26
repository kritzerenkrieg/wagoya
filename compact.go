package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/llm"
	"github.com/kritzerenkrieg/wagoya/internal/router"
	"github.com/kritzerenkrieg/wagoya/internal/store"
)

// AC1: the fact compaction pass. Facts that repeat or overlap are rewritten
// into one, and the rows the rewrite absorbed are deleted: the table holds
// only what is true. One cheap model call per person, one transaction per
// person, on a copy of the database (the only undo there is).

// compactMinFacts is how many valid facts a person needs for a compaction.
const compactMinFacts = 2

// compactReport is what one compaction pass did.
type compactReport struct {
	people   int    // people with enough facts to compact
	rewrites int    // facts written
	deleted  int    // rows absorbed and deleted
	backup   string // the database copy taken first
	stopped  string // why it stopped early, "" if it ran through
}

// compactFacts compacts the valid facts of every person with at least
// compactMinFacts of them (or only the given keys), one person at a time.
func (b *bot) compactFacts(ctx context.Context, keys []string) compactReport {
	rep := compactReport{}
	if b.curatorLLM() == nil {
		rep.stopped = "no model"
		return rep
	}
	people, err := b.db.PeopleWithFacts(ctx, compactMinFacts)
	if err != nil {
		log.Printf("fact compaction: %v", err)
		rep.stopped = "could not list people"
		return rep
	}
	if keys != nil {
		want := map[string]bool{}
		for _, k := range keys {
			want[k] = true
		}
		people = people[:0]
		for _, k := range people {
			if want[k] {
				people = append(people, k)
			}
		}
	}
	if len(people) == 0 {
		rep.stopped = "nothing to compact"
		return rep
	}
	if rep.backup, err = b.backupDB(ctx); err != nil {
		log.Printf("fact compaction: backup: %v", err)
		rep.stopped = "the database copy failed, so nothing was touched"
		return rep
	}
	rep.people = len(people)
	for i, k := range people {
		if b.overBudget(ctx) { // M3
			rep.stopped = fmt.Sprintf("over the daily budget with %d people left", len(people)-i)
			break
		}
		facts, err := b.db.SearchPersonFacts(ctx, []string{k}, "", 1<<30, false)
		if err != nil {
			log.Printf("fact compaction %s: %v", k, err)
			continue
		}
		if len(facts) < compactMinFacts {
			continue
		}
		store.SortByID(facts)
		name, _ := b.db.PersonName(ctx, k)
		var rewritten, deleted int
		for _, batch := range compactBatches(facts) {
			merges, err := b.askCompact(ctx, k, batch)
			if err != nil {
				log.Printf("fact compaction %s: %v", k, err)
				continue
			}
			if len(merges) == 0 {
				continue
			}
			b.curMu.Lock() // not while a curator pass writes the same person
			r, d, err := b.db.CompactFacts(ctx, k, merges)
			b.curMu.Unlock()
			if err != nil {
				log.Printf("fact compaction %s: %v", k, err)
				continue
			}
			rewritten += r
			deleted += d
		}
		rep.rewrites += rewritten
		rep.deleted += deleted
		if rewritten > 0 || deleted > 0 {
			log.Printf("fact compaction: %s (%s): %d facts rewritten, %d rows deleted", name, k, rewritten, deleted)
		}
	}
	return rep
}

// compactBatch caps how many facts one compaction call sees: a person with
// hundreds of facts would otherwise spend the call's whole output budget
// thinking and answer nothing.
const compactBatch = 60

// compactBatches splits a person's facts into call-sized batches, same label
// together (that is where repeats are) and oldest first within a label.
func compactBatches(facts []store.Fact) [][]store.Fact {
	groups := map[string][]store.Fact{}
	var labels []string
	for _, f := range facts {
		l := ""
		if i := strings.IndexByte(f.Text, ':'); i > 0 && i <= 20 {
			l = strings.ToLower(strings.TrimSpace(f.Text[:i]))
		}
		if _, ok := groups[l]; !ok {
			labels = append(labels, l)
		}
		groups[l] = append(groups[l], f)
	}
	var out [][]store.Fact
	var cur []store.Fact
	for _, l := range labels {
		for _, f := range groups[l] {
			if len(cur) >= compactBatch {
				out = append(out, cur)
				cur = nil
			}
			cur = append(cur, f)
		}
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// askCompact runs the compaction call for one batch and turns its reply into
// merges. The rows are checked again when the merges are applied, so a fact
// the curator changed during the call is simply skipped.
func (b *bot) askCompact(ctx context.Context, key string, facts []store.Fact) ([]store.FactMerge, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	name, _ := b.db.PersonName(ctx, key)
	offered := make([]router.CompactFact, len(facts))
	byID := make(map[int64]string, len(facts))
	for i, f := range facts {
		offered[i] = router.CompactFact{ID: f.ID, Text: f.Text}
		byID[f.ID] = f.Text
	}
	var st llm.Stats
	out, err := b.curatorLLM().Reply(llm.WithStats(ctx, &st), router.FactCompactSystem, router.FactCompactPrompt(name, offered), nil, nil)
	b.account("fact compaction "+key, st)
	if err != nil {
		return nil, err
	}
	var merges []store.FactMerge
	for _, m := range router.ParseFactCompact(out, byID) {
		merges = append(merges, store.FactMerge{Keep: m.IDs[0], Absorb: m.IDs[1:], Text: m.Text})
	}
	return merges, nil
}

// backupDB copies the database into the data folder's backup/ directory
// (AC1) and returns the copy's path.
func (b *bot) backupDB(ctx context.Context) (string, error) {
	dir := filepath.Join(b.cfg.DataDir, "backup")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "bot-"+time.Now().Format("20060102-150405")+".db")
	if err := b.db.Backup(ctx, path); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// Text is the !compact report.
func (r compactReport) Text() string {
	var b strings.Builder
	switch {
	case r.people == 0:
		b.WriteString("Nothing to compact.")
	case r.rewrites == 0 && r.deleted == 0:
		fmt.Fprintf(&b, "Checked %d people; no facts repeated, so nothing was rewritten.", r.people)
	default:
		fmt.Fprintf(&b, "Compacted %d people: %d facts rewritten, %d absorbed rows deleted.", r.people, r.rewrites, r.deleted)
	}
	if r.backup != "" {
		fmt.Fprintf(&b, "\nDatabase copy: %s", r.backup)
	}
	if r.stopped != "" {
		b.WriteString("\nStopped: " + r.stopped + ".")
	}
	return b.String()
}
