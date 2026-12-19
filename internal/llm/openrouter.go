package llm

// OpenRouter client (G1-G4): OpenAI-style chat completions over plain
// net/http, no extra dependency. search_facts runs as a function tool in a
// client loop, like the bot's own web tools (W1).

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const openRouterURL = "https://openrouter.ai/api/v1/chat/completions"

// imageFallbackNote is added when the model rejects the image (G4).
// It overrides F7's "start by saying what the photo shows": the model never
// got the photo, so it must not describe or guess it.
const imageFallbackNote = "\n\n[An image was attached, but your current model cannot see images, so you were not given it. This overrides any instruction above to describe the photo: say briefly that you couldn't see it, and never describe it or guess what it shows.]"

type orClient struct {
	key, model, effort, url string
	http                    *http.Client
	// compat is G5: a plain OpenAI-compatible API, not OpenRouter. It gets
	// reasoning_effort instead of OpenRouter's reasoning object, and none
	// of OpenRouter's provider routing (P2, P3) or headers.
	compat bool

	costMu sync.Mutex
	cost   float64 // USD reported by OpenRouter, summed over all requests (J6)
}

// Cost is the total USD OpenRouter reported for this client's requests.
func (c *orClient) Cost() float64 {
	c.costMu.Lock()
	defer c.costMu.Unlock()
	return c.cost
}

// NewOpenRouter returns a client for OpenRouter (G1). model is an OpenRouter
// slug such as "deepseek/deepseek-v4.1-flash-1017". It sends no OpenRouter
// server tools: web search and page reading are the bot's own tools (W1).
func NewOpenRouter(key, model, effort string) Client {
	return &orClient{key: key, model: model, effort: effort, url: openRouterURL,
		http: &http.Client{Timeout: 3 * time.Minute}}
}

// NewOpenAICompat returns a client for any OpenAI-compatible chat completions
// API (G5). baseURL is the API root, e.g. "https://api.abliteration.ai/v1".
func NewOpenAICompat(baseURL, key, model, effort string) Client {
	u := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(u, "/chat/completions") {
		u += "/chat/completions"
	}
	return &orClient{key: key, model: model, effort: effort, url: u, compat: true,
		http: &http.Client{Timeout: 3 * time.Minute}}
}

func (c *orClient) SupportsTools() bool { return true }

type orMessage struct {
	Role       string       `json:"role"`
	Content    any          `json:"content"` // string or []orPart
	ToolCalls  []orToolCall `json:"tool_calls,omitempty"`
	ToolCallID string       `json:"tool_call_id,omitempty"`
}

type orPart struct {
	Type     string      `json:"type"`
	Text     string      `json:"text,omitempty"`
	ImageURL *orImageURL `json:"image_url,omitempty"`
}

type orImageURL struct {
	URL string `json:"url"`
}

type orToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type orRequest struct {
	Model      string      `json:"model"`
	Messages   []orMessage `json:"messages"`
	Tools      []any       `json:"tools,omitempty"`
	ToolChoice string      `json:"tool_choice,omitempty"`
	MaxTokens  int         `json:"max_tokens"`
	// MaxToolCalls caps OpenRouter's server tool calls in one request (W8).
	MaxToolCalls int            `json:"max_tool_calls,omitempty"`
	Reasoning    map[string]any `json:"reasoning,omitempty"`
	Provider     map[string]any `json:"provider,omitempty"` // P2, P3
	// G5: OpenAI-style effort for compatible APIs; "none" turns thinking off.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

// cheapestFirst is P3: OpenRouter tries this model's providers cheapest
// first instead of balancing load across them. P7: only at fp8 or better;
// on fp4 the model broke prompt rules far more often.
var cheapestFirst = map[string]any{"sort": "price", "quantizations": precisionFloor}

var precisionFloor = []string{"fp8", "bf16", "fp16", "fp32"}

// CheapestFirst is a fresh copy of P3/P7's provider preferences, for
// requests wagoya forwards for Claude Code (O3).
func CheapestFirst() map[string]any {
	return map[string]any{"sort": "price", "quantizations": slices.Clone(precisionFloor)}
}

type orResponse struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content   string       `json:"content"`
			ToolCalls []orToolCall `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Provider string `json:"provider"` // who served it (P1)
	Usage    struct {
		Cost                float64 `json:"cost"`
		PromptTokens        int     `json:"prompt_tokens"`
		CompletionTokens    int     `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
		ServerToolUse struct {
			WebSearchRequests int `json:"web_search_requests"`
		} `json:"server_tool_use_details"`
	} `json:"usage"`
}

