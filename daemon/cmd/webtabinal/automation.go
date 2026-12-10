// Tabghostty: the parts the automation subcommands (ls, new, send, capture, wait, events, focus)
// share: reaching the daemon, checking that it announces automation, resolving TARGET, and
// turning responses into exit codes (openspec/changes/add-automation-cli design D1–D3, spec
// automation-cli「Automation command connection」「Automation command exit codes」「Target
// resolution」). Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"unicode/utf8"

	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/paths"
)

// Exit codes of the automation subcommands (design D3).
const (
	exitOK          = 0
	exitFailure     = 1
	exitUsage       = 2
	exitTarget      = 3
	exitUnreachable = 4
)

// automationCommands are the subcommands main hands to runAutomation.
var automationCommands = []string{"ls", "new", "send", "capture", "wait", "events", "focus"}

// autoEnv is what an automation subcommand works with; tests build one around a fake daemon.
type autoEnv struct {
	out    io.Writer
	errw   io.Writer
	in     io.Reader
	api    daemonClient // ordinary requests, 5 seconds each
	stream daemonClient // event streams: no overall timeout
	getenv func(string) string
	wd     string // the working directory new resolves -c against
}

// usageError is a usage mistake found before any request (exit code 2).
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error { return usageError{fmt.Sprintf(format, args...)} }

// runAutomation runs one automation subcommand for main and returns its exit code.
func runAutomation(name string, args []string) int {
	ctx, signalCode, stop := signalContext()
	defer stop()
	cfg, err := config.LoadOrCreate()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		return exitFailure
	}
	wd, _ := os.Getwd()
	env := autoEnv{
		out:    os.Stdout,
		errw:   os.Stderr,
		in:     os.Stdin,
		api:    daemonClientFromConfig(cfg, nil, daemonHTTPTimeout),
		stream: daemonStreamClientFromConfig(cfg),
		getenv: os.Getenv,
		wd:     wd,
	}
	code := runAutomationCommand(ctx, env, name, args)
	if sig := signalCode(); sig != 0 {
		return sig
	}
	return code
}

// runAutomationCommand parses args for name and runs it.
func runAutomationCommand(ctx context.Context, env autoEnv, name string, args []string) int {
	var run func() int
	var err error
	switch name {
	case "ls":
		var opts lsOptions
		if opts, err = parseLsArgs(args); err == nil {
			run = func() int { return runLs(ctx, env, opts) }
		}
	case "new":
		var opts newOptions
		if opts, err = parseNewArgs(args, env.wd); err == nil {
			run = func() int { return runNew(ctx, env, opts) }
		}
	case "send":
		var opts sendOptions
		if opts, err = parseSendArgs(args); err == nil {
			run = func() int { return runSend(ctx, env, opts) }
		}
	case "capture":
		var opts captureOptions
		if opts, err = parseCaptureArgs(args); err == nil {
			run = func() int { return runCapture(ctx, env, opts) }
		}
	case "wait":
		var opts waitOptions
		if opts, err = parseWaitArgs(args); err == nil {
			run = func() int { return runWait(ctx, env, opts) }
		}
	case "events":
		var opts eventsOptions
		if opts, err = parseEventsArgs(args); err == nil {
			run = func() int { return runEvents(ctx, env, opts) }
		}
	case "focus":
		var opts focusOptions
		if opts, err = parseFocusArgs(args); err == nil {
			run = func() int { return runFocus(ctx, env, opts) }
		}
	default:
		err = usagef("unknown subcommand %s", name)
	}
	if err != nil {
		fmt.Fprintf(env.errw, "%s: %v\n%s\n", name, err, automationUsage(name))
		return exitUsage
	}
	return run()
}

