// Package llm talks to the model through OpenRouter (G1, O10): the curator,
// digests and embeddings call it directly; reply turns are Claude Code's
// (O1), whose result this package parses.
package llm

import (
	"context"
	"encoding/json"
	"strings"
)

// Image is an image attached to the request (B8).
type Image struct {
	MediaType string
	Data      []byte
}

// FactSearch looks up stored facts about people in the chat (D7). person is
// a handle like "P1" or ""; query is words to look for or "" to list;
// history also returns facts that are no longer true (J1).
type FactSearch func(ctx context.Context, person, query string, history bool) string

// Tool is a client-side tool the model may call: search_facts, http_request
// or an MCP server's tool (D7, I1). Run gets the model's JSON input and
// returns the text result; errors are reported in that text.
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any // JSON Schema of the input object
	Run         func(ctx context.Context, input json.RawMessage) string
}

// Client sends one stateless request and returns the model's text.
type Client interface {
	// Reply asks the model; tools may be empty. Clients without tool support
	// ignore them, and the caller puts facts in the prompt instead.
	Reply(ctx context.Context, system, prompt string, img *Image, tools []Tool) (string, error)
	SupportsTools() bool
}

const maxToolRounds = 8

// CostReporter is implemented by clients that know what they spent (J6).
type CostReporter interface {
	Cost() float64 // USD
}

// FactSearchTool wraps a FactSearch as the search_facts tool (D7).
func FactSearchTool(search FactSearch) Tool {
	return Tool{
		Name: searchFactsName, Description: searchFactsDesc,
		Schema: map[string]any{"type": "object", "properties": searchFactsProps},
		Run: func(ctx context.Context, input json.RawMessage) string {
			var in struct {
				Person  string `json:"person"`
				Query   string `json:"query"`
				History bool   `json:"history"`
			}
			if json.Unmarshal(input, &in) != nil {
				return "invalid input"
			}
			return search(ctx, in.Person, in.Query, in.History)
		},
	}
}

// findTool returns the tool called name.
func findTool(tools []Tool, name string) (Tool, bool) {
	for _, t := range tools {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// anthropicTool converts a Tool for the Messages API.
// search_facts is the curator's and old clients' fact search (D7).
const (
	searchFactsName = "search_facts"
	searchFactsDesc = "Search your stored facts about people: anyone you know, from any chat, not only this one. " +
		"Facts are short and start with a label such as Name:, Origin:, Job:, Education:, Skills:, Likes: or Games:, so label words match well. Search with a few short keywords; with no match you get their newest facts instead. " +
		"Results are labelled with the handle, or the name for people not in this chat; people who share a name get an ID tag like Jack #9249, which you can pass as person. " +
		"Notes in brackets tell you how sure a fact is: [unverified] means someone else said it or it was inferred, so don't state it as certain; " +
		"[claim] and [joke] are talk, not facts; [state since ...] is short-lived. Higher-trust facts come first. Outdated facts are hidden unless you set history. Results look like \"fact 123 | P2: Job: nurse\"; the number is the id for invalidate_fact."
)

var searchFactsProps = map[string]any{
	"person":  map[string]any{"type": "string", "description": "Optional: a handle like P1, or a person's name (e.g. Jack) for someone from another chat. Empty searches everyone you know."},
	"query":   map[string]any{"type": "string", "description": "Keywords to look for. Empty, with a person, lists all of that person's facts."},
	"history": map[string]any{"type": "boolean", "description": "Optional: also show facts that are no longer true (old jobs, expired states), e.g. for \"what did he do before?\"."},
}

// MaxCallTokens caps the input of every model call (W2): CONTEXT_TOKENS,
// set once at startup (default 1,000,000, the current model's context). The
// prompt is fitted below it, leaving ToolHeadroom for tool rounds; if a
// round's results would still push the next call past it, they are withheld
// and the model answers with what it has.
var MaxCallTokens = 1_000_000

const ToolHeadroom = 16000

// resultBytesPerToken is a deliberately low estimate (more tokens per byte
// than usual), so the cap errs on the safe side.
const resultBytesPerToken = 2.5

const overLimitResult = "[Not shown: this reply has reached its token limit. Answer now with what you have, and say what you couldn't check.]"

// overLimit reports whether a call of prompt+output tokens plus these new
// tool results would pass MaxCallTokens.
func overLimit(prompt, output int, results []string) bool {
	n := 0
	for _, r := range results {
		n += len(r)
	}
	return prompt+output+int(float64(n)/resultBytesPerToken) > MaxCallTokens
}

// CLIResult is the {"type":"result"} event that ends a Claude Code
// stream-json run.
type CLIResult struct {
	SessionID         string             `json:"session_id"`
	IsError           bool               `json:"is_error"`
	Subtype           string             `json:"subtype"`
	Result            string             `json:"result"`
	CostUSD           float64            `json:"total_cost_usd"`
	NumTurns          int                `json:"num_turns"`
	PermissionDenials []PermissionDenial `json:"permission_denials"`
}

// PermissionDenial is a tool call Claude Code refused to run.
type PermissionDenial struct {
	ToolName  string          `json:"tool_name"`
	ToolUseID string          `json:"tool_use_id"`
	ToolInput json.RawMessage `json:"tool_input"`
}

// ParseCLIResult finds the last result event in stream-json output.
func ParseCLIResult(out []byte) (CLIResult, bool) {
	var r CLIResult
	found := false
	for _, l := range strings.Split(string(out), "\n") {
		var ev struct {
			Type string `json:"type"`
		}
		if json.Unmarshal([]byte(l), &ev) != nil || ev.Type != "result" {
			continue
		}
		var cur CLIResult
		if json.Unmarshal([]byte(l), &cur) == nil {
			r, found = cur, true
		}
	}
	return r, found
}