// orHTTPError is a non-2xx answer from OpenRouter.
type orHTTPError struct {
	Status int
	Body   string
}

func (e *orHTTPError) Error() string { return fmt.Sprintf("openrouter %d: %s", e.Status, e.Body) }

// orEffort maps EFFORT to OpenRouter's reasoning effort values; "none"
// turns reasoning off (OpenRouter and OpenAI-style APIs both take it).
func orEffort(e string) string {
	switch e {
	case "none", "minimal", "low", "medium", "high":
		return e
	case "xhigh", "max":
		return "high"
	}
	return "low"
}

// EffectiveEffort is the effort a provider's client really runs at for
// effort e (L13, Y1), with the mapping the clients use: Claude's for
// anthropic, OpenRouter's for openrouter and openai.
func EffectiveEffort(provider, e string) string {
	if provider == "anthropic" {
		return claudeEffort(e)
	}
	return orEffort(e)
}

func (c *orClient) tools(tools []Tool) []any {
	var t []any
	for _, tl := range tools {
		schema := tl.Schema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		t = append(t, map[string]any{"type": "function", "function": map[string]any{
			"name": tl.Name, "description": tl.Description, "parameters": schema,
		}})
	}
	return t
}

func (c *orClient) Reply(ctx context.Context, system, prompt string, img *Image, tools []Tool) (string, error) {
	out, err := c.reply(ctx, system, prompt, img, tools)
	var he *orHTTPError
	if img != nil && errors.As(err, &he) && (he.Status == http.StatusBadRequest || he.Status == http.StatusNotFound) {
		// G4: the model (or every provider for it) may not take images.
		log.Printf("openrouter rejected the image (%v); retrying without it", err)
		return c.reply(ctx, system, prompt+imageFallbackNote, nil, tools)
	}
	return out, err
}

func (c *orClient) reply(ctx context.Context, system, prompt string, img *Image, tools []Tool) (string, error) {
	var user any = prompt
	if img != nil {
		user = []orPart{
			{Type: "image_url", ImageURL: &orImageURL{URL: "data:" + img.MediaType + ";base64," + base64.StdEncoding.EncodeToString(img.Data)}},
			{Type: "text", Text: prompt},
		}
	}
	req := orRequest{
		Model:     c.model,
		Messages:  []orMessage{{Role: "system", Content: system}, {Role: "user", Content: user}},
		Tools:     c.tools(tools),
		MaxTokens: maxTokens(ctx),
		Reasoning: map[string]any{"effort": orEffort(c.effort), "exclude": true},
		Provider:  cheapestFirst,
	}
	if c.compat { // G5
		req.Reasoning, req.Provider, req.ReasoningEffort = nil, nil, orEffort(c.effort)
	}
	markupRetries := 0
	for round := 0; ; round++ {
		if len(tools) > 0 && round == maxToolRounds {
			req.ToolChoice = "none" // last round: answer with what it has
		}
		resp, err := c.post(ctx, req)
		if err != nil {
			return "", err
		}
		if round == 0 {
			reportPromptTokens(ctx, resp.Usage.PromptTokens) // J5
			if !c.compat {
				req.Provider = stickTo(resp.Provider) // P2
			}
		}
		if len(resp.Choices) == 0 {
			return "", errors.New("openrouter: no choices in response")
		}
		msg := resp.Choices[0].Message
		var calls []orToolCall
		for _, tc := range msg.ToolCalls {
			if !strings.HasPrefix(tc.Function.Name, "openrouter:") {
				calls = append(calls, tc)
			} else if st := statsFrom(ctx); st != nil && strings.Contains(tc.Function.Name, "search") {
				st.WebSearches++
			}
		}
		if len(calls) == 0 && len(tools) > 0 && round < maxToolRounds && markupRetries < 2 && toolMarkup.MatchString(msg.Content) {
			// The model wrote a tool call as text (DeepSeek's DSML), so it
			// never ran. Send it back once or twice to use real tool calls,
			// instead of returning a reply that claims it was done.
			markupRetries++
			log.Printf("openrouter: tool call written as text, retrying (%d)", markupRetries)
			req.Messages = append(req.Messages,
				orMessage{Role: "assistant", Content: strings.TrimSpace(toolMarkup.ReplaceAllString(msg.Content, ""))},
				orMessage{Role: "user", Content: "[Your last message wrote a tool call as text, so it did not run and nothing was done. " +
					"Make the call through the tool-calling interface now, or answer without it. Never say something was done unless a tool result says so.]"})
			continue
		}
		if len(calls) == 0 || len(tools) == 0 || round == maxToolRounds {
			if strings.TrimSpace(msg.Content) == "" && round > 0 {
				// Tool rounds ran out without an answer: one last call with
				// no tools, so the chat never gets silence.
				req.Tools, req.ToolChoice = nil, ""
				req.Messages = append(req.Messages, orMessage{Role: "user",
					Content: "[No more tool calls. Answer the request now with what you found, and say what you couldn't get.]"})
				if resp, err := c.post(ctx, req); err == nil && len(resp.Choices) > 0 {
					msg.Content = resp.Choices[0].Message.Content
				}
			}
			return stripToolMarkup(msg.Content), nil
		}
		req.Messages = append(req.Messages, orMessage{Role: "assistant", Content: msg.Content, ToolCalls: calls})
		results := make([]string, len(calls))
		for i, tc := range calls {
			results[i] = "unknown tool " + tc.Function.Name
			if t, ok := findTool(tools, tc.Function.Name); ok {
				args := json.RawMessage(tc.Function.Arguments)
				if len(args) == 0 {
					args = json.RawMessage("{}")
				}
				results[i] = t.Run(ctx, args)
			}
			log.Printf("tool %s -> %s", tc.Function.Name, firstLine(results[i], 80))
		}
		if overLimit(resp.Usage.PromptTokens, resp.Usage.CompletionTokens, results) { // W2
			log.Printf("tool results withheld: next call would pass %d tokens", MaxCallTokens)
			for i := range results {
				results[i] = overLimitResult
			}
			req.ToolChoice = "none"
		}
		for i, tc := range calls {
			req.Messages = append(req.Messages, orMessage{Role: "tool", ToolCallID: tc.ID, Content: results[i]})
		}
	}
}

