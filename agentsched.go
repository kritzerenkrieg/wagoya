package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/types"
)

// AA1: the owner's daily agent tasks, from customs/schedule.json.

const (
	scheduleFile  = "schedule.json"
	scheduleGrace = 12 * time.Hour // how late a run may still start, as J10's one-offs
	scheduleMax   = 4000           // runes in a task
)

// schedTask is one entry: Task runs every day at At (the bot's time zone,
// !time) as a task of the owner To, a whitelisted number or LID.
type schedTask struct {
	Name string `json:"name"`
	At   string `json:"at"` // HH:MM
	To   string `json:"to"` // may be left out with one whitelisted number
	Task string `json:"task"`

	hour, min int
}

var schedName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// loadSchedule reads the schedule in dir, again for every round (as R9). A
// missing file is an empty schedule; a bad entry is skipped with a warning.
func loadSchedule(dir string) (tasks []schedTask, warnings []string) {
	raw, err := os.ReadFile(filepath.Join(dir, scheduleFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []string{err.Error()}
	}
	var all []schedTask
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields() // a misspelt key must not be ignored
	err = dec.Decode(&all)
	if err == nil && dec.Decode(new(any)) != io.EOF {
		err = errors.New("text after the list")
	}
	if err != nil {
		return nil, []string{"not a list of tasks: " + err.Error()}
	}
	seen := map[string]bool{}
	for i, t := range all {
		at, err := time.Parse("15:04", t.At)
		t.Task = strings.TrimSpace(t.Task)
		bad := ""
		switch {
		case !schedName.MatchString(t.Name):
			bad = "name must be a-z, 0-9 and -, at most 40 characters"
		case seen[t.Name]:
			bad = "the name is already used"
		case err != nil:
			bad = "at must be a time like 21:00"
		case t.Task == "" || len([]rune(t.Task)) > scheduleMax:
			bad = fmt.Sprintf("task must be 1 to %d characters", scheduleMax)
		}
		if bad != "" {
			warnings = append(warnings, fmt.Sprintf("entry %d (%q) skipped: %s", i+1, t.Name, bad))
			continue
		}
		seen[t.Name] = true
		t.hour, t.min = at.Hour(), at.Minute()
		tasks = append(tasks, t)
	}
	return tasks, warnings
}

// latest is the task's most recent scheduled time, at or before now.
func (t schedTask) latest(now time.Time) time.Time {
	at := time.Date(now.Year(), now.Month(), now.Day(), t.hour, t.min, 0, 0, now.Location())
	if at.After(now) {
		at = time.Date(now.Year(), now.Month(), now.Day()-1, t.hour, t.min, 0, 0, now.Location())
	}
	return at
}

// schedAction says whether to start the run set for at, and whether to record
// its day. last is the last recorded day, "" for a new task, which waits for
// its next time instead of running at once. Days compare as text.
func schedAction(at, now time.Time, last string) (start, mark bool) {
	switch day := at.Format(time.DateOnly); {
	case last == "":
		return false, true
	case last >= day:
		return false, false
	}
	return now.Sub(at) <= scheduleGrace, true
}

// schedOwner is the DM a scheduled task belongs to. Only a whitelisted
// number or LID will do (R1, B9).
func (b *bot) schedOwner(ctx context.Context, to string) (types.JID, error) {
	if to == "" {
		if len(b.cfg.WhitelistPN) != 1 {
			return types.JID{}, errors.New(`"to" is needed with more than one whitelisted number`)
		}
		for pn := range b.cfg.WhitelistPN {
			to = pn
		}
	}
	switch {
	case b.allowed(to, ""):
		return types.NewJID(to, types.HiddenUserServer), nil
	case b.allowed("", to):
		pn := types.NewJID(to, types.DefaultUserServer)
		if b.wa != nil {
			if lid, err := b.wa.Store.LIDs.GetLIDForPN(ctx, pn); err == nil && !lid.IsEmpty() {
				return types.NewJID(lid.User, types.HiddenUserServer), nil // where the DM's history is
			}
		}
		return pn, nil
	}
	return types.JID{}, errors.New(`"to" is not a whitelisted number`)
}

// schedPrompt is the task text for Claude Code: R3's, with where it came from.
func schedPrompt(t schedTask, at time.Time) string {
	return fmt.Sprintf("The owner's scheduled task %q, which they set up to run every day at %s. "+
		"This run is the one for %s. It was started by the schedule, not by a new message, so nobody may be there to answer questions.\n\n%s",
		t.Name, t.At, at.Format("Monday 2006-01-02 15:04 -07:00"), t.Task)
}

// runAgentSchedule starts the daily tasks that are due. A run's day is
// recorded before it starts, so it starts at most once. Over the day's cap
// (M3) it stays due, up to scheduleGrace.
func (b *bot) runAgentSchedule(now time.Time) {
	if b.agent == nil {
		return
	}
	ctx, cancel := context.WithTimeout(b.cutCtx(), time.Minute)
	defer cancel()
	tasks, warnings := loadSchedule(b.agent.Customs.Dir)
	note := strings.Join(warnings, "; ")
	for _, t := range tasks {
		if b.stopping() {
			return
		}
		chat, err := b.schedOwner(ctx, t.To)
		if err != nil {
			note += fmt.Sprintf("; %s: %v", t.Name, err)
			continue
		}
		key := "agentsched:" + t.Name
		last, err := b.db.Setting(ctx, key)
		if err != nil {
			log.Printf("agent schedule: %s: %v", t.Name, err)
			continue
		}
		at := t.latest(now)
		start, mark := schedAction(at, now, last)
		if start && b.overBudget(ctx) {
			note += fmt.Sprintf("; %s: waiting, today's budget is used up", t.Name)
			continue
		}
		if !mark {
			continue
		}
		if err := b.db.SetSetting(ctx, key, at.Format(time.DateOnly)); err != nil {
			log.Printf("agent schedule: %s: %v", t.Name, err)
			continue
		}
		if !start {
			log.Printf("agent schedule: %s: not run for %s (new, or too late)", t.Name, at.Format(time.DateOnly))
			continue
		}
		log.Printf("agent schedule: %s: starting the run for %s", t.Name, at.Format(time.DateOnly))
		run := b.runAgent
		if b.startAgent != nil {
			run = b.startAgent
		}
		go run(agentRequest{chat: chat, chatKey: chat.String(), label: "Scheduled task: " + t.Name}, schedPrompt(t, at))
	}
	if note = strings.TrimPrefix(note, "; "); note != b.schedNote { // once per change, not every round
		b.schedNote = note
		if note != "" {
			log.Printf("agent schedule: %s", note)
		}
	}
}

// scheduleText lists the schedule for !agent.
func (b *bot) scheduleText() string {
	tasks, warnings := loadSchedule(b.agent.Customs.Dir)
	var s strings.Builder
	for _, t := range tasks {
		fmt.Fprintf(&s, "\nDaily at %s: %s", t.At, t.Name)
		if _, err := b.schedOwner(context.Background(), t.To); err != nil {
			fmt.Fprintf(&s, " (off: %v)", err)
		}
	}
	for _, w := range warnings {
		s.WriteString("\n" + scheduleFile + ": " + w)
	}
	return s.String()
}
