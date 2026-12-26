package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/llm"
	"github.com/kritzerenkrieg/wagoya/internal/router"
	"github.com/kritzerenkrieg/wagoya/internal/store"
)

// backfillMinFacts is how many facts a person needs for a first profile
// written from them (V1).
const backfillMinFacts = 5

// backfillProfiles writes a first profile for everyone with enough stored
// facts and no profile yet (V1), one at a time. It runs once per start; once
// a person has a profile, the curator keeps it up to date.
func (b *bot) backfillProfiles() {
	if !b.curatorLLM().SupportsTools() {
		return // CLI mode: replies see every fact inline, and there is no read_profile
	}
	ctx := context.Background()
	keys, err := b.db.PeopleWithoutProfile(ctx, backfillMinFacts)
	if err != nil {
		log.Printf("profile backfill: %v", err)
		return
	}
	for _, k := range keys {
		if b.overBudget(ctx) { // M3
			log.Printf("profile backfill: over the daily budget, %d left for later", len(keys))
			return
		}
		b.backfillProfile(k)
	}
}

func (b *bot) backfillProfile(key string) {
	b.curMu.Lock() // not at the same time as a curator pass
	defer b.curMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if p, err := b.db.GetProfile(ctx, key); err != nil || p.Text != "" {
		return // a curator pass wrote one meanwhile
	}
	facts, err := b.db.PersonFacts(ctx, []string{key})
	if err != nil {
		log.Printf("profile backfill %s: %v", key, err)
		return
	}
	name, _ := b.db.PersonName(ctx, key)
	var st llm.Stats
	out, err := b.curatorLLM().Reply(llm.WithStats(ctx, &st), router.ProfileBackfillSystem, router.ProfileBackfillPrompt(name, facts[key]), nil, nil)
	b.account("profile backfill "+key, st)
	if err != nil {
		log.Printf("profile backfill %s: %v", key, err)
		return
	}
	text := router.ParseProfile(out, store.MaxProfileWords)
	if text == "" {
		log.Printf("profile backfill %s: no profile in the reply", key)
		return
	}
	if err := b.db.SetProfile(ctx, key, text, "first profile, from stored facts"); err != nil {
		log.Printf("profile backfill %s: %v", key, err)
		return
	}
	log.Printf("profile backfill: %s (%s) from %d facts, %d words", name, key, len(facts[key]), len(strings.Fields(text)))
}

// V3: facts that only say who a person is are folded into their profile,
// then retired as history.
const (
	foldThreshold = 30  // foldable facts added since the last fold that start a fold
	foldBatch     = 200 // facts folded per model call, oldest first
)

// foldProfiles folds the profiles of keys (everyone when nil) that have at
// least foldThreshold foldable facts, one person at a time.
func (b *bot) foldProfiles(keys []string) {
	if !b.curatorLLM().SupportsTools() {
		return // CLI mode: replies see facts inline, and there is no read_profile
	}
	ctx := context.Background()
	cands, err := b.db.FoldCandidates(ctx, keys, foldThreshold)
	if err != nil {
		log.Printf("profile fold: %v", err)
		return
	}
	for i, k := range cands {
		if b.overBudget(ctx) { // M3
			log.Printf("profile fold: over the daily budget, %d left for later", len(cands)-i)
			return
		}
		b.foldProfile(k)
	}
}

func (b *bot) foldProfile(key string) {
	b.curMu.Lock() // not at the same time as a curator pass
	defer b.curMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	name, _ := b.db.PersonName(ctx, key)
	ask := func(system, prompt string) (string, error) {
		var st llm.Stats
		out, err := b.curatorLLM().Reply(llm.WithStats(ctx, &st), system, prompt, nil, nil)
		b.account("profile fold "+key, st)
		return out, err
	}
	if _, err := b.backupDB(ctx); err != nil { // AD3: a fold deletes, so the copy is the only undo
		log.Printf("profile fold %s: backup: %v", key, err)
		return
	}
	n, err := foldPerson(ctx, b.db, key, name, ask, func() bool { return b.overBudget(ctx) })
	if err != nil {
		log.Printf("profile fold %s: %v (%d facts folded before)", key, err, n)
		return
	}
	p, _ := b.db.GetProfile(ctx, key)
	log.Printf("profile fold: %s (%s) from %d facts, %d words", name, key, n, len(strings.Fields(p.Text)))
}

// foldPerson folds key's foldable facts into their profile in batches,
// oldest first (V3): each batch is written into the profile by ask, the
// profile is saved, and only then is the batch deleted (AD3). A failed or
// over-long rewrite stops the fold and drops nothing of its batch. It
// returns how many facts were folded.
func foldPerson(ctx context.Context, db *store.Store, key, name string, ask func(system, prompt string) (string, error), over func() bool) (int, error) {
	facts, err := db.FoldableFacts(ctx, key)
	if err != nil {
		return 0, err
	}
	folded := 0
	for len(facts) > 0 {
		if folded > 0 && over() {
			return folded, errors.New("over the daily budget")
		}
		batch := facts[:min(foldBatch, len(facts))]
		facts = facts[len(batch):]
		prof, err := db.GetProfile(ctx, key)
		if err != nil {
			return folded, err
		}
		notes := make([]string, len(batch))
		ids := make([]int64, len(batch))
		for i, f := range batch {
			notes[i], ids[i] = f.String(), f.ID
		}
		out, err := ask(router.ProfileFoldSystem, router.ProfileFoldPrompt(name, prof.Text, notes))
		if err != nil {
			return folded, err
		}
		text := router.ParseProfile(out, 1<<20)
		for try := 1; try <= 2 && len(strings.Fields(text)) > store.MaxProfileWords; try++ { // V2
			short, err := ask(router.ProfileCompressSystem, router.ProfileCompressPrompt(text, store.MaxProfileWords-25*try))
			if err != nil {
				return folded, err
			}
			if short = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(short), "<profile>"), "</profile>")); short != "" {
				text = router.StripHandles(router.DropIdentityMerges(short), nil)
			}
		}
		switch n := len(strings.Fields(text)); {
		case n == 0:
			return folded, errors.New("no profile in the reply")
		case n > store.MaxProfileWords:
			return folded, fmt.Errorf("profile still %d words after compaction", n)
		}
		if err := db.SetProfile(ctx, key, text, fmt.Sprintf("folded %d stored facts (V3)", len(batch))); err != nil {
			return folded, err
		}
		n, err := db.DropFacts(ctx, ids)
		folded += n
		if err != nil {
			return folded, err
		}
	}
	return folded, nil
}
