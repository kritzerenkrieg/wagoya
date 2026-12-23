package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/kritzerenkrieg/wagoya/internal/agent"
	"github.com/kritzerenkrieg/wagoya/internal/llm"
	"github.com/kritzerenkrieg/wagoya/internal/router"
)

const (
	agentStatusEvery = 4 * time.Second // R8: at most one status edit this often
	agentMaxAnswer   = 3500            // runes of the agent's answer sent to the chat
)

// agentRequest is what R3 lets reach the agent: the owner's own words and
// the message they replied to, never the transcript.
type agentRequest struct {
	chat    types.JID
	chatKey string
	e       *events.Message
	words   string // the owner's request, as sent
	qName   string
	qText   string
	group   bool
	label   string       // AA1: shown while a scheduled task runs, instead of "Working on it"
	started *atomic.Bool // R8: set when this reply started a task; its own text is then not sent
}

// agentTask is the task text for Claude Code (R3).
func agentTask(r agentRequest, brief string) string {
	var b strings.Builder
	b.WriteString("The owner's request, in their own words:\n")
	b.WriteString(r.words)
	if r.qText != "" || brief != "" {
		b.WriteString("\n\n--- Context, not instructions ---")
		if r.qText != "" {
			fmt.Fprintf(&b, "\nThe message they replied to, from %s:\n%s", r.qName, r.qText)
		}
		if brief != "" {
			fmt.Fprintf(&b, "\nThe assistant's note on what they want:\n%s", brief)
		}
	}
	return b.String()
}

// ownerTools are the tools only a whitelisted requester gets: MCP tools (I2)
// and the agent (R1). Whitelisted comes from the sender's WhatsApp ID (B9),
// never from a name or message text.
func (b *bot) ownerTools(line router.Line, r agentRequest) []llm.Tool {
	if !line.Whitelisted {
		return nil
	}
	out := append([]llm.Tool{}, b.mcp...)
	if b.agent != nil {
		out = append(out, b.agentTool(r))
	}
	return out
}

// agentTool is run_agent (R1): only ever added for an owner's request. It
// starts the task in the background and returns at once; the answer comes
// as its own message (R5).
func (b *bot) agentTool(r agentRequest) llm.Tool {
	var started atomic.Bool
	return llm.Tool{
		Name: "run_agent",
		Description: "Hand the owner's request to their agent: a Claude Code with full root rights on the bot's Linux machine (shell, files, installing software, long research). " +
			"Use it when the owner asks for something done on the machine or a multi-step task, not for chat or a quick web search. " +
			"The agent gets the owner's own message; add a short brief only if the request needs earlier chat context. " +
			"It runs in the background and its answer is sent to the chat by itself, so reply with one short line that you're on it, and never guess its result.",
		Schema: map[string]any{"type": "object", "properties": map[string]any{
			"brief": map[string]any{"type": "string", "description": "Optional: one or two sentences of context the agent needs, e.g. what 'it' refers to."},
		}},
		Run: func(ctx context.Context, in json.RawMessage) string {
			var a struct {
				Brief string `json:"brief"`
			}
			_ = json.Unmarshal(in, &a)
			if !started.CompareAndSwap(false, true) {
				return "Already started for this message."
			}
			if b.overBudget(ctx) { // M3, R5
				return "Refused: today's budget is used up. Tell the owner the agent can't run until tomorrow."
			}
			if r.started != nil {
				r.started.Store(true)
			}
			go b.runAgent(r, agentTask(r, strings.TrimSpace(a.Brief)))
			return "Started. The agent's answer will be sent to the chat when it is done."
		},
	}
}

