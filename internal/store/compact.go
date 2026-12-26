package store

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"
)

// Fact compaction (AC1): a rewrite of a person's facts lands on one row and
// the rows it absorbed are deleted, so the table holds only facts that are
// true. There is no history to fall back on, which is why the bot copies the
// database before a pass.

// FactMerge is one rewritten fact and the rows it replaces, for
// CompactFacts. Keep is the row the rewrite lands on; it must be one of the
// merge's own facts.
type FactMerge struct {
	Keep   int64
	Absorb []int64 // the other rows the rewrite absorbs; deleted
	Text   string
}

// CompactFacts applies rewrites for one person in one transaction (AC1). The
// rewritten text lands on the kept row, with the highest tier of the group,
// its kind read from the label, and the newest valid_from, so a state keeps
// its clock; the absorbed rows are deleted. Rows that aren't this person's or
// aren't valid are ignored. A rewrite whose text another valid fact of the
// person already has is absorbed into that fact instead of failing the
// unique constraint. It returns how many rewrites landed and how many rows
// went.
func (s *Store) CompactFacts(ctx context.Context, key string, merges []FactMerge) (rewritten, absorbed int, err error) {
	if key == "" || len(merges) == 0 {
		return 0, 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	for _, m := range merges {
		ids := append([]int64{m.Keep}, m.Absorb...)
		rows, err := compactRows(ctx, tx, key, ids)
		if err != nil {
			return rewritten, absorbed, err
		}
		if len(rows) == 0 {
			continue
		}
		keep, ok := rows[m.Keep]
		if !ok { // the kept row isn't valid any more; keep the oldest of the rest
			for _, id := range ids {
				if f, ok := rows[id]; ok && (keep.ID == 0 || f.ValidFrom.Before(keep.ValidFrom)) {
					keep = f
				}
			}
		}
		text := strings.TrimSpace(m.Text)
		if text == "" || text == keep.Text && len(rows) == 1 {
			continue
		}
		var gone []int64
		for id := range rows {
			if id != keep.ID {
				gone = append(gone, id)
			}
		}
		// Another valid fact already saying this: the kept row is absorbed into it.
		var other int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM person_facts WHERE person = ? AND text = ? AND invalid_at IS NULL`,
			key, text).Scan(&other); err == nil && other != 0 {
			gone = append(gone, keep.ID)
		} else {
			tier, from := keep.Tier, keep.ValidFrom.Unix()
			for _, f := range rows {
				if f.Tier.rank() > tier.rank() {
					tier = f.Tier
				}
				if f.ValidFrom.Unix() > from {
					from = f.ValidFrom.Unix()
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE person_facts SET text = ?, tier = ?, kind = ?, valid_from = ? WHERE id = ?`,
				text, string(tier), string(ClassifyKind(text, tier)), from, keep.ID); err != nil {
				return rewritten, absorbed, err
			}
			rewritten++
		}
		for _, id := range gone {
			if _, err := tx.ExecContext(ctx, `DELETE FROM person_facts WHERE id = ? AND person = ?`, id, key); err != nil {
				return rewritten, absorbed, err
			}
			absorbed++
		}
	}
	return rewritten, absorbed, tx.Commit()
}

// compactRows returns the valid facts among ids that belong to key, by id.
func compactRows(ctx context.Context, tx *sql.Tx, key string, ids []int64) (map[int64]Fact, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(ids)+1)
	args = append(args, key)
	for _, id := range ids {
		args = append(args, id)
	}
	q := `SELECT ` + factCols + ` FROM person_facts f WHERE f.person = ? AND f.invalid_at IS NULL AND f.id IN (` +
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]Fact{}
	for rows.Next() {
		var f Fact
		var from, inv int64
		if err := rows.Scan(&f.ID, &f.Person, &f.Text, &f.Chat, &f.SaidBy, &f.Tier, &f.Kind, &from, &inv, &f.Reason); err != nil {
			return nil, err
		}
		f.ValidFrom = time.Unix(from, 0)
		out[f.ID] = f
	}
	return out, rows.Err()
}

// PeopleWithFacts returns the people with at least min valid facts, most
// facts first (AC1).
func (s *Store) PeopleWithFacts(ctx context.Context, min int) ([]string, error) {
	if err := s.expireStates(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT person FROM person_facts WHERE invalid_at IS NULL
		GROUP BY person HAVING count(*) >= ? ORDER BY count(*) DESC, person`, min)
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

// Backup writes a consistent copy of the database to path (AC1): the only
// undo for a compaction that deletes rows.
func (s *Store) Backup(ctx context.Context, path string) error {
	_, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

// SortByID orders facts oldest first, the order a compaction prompt shows
// them in.
func SortByID(fs []Fact) {
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].ID < fs[j].ID })
}
