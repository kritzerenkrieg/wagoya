package config

import (
	"strings"
	"testing"
	"time"
)

func TestParseWhitelist(t *testing.T) {
	pn, err := ParseWhitelist(" 6281234567890, 6289876543210 ,, ")
	if err != nil || !pn["6281234567890"] || !pn["6289876543210"] || len(pn) != 2 {
		t.Fatalf("phone numbers: %v %v", pn, err)
	}
	// B9: digits with country code only.
	for _, bad := range []string{"+6281234567890", "62 812-3456-7890", "123456789@lid", "6281:3", "abc"} {
		if _, err := ParseWhitelist("6281234567890," + bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// ready sets the keys v2 needs (O10) and clears the retired ones.
func ready(t *testing.T) {
	for _, k := range append(RetiredKeys, "OPENROUTER_MODEL", "AGENT_MODEL", "WHITELIST") {
		t.Setenv(k, "")
	}
	t.Setenv("OPENROUTER_API_KEY", "k")
	t.Setenv("AGENT_COMMAND", "sudo -n -u a /run-a")
	t.Setenv("GUEST_COMMAND", "sudo -n -u g /run-g")
}

// O10: Claude Code on OpenRouter is the only path; its key and both
// launchers are required, and retired keys are reported.
func TestRequired(t *testing.T) {
	ready(t)
	c, err := Load()
	if err != nil || c.Model != "deepseek/deepseek-v4.1-flash-1017" || c.AgentModel != c.Model || len(c.GuestCommand) != 5 ||
		c.ProxyAddr != "127.0.0.1:3230" || c.ReplyMaxTurns != 30 || c.RunDir != "run" || len(c.IgnoredKeys) != 0 {
		t.Fatalf("config: %+v %v", c, err)
	}
	t.Setenv("DEFAULT_PROVIDER", "anthropic")
	t.Setenv("ANTHROPIC_EFFORT", "high")
	if c, err = Load(); err != nil || len(c.IgnoredKeys) != 2 {
		t.Fatalf("retired keys: %v %v", c.IgnoredKeys, err)
	}
	for _, k := range []string{"OPENROUTER_API_KEY", "AGENT_COMMAND", "GUEST_COMMAND"} {
		ready(t)
		t.Setenv(k, "")
		if _, err := Load(); err == nil {
			t.Errorf("loaded without %s", k)
		}
	}
	ready(t)
	t.Setenv("WHITELIST", "+62 812")
	if _, err := Load(); err == nil {
		t.Fatal("bad WHITELIST accepted")
	}
}

func TestEmbedModel(t *testing.T) {
	ready(t)
	t.Setenv("EMBED_MODEL", "")
	if c, _ := Load(); c.EmbedModel != "openai/text-embedding-3-small" {
		t.Fatalf("default: %q", c.EmbedModel)
	}
	t.Setenv("EMBED_MODEL", "off")
	if c, _ := Load(); c.EmbedModel != "" {
		t.Fatalf("off: %q", c.EmbedModel)
	}
}

// W2: CONTEXT_TOKENS is the one cap on a call, default 1,000,000, at least 32,000.
func TestContextTokens(t *testing.T) {
	ready(t)
	t.Setenv("CONTEXT_TOKENS", "")
	if c, err := Load(); err != nil || c.ContextTokens != 1000000 {
		t.Fatalf("default: %v %v", c, err)
	}
	t.Setenv("CONTEXT_TOKENS", "200000")
	if c, err := Load(); err != nil || c.ContextTokens != 200000 {
		t.Fatalf("set: %v", err)
	}
	t.Setenv("CONTEXT_TOKENS", "8000")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "at least 32000") {
		t.Fatalf("too small: %v", err)
	}
}

// O13: the owner's tasks have no step or time limit unless .env sets one.
func TestAgentLimits(t *testing.T) {
	ready(t)
	t.Setenv("AGENT_TIMEOUT", "")
	t.Setenv("AGENT_MAX_TURNS", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.AgentTimeout != 0 || c.AgentMaxTurns != 0 {
		t.Errorf("defaults %v, %d", c.AgentTimeout, c.AgentMaxTurns)
	}
	t.Setenv("AGENT_TIMEOUT", "15m")
	t.Setenv("AGENT_MAX_TURNS", "60")
	if c, err = Load(); err != nil || c.AgentTimeout != 15*time.Minute || c.AgentMaxTurns != 60 {
		t.Errorf("set: %v %v %d", err, c.AgentTimeout, c.AgentMaxTurns)
	}
}
