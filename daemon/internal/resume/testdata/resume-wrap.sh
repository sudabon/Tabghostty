#!/bin/sh
# Tabghostty: test helper for agent-resume OSC 7577 reports
# (openspec/changes/add-precise-agent-resume tasks 3.8, 8.7), modeled on the
# resume-wrap example of the Rex Program Resume Protocol. Not part of upstream
# webtabinal.
#
# Usage: resume-wrap.sh <command> [args...]
#
# Reports `pi --session <uuid>` over OSC 7577 as this process, then execs the
# command, so the reporting process ID stays alive as that command until it
# exits. RESUME_WRAP_UUID replaces the conversation ID, and RESUME_WRAP_EXTRA
# (for example ":need=x") is added to the report before its mac.
if [ -n "$OSC7577_TOKEN" ]; then
	uuid=${RESUME_WRAP_UUID:-6a7b8c9d-0000-4000-8000-000000000002}
	args=$(for a in pi --session "$uuid"; do printf '%s' "$a" | base64 | tr -d '\n'; echo; done | paste -sd, -)
	body=$(printf 'pid=%s:time=%s:argv=%s%s' "$$" "$(date +%s)" "$args" "${RESUME_WRAP_EXTRA:-}")
	# printf is a builtin, so the token never shows in the process list.
	mac=$(printf '%s:%s' "$body" "$OSC7577_TOKEN" | { sha256sum 2>/dev/null || shasum -a 256; } | cut -c1-64)
	printf '\033]7577;%s:mac=%s\033\\' "$body" "$mac" >/dev/tty
	unset OSC7577_TOKEN
fi
exec "$@"
