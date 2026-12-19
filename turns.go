package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/kritzerenkrieg/wagoya/internal/agent"
	"github.com/kritzerenkrieg/wagoya/internal/claudecode"
	"github.com/kritzerenkrieg/wagoya/internal/control"
	"github.com/kritzerenkrieg/wagoya/internal/llm"
	"github.com/kritzerenkrieg/wagoya/internal/orproxy"
)

// ccReply is the claudecode provider's reply client, nil when it isn't set
// up (O1). newModels uses it.
var ccReply llm.Client

// openRouterAPI is where the proxy forwards Claude Code's requests (O3).
const openRouterAPI = "https://openrouter.ai/api"

// startClaudeCode starts O1-O3: the turn registry on its control socket,
// the model proxy and the reply client. It runs before the first models are
// built. The servers stop when ctx ends.
func (b *bot) startClaudeCode(ctx context.Context) error {
	cfg := b.cfg
	run, err := filepath.Abs(cfg.RunDir)
	if err != nil {
		return err
	}
	// The deploy makes owner/ and guest/ setgid to each run user's group
	// (O5); here they are only created if missing, for a local run.
	if err := os.MkdirAll(run, 0o711); err != nil {
		return err
	}
	// O5, O11: a role's user may open its own turn files by name but not
	// list them, so one guest turn can't find another chat's token or file.
	// The deploy makes owner/ and guest/ setgid to each run user's group;
	// wagoya can't set that bit itself (Linux clears it on a chmod by a user
	// outside the group), so it only creates what is missing, at 0710, and
	// subfolders inherit the bit.
	for _, d := range []string{"owner", "guest", "owner/files", "guest/files"} {
		p := filepath.Join(run, d)
		if err := os.MkdirAll(p, 0o710); err != nil {
			return err
		}
		if fi, err := os.Stat(p); err == nil && (fi.Mode()&os.ModeSetgid == 0 || fi.Mode().Perm()&0o047 != 0) {
			log.Printf("claudecode: %s is %v; want drwx--s--- with the run user's group, or its turns can't read their files (O5)", p, fi.Mode())
		}
	}
	b.files = map[bool]string{true: filepath.Join(run, "owner", "files"), false: filepath.Join(run, "guest", "files")}
	reg := control.NewRegistry()
	sock := filepath.Join(run, "control.sock")
	os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		return fmt.Errorf("control socket: %w", err)
	}
	if err := os.Chmod(sock, 0o666); err != nil { // every run user connects; the token decides what it gets (O2)
		return err
	}
	pl, err := net.Listen("tcp", cfg.ProxyAddr)
	if err != nil {
		return fmt.Errorf("model proxy: %w", err)
	}
	proxy := &orproxy.Proxy{Upstream: openRouterAPI, Key: cfg.OpenRouterKey, Turns: reg,
		OverLimit: func() bool { return b.overBudget(context.Background()) }}
	csrv, psrv := &http.Server{Handler: reg.Handler()}, &http.Server{Handler: proxy}
	go csrv.Serve(l)
	go psrv.Serve(pl)
	go func() {
		<-ctx.Done()
		csrv.Close()
		psrv.Close()
	}()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	proxyURL := "http://" + pl.Addr().String()
	b.turns = reg
	b.outbox = map[bool]string{true: cfg.AgentOutbox, false: cfg.GuestOutbox}
	ccReply = &claudecode.Client{
		// O13: the owner's turns have no step or time limit; a guest's
		// keep the reply limits.
		Owner: claudecode.Role{Command: cfg.AgentCommand, Dir: filepath.Join(run, "owner"), Outbox: cfg.AgentOutbox,
			Unlimited: true},
		Guest:    claudecode.Role{Guest: true, Command: cfg.GuestCommand, Dir: filepath.Join(run, "guest"), Outbox: cfg.GuestOutbox},
		Model:    cfg.AgentModel,
		MaxTurns: cfg.ReplyMaxTurns,
		Timeout:  replyTimeout - 30*time.Second,
		Turns:    reg, Socket: sock, ProxyURL: proxyURL, Binary: exe,
		Customs: agent.Customs{Dir: cfg.AgentCustoms},
	}
	// O3: the owner's background tasks go through the proxy too, so their
	// cost is exact and the key stays here.
	b.taskTurn = func() (agent.TaskTurn, error) {
		ttl := cfg.AgentTimeout + time.Minute
		if cfg.AgentTimeout == 0 { // O13: no limit; released when the task ends
			ttl = 7 * 24 * time.Hour
		}
		tok, release := reg.Register(nil, ttl)
		s, err := agent.WriteSettings(filepath.Join(run, "owner"), agent.TurnEnv(proxyURL, sock, cfg.AgentModel, tok))
		if err != nil {
			release()
			return agent.TaskTurn{}, err
		}
		return agent.TaskTurn{Dir: filepath.Join(run, "owner"), Settings: s, Stats: func() llm.Stats { return reg.Stats(tok) }, Release: release}, nil
	}
	log.Printf("claudecode: replies are Claude Code turns (owner %s, guests %s), model %s via %s (O1-O5)",
		cfg.AgentCommand[len(cfg.AgentCommand)-1], cfg.GuestCommand[len(cfg.GuestCommand)-1], cfg.AgentModel, proxyURL)
	return nil
}

