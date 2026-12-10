// Tabghostty: tabghostty-daemon focus (openspec/changes/add-automation-cli design D9, spec
// automation-cli「Focus a tab from the command line」). Not part of upstream webtabinal; see
// daemon/UPSTREAM.md.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

type focusOptions struct {
	Target string
}

func parseFocusArgs(args []string) (focusOptions, error) {
	var opts focusOptions
	target, rest, err := takeTarget(args)
	if err != nil {
		return opts, err
	}
	if len(rest) > 0 {
		return opts, usagef("unexpected argument %s", rest[0])
	}
	opts.Target = target
	return opts, nil
}

func runFocus(ctx context.Context, env autoEnv, opts focusOptions) int {
	if _, code := env.requireAutomation(ctx); code != exitOK {
		return code
	}
	s, code := env.target(ctx, opts.Target)
	if code != exitOK {
		return code
	}
	resp, err := env.request(ctx, http.MethodPost, sessionPath(s.ID, "/focus"), nil)
	if err != nil {
		return env.unreachable(ctx, err)
	}
	if resp.status != http.StatusOK {
		return env.failure("focus", resp)
	}
	var doc struct {
		Clients int `json:"clients"`
	}
	_ = json.Unmarshal(resp.body, &doc)
	if doc.Clients == 0 {
		fmt.Fprintln(env.errw, "focus: no Tabghostty app is connected, so no window shows the tab")
	}
	return exitOK
}
