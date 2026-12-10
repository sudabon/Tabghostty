// Tabghostty: tabghostty-daemon events (openspec/changes/add-automation-cli design D7, spec
// automation-cli「Stream events from the command line」). Not part of upstream webtabinal; see
// daemon/UPSTREAM.md.

package main

import (
	"context"
	"fmt"
	"strings"
	"time"
)

type eventsOptions struct {
	Session string // TARGET, or empty for every tab
	JSON    bool
}

func parseEventsArgs(args []string) (eventsOptions, error) {
	var opts eventsOptions
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			opts.JSON = true
		case "--session":
			value, err := optionValue(args, i)
			if err != nil {
				return opts, err
			}
			i++
			opts.Session = value
		default:
			return opts, usagef("unknown option %s", args[i])
		}
	}
	return opts, nil
}

func runEvents(ctx context.Context, env autoEnv, opts eventsOptions) int {
	if _, code := env.requireAutomation(ctx); code != exitOK {
		return code
	}
	sid := ""
	if opts.Session != "" {
		s, code := env.target(ctx, opts.Session)
		if code != exitOK {
			return code
		}
		sid = s.ID
	}
	resp, code := env.openEvents(ctx, sid)
	if code == exitTarget {
		fmt.Fprintln(env.errw, "events: the tab no longer exists")
	}
	if code != exitOK {
		return code
	}
	defer resp.Body.Close()
	lines := make(chan eventLine, 256)
	result := make(chan eventStreamResult, 1)
	go readEvents(ctx, resp.Body, lines, result)
	reason := ""
	for line := range lines {
		if opts.JSON {
			fmt.Fprintf(env.out, "%s\n", line.raw)
		} else {
			fmt.Fprintln(env.out, humanEvent(line.event))
		}
		if stringField(line.event, "t") == "end" {
			reason = stringField(line.event, "reason")
		}
	}
	switch <-result {
	case streamEnded:
		return reportStreamEnd(env, "events", reason)
	case streamLost:
		fmt.Fprintln(env.errw, "events: the connection to the daemon was lost")
		return exitUnreachable
	}
	return exitOK // interrupted; runAutomation reports the signal's code
}

// humanEvent is one event as a line: time, short session ID, type, and a summary.
func humanEvent(ev map[string]any) string {
	at := stringField(ev, "at")
	if parsed, err := time.Parse(time.RFC3339Nano, at); err == nil {
		at = parsed.Local().Format("15:04:05.000")
	}
	if at == "" {
		at = "            "
	}
	sid := stringField(ev, "sid")
	if len(sid) > 8 {
		sid = sid[:8]
	}
	if sid == "" {
		sid = "--------"
	}
	kind := stringField(ev, "t")
	return strings.TrimRight(fmt.Sprintf("%s  %s  %-14s %s", at, sid, kind, eventSummary(ev)), " ")
}

func eventSummary(ev map[string]any) string {
	switch stringField(ev, "t") {
	case "sessions":
		list, _ := ev["list"].([]any)
		return fmt.Sprintf("%d tab(s)", len(list))
	case "session_created":
		info, _ := ev["session"].(map[string]any)
		memo := stringField(info, "memo")
		if memo == "" {
			memo = "-"
		}
		return memo + "  " + stringField(info, "cwd")
	case "state":
		out := stringField(ev, "state")
		if exit := intField(ev, "exit"); exit != nil {
			out += fmt.Sprintf(" (exit %d)", *exit)
		}
		if cmd := stringField(ev, "cmd"); cmd != "" {
			out += "  " + cmd
		}
		return out
	case "agent_state":
		out := stringField(ev, "agent_state")
		if agent := stringField(ev, "agent"); agent != "" {
			out = agent + ":" + out
		}
		if msg := stringField(ev, "agent_state_message"); msg != "" {
			out += "  " + msg
		}
		return out
	case "notify":
		title, body := stringField(ev, "title"), stringField(ev, "body")
		if title != "" && body != "" {
			return title + ": " + body
		}
		return title + body
	case "end":
		return stringField(ev, "reason")
	}
	return ""
}
