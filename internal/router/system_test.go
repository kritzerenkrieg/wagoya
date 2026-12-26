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

// AB2: the prompt tells the agent to read the persona only from its block and
// never to claim a persona change without the tag in that reply.
func TestPersonaRule(t *testing.T) {
	for _, tools := range []bool{true, false} {
		p := SystemPrompt("Bot", "Persona text", tools)
		for _, want := range []string{"The <persona> block above is the only current persona", "Never say the persona was changed, updated, saved, written or had something removed unless that reply actually carries the <persona> tag"} {
			if !strings.Contains(p, want) {
				t.Errorf("tools=%v: prompt misses %q", tools, want)
			}
		}
	}
	if strings.Contains(ScheduledSystemPrompt("Bot", "Persona text", true), "Persona read, write and delete") {
		t.Error("scheduled prompt has the persona tag rule; it cannot set a persona")
	}
}
