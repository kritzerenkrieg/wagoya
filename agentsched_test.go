package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/agent"
	"github.com/kritzerenkrieg/wagoya/internal/config"
	"github.com/kritzerenkrieg/wagoya/internal/store"
)

func writeSchedule(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, scheduleFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// AA1: a bad entry is skipped with a warning, the others still load.
func TestLoadSchedule(t *testing.T) {
	dir := t.TempDir()
	if ts, w := loadSchedule(dir); len(ts)+len(w) != 0 {
		t.Fatalf("no file: %v %v", ts, w)
	}
	writeSchedule(t, dir, `[
		{"name":"diary","at":"21:00","task":" write it "},
		{"name":"diary","at":"22:00","task":"again"},
		{"name":"Bad Name","at":"21:00","task":"x"},
		{"name":"late","at":"25:00","task":"x"},
		{"name":"empty","at":"21:00","task":" "}]`)
	ts, w := loadSchedule(dir)
	if len(ts) != 1 || ts[0].Task != "write it" || ts[0].hour != 21 || len(w) != 4 {
		t.Fatalf("got %+v, warnings %q", ts, w)
	}
	for _, bad := range []string{`{"name":"x"}`, `[{"name":"x","att":"21:00","task":"x"}]`, `[] []`, ``} {
		writeSchedule(t, dir, bad)
		if ts, w := loadSchedule(dir); len(ts) != 0 || len(w) != 1 {
			t.Errorf("%q: %v %q", bad, ts, w)
		}
	}
}

// AA1: once a day, catching up within the grace, also past midnight; a new
// task waits for its next time.
func TestSchedAction(t *testing.T) {
	zone := time.FixedZone("x", 7*3600)
	task := schedTask{hour: 21}
	on := func(day, h, m int) time.Time { return time.Date(2026, 3, day, h, m, 0, 0, zone) }
	for _, c := range []struct {
		name        string
		now         time.Time
		last, day   string
		start, mark bool
	}{
		{"before its time", on(2, 20, 59), "2026-03-01", "2026-03-01", false, false},
		{"on time", on(2, 21, 0), "2026-03-01", "2026-03-02", true, true},
		{"already ran", on(2, 21, 1), "2026-03-02", "2026-03-02", false, false},
		{"down until after midnight", on(3, 1, 0), "2026-03-01", "2026-03-02", true, true},
		{"too late", on(3, 9, 1), "2026-03-01", "2026-03-02", false, true},
		{"new, past its time", on(2, 22, 0), "", "2026-03-02", false, true},
		{"month start", on(1, 1, 0), "2026-02-27", "2026-02-28", true, true},
	} {
		at := task.latest(c.now)
		start, mark := schedAction(at, c.now, c.last)
		if at.Format(time.DateOnly) != c.day || start != c.start || mark != c.mark {
			t.Errorf("%s: day %s start %v mark %v", c.name, at.Format(time.DateOnly), start, mark)
		}
	}
}

// AA1, R1, B9, M3: runs start once, only for a whitelisted owner, in their
// DM, and wait while the day's budget is used up.
func TestRunAgentSchedule(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "b.db"), 16)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	type run struct {
		r    agentRequest
		task string
	}
	runs := make(chan run, 8)
	b := &bot{db: db, agent: &agent.Runner{Customs: agent.Customs{Dir: dir}}, wlLID: map[string]bool{"111": true},
		cfg:        &config.Config{WhitelistPN: map[string]bool{"62800": true, "62801": true}},
		startAgent: func(r agentRequest, task string) { runs <- run{r, task} }}
	none := func(when string) {
		t.Helper()
		select {
		case r := <-runs:
			t.Fatalf("%s: started %+v", when, r)
		case <-time.After(50 * time.Millisecond):
		}
	}
	writeSchedule(t, dir, `[
		{"name":"diary","at":"21:00","to":"111","task":"write the diary"},
		{"name":"stranger","at":"21:00","to":"999","task":"no"},
		{"name":"nobody","at":"21:00","task":"no"}]`)
	day := time.Date(2026, 3, 2, 0, 0, 0, 0, time.Local)
	b.runAgentSchedule(day.Add(12 * time.Hour))
	none("before its time")

	db.AddSpend(context.Background(), today(), dailyBudget)
	b.runAgentSchedule(day.Add(21 * time.Hour))
	none("over budget")
	if !strings.Contains(b.schedNote, "budget") || !strings.Contains(b.schedNote, "stranger") || !strings.Contains(b.schedNote, "nobody") {
		t.Fatalf("note: %q", b.schedNote)
	}
	db.AddSpend(context.Background(), today(), -dailyBudget)

	b.runAgentSchedule(day.Add(21*time.Hour + time.Minute))
	select {
	case r := <-runs:
		if r.r.chatKey != "111@lid" || r.r.group || r.r.e != nil || !strings.Contains(r.task, "write the diary") || !strings.Contains(r.task, "2026-03-02 21:00") {
			t.Fatalf("run: %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not started")
	}
	b.runAgentSchedule(day.Add(21*time.Hour + 2*time.Minute))
	none("second time the same day")

	if s := b.agentCommand(nil); !strings.Contains(s, "Daily at 21:00: diary") || !strings.Contains(s, "stranger (off:") {
		t.Fatalf("!agent: %q", s)
	}
}