// turnStatusAfter is how long a reply turn runs before it gets a status
// message (O7); a command or file change gets one at once.
const turnStatusAfter = 10 * time.Second

// turnProgress shows a reply turn's steps in an R8 status message, opened
// only when the turn is slow or does real work (O7).
type turnProgress struct {
	b      *bot
	chat   types.JID
	e      *events.Message
	detail bool // the owner's DM; elsewhere steps are generic
	owner  bool // the owner asked: failures show their cause (O13)
	start  time.Time
	mu     sync.Mutex
	st     *agentStatus
	steps  int
	last   string
	timer  *time.Timer
	ended  bool
}

func (b *bot) newTurnProgress(chat types.JID, e *events.Message, detail bool) *turnProgress {
	p := &turnProgress{b: b, chat: chat, e: e, detail: detail, start: time.Now()}
	p.timer = time.AfterFunc(turnStatusAfter, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.open()
	})
	return p
}

// open posts the status message; the caller holds mu.
func (p *turnProgress) open() {
	if p.st != nil || p.ended {
		return
	}
	text := p.last
	if text == "" {
		text = "⏳ Working on it"
	}
	p.st = newAgentStatus(p.b, p.chat, p.b.send(p.b.cutCtx(), p.chat, text, p.e), text)
}

// step is the turn's Progress callback.
func (p *turnProgress) step(tool string, in map[string]any) {
	line := agent.Describe(tool, in, p.detail)
	if line == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.steps++
	p.last = line
	switch {
	case p.st != nil:
		p.st.set(line)
	case heavyTool(tool):
		p.open()
	}
}

// heavyTool is a step that changes or runs something, worth showing at once.
func heavyTool(name string) bool {
	switch name {
	case "Bash", "Write", "Edit", "MultiEdit", "NotebookEdit", "Task", "Agent":
		return true
	}
	return false
}

// finish gives an opened status its last edit (R8); a quick turn had none.
// shown reports whether there was a status, which then carries any failure
// (O13), so no second message is needed.
func (p *turnProgress) finish(err error) (shown bool) {
	p.timer.Stop()
	p.mu.Lock()
	p.ended = true
	st, steps := p.st, p.steps
	p.mu.Unlock()
	if st == nil {
		return false
	}
	final := agentFinal(err, time.Since(p.start), steps)
	if err != nil {
		final = p.failure(err)
	}
	st.finish(final)
	return true
}

