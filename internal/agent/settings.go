package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kritzerenkrieg/wagoya/internal/llm"
)

// TurnEnv is a Claude Code run's environment under wagoya (O3): the model
// through the local proxy with the turn token as its key, and the control
// socket for `wagoya mcp`.
func TurnEnv(proxyURL, socket, model, token string) map[string]string {
	env := map[string]string{
		"ANTHROPIC_BASE_URL":                       proxyURL,
		"ANTHROPIC_AUTH_TOKEN":                     token,
		"ANTHROPIC_API_KEY":                        "",
		"WAGOYA_TURN":                              token,
		"WAGOYA_SOCKET":                            socket,
		"DISABLE_TELEMETRY":                        "1",
		"DISABLE_AUTOUPDATER":                      "1",
		"DISABLE_ERROR_REPORTING":                  "1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
	}
	if model != "" {
		for _, k := range []string{"ANTHROPIC_MODEL", "ANTHROPIC_SMALL_FAST_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL",
			"ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL"} {
			env[k] = model
		}
	}
	return env
}

// WriteSettings puts env in a Claude Code settings file in dir, mode 0640:
// dir is setgid to the run user's group, so only that user (and wagoya)
// can read the token. The token never goes on a command line.
func WriteSettings(dir string, env map[string]string) (string, error) {
	b, _ := json.Marshal(map[string]any{"env": env})
	f, err := os.CreateTemp(dir, "turn-*.json")
	if err != nil {
		return "", fmt.Errorf("settings: %w", err)
	}
	defer f.Close()
	if err := f.Chmod(0o640); err == nil {
		_, err = f.Write(b)
	}
	if err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("settings: %w", err)
	}
	return filepath.Abs(f.Name())
}

// TaskTurn is a task's turn under wagoya's proxy (O3): its settings file,
// what it has cost so far, and the release that ends it.
type TaskTurn struct {
	Settings string
	Stats    func() llm.Stats
	Release  func()
}