// signalContext is canceled by SIGINT or SIGTERM; signalCode then reports the shell's exit code
// for that signal (130 or 143).
func signalContext() (ctx context.Context, signalCode func() int, stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	var code atomic.Int32
	go func() {
		select {
		case sig := <-ch:
			if sig == syscall.SIGTERM {
				code.Store(143)
			} else {
				code.Store(130)
			}
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, func() int { return int(code.Load()) }, func() {
		signal.Stop(ch)
		cancel()
	}
}

// commandExitCode reduces a command's exit code to 0–255, the remainder of division by 256.
func commandExitCode(code int) int {
	r := code % 256
	if r < 0 {
		r += 256
	}
	return r
}

// --- requests ---

// apiResponse is a finished request: its status, Content-Type, and body.
type apiResponse struct {
	status      int
	contentType string
	body        []byte
}

// request sends one ordinary request and reads its response. A transport error means the daemon
// cannot be reached.
func (env autoEnv) request(ctx context.Context, method, path string, body any) (apiResponse, error) {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return apiResponse{}, err
		}
		reader = strings.NewReader(string(payload))
	}
	ctx, cancel := context.WithTimeout(ctx, daemonHTTPTimeout)
	defer cancel()
	resp, err := env.api.do(ctx, method, path, reader)
	if err != nil {
		return apiResponse{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return apiResponse{}, err
	}
	return apiResponse{status: resp.StatusCode, contentType: resp.Header.Get("Content-Type"), body: data}, nil
}

// unreachable reports a request that did not reach the daemon and returns its exit code.
func (env autoEnv) unreachable(ctx context.Context, err error) int {
	if ctx.Err() != nil {
		return exitFailure // interrupted; runAutomation reports the signal's code
	}
	fmt.Fprintf(env.errw, "cannot reach the Tabghostty daemon at %s: %v\n", env.api.baseURL, redactURLError(err))
	fmt.Fprintf(env.errw, "is Tabghostty running? this command does not start the daemon.\n")
	return exitUnreachable
}

// redactURLError drops the query of a failed request's URL; the token is never in it, but a
// message should not echo request details either.
func redactURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

// failure reports a response that is not the expected success and returns its exit code: 3 for
// 404, 1 otherwise. what names the request (e.g. "send"). The body is shown for 400 only; the
// token is never part of a response.
func (env autoEnv) failure(what string, resp apiResponse) int {
	switch resp.status {
	case http.StatusNotFound:
		fmt.Fprintf(env.errw, "%s: the tab no longer exists (HTTP 404)\n", what)
		return exitTarget
	case http.StatusUnauthorized:
		fmt.Fprintf(env.errw, "%s: the daemon refused the auth token (HTTP 401); config.json does not match the running daemon\n", what)
	case http.StatusForbidden:
		if errorCode(resp) == "automation_disabled" {
			fmt.Fprintf(env.errw, "%s: %s\n", what, msgAutomationDisabled)
		} else {
			fmt.Fprintf(env.errw, "%s: the daemon refused the request (HTTP 403)\n", what)
		}
	case http.StatusRequestEntityTooLarge:
		fmt.Fprintf(env.errw, "%s: the request is too large (HTTP 413)\n", what)
	case http.StatusBadRequest:
		fmt.Fprintf(env.errw, "%s: the daemon rejected the request (HTTP 400): %s\n", what, strings.TrimSpace(string(resp.body)))
	default:
		fmt.Fprintf(env.errw, "%s: failed (HTTP %d)\n", what, resp.status)
	}
	return exitFailure
}

// errorCode returns the "error" field of a JSON error response.
func errorCode(resp apiResponse) string {
	var doc struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(resp.body, &doc)
	return doc.Error
}

const (
	msgDaemonTooOld       = "the running Tabghostty daemon is older than this command and must be restarted after updating: when its tabs may close, run `pkill -f 'tabghostty-daemon serve'` and open Tabghostty again (see the README's update steps)"
	msgAutomationDisabled = "automation is turned off in Tabghostty's settings (設定 > 一般 > 外部のプログラムからのタブの操作を許可する)"
)

// requireAutomation checks that the daemon announces automation (「Automation command
// connection」) and returns its capability values, or the exit code to stop with. When automation
// is missing, GET /api/config tells an older daemon from one where it is turned off.
func (env autoEnv) requireAutomation(ctx context.Context) ([]string, int) {
	resp, err := env.request(ctx, http.MethodGet, "/api/capabilities", nil)
	if err != nil {
		return nil, env.unreachable(ctx, err)
	}
	if resp.status == http.StatusUnauthorized {
		return nil, env.failure("connect", resp)
	}
	caps, ok := parseCapabilities(resp)
	if !ok {
		fmt.Fprintln(env.errw, msgDaemonTooOld)
		return nil, exitFailure
	}
	if slices.Contains(caps, "automation") {
		return caps, exitOK
	}
	cfgResp, err := env.request(ctx, http.MethodGet, "/api/config", nil)
	if err != nil {
		return nil, env.unreachable(ctx, err)
	}
	var doc struct {
		Automation *struct {
			Enabled *bool `json:"enabled"`
		} `json:"automation"`
	}
	if cfgResp.status == http.StatusOK && json.Unmarshal(cfgResp.body, &doc) == nil &&
		doc.Automation != nil && doc.Automation.Enabled != nil && !*doc.Automation.Enabled {
		fmt.Fprintln(env.errw, msgAutomationDisabled)
		return nil, exitFailure
	}
	fmt.Fprintln(env.errw, msgDaemonTooOld)
	return nil, exitFailure
}

// parseCapabilities reads {"caps": [...]} from a 200 application/json response, the only form
// add-capabilities-handshake promises; anything else (an older daemon's HTML page) is not one.
func parseCapabilities(resp apiResponse) ([]string, bool) {
	if resp.status != http.StatusOK {
		return nil, false
	}
	if mediaType, _, err := mime.ParseMediaType(resp.contentType); err != nil || mediaType != "application/json" {
		return nil, false
	}
	var doc struct {
		Caps *[]string `json:"caps"`
	}
	if err := json.Unmarshal(resp.body, &doc); err != nil || doc.Caps == nil {
		return nil, false
	}
	return *doc.Caps, true
}

// --- sessions and TARGET ---

// sessionItem is one session of GET /api/sessions: the fields the CLI reads, and the object as
// the daemon sent it.
type sessionItem struct {
	ID         string `json:"id"`
	Memo       string `json:"memo"`
	Cwd        string `json:"cwd"`
	State      string `json:"state"`
	Exit       *int   `json:"exit"`
	Agent      string `json:"agent"`
	AgentState string `json:"agent_state"`
	raw        json.RawMessage
}

func (s sessionItem) shortID() string {
	if len(s.ID) > 8 {
		return s.ID[:8]
	}
	return s.ID
}

// listSessions reads the daemon's sessions in its order (the sidebar's order).
func (env autoEnv) listSessions(ctx context.Context) ([]sessionItem, int) {
	resp, err := env.request(ctx, http.MethodGet, "/api/sessions", nil)
	if err != nil {
		return nil, env.unreachable(ctx, err)
	}
	if resp.status != http.StatusOK {
		return nil, env.failure("list tabs", resp)
	}
	var doc struct {
		Sessions []json.RawMessage `json:"sessions"`
	}
	if err := json.Unmarshal(resp.body, &doc); err != nil {
		fmt.Fprintf(env.errw, "list tabs: the daemon sent an unreadable list: %v\n", err)
		return nil, exitFailure
	}
	list := make([]sessionItem, 0, len(doc.Sessions))
	for _, raw := range doc.Sessions {
		var item sessionItem
		if err := json.Unmarshal(raw, &item); err != nil || item.ID == "" {
			continue
		}
		item.raw = raw
		list = append(list, item)
	}
	return list, exitOK
}

// targetError is a TARGET that matches no tab, or more than one (exit code 3).
type targetError struct{ msg string }

func (e targetError) Error() string { return e.msg }

// minPrefixLen is the shortest TARGET tried as an ID prefix, so that 1–999 stay positions and a
// short memo is not taken for an ID (design D2).
const minPrefixLen = 4

// resolveTarget picks the session TARGET names (「Target resolution」): self, a full ID, an ID
// prefix of at least 4 characters, a memo (ignoring case and surrounding space), then a position
// counting from 1. A step that matches several sessions stops there.
func resolveTarget(list []sessionItem, target, self string) (sessionItem, error) {
	if target == "self" {
		if self == "" {
			return sessionItem{}, targetError{"self: not running in a Tabghostty tab (TABGHOSTTY_SESSION_ID is not set)"}
		}
		for _, s := range list {
			if s.ID == self {
				return s, nil
			}
		}
		return sessionItem{}, targetError{fmt.Sprintf("self: this tab's session %s is not in the daemon's list", self)}
	}
	for _, s := range list {
		if s.ID == target {
			return s, nil
		}
	}
	if utf8.RuneCountInString(target) >= minPrefixLen {
		if s, err := onlyMatch(list, target, "ID prefix", func(s sessionItem) bool { return strings.HasPrefix(s.ID, target) }); err != nil || s.ID != "" {
			return s, err
		}
	}
	memo := strings.TrimSpace(target)
	if memo != "" {
		if s, err := onlyMatch(list, target, "memo", func(s sessionItem) bool { return strings.EqualFold(strings.TrimSpace(s.Memo), memo) }); err != nil || s.ID != "" {
			return s, err
		}
	}
	if isDecimal(target) {
		if n, err := strconv.Atoi(target); err == nil && n >= 1 && n <= len(list) {
			return list[n-1], nil
		}
	}
	return sessionItem{}, targetError{fmt.Sprintf("no tab matches %q (try `%s ls`)", target, paths.CLIName)}
}

// onlyMatch returns the one session match accepts, an empty item when none does, or an error
// listing the candidates when several do.
func onlyMatch(list []sessionItem, target, kind string, match func(sessionItem) bool) (sessionItem, error) {
	var found []sessionItem
	for _, s := range list {
		if match(s) {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 0:
		return sessionItem{}, nil
	case 1:
		return found[0], nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%q matches %d tabs by %s; use a longer ID prefix or the full ID:", target, len(found), kind)
	for _, s := range found {
		memo := s.Memo
		if memo == "" {
			memo = "(no memo)"
		}
		fmt.Fprintf(&b, "\n  %s  %s", s.shortID(), memo)
	}
	return sessionItem{}, targetError{b.String()}
}

func isDecimal(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// target resolves TARGET against the daemon's list, reporting failures; it returns the session or
// the exit code to stop with.
func (env autoEnv) target(ctx context.Context, target string) (sessionItem, int) {
	list, code := env.listSessions(ctx)
	if code != exitOK {
		return sessionItem{}, code
	}
	s, err := resolveTarget(list, target, sessionFromEnv(env.getenv))
	if err != nil {
		fmt.Fprintln(env.errw, err)
		return sessionItem{}, exitTarget
	}
	return s, exitOK
}

func sessionPath(id, suffix string) string {
	return "/api/sessions/" + url.PathEscape(id) + suffix
}

// --- event streams ---

// eventLine is one line of GET /api/events, kept as received and decoded.
type eventLine struct {
	raw   []byte
	event map[string]any
}

// eventStreamResult is how a stream ended.
type eventStreamResult int

const (
	streamEnded    eventStreamResult = iota // the daemon wrote an end line
	streamLost                              // the connection was lost
	streamCanceled                          // ctx was canceled
)

// openEvents subscribes to GET /api/events (for one session when sid is not empty). The
// response is returned open; readEvents reads it. A session that closed after it was resolved
// (404) is returned as exitTarget without a message, for the caller to handle: for wait it is
// the session closing, not an error.
func (env autoEnv) openEvents(ctx context.Context, sid string) (*http.Response, int) {
	path := "/api/events"
	if sid != "" {
		path += "?session=" + url.QueryEscape(sid)
	}
	resp, err := env.stream.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, env.unreachable(ctx, err)
	}
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, exitTarget
		}
		return nil, env.failure("events", apiResponse{status: resp.StatusCode, body: data})
	}
	return resp, exitOK
}

// readEvents sends each line of an open stream to lines, then closes lines and reports how the
// stream ended on result.
func readEvents(ctx context.Context, body io.ReadCloser, lines chan<- eventLine, result chan<- eventStreamResult) {
	defer close(lines)
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	for sc.Scan() {
		raw := append([]byte(nil), sc.Bytes()...)
		var event map[string]any
		if json.Unmarshal(raw, &event) != nil {
			continue
		}
		select {
		case lines <- eventLine{raw: raw, event: event}:
		case <-ctx.Done():
			result <- streamCanceled
			return
		}
		if event["t"] == "end" {
			result <- streamEnded
			return
		}
	}
	if ctx.Err() != nil {
		result <- streamCanceled
		return
	}
	result <- streamLost
}

// stringField and intField read event fields.
func stringField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func intField(m map[string]any, key string) *int {
	f, ok := m[key].(float64)
	if !ok {
		return nil
	}
	n := int(f)
	return &n
}

// automationUsage is the usage line of one subcommand.
func automationUsage(name string) string {
	cli := paths.CLIName
	switch name {
	case "ls":
		return fmt.Sprintf("usage: %s ls [-q | --json]", cli)
	case "new":
		return fmt.Sprintf("usage: %s new [-c DIR] [--memo TEXT] [--focus] [--json] [--wait] [-- CMD...]", cli)
	case "send":
		return fmt.Sprintf("usage: %s send TARGET [TEXT] [--submit] [--key KEY]...", cli)
	case "capture":
		return fmt.Sprintf("usage: %s capture TARGET [--lines N] [--scrollback] [--format text|vt] [--trim]", cli)
	case "wait":
		return fmt.Sprintf("usage: %s wait TARGET [--until command-exit|agent:idle|agent:blocked|agent:done|exit] [--timeout DUR] [--json]", cli)
	case "events":
		return fmt.Sprintf("usage: %s events [--session TARGET] [--json]", cli)
	case "focus":
		return fmt.Sprintf("usage: %s focus TARGET", cli)
	}
	return fmt.Sprintf("usage: %s <ls|new|send|capture|wait|events|focus> ...", cli)
}

// takeTarget splits the TARGET off args: the first argument, which must not look like an option.
func takeTarget(args []string) (string, []string, error) {
	if len(args) == 0 || args[0] == "" {
		return "", nil, usagef("TARGET is required")
	}
	if strings.HasPrefix(args[0], "-") {
		return "", nil, usagef("TARGET is required before %s", args[0])
	}
	return args[0], args[1:], nil
}

// optionValue returns the value after option args[i].
func optionValue(args []string, i int) (string, error) {
	if i+1 >= len(args) {
		return "", usagef("%s requires a value", args[i])
	}
	return args[i+1], nil
}