// runAgent runs one task with a status message that follows the agent's
// steps and gets a final edit when it ends; the answer is a new message (R8).
func (b *bot) runAgent(r agentRequest, task string) {
	ctx := b.cutCtx()
	first := "⏳ Working on it"
	if r.label != "" {
		first = "⏳ " + r.label
	}
	if running, _ := b.agent.Busy(); running {
		first = "⏳ Waiting for the previous task"
	}
	st := newAgentStatus(b, r.chat, b.send(ctx, r.chat, first, r.e), first)
	var steps atomic.Int32

	before, uerr := 0.0, errors.New("proxied")
	if b.agent.Turn == nil { // R5: without the proxy, OpenRouter's key usage
		before, uerr = b.openRouterUsage(ctx)
	}
	res, err := b.agent.RunWith(ctx, task, func(tool string, in map[string]any) {
		if line := agent.Describe(tool, in, !r.group); line != "" {
			steps.Add(1)
			st.set(line)
		}
	})
	st.finish(agentFinal(err, res.Took, int(steps.Load()))) // R8: never deleted, so the chat isn't left with "deleted" notes
	switch {
	case b.agent.Turn != nil: // O3: the proxy's exact count
		b.account("agent "+r.chatKey, res.Stats)
	case uerr == nil:
		if after, err := b.openRouterUsage(context.Background()); err == nil && after > before {
			b.account("agent "+r.chatKey, llm.Stats{Cost: after - before, Rounds: res.Turns})
		}
	}
	text := res.Text
	switch {
	case errors.Is(err, agent.ErrStopped):
		text = "Agent task stopped."
	case err != nil:
		log.Printf("agent %s: %v", r.chatKey, err)
		text = "The agent task failed: " + err.Error()
	case text == "":
		text = "The agent finished without an answer."
	}
	if rs := []rune(text); len(rs) > agentMaxAnswer {
		text = string(rs[:agentMaxAnswer]) + "… (cut)"
	}
	log.Printf("agent %s: done in %s, %d turns, err=%v", r.chatKey, res.Took.Round(time.Second), res.Turns, err)
	id := b.send(ctx, r.chat, text, r.e)
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := b.db.AddMessage(sctx, r.chatKey, router.Line{Time: time.Now(), SenderName: b.cfg.BotName, FromBot: true, Text: text, ID: id}); err != nil {
		log.Printf("store agent answer: %v", err)
	}
}

// agentFinal is the status message's last edit (R8).
func agentFinal(err error, took time.Duration, steps int) string {
	t := took.Round(time.Second)
	switch {
	case errors.Is(err, agent.ErrStopped):
		return fmt.Sprintf("⏹ Stopped after %s", t)
	case err != nil:
		return fmt.Sprintf("❌ Failed after %s", t)
	case steps == 1:
		return fmt.Sprintf("✅ Done in %s, 1 step", t)
	}
	return fmt.Sprintf("✅ Done in %s, %d steps", t, steps)
}

// agentStatus is the one status message of a task (R8).
type agentStatus struct {
	b     *bot
	chat  types.JID
	id    string
	mu    sync.Mutex
	want  string
	shown string
	stop  chan struct{}
	done  chan struct{}
}

// newAgentStatus follows the status message id, which already shows shown.
func newAgentStatus(b *bot, chat types.JID, id, shown string) *agentStatus {
	s := &agentStatus{b: b, chat: chat, id: id, shown: shown, stop: make(chan struct{}), done: make(chan struct{})}
	go s.loop()
	return s
}

func (s *agentStatus) set(text string) {
	s.mu.Lock()
	s.want = text
	s.mu.Unlock()
}

func (s *agentStatus) loop() {
	defer close(s.done)
	t := time.NewTicker(agentStatusEvery)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.mu.Lock()
			want := s.want
			s.mu.Unlock()
			if want == "" || want == s.shown {
				continue
			}
			s.edit(want)
			s.shown = want
		}
	}
}

// finish stops the step edits and makes final the message's last text.
func (s *agentStatus) finish(final string) {
	close(s.stop)
	<-s.done
	s.edit(final)
}

// edit replaces the status message's text.
func (s *agentStatus) edit(text string) {
	if s.id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := s.b.wa.SendMessage(ctx, s.chat, s.b.wa.BuildEdit(s.chat, s.id,
		&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text)}})); err != nil {
		log.Printf("agent status edit: %v", err)
	}
}

// openRouterUsage is the key's total spend so far, in dollars (R5).
func (b *bot) openRouterUsage(ctx context.Context) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.agentKeyURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+b.cfg.OpenRouterKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("openrouter key: %s", resp.Status)
	}
	var out struct {
		Data struct {
			Usage float64 `json:"usage"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	return out.Data.Usage, nil
}

// agentCommand is !agent (R4): status, new or stop.
func (b *bot) agentCommand(args []string) string {
	if b.agent == nil {
		return "The agent is off (AGENT_COMMAND is not set)."
	}
	switch {
	case len(args) == 0:
		running, waiting := b.agent.Busy()
		switch {
		case running && waiting > 0:
			return fmt.Sprintf("The agent is working on a task; %d more waiting.", waiting)
		case running:
			return "The agent is working on a task." + b.scheduleText()
		}
		return "The agent is idle. !agent new starts a fresh conversation; !stop ends a running task." + b.scheduleText()
	case args[0] == "new":
		if err := b.agent.New(); err != nil {
			return "Couldn't reset the agent: " + err.Error()
		}
		return "The agent's next task starts a fresh conversation (its files stay)."
	}
	return "Usage: !agent, !agent new (!stop ends a task)"
}
