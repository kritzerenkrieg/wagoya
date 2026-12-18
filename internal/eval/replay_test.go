package eval

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/config"
	"github.com/kritzerenkrieg/wagoya/internal/llm"
	"github.com/kritzerenkrieg/wagoya/internal/memtools"
	"github.com/kritzerenkrieg/wagoya/internal/router"
	"github.com/kritzerenkrieg/wagoya/internal/store"
)

// TestCuratorReplay replays real curator windows at each reasoning effort
// (an experiment for Y1; it never stamps the deploy gate). EVAL_REPLAY is a
// copy of a bot database; it is only read: every effort works on its own
// throwaway copy, through the same windows in the same order.
// EVAL_REPLAY_EFFORTS (default "low,none") and EVAL_REPLAY_WINDOWS (default
// 12) pick what runs. Only counts are logged, never chat text.
func TestCuratorReplay(t *testing.T) {
	src := os.Getenv("EVAL_REPLAY")
	if src == "" {
		t.Skip("set EVAL_REPLAY=<copy of bot.db> to replay curator windows (real, paid model calls)")
	}
	config.LoadDotEnv("../../.env")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "openrouter" || cfg.OpenRouterKey == "" {
		t.Skip("the replay needs OpenRouter")
	}
	maxWin := 12
	fmt.Sscan(envOr("EVAL_REPLAY_WINDOWS", "12"), &maxWin)
	windows := replayWindows(t, src, maxWin)
	t.Logf("%d windows, %d lines", len(windows), func() (n int) {
		for _, w := range windows {
			n += len(w.lines)
		}
		return
	}())
	for _, effort := range strings.Split(envOr("EVAL_REPLAY_EFFORTS", "low,none"), ",") {
		r := replayAt(t, src, strings.TrimSpace(effort), cfg.Model, cfg.OpenRouterKey, windows)
		t.Logf("effort %-5s: %s, $%.4f, %d rounds, %d output tokens (%d thinking); %d facts saved, %d profiles rewritten, summaries %d words avg; %d tool errors %v",
			effort, r.took.Round(time.Second), r.st.Cost, r.st.Rounds, r.st.OutputTokens, r.st.ThinkingTokens, r.facts, r.profiles, r.summaryWords/max(1, len(windows)), r.errors, r.errKinds)
	}
}

type replayWindow struct {
	chat  string
	lines []router.Line
}

// replayWindows cuts each chat's stored window into passes of 20 lines,
// newest chats' passes interleaved, at most n in all.
func replayWindows(t *testing.T, src string, n int) []replayWindow {
	path := copyDB(t, src)
	db, err := store.Open(path, 120)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	chats := replayChats(t, path)
	var per [][]replayWindow
	for _, c := range chats {
		lines, err := db.History(context.Background(), c)
		if err != nil {
			t.Fatal(err)
		}
		var ws []replayWindow
		for i := 0; i+10 <= len(lines); i += 20 {
			ws = append(ws, replayWindow{chat: c, lines: lines[i:min(i+20, len(lines))]})
		}
		per = append(per, ws)
	}
	var out []replayWindow
	for i := 0; len(out) < n; i++ {
		added := false
		for _, ws := range per {
			if i < len(ws) && len(out) < n {
				out, added = append(out, ws[i]), true
			}
		}
		if !added {
			break
		}
	}
	return out
}

type replayResult struct {
	facts, profiles, errors, summaryWords int
	errKinds                              map[string]int
	st                                    llm.Stats
	took                                  time.Duration
}

// replayAt runs the windows at one effort on a fresh copy, as main.go's
// curate does (tool mode).
func replayAt(t *testing.T, src, effort, model, key string, windows []replayWindow) replayResult {
	db, err := store.Open(copyDB(t, src), 120)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := llm.NewOpenRouter(key, model, effort)
	r := replayResult{errKinds: map[string]int{}}
	start := time.Now()
	for _, w := range windows {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		handles := router.AssignHandles(w.lines, &router.Line{})
		keys := make([]string, 0, len(handles))
		for _, k := range handles {
			keys = append(keys, k)
		}
		facts, err := db.PersonFacts(ctx, keys)
		if err != nil {
			t.Fatal(err)
		}
		var people []router.Person
		names := map[string]string{}
		for i := 1; i <= len(handles); i++ {
			h := fmt.Sprintf("P%d", i)
			k := handles[h]
			name, _ := db.PersonName(ctx, k)
			f := facts[k]
			if len(f) > 40 {
				f = f[len(f)-40:]
			}
			prof, _ := db.GetProfile(ctx, k)
			people = append(people, router.Person{Handle: h, Name: name, Facts: f, Profile: prof.Text})
			names[h] = name
		}
		old, _ := db.Summary(ctx, w.chat)
		turn := &memtools.Turn{DB: db, Chat: w.chat, Handles: handles, Names: names}
		tools := turn.CuratorTools()
		for i := range tools {
			run, name := tools[i].Run, tools[i].Name
			tools[i].Run = func(ctx context.Context, in json.RawMessage) string {
				out := run(ctx, in)
				switch {
				case strings.HasPrefix(out, "error"):
					r.errors++
					r.errKinds[name+": "+errKind(out)]++
				case name == "update_profile":
					r.profiles++
				}
				return out
			}
		}
		var st llm.Stats
		out, err := c.Reply(llm.WithStats(ctx, &st), router.CuratorSystemTools, router.CuratorPrompt(people, w.lines, old), nil, tools)
		cancel()
		addStats(&r.st, st)
		if err != nil {
			t.Logf("effort %s: window failed: %v", effort, err)
			continue
		}
		r.facts += turn.Saved()
		if s := router.ParseSummaryFor(out, names); s != "" {
			r.summaryWords += len(strings.Fields(s))
			db.SetSummary(context.Background(), w.chat, s)
		}
	}
	r.took = time.Since(start)
	return r
}

// errKind is a tool error's first words, without anything the model wrote.
func errKind(out string) string {
	s := strings.TrimPrefix(out, "error: ")
	if i := strings.IndexAny(s, ";(\":"); i > 0 {
		s = s[:i]
	}
	if w := strings.Fields(s); len(w) > 6 {
		s = strings.Join(w[:6], " ")
	}
	return strings.TrimSpace(digits.ReplaceAllString(s, "N"))
}

var digits = regexp.MustCompile(`[0-9]+`)

func addStats(to *llm.Stats, st llm.Stats) {
	to.Cost += st.Cost
	to.Rounds += st.Rounds
	to.PromptTokens += st.PromptTokens
	to.OutputTokens += st.OutputTokens
	to.ThinkingTokens += st.ThinkingTokens
}

// replayChats lists the chats with stored messages, busiest first.
func replayChats(t *testing.T, path string) []string {
	raw, err := sql.Open("sqlite", path) // the driver store registers
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	rows, err := raw.Query(`SELECT chat FROM messages GROUP BY chat ORDER BY count(*) DESC`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

// copyDB copies the database file to a temporary directory.
func copyDB(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "bot.db")
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return dst
}
