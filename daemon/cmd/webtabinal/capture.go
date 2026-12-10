// Tabghostty: tabghostty-daemon capture (openspec/changes/add-automation-cli design D6, spec
// automation-cli「Capture a tab's screen」). Not part of upstream webtabinal; see
// daemon/UPSTREAM.md.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// maxCaptureLines bounds --lines (the daemon's limit).
const maxCaptureLines = 100000

type captureOptions struct {
	Target     string
	Lines      int
	Scrollback bool
	Format     string
	Trim       bool
}

func parseCaptureArgs(args []string) (captureOptions, error) {
	opts := captureOptions{Format: "text"}
	target, rest, err := takeTarget(args)
	if err != nil {
		return opts, err
	}
	opts.Target = target
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--scrollback":
			opts.Scrollback = true
		case "--trim":
			opts.Trim = true
		case "--lines":
			value, err := optionValue(rest, i)
			if err != nil {
				return opts, err
			}
			i++
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 || n > maxCaptureLines {
				return opts, usagef("--lines must be a whole number from 1 to %d", maxCaptureLines)
			}
			opts.Lines = n
		case "--format":
			value, err := optionValue(rest, i)
			if err != nil {
				return opts, err
			}
			i++
			if value != "text" && value != "vt" {
				return opts, usagef("--format must be text or vt")
			}
			opts.Format = value
		default:
			return opts, usagef("unknown option %s", rest[i])
		}
	}
	return opts, nil
}

// query is the screen API's query for opts.
func (opts captureOptions) query() string {
	q := url.Values{}
	if opts.Lines > 0 {
		q.Set("lines", strconv.Itoa(opts.Lines))
	}
	if opts.Scrollback {
		q.Set("scrollback", "true")
	}
	if opts.Trim {
		q.Set("trim", "true")
	}
	q.Set("format", opts.Format)
	return q.Encode()
}

func runCapture(ctx context.Context, env autoEnv, opts captureOptions) int {
	if _, code := env.requireAutomation(ctx); code != exitOK {
		return code
	}
	s, code := env.target(ctx, opts.Target)
	if code != exitOK {
		return code
	}
	resp, err := env.request(ctx, http.MethodGet, sessionPath(s.ID, "/screen")+"?"+opts.query(), nil)
	if err != nil {
		return env.unreachable(ctx, err)
	}
	if resp.status == http.StatusConflict && errorCode(resp) == "screen_unavailable" {
		fmt.Fprintln(env.errw, "capture: this build of the daemon cannot read screens (screen_unavailable); use the daemon bundled with Tabghostty")
		return exitFailure
	}
	if resp.status != http.StatusOK {
		return env.failure("capture", resp)
	}
	var doc struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(resp.body, &doc); err != nil || doc.Text == nil {
		fmt.Fprintln(env.errw, "capture: the daemon sent an unreadable screen")
		return exitFailure
	}
	fmt.Fprintf(env.out, "%s\n", *doc.Text)
	return exitOK
}