func (c *orClient) post(ctx context.Context, body orRequest) (*orResponse, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Authorization", "Bearer "+c.key)
	hr.Header.Set("Content-Type", "application/json")
	if !c.compat {
		hr.Header.Set("X-Title", "wagoya")
	}
	res, err := c.http.Do(hr)
	if err != nil {
		return nil, fmt.Errorf("openrouter: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("openrouter: %w", err)
	}
	if res.StatusCode/100 != 2 {
		s := strings.TrimSpace(string(raw))
		if len(s) > 500 {
			s = s[:500]
		}
		return nil, &orHTTPError{Status: res.StatusCode, Body: s}
	}
	var out orResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("openrouter: bad response: %w", err)
	}
	if out.Error != nil {
		return nil, fmt.Errorf("openrouter: %s", out.Error.Message)
	}
	c.costMu.Lock()
	c.cost += out.Usage.Cost
	c.costMu.Unlock()
	if st := statsFrom(ctx); st != nil { // L4
		st.Cost += out.Usage.Cost
		st.Rounds++
		st.PromptTokens += out.Usage.PromptTokens
		st.OutputTokens += out.Usage.CompletionTokens
		st.ThinkingTokens += out.Usage.CompletionTokensDetails.ReasoningTokens
		st.CachedTokens += out.Usage.PromptTokensDetails.CachedTokens // P1
		if out.Provider != "" && !slices.Contains(st.Providers, out.Provider) {
			st.Providers = append(st.Providers, out.Provider)
		}
	}
	return &out, nil
}

// stickTo is P2: later rounds of one call go to the provider that answered
// the first, whose cache holds the shared prefix; others are the fallback,
// cheapest first (P3).
func stickTo(provider string) map[string]any {
	if provider == "" {
		return cheapestFirst
	}
	return map[string]any{"order": []string{provider}, "allow_fallbacks": true, "sort": "price", "quantizations": precisionFloor}
}

// firstLine is the start of s for logs.
func firstLine(s string, n int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > n {
		s = s[:n] + "…"
	}
	return s
}

// toolMarkup matches tool-call syntax some models (DeepSeek's "<｜DSML｜...")
// print as plain text when they can't call tools; it must never reach the chat.
var toolMarkup = regexp.MustCompile(`(?s)<[｜|]\s*DSML\s*[｜|].*`)

func stripToolMarkup(s string) string {
	if !toolMarkup.MatchString(s) {
		return s
	}
	out := strings.TrimSpace(toolMarkup.ReplaceAllString(s, ""))
	if out == "" {
		out = "I couldn't finish that: I ran out of tool calls before getting an answer."
	}
	return out
}