// failure explains a failed turn (O13): what stopped it, after how long and
// how many steps, the last step, and what to do. Only the owner sees the
// raw cause, which can name paths or services.
func (p *turnProgress) failure(err error) string {
	p.mu.Lock()
	steps, last := p.steps, p.last
	p.mu.Unlock()
	return turnFailure(err, time.Since(p.start), steps, last, p.owner)
}

func turnFailure(err error, took time.Duration, steps int, last string, owner bool) string {
	t := took.Round(time.Second)
	where := ""
	if last != "" {
		where = "\nLast step: " + strings.TrimSpace(strings.TrimLeft(last, "⏳🔎📖🖼️🤖⚙️ "))
	}
	var lim *claudecode.LimitError
	msg := err.Error()
	switch {
	case errors.As(err, &lim) && lim.Kind == claudecode.ErrMaxTurns:
		return fmt.Sprintf("⚠️ Stopped: I used all %d steps one message gets (%s) before I could answer.%s\nAsk something narrower, one thing at a time. Each message starts over, so \"continue\" won't pick this up.", lim.Steps, t, where)
	case errors.As(err, &lim) && lim.Kind == claudecode.ErrTimeLimit:
		return fmt.Sprintf("⚠️ Stopped: this ran past the %s one message gets, after %s.%s\nAsk something narrower, one thing at a time. Each message starts over.", lim.Time.Round(time.Second), stepCount(steps), where)
	case strings.Contains(msg, "spending cap"):
		return "⚠️ I can't answer right now: today's spending cap is reached. Replies work again tomorrow."
	case errors.Is(err, agent.ErrStopped):
		return fmt.Sprintf("⏹ Stopped by the owner after %s, %s.", t, stepCount(steps))
	case errors.Is(err, context.Canceled):
		return fmt.Sprintf("⚠️ Stopped after %s: I was restarting. Send it again.", t)
	case owner:
		cause := strings.TrimPrefix(msg, "claudecode: ")
		if len(cause) > 300 {
			cause = cause[:300] + "…"
		}
		return fmt.Sprintf("❌ Failed after %s, %s.%s\nCause: %s", t, stepCount(steps), where, cause)
	}
	return fmt.Sprintf("❌ Something broke on my side after %s, so I have no answer. The owner can see why in the log. Try again in a bit.", t)
}

func stepCount(n int) string {
	if n == 1 {
		return "1 step"
	}
	return fmt.Sprintf("%d steps", n)
}

// maxImageBytes is the largest image send_image sends.
const maxImageBytes = 16 << 20

// sendImageTool sends an image file from the role's outbox to the chat (O8).
func (b *bot) sendImageTool(chat types.JID, e *events.Message, owner bool) (llm.Tool, bool) {
	box := b.outbox[owner]
	if box == "" {
		return llm.Tool{}, false
	}
	return llm.Tool{
		Name:        "send_image",
		Description: "Send an image file to this chat as a WhatsApp photo, quoting the request. The file must be a JPEG, PNG or WebP in " + box + ", up to 16 MB. Use it for images you made or fetched; mention it in your answer.",
		Schema: map[string]any{"type": "object", "properties": map[string]any{
			"path":    map[string]any{"type": "string", "description": "absolute path of the image, inside " + box},
			"caption": map[string]any{"type": "string", "description": "optional short caption"},
		}, "required": []string{"path"}},
		Run: func(ctx context.Context, raw json.RawMessage) string {
			var in struct{ Path, Caption string }
			if err := json.Unmarshal(raw, &in); err != nil {
				return "Error: bad arguments."
			}
			data, mime, err := readOutbox(box, in.Path)
			if err != nil {
				return "Error: " + err.Error()
			}
			if err := b.sendImage(chat, data, mime, in.Caption, e); err != nil {
				log.Printf("send_image: %v", err)
				return "Error: the image couldn't be sent."
			}
			return "Sent."
		},
	}, true
}

