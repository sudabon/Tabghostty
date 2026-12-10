// Tabghostty: tabghostty-daemon send (openspec/changes/add-automation-cli design D5, spec
// automation-cli「Send input to a tab」). Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// sendChunkBytes is the most one input request carries (the daemon's limit).
const sendChunkBytes = 64 << 10

// sendKeys is --key's table. Keys are sent the way a terminal in its normal modes sends them; the
// application cursor key mode and the kitty keyboard protocol are not followed (design D5).
var sendKeys = func() map[string][]byte {
	keys := map[string][]byte{
		"enter":     {'\r'},
		"tab":       {'\t'},
		"esc":       {0x1b},
		"backspace": {0x7f},
		"up":        []byte("\x1b[A"),
		"down":      []byte("\x1b[B"),
		"right":     []byte("\x1b[C"),
		"left":      []byte("\x1b[D"),
		"home":      []byte("\x1b[H"),
		"end":       []byte("\x1b[F"),
		"pageup":    []byte("\x1b[5~"),
		"pagedown":  []byte("\x1b[6~"),
	}
	for c := 'a'; c <= 'z'; c++ {
		keys["ctrl+"+string(c)] = []byte{byte(c-'a') + 1}
	}
	return keys
}()

type sendOptions struct {
	Target  string
	Text    string
	HasText bool
	Keys    [][]byte
	Submit  bool
}

func parseSendArgs(args []string) (sendOptions, error) {
	var opts sendOptions
	target, rest, err := takeTarget(args)
	if err != nil {
		return opts, err
	}
	opts.Target = target
	setText := func(text string) error {
		if opts.HasText {
			return usagef("unexpected argument %q (quote TEXT that has spaces)", text)
		}
		opts.Text, opts.HasText = text, true
		return nil
	}
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		switch {
		case arg == "--submit":
			opts.Submit = true
		case arg == "--key":
			value, err := optionValue(rest, i)
			if err != nil {
				return opts, err
			}
			i++
			key, ok := sendKeys[strings.ToLower(value)]
			if !ok {
				return opts, usagef("unknown key %q (keys: enter, tab, esc, backspace, up, down, right, left, home, end, pageup, pagedown, ctrl+a … ctrl+z)", value)
			}
			opts.Keys = append(opts.Keys, key)
		case arg == "--":
			for _, text := range rest[i+1:] {
				if err := setText(text); err != nil {
					return opts, err
				}
			}
			i = len(rest)
		case strings.HasPrefix(arg, "-") && arg != "-":
			return opts, usagef("unknown option %s (use -- before TEXT that starts with -)", arg)
		default:
			if err := setText(arg); err != nil {
				return opts, err
			}
		}
	}
	return opts, nil
}

func runSend(ctx context.Context, env autoEnv, opts sendOptions) int {
	if _, code := env.requireAutomation(ctx); code != exitOK {
		return code
	}
	s, code := env.target(ctx, opts.Target)
	if code != exitOK {
		return code
	}
	var input []byte
	switch {
	case opts.HasText:
		input = []byte(opts.Text)
	case len(opts.Keys) == 0:
		data, err := io.ReadAll(env.in)
		if err != nil {
			fmt.Fprintf(env.errw, "send: reading standard input: %v\n", err)
			return exitFailure
		}
		input = data
	}
	for _, key := range opts.Keys {
		input = append(input, key...)
	}
	if opts.Submit {
		input = append(input, '\r')
	}
	// One request at least, so that an exited or vanished tab is reported.
	for start := 0; start == 0 || start < len(input); start += sendChunkBytes {
		end := min(start+sendChunkBytes, len(input))
		body := map[string]any{"data": base64.StdEncoding.EncodeToString(input[start:end])}
		resp, err := env.request(ctx, http.MethodPost, sessionPath(s.ID, "/input"), body)
		if err != nil {
			return env.unreachable(ctx, err)
		}
		if resp.status == http.StatusConflict {
			fmt.Fprintf(env.errw, "send: the tab %s has exited; nothing more was sent\n", s.shortID())
			return exitFailure
		}
		if resp.status != http.StatusNoContent {
			return env.failure("send", resp)
		}
		if end == len(input) {
			break
		}
	}
	return exitOK
}
