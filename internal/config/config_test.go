package config

import (
	"strings"
	"testing"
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

func clearProviders(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "OPENROUTER_API_KEY", "LLM_BASE_URL", "LLM_API_KEY",
		"LLM_MODEL", "DEFAULT_PROVIDER", "ANTHROPIC_MODEL", "ANTHROPIC_EFFORT", "OPENROUTER_MODEL", "OPENROUTER_EFFORT", "LLM_EFFORT", "WHITELIST"} {
		t.Setenv(k, "")
	}
}

func TestProvider(t *testing.T) {
	clearProviders(t)
	t.Setenv("DEFAULT_PROVIDER", "openrouter")
	if _, err := Load(); err == nil {
		t.Fatal("openrouter without key accepted")
	}
	t.Setenv("OPENROUTER_API_KEY", "k")
	c, err := Load()
	if err != nil || c.Provider != "openrouter" || c.Model != "deepseek/deepseek-v4.1-flash-1017" || len(c.IgnoredKeys) != 0 {
		t.Fatalf("openrouter config: %+v %v", c, err)
	}
	if _, ok := c.Ready["anthropic"]; ok || len(c.Ready) != 1 {
		t.Fatalf("ready without keys: %v", c.Ready)
	}
	t.Setenv("DEFAULT_PROVIDER", "")
	if _, err := Load(); err == nil {
		t.Fatal("anthropic without key accepted")
	}
	t.Setenv("ANTHROPIC_API_KEY", "a")
	t.Setenv("ANTHROPIC_EFFORT", "medium") // Y1: retired, ignored and reported
	if c, err = Load(); err != nil || c.Provider != "anthropic" || c.Model != "claude-haiku-5-5" || len(c.IgnoredKeys) != 1 || c.IgnoredKeys[0] != "ANTHROPIC_EFFORT" {
		t.Fatalf("anthropic config: %+v %v", c, err)
	}
	t.Setenv("LLM_BASE_URL", "https://api.example.com/v1")
	t.Setenv("LLM_API_KEY", "k")
	if _, err := Load(); err == nil {
		t.Fatal("openai without LLM_MODEL accepted")
	}
	t.Setenv("LLM_MODEL", "m")
	t.Setenv("LLM_EFFORT", "none")
	t.Setenv("DEFAULT_PROVIDER", "OpenAI")
	if c, err = Load(); err != nil || c.Provider != "openai" || c.Model != "m" || len(c.IgnoredKeys) != 2 || c.LLMBaseURL != "https://api.example.com/v1" {
		t.Fatalf("openai config: %+v %v", c, err)
	}
	// L13: every provider with credentials is ready to switch to.
	if len(c.Ready) != 3 || c.Ready["anthropic"].Model == "" || c.Ready["openrouter"].Model == "" {
		t.Fatalf("ready: %v", c.Ready)
	}
	t.Setenv("DEFAULT_PROVIDER", "gemini")
	if _, err := Load(); err == nil {
		t.Fatal("unknown provider accepted")
	}
	t.Setenv("DEFAULT_PROVIDER", "")
	t.Setenv("WHITELIST", "+62 812")
	if _, err := Load(); err == nil {
		t.Fatal("bad WHITELIST accepted")
	}
}

func TestEmbedModel(t *testing.T) {
	clearProviders(t)
	t.Setenv("ANTHROPIC_API_KEY", "a")
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("EMBED_MODEL", "")
	if c, _ := Load(); c.EmbedModel != "" {
		t.Fatalf("embeddings without an OpenRouter key: %q", c.EmbedModel)
	}
	t.Setenv("OPENROUTER_API_KEY", "k")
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
	clearProviders(t)
	t.Setenv("ANTHROPIC_API_KEY", "a")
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

// O1: claudecode is ready only with both launchers and the OpenRouter key.
func TestClaudeCodeProvider(t *testing.T) {
	clearProviders(t)
	t.Setenv("OPENROUTER_API_KEY", "k")
	t.Setenv("AGENT_COMMAND", "sudo -n -u a /run-a")
	t.Setenv("GUEST_COMMAND", "")
	t.Setenv("DEFAULT_PROVIDER", "claudecode")
	if _, err := Load(); err == nil {
		t.Fatal("claudecode without GUEST_COMMAND accepted")
	}
	t.Setenv("GUEST_COMMAND", "sudo -n -u g /run-g")
	c, err := Load()
	if err != nil || c.Provider != "claudecode" || c.Model != c.AgentModel || len(c.GuestCommand) != 5 || c.ProxyAddr != "127.0.0.1:3230" || c.ReplyMaxTurns != 30 || c.RunDir != "run" {
		t.Fatalf("claudecode config: %+v %v", c, err)
	}
	t.Setenv("AGENT_COMMAND", "")
	if _, err := Load(); err == nil {
		t.Fatal("GUEST_COMMAND without AGENT_COMMAND accepted")
	}
}