// readOutbox reads an image that must really lie inside box (O8): the path
// is opened without following a final link, and the file actually opened is
// checked, so a swapped link can't send another file.
func readOutbox(box, path string) ([]byte, string, error) {
	if !filepath.IsAbs(path) {
		return nil, "", errors.New("the path must be absolute")
	}
	root, err := filepath.EvalSymlinks(box)
	if err != nil {
		return nil, "", errors.New("the outbox is missing")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, "", errors.New("can't open the file")
	}
	defer f.Close()
	real, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	if err != nil {
		real, err = filepath.EvalSymlinks(path)
		if err != nil {
			return nil, "", errors.New("can't open the file")
		}
	}
	if rel, err := filepath.Rel(root, real); err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return nil, "", errors.New("the file must be inside " + box)
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil, "", errors.New("not a regular file")
	}
	if fi.Size() > maxImageBytes {
		return nil, "", errors.New("the file is larger than 16 MB")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxImageBytes+1))
	if err != nil {
		return nil, "", errors.New("can't read the file")
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/jpeg", "image/png", "image/webp":
		return data, mime, nil
	}
	return nil, "", fmt.Errorf("not a JPEG, PNG or WebP image (%s)", mime)
}

// sendImage uploads and sends an image, quoting the request, in the send queue.
func (b *bot) sendImage(chat types.JID, data []byte, mime, caption string, quote *events.Message) error {
	ctx, cancel := context.WithTimeout(b.cutCtx(), 10*time.Minute)
	defer cancel()
	up, err := b.wa.Upload(ctx, data, whatsmeow.MediaImage)
	if err != nil {
		return fmt.Errorf("upload: %w", err)
	}
	if err := b.pacer.Wait(ctx); err != nil {
		return err
	}
	img := &waE2E.ImageMessage{
		URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
		FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
		Mimetype: proto.String(mime),
	}
	if caption != "" {
		img.Caption = proto.String(caption)
	}
	if quote != nil {
		img.ContextInfo = &waE2E.ContextInfo{StanzaID: proto.String(quote.Info.ID),
			Participant: proto.String(quote.Info.Sender.ToNonAD().String()), QuotedMessage: quote.Message}
	}
	_, err = b.wa.SendMessage(ctx, chat, &waE2E.Message{ImageMessage: img})
	return err
}

// trackTurn records a running reply turn in chat so !stop can end it (O14);
// the returned func forgets it.
func (b *bot) trackTurn(chat string, stop context.CancelCauseFunc) func() {
	b.runMu.Lock()
	defer b.runMu.Unlock()
	if b.running == nil {
		b.running = map[string]map[int64]context.CancelCauseFunc{}
	}
	if b.running[chat] == nil {
		b.running[chat] = map[int64]context.CancelCauseFunc{}
	}
	b.runSeq++
	id := b.runSeq
	b.running[chat][id] = stop
	return func() {
		b.runMu.Lock()
		defer b.runMu.Unlock()
		delete(b.running[chat], id)
		if len(b.running[chat]) == 0 {
			delete(b.running, chat)
		}
	}
}

// stopTurns ends every reply turn running in chat and says how many (O14).
func (b *bot) stopTurns(chat string) int {
	b.runMu.Lock()
	defer b.runMu.Unlock()
	for _, stop := range b.running[chat] {
		stop(agent.ErrStopped)
	}
	return len(b.running[chat])
}

// stopCommand runs !stop and !abort (O14): the chat's running replies and
// the agent's task, whichever chat started it.
func (b *bot) stopCommand(chat string) string {
	n := b.stopTurns(chat)
	task := b.agent != nil && b.agent.Stop()
	var parts []string
	switch {
	case n == 1:
		parts = append(parts, "the reply running here")
	case n > 1:
		parts = append(parts, fmt.Sprintf("the %d replies running here", n))
	}
	if task {
		parts = append(parts, "the agent's task")
	}
	if len(parts) == 0 {
		return "Nothing is running here, and the agent has no task."
	}
	return "Stopping " + strings.Join(parts, " and ") + "."
}
