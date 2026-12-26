package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/router"
)

// Person profiles (V1): a prose picture of each person, written by the
// curator from what they say over time and rewritten only when there is a
// reason, so understanding grows with the chat instead of resting on the
// recent transcript and scattered one-line facts.

const profilesSchema = `
CREATE TABLE IF NOT EXISTS person_profiles (
	person TEXT PRIMARY KEY,         -- person key
	text TEXT NOT NULL,
	reason TEXT NOT NULL DEFAULT '', -- why it was last rewritten
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
`

// MaxProfileWords caps a profile (V1, raised for V3's folding).
const MaxProfileWords = router.ProfileWords

// Profile is a person's profile.
type Profile struct {
	Person  string
	Text    string
	Reason  string
	Created time.Time
	Updated time.Time
}

// SetProfile stores (replaces) a person's profile.
func (s *Store) SetProfile(ctx context.Context, person, text, reason string) error {
	text = strings.TrimSpace(text)
	if person == "" || text == "" {
		return errors.New("profile needs a person and text")
	}
	now := s.now().Unix()
	_, err := s.db.ExecContext(ctx, `INSERT INTO person_profiles(person, text, reason, created_at, updated_at) VALUES (?,?,?,?,?)
		ON CONFLICT(person) DO UPDATE SET text = excluded.text, reason = excluded.reason, updated_at = excluded.updated_at`,
		person, text, strings.TrimSpace(reason), now, now)
	return err
}

// GetProfile returns a person's profile, or a zero Profile if none.
func (s *Store) GetProfile(ctx context.Context, person string) (Profile, error) {
	p := Profile{Person: person}
	var created, updated int64
	err := s.db.QueryRowContext(ctx, `SELECT text, reason, created_at, updated_at FROM person_profiles WHERE person = ?`, person).
		Scan(&p.Text, &p.Reason, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Profile{Person: person}, nil
	}
	if err != nil {
		return Profile{}, err
	}
	p.Created, p.Updated = time.Unix(created, 0), time.Unix(updated, 0)
	return p, nil
}

// HasProfiles reports which of keys have a profile.
func (s *Store) HasProfiles(ctx context.Context, keys []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, k := range keys {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM person_profiles WHERE person = ?`, k).Scan(&n); err != nil {
			return nil, err
		}
		out[k] = n > 0
	}
	return out, nil
}

// PeopleWithoutProfile returns people with at least minFacts valid facts and
// no profile, most facts first (V1: the one-time backfill).
func (s *Store) PeopleWithoutProfile(ctx context.Context, minFacts int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.person FROM person_facts f
		WHERE f.invalid_at IS NULL AND f.person NOT IN (SELECT person FROM person_profiles)
		GROUP BY f.person HAVING count(*) >= ? ORDER BY count(*) DESC, f.person`, minFacts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// mergeProfile moves a profile from one key to another inside a merge (H3):
// the destination's own profile wins; the source's is dropped either way.
func mergeProfile(ctx context.Context, tx *sql.Tx, from, to string) error {
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO person_profiles(person, text, reason, created_at, updated_at)
		SELECT ?, text, reason, created_at, updated_at FROM person_profiles WHERE person = ?`, to, from); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM person_profiles WHERE person = ?`, from)
	return err
}

// FoldReason used to mark facts folded into their person's profile (V3);
// folded facts are now deleted (AD3), so it is only read in old rows.
const FoldReason = "folded into profile"

// keepLabels are fact labels that stay facts when a profile is folded (V3):
// lookups (H3), standing preferences (K1) and precise details.
var keepLabels = map[string]bool{"alias": true, "name": true, "prefers": true, "rule": true, "birthday": true, "age": true,
	"contact": true, "phone": true, "email": true, "address": true, "account": true}

// describeLabels are labels that only describe who someone is; they fold
// even with a number or date in them (V3: the fold prompt keeps figures).
var describeLabels = map[string]bool{"interest": true, "opinion": true, "habit": true, "joke": true, "claim": true,
	"likes": true, "dislikes": true, "preference": true}

// Foldable reports whether a valid fact belongs in its person's profile
// (V3): not a state (K4), not a kept label, and, outside the describing
// labels, no number or date, which a prose profile would blur.
func Foldable(f Fact) bool {
	if f.Kind == KindState {
		return false
	}
	label, body := factLabel(f.Text)
	switch {
	case keepLabels[label]:
		return false
	case describeLabels[label]:
		return true
	}
	return !strings.ContainsAny(body, "0123456789")
}

// FoldableFacts returns a person's valid foldable facts, oldest first (V3).
func (s *Store) FoldableFacts(ctx context.Context, key string) ([]Fact, error) {
	if err := s.expireStates(ctx); err != nil {
		return nil, err
	}
	facts, err := s.queryFacts(ctx, 1<<30, map[int64]bool{}, nil,
		`SELECT `+factCols+` FROM person_facts f WHERE f.person = ? AND f.invalid_at IS NULL ORDER BY f.id`, key)
	if err != nil {
		return nil, err
	}
	out := facts[:0]
	for _, f := range facts {
		if Foldable(f) {
			out = append(out, f)
		}
	}
	return out, nil
}

// FoldCandidates returns the people among keys (all people if keys is nil)
// with at least min valid foldable facts, most first (V3).
func (s *Store) FoldCandidates(ctx context.Context, keys []string, min int) ([]string, error) {
	if err := s.expireStates(ctx); err != nil {
		return nil, err
	}
	facts, err := s.queryFacts(ctx, 1<<30, map[int64]bool{}, nil,
		`SELECT `+factCols+` FROM person_facts f WHERE f.invalid_at IS NULL ORDER BY f.id`)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	n := map[string]int{}
	for _, f := range facts {
		if (keys == nil || want[f.Person]) && Foldable(f) {
			n[f.Person]++
		}
	}
	var out []string
	for k, c := range n {
		if c >= min {
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if n[out[i]] != n[out[j]] {
			return n[out[i]] > n[out[j]]
		}
		return out[i] < out[j]
	})
	return out, nil
}

// DropFacts deletes still-valid facts by id in one transaction (AD3: a fact
// folded into a profile is gone, not kept as history; the profile is the
// only copy, which is why the bot copies the database before a fold). Their
// vectors go with them, by trigger. It returns how many it dropped.
func (s *Store) DropFacts(ctx context.Context, ids []int64) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n := 0
	for _, id := range ids {
		res, err := tx.ExecContext(ctx, `DELETE FROM person_facts WHERE id = ? AND invalid_at IS NULL`, id)
		if err != nil {
			return 0, err
		}
		c, _ := res.RowsAffected()
		n += int(c)
	}
	return n, tx.Commit()
}
