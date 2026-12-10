// Tabghostty: tabghostty-daemon new (openspec/changes/add-automation-cli design D4, D8, spec
// automation-cli「Create a tab from the command line」). Not part of upstream webtabinal; see
// daemon/UPSTREAM.md.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// The daemon's limits for a new tab's command and memo, checked here first so that a mistake is a
// usage error (2) and no request is sent.
const (
	maxNewCommandBytes = 4096
	maxNewMemoRunes    = 30
)

type newOptions struct {
	Dir     string
	Memo    *string
	Focus   bool
	JSON    bool
	Wait    bool
	Command string // CMD's words joined with single spaces; empty without CMD
}

// parseNewArgs reads new's options; wd is the directory a relative -c and a missing -c resolve
// against (the subcommand's own working directory).
func parseNewArgs(args []string, wd string) (newOptions, error) {
	opts := newOptions{Dir: wd}
	dirGiven := false
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; arg {
		case "-c":
			value, err := optionValue(args, i)
			if err != nil {
				return opts, err
			}
			i++
			opts.Dir, dirGiven = value, true
		case "--memo":
			value, err := optionValue(args, i)
			if err != nil {
				return opts, err
			}
			i++
			opts.Memo = &value
		case "--focus":
			opts.Focus = true
		case "--json":
			opts.JSON = true
		case "--wait":
			opts.Wait = true
		case "--":
			opts.Command = strings.Join(args[i+1:], " ")
			i = len(args)
		default:
			if strings.HasPrefix(arg, "-") {
				return opts, usagef("unknown option %s", arg)
			}
			return opts, usagef("unexpected argument %q; put the command after -- (new -- %s)", arg, strings.Join(args[i:], " "))
		}
	}
	if dirGiven && !filepath.IsAbs(opts.Dir) {
		opts.Dir = filepath.Join(wd, opts.Dir)
	}
	if opts.Dir == "" {
		return opts, usagef("cannot determine the working directory; pass -c DIR")
	}
	if info, err := os.Stat(opts.Dir); err != nil || !info.IsDir() {
		return opts, usagef("-c %s is not a directory", opts.Dir)
	}
	if opts.Wait && strings.TrimSpace(opts.Command) == "" {
		return opts, usagef("--wait needs a command after --")
	}
	if len(opts.Command) > maxNewCommandBytes {
		return opts, usagef("the command is longer than %d bytes", maxNewCommandBytes)
	}
	for _, r := range opts.Command {
		if r < 0x20 || r == 0x7f {
			return opts, usagef("the command must not contain line breaks or other control characters")
		}
	}
	if opts.Memo != nil && utf8.RuneCountInString(strings.TrimSpace(*opts.Memo)) > maxNewMemoRunes {
		return opts, usagef("--memo is longer than %d characters", maxNewMemoRunes)
	}
	return opts, nil
}

