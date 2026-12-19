package agent

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/kritzerenkrieg/wagoya/internal/llm"
)

// Spec is one headless Claude Code run (R1, O1).
type Spec struct {
	Command  string
	Args     []string
	Env      []string // added to a bare PATH and LANG (R6)
	Stdin    string
	Progress Progress
}

// Exec runs Claude Code with stream-json output, reports each tool call to
// Progress as it starts, and parses the final result. ok is false when no
// result line came; stderr is trimmed for messages.
func Exec(ctx context.Context, s Spec) (res llm.CLIResult, ok bool, stderr string, err error) {
	cmd := exec.CommandContext(ctx, s.Command, s.Args...)
	cmd.Env = append([]string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}, s.Env...)
	cmd.Stdin = strings.NewReader(s.Stdin)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) } // sudo passes it on
	cmd.WaitDelay = 15 * time.Second
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return res, false, "", err
	}
	if err := cmd.Start(); err != nil {
		return res, false, "", fmt.Errorf("agent: %w", err)
	}
	var out bytes.Buffer
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 16<<20)
	for sc.Scan() {
		out.Write(sc.Bytes())
		out.WriteByte('\n')
		if s.Progress != nil {
			for _, t := range toolUses(sc.Bytes()) {
				s.Progress(t.Name, t.Input)
			}
		}
	}
	io.Copy(io.Discard, stdout)
	runErr := cmd.Wait()
	res, ok = llm.ParseCLIResult(out.Bytes())
	return res, ok, strings.TrimSpace(errBuf.String()), runErr
}
