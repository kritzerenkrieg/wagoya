package router

import (
	"strings"
	"testing"
)

// O12: a reply turn may act and make images; a scheduled message only chats.
func TestMediaRule(t *testing.T) {
	turn, sched := SystemPrompt("Bot", "", true), ScheduledSystemPrompt("Bot", "", true)
	if !strings.Contains(turn, "send_image") || strings.Contains(turn, "Pure chat") || strings.Contains(turn, "{{MEDIA}}") {
		t.Error("reply turn's media rule")
	}
	if !strings.Contains(sched, "Pure chat") || strings.Contains(sched, "{{MEDIA}}") {
		t.Error("scheduled media rule")
	}
}
