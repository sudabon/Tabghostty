// Tabghostty: `tabghostty-daemon resume-report --agent claude`, the Claude Code
// SessionStart hook that reports the conversation a tab is running
// (openspec/changes/add-precise-agent-resume design D10, spec agent-resume
// "Claude Code resume report command"). Not part of upstream webtabinal.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/paths"
	"github.com/sudabon/webtabinal/internal/resume"
)

// resumeReportTimeout bounds the whole command, reading the hook input
// included: a SessionStart hook runs before the conversation starts.
const resumeReportTimeout = 2 * time.Second

// maxHookInput bounds the hook input read from standard input.
const maxHookInput = 1 << 20

func resumeReportUsage() string {
	return fmt.Sprintf("usage: %s resume-report --agent claude  (reads a SessionStart hook input on stdin)", paths.CLIName)
}

// runResumeReport takes no standard output on purpose: Claude Code adds a
// SessionStart hook's standard output to the conversation, so this command
// must have no way to write there.
func runResumeReport(stdin io.Reader, wErr io.Writer, cfg *config.Store, client *http.Client, args []string, getenv func(string) string) int {
	return runResumeReportClient(stdin, wErr, daemonClientFromConfig(cfg, client, resumeReportTimeout), args, getenv)
}

// runResumeReportClient reports the conversation in the SessionStart input to
// the tab's session. It exits 0 whatever happens: an unreported conversation
// only means the tab resumes with `claude --continue`, as without the hook.
func runResumeReportClient(stdin io.Reader, wErr io.Writer, c daemonClient, args []string, getenv func(string) string) int {
	if len(args) != 2 || args[0] != "--agent" {
		fmt.Fprintln(wErr, resumeReportUsage())
		return 0
	}
	if args[1] != "claude" {
		fmt.Fprintf(wErr, "resume-report: unsupported agent %q (supported: claude)\n", args[1])
		return 0
	}
	sessionID := sessionFromEnv(getenv)
	if sessionID == "" {
		return 0
	}

	ctx, cancel := context.WithTimeout(context.Background(), resumeReportTimeout)
	defer cancel()
	raw, ok := readHookInput(ctx, stdin)
	if !ok {
		return 0
	}
	var input struct {
		SessionID string `json:"session_id"`
		Cwd       string `json:"cwd"`
		// Source (startup, resume, clear, compact, fork, ...) is read but
		// changes nothing: every SessionStart replaces the tab's record.
		Source string `json:"source"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || !resume.IsUUID(input.SessionID) {
		return 0
	}
	payload, err := json.Marshal(map[string]any{
		"agent":  "claude",
		"argv":   []string{"claude", "--resume", input.SessionID},
		"cwd":    input.Cwd,
		"source": "hook:claude",
	})
	if err != nil {
		return 0
	}
	resp, err := c.do(ctx, http.MethodPut, "/api/sessions/"+url.PathEscape(sessionID)+"/resume", bytes.NewReader(payload))
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	return 0
}

// readHookInput reads standard input to its end, or gives up when ctx ends:
// a hook input that is never closed must not hold the conversation.
func readHookInput(ctx context.Context, stdin io.Reader) ([]byte, bool) {
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput))
		done <- result{data, err}
	}()
	select {
	case r := <-done:
		return r.data, r.err == nil
	case <-ctx.Done():
		return nil, false
	}
}
