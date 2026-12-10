// Tabghostty: tabghostty-daemon ls (openspec/changes/add-automation-cli design D1, spec
// automation-cli「List tabs」). It reads GET /api/sessions only, so it works with any daemon,
// automation or not. Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"text/tabwriter"
)

type lsOptions struct {
	IDsOnly bool
	JSON    bool
}

func parseLsArgs(args []string) (lsOptions, error) {
	var opts lsOptions
	for _, arg := range args {
		switch arg {
		case "-q":
			opts.IDsOnly = true
		case "--json":
			opts.JSON = true
		default:
			return opts, usagef("unknown option %s", arg)
		}
	}
	if opts.IDsOnly && opts.JSON {
		return opts, usagef("-q and --json cannot be used together")
	}
	return opts, nil
}

func runLs(ctx context.Context, env autoEnv, opts lsOptions) int {
	list, code := env.listSessions(ctx)
	if code != exitOK {
		return code
	}
	switch {
	case opts.IDsOnly:
		for _, s := range list {
			fmt.Fprintln(env.out, s.ID)
		}
	case opts.JSON:
		out := make([]map[string]any, 0, len(list))
		for i, s := range list {
			var obj map[string]any
			if err := json.Unmarshal(s.raw, &obj); err != nil {
				continue
			}
			obj["position"] = i + 1
			out = append(out, obj)
		}
		data, err := json.Marshal(out)
		if err != nil {
			fmt.Fprintf(env.errw, "ls: %v\n", err)
			return exitFailure
		}
		fmt.Fprintf(env.out, "%s\n", data)
	default:
		self := sessionFromEnv(env.getenv)
		tw := tabwriter.NewWriter(env.out, 0, 0, 2, ' ', 0)
		for i, s := range list {
			mark := " "
			if self != "" && s.ID == self {
				mark = "*"
			}
			state := s.State
			if s.AgentState != "" && s.AgentState != "none" {
				agent := s.AgentState
				if s.Agent != "" {
					agent = s.Agent + ":" + s.AgentState
				}
				state += " " + agent
			}
			memo := s.Memo
			if memo == "" {
				memo = "-"
			}
			fmt.Fprintf(tw, "%s%s\t%s\t%s\t%s\t%s\n", mark, strconv.Itoa(i+1), s.shortID(), state, memo, s.Cwd)
		}
		_ = tw.Flush()
	}
	return exitOK
}