func runNew(ctx context.Context, env autoEnv, opts newOptions) int {
	if _, code := env.requireAutomation(ctx); code != exitOK {
		return code
	}
	// --wait subscribes before the creation request, so that a command that
	// finishes at once is not missed (design D8).
	var events *commandWatch
	if opts.Wait {
		streamCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		w, code := env.watchCommand(streamCtx)
		if code != exitOK {
			return code
		}
		defer w.close()
		events = w
	}
	body := map[string]any{"cwd": opts.Dir}
	if opts.Command != "" {
		body["command"] = opts.Command
	}
	if opts.Memo != nil {
		body["memo"] = *opts.Memo
	}
	if opts.Focus {
		body["focus"] = true
	}
	resp, err := env.request(ctx, http.MethodPost, "/api/sessions", body)
	if err != nil {
		return env.unreachable(ctx, err)
	}
	if resp.status != http.StatusCreated {
		return env.failure("new", resp)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(resp.body, &created); err != nil || created.ID == "" {
		fmt.Fprintln(env.errw, "new: the daemon sent an unreadable session")
		return exitFailure
	}
	if opts.JSON {
		fmt.Fprintf(env.out, "%s\n", bytes.TrimSpace(resp.body))
	} else {
		fmt.Fprintln(env.out, created.ID)
	}
	if events == nil {
		return exitOK
	}
	return events.waitFor(ctx, env, created.ID)
}

// commandWatch follows the event stream for new --wait.
type commandWatch struct {
	ctx    context.Context
	body   interface{ Close() error }
	lines  chan eventLine
	result chan eventStreamResult
}

func (env autoEnv) watchCommand(ctx context.Context) (*commandWatch, int) {
	resp, code := env.openEvents(ctx, "")
	if code != exitOK {
		return nil, code
	}
	w := &commandWatch{ctx: ctx, body: resp.Body, lines: make(chan eventLine, 4096), result: make(chan eventStreamResult, 1)}
	go readEvents(ctx, resp.Body, w.lines, w.result)
	return w, exitOK
}

func (w *commandWatch) close() { _ = w.body.Close() }

// waitFor waits until the command typed into sid has finished: its first idle or exited state
// after running, whose exit code it returns. Events that arrived before sid was known were kept.
func (w *commandWatch) waitFor(ctx context.Context, env autoEnv, sid string) int {
	sawRunning := false
	for {
		line, ok := <-w.lines
		if !ok {
			return w.lost(ctx, env)
		}
		ev := line.event
		switch stringField(ev, "t") {
		case "end":
			if stringField(ev, "reason") != "overflow" {
				return reportStreamEnd(env, "new --wait", stringField(ev, "reason"))
			}
			// Fell behind: subscribe again for this tab and go on from its
			// current state.
			w.close()
			resp, code := env.openEvents(w.ctx, sid)
			if code == exitTarget {
				fmt.Fprintln(env.errw, "new --wait: the tab was closed before the command finished")
				return exitFailure
			}
			if code != exitOK {
				return code
			}
			w.body, w.lines, w.result = resp.Body, make(chan eventLine, 4096), make(chan eventStreamResult, 1)
			go readEvents(w.ctx, resp.Body, w.lines, w.result)
		case "sessions":
			list, _ := ev["list"].([]any)
			for _, item := range list {
				info, _ := item.(map[string]any)
				if stringField(info, "id") != sid {
					continue
				}
				if done, code := commandProgress(env, info, &sawRunning); done {
					return code
				}
			}
		case "state":
			if stringField(ev, "sid") != sid {
				continue
			}
			if done, code := commandProgress(env, ev, &sawRunning); done {
				return code
			}
		case "session_closed":
			if stringField(ev, "sid") == sid {
				fmt.Fprintln(env.errw, "new --wait: the tab was closed before the command finished")
				return exitFailure
			}
		}
	}
}

// commandProgress applies one state of the new tab; done reports that waiting is over.
func commandProgress(env autoEnv, state map[string]any, sawRunning *bool) (done bool, code int) {
	switch stringField(state, "state") {
	case "running":
		*sawRunning = true
	case "idle", "exited":
		if !*sawRunning {
			if stringField(state, "state") == "exited" {
				fmt.Fprintln(env.errw, "new --wait: the tab exited before the command finished")
				return true, exitFailure
			}
			return false, 0
		}
		exit := intField(state, "exit")
		if exit == nil {
			fmt.Fprintln(env.errw, "new --wait: the command finished, but the shell reported no exit code (no shell integration?)")
			return true, exitFailure
		}
		return true, commandExitCode(*exit)
	}
	return false, 0
}

func (w *commandWatch) lost(ctx context.Context, env autoEnv) int {
	if <-w.result == streamLost && ctx.Err() == nil {
		fmt.Fprintln(env.errw, "new --wait: the connection to the daemon was lost")
		return exitUnreachable
	}
	return exitFailure
}

// reportStreamEnd explains an end line that stops a command and returns 1.
func reportStreamEnd(env autoEnv, what, reason string) int {
	switch reason {
	case "disabled":
		fmt.Fprintf(env.errw, "%s: %s\n", what, msgAutomationDisabled)
	case "shutdown":
		fmt.Fprintf(env.errw, "%s: the daemon is shutting down\n", what)
	default:
		fmt.Fprintf(env.errw, "%s: the daemon ended the event stream (%s)\n", what, reason)
	}
	return exitFailure
}
