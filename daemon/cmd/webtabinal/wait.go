// Tabghostty: tabghostty-daemon wait (openspec/changes/add-automation-cli design D8, spec
// automation-cli「Wait for a condition」). Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

type waitOptions struct {
	Target  string
	Until   string
	Timeout time.Duration
	JSON    bool
}

var waitConditions = []string{"command-exit", "agent:idle", "agent:blocked", "agent:done", "exit"}

func parseWaitArgs(args []string) (waitOptions, error) {
	opts := waitOptions{Until: "command-exit"}
	target, rest, err := takeTarget(args)
	if err != nil {
		return opts, err
	}
	opts.Target = target
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--json":
			opts.JSON = true
		case "--until":
			value, err := optionValue(rest, i)
			if err != nil {
				return opts, err
			}
			i++
			if !slices.Contains(waitConditions, value) {
				return opts, usagef("--until must be one of %s", strings.Join(waitConditions, ", "))
			}
			opts.Until = value
		case "--timeout":
			value, err := optionValue(rest, i)
			if err != nil {
				return opts, err
			}
			i++
			d, err := time.ParseDuration(value)
			if err != nil || d <= 0 {
				return opts, usagef("--timeout must be a positive duration such as 30s or 5m")
			}
			opts.Timeout = d
		default:
			return opts, usagef("unknown option %s", rest[i])
		}
	}
	return opts, nil
}

// waitOutcome is how a wait ended.
type waitOutcome struct {
	result string // met, timeout, closed, or error
	code   int
}

// waitState is the session as the wait last saw it.
type waitState struct {
	until   string
	session map[string]any
	closed  bool
}

// evaluate reports whether the wait is over.
func (w *waitState) evaluate() (waitOutcome, bool) {
	state := stringField(w.session, "state")
	agent := stringField(w.session, "agent_state")
	switch w.until {
	case "command-exit":
		if w.closed {
			return waitOutcome{"closed", exitFailure}, true
		}
		if state == "idle" || state == "exited" {
			if exit := intField(w.session, "exit"); exit != nil {
				return waitOutcome{"met", commandExitCode(*exit)}, true
			}
			return waitOutcome{"met", exitFailure}, true
		}
	case "exit":
		if w.closed || state == "exited" {
			return waitOutcome{"met", exitOK}, true
		}
	default: // agent:STATE
		want := strings.TrimPrefix(w.until, "agent:")
		if !w.closed && agent == want {
			return waitOutcome{"met", exitOK}, true
		}
		if want == "done" && agent == "error" {
			return waitOutcome{"error", exitFailure}, true
		}
		if w.closed || state == "exited" {
			return waitOutcome{"closed", exitFailure}, true
		}
	}
	return waitOutcome{}, false
}

// apply merges one event of the session into what the wait knows.
func (w *waitState) apply(ev map[string]any) {
	switch stringField(ev, "t") {
	case "state":
		for _, key := range []string{"cwd", "state", "exit", "integrated", "run_ms"} {
			if v, ok := ev[key]; ok {
				w.session[key] = v
			}
		}
		if v, ok := ev["cmd"]; ok {
			w.session["command"] = v
		}
	case "agent_state":
		for _, key := range []string{"agent_state_detail", "agent_state_message", "agent_state_progress"} {
			delete(w.session, key)
		}
		for key, v := range ev {
			if strings.HasPrefix(key, "agent") {
				w.session[key] = v
			}
		}
	case "session_closed":
		w.closed = true
	}
}

func runWait(ctx context.Context, env autoEnv, opts waitOptions) int {
	caps, code := env.requireAutomation(ctx)
	if code != exitOK {
		return code
	}
	s, code := env.target(ctx, opts.Target)
	if code != exitOK {
		return code
	}
	if opts.Until == "agent:done" && !slices.Contains(caps, "program_status") {
		fmt.Fprintln(env.errw, "wait: note: this daemon does not announce program_status, so agent:done may never come")
	}
	waitCtx := ctx
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	w := &waitState{until: opts.Until, session: map[string]any{}}
	_ = json.Unmarshal(s.raw, &w.session)
	outcome := env.waitLoop(waitCtx, s.ID, w, opts)
	if outcome.result == "timeout" {
		fmt.Fprintf(env.errw, "wait: timed out after %s\n", opts.Timeout)
	}
	if opts.JSON {
		data, _ := json.Marshal(map[string]any{
			"sid":     s.ID,
			"until":   opts.Until,
			"result":  outcome.result,
			"exit":    outcome.code,
			"session": w.session,
		})
		fmt.Fprintf(env.out, "%s\n", data)
	}
	return outcome.code
}

// waitLoop follows the session's events until the condition holds or can no longer hold,
// subscribing again when the daemon ends the stream for falling behind.
func (env autoEnv) waitLoop(ctx context.Context, sid string, w *waitState, opts waitOptions) waitOutcome {
	for {
		resp, code := env.openEvents(ctx, sid)
		if code == exitTarget {
			// Gone between resolving it and subscribing.
			w.closed = true
			if outcome, done := w.evaluate(); done {
				return outcome
			}
			return waitOutcome{"closed", exitFailure}
		}
		if code != exitOK {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return waitOutcome{"timeout", exitFailure}
			}
			return waitOutcome{"error", code}
		}
		lines := make(chan eventLine, 256)
		result := make(chan eventStreamResult, 1)
		go readEvents(ctx, resp.Body, lines, result)
		outcome, resubscribe := env.followWait(ctx, lines, result, w)
		resp.Body.Close()
		if !resubscribe {
			return outcome
		}
	}
}

func (env autoEnv) followWait(ctx context.Context, lines <-chan eventLine, result <-chan eventStreamResult, w *waitState) (waitOutcome, bool) {
	for line := range lines {
		ev := line.event
		switch stringField(ev, "t") {
		case "sessions":
			list, _ := ev["list"].([]any)
			if len(list) == 0 {
				w.closed = true
			} else if info, ok := list[0].(map[string]any); ok {
				w.session = maps.Clone(info)
			}
		case "end":
			reason := stringField(ev, "reason")
			if reason == "overflow" {
				return waitOutcome{}, true
			}
			reportStreamEnd(env, "wait", reason)
			return waitOutcome{"error", exitFailure}, false
		default:
			w.apply(ev)
		}
		if outcome, done := w.evaluate(); done {
			return outcome, false
		}
	}
	switch <-result {
	case streamLost:
		fmt.Fprintln(env.errw, "wait: the connection to the daemon was lost")
		return waitOutcome{"error", exitUnreachable}, false
	default:
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return waitOutcome{"timeout", exitFailure}, false
		}
		return waitOutcome{"error", exitFailure}, false
	}
}
