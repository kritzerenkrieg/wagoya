package router

import (
	"strings"
	"testing"
	"time"
)

func TestPartOfDay(t *testing.T) {
	for h, want := range map[int]string{0: "night", 3: "night", 5: "dawn", 7: "early morning", 10: "mid-morning", 12: "midday", 13: "afternoon", 16: "late afternoon", 19: "evening", 23: "late evening"} {
		if got := partOfDay(time.Date(2026, 12, 15, h, 26, 0, 0, time.UTC)); !strings.Contains(got, want) {
			t.Errorf("partOfDay(%d:26) = %q, want %q", h, got, want)
		}
	}
}

// The reminder next to the request states the time itself (D13).
func TestReminderStatesTime(t *testing.T) {
	got := reminder(nil, false, time.Date(2026, 12, 15, 13, 26, 0, 0, time.UTC))
	if !strings.Contains(got, "It is now Tuesday 13:26, early afternoon") {
		t.Errorf("no time in the reminder:\n%s", got)
	}
	if strings.Contains(reminder(nil, false, time.Time{}), "It is now") {
		t.Error("a zero time must leave the line out")
	}
}
