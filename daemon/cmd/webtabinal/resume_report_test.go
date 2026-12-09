// Tabghostty: tests for agent-resume "Claude Code resume report command"
// (openspec/changes/add-precise-agent-resume design D10, tasks 4.2 and 7.2).
// Not part of upstream webtabinal.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	reportUUID  = "0f1c2d3e-0000-4000-8000-000000000001"
	reportUUID2 = "9e8d7c6b-0000-4000-8000-000000000003"
)

// childEnvVar makes the test binary run main() instead of the tests, so the
// real command can be run as a child process.
const childEnvVar = "TABGHOSTTY_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(childEnvVar) == "1" {
		os.Args = append([]string{"tabghostty-daemon"}, strings.Fields(os.Getenv(childEnvVar+"_ARGS"))...)
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type reportRequest struct {
	method, path, auth string
	body               map[string]any
}

// reportServer records the requests it receives and answers with status.
func reportServer(t *testing.T, status int) (*httptest.Server, func() []reportRequest) {
	t.Helper()
	var mu sync.Mutex
	var got []reportRequest
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		req := reportRequest{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization")}
		_ = json.Unmarshal(raw, &req.body)
		mu.Lock()
		got = append(got, req)
		mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(ts.Close)
	return ts, func() []reportRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]reportRequest(nil), got...)
	}
}

func envOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

var tabEnv = envOf(map[string]string{"TABGHOSTTY_SESSION_ID": "s1"})

func sessionStart(id, source string) string {
	return fmt.Sprintf(`{"session_id":%q,"transcript_path":"/Users/me/.claude/projects/x.jsonl","cwd":"/Users/me/proj","hook_event_name":"SessionStart","source":%q,"model":"claude-opus-5"}`, id, source)
}

func runReport(t *testing.T, ts *httptest.Server, stdin io.Reader, args []string, getenv func(string) string) (int, string) {
	t.Helper()
	var errBuf strings.Builder
	c := daemonClient{baseURL: ts.URL, token: "secret-token", client: ts.Client()}
	code := runResumeReportClient(stdin, &errBuf, c, args, getenv)
	return code, errBuf.String()
}

func TestResumeReportSendsTheSessionStart(t *testing.T) {
	ts, requests := reportServer(t, http.StatusNoContent)
	args := []string{"--agent", "claude"}

	if code, stderr := runReport(t, ts, strings.NewReader(sessionStart(reportUUID, "startup")), args, tabEnv); code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q, want 0 and silence", code, stderr)
	}
	if code, _ := runReport(t, ts, strings.NewReader(sessionStart(reportUUID2, "clear")), args, tabEnv); code != 0 {
		t.Fatalf("exit %d", code)
	}

	got := requests()
	if len(got) != 2 {
		t.Fatalf("requests = %+v, want two", got)
	}
	for i, id := range []string{reportUUID, reportUUID2} {
		r := got[i]
		if r.method != http.MethodPut || r.path != "/api/sessions/s1/resume" || r.auth != "Bearer secret-token" {
			t.Fatalf("request %d = %s %s (%s)", i, r.method, r.path, r.auth)
		}
		want := map[string]any{
			"agent":  "claude",
			"argv":   []any{"claude", "--resume", id},
			"cwd":    "/Users/me/proj",
			"source": "hook:claude",
		}
		if !reflect.DeepEqual(r.body, want) {
			t.Fatalf("body %d = %#v, want %#v", i, r.body, want)
		}
	}
}

// Every source, fork included, sends the same report.
func TestResumeReportIgnoresTheInputSource(t *testing.T) {
	ts, requests := reportServer(t, http.StatusNoContent)
	for _, source := range []string{"startup", "resume", "clear", "compact", "fork", "something-new", ""} {
		runReport(t, ts, strings.NewReader(sessionStart(reportUUID, source)), []string{"--agent", "claude"}, tabEnv)
	}
	if got := requests(); len(got) != 7 {
		t.Fatalf("%d requests, want one per source", len(got))
	}
}

func TestResumeReportSendsNothing(t *testing.T) {
	cases := []struct {
		name   string
		stdin  string
		args   []string
		getenv func(string) string
	}{
		{"not a UUID", sessionStart("abc; rm -rf ~", "startup"), []string{"--agent", "claude"}, tabEnv},
		{"empty session_id", sessionStart("", "startup"), []string{"--agent", "claude"}, tabEnv},
		{"invalid JSON", "{not json", []string{"--agent", "claude"}, tabEnv},
		{"empty input", "", []string{"--agent", "claude"}, tabEnv},
		{"outside Tabghostty", sessionStart(reportUUID, "startup"), []string{"--agent", "claude"}, envOf(nil)},
		{"inside webtabinal", sessionStart(reportUUID, "startup"), []string{"--agent", "claude"},
			envOf(map[string]string{"TABGHOSTTY_SESSION_ID": "s1", "WEBTABINAL_SESSION_ID": "wt"})},
		{"no --agent", sessionStart(reportUUID, "startup"), nil, tabEnv},
		{"--agent without a value", sessionStart(reportUUID, "startup"), []string{"--agent"}, tabEnv},
		{"--agent codex", sessionStart(reportUUID, "startup"), []string{"--agent", "codex"}, tabEnv},
		{"extra argument", sessionStart(reportUUID, "startup"), []string{"--agent", "claude", "extra"}, tabEnv},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts, requests := reportServer(t, http.StatusNoContent)
			code, _ := runReport(t, ts, strings.NewReader(tc.stdin), tc.args, tc.getenv)
			if code != 0 {
				t.Fatalf("exit %d, want 0", code)
			}
			if got := requests(); len(got) != 0 {
				t.Fatalf("requests = %+v, want none", got)
			}
		})
	}
}

// An argument mistake is worth one line on standard error; nothing else is.
func TestResumeReportUsageErrorsGoToStderr(t *testing.T) {
	ts, _ := reportServer(t, http.StatusNoContent)
	_, stderr := runReport(t, ts, strings.NewReader(""), []string{"--agent", "codex"}, tabEnv)
	if strings.Count(stderr, "\n") != 1 {
		t.Fatalf("stderr = %q, want one line", stderr)
	}
}

func TestResumeReportSucceedsWhateverTheDaemonSays(t *testing.T) {
	// Status 404 and 405 are what a daemon without the route answers (7.2).
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusUnprocessableEntity,
		http.StatusUnauthorized, http.StatusInternalServerError} {
		ts, requests := reportServer(t, status)
		code, stderr := runReport(t, ts, strings.NewReader(sessionStart(reportUUID, "startup")), []string{"--agent", "claude"}, tabEnv)
		if code != 0 || stderr != "" {
			t.Fatalf("status %d: exit %d stderr %q, want 0 and silence", status, code, stderr)
		}
		if len(requests()) != 1 {
			t.Fatalf("status %d: the report was not sent", status)
		}
	}
}

func TestResumeReportDaemonNotRunning(t *testing.T) {
	ts, _ := reportServer(t, http.StatusNoContent)
	ts.Close()
	start := time.Now()
	code, _ := runReport(t, ts, strings.NewReader(sessionStart(reportUUID, "startup")), []string{"--agent", "claude"}, tabEnv)
	if code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if took := time.Since(start); took > 2500*time.Millisecond {
		t.Fatalf("took %v, want within about 2s", took)
	}
}

func TestResumeReportDaemonNotAnswering(t *testing.T) {
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	t.Cleanup(func() { close(release); ts.Close() })
	start := time.Now()
	code, _ := runReport(t, ts, strings.NewReader(sessionStart(reportUUID, "startup")), []string{"--agent", "claude"}, tabEnv)
	took := time.Since(start)
	if code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if took < 1500*time.Millisecond || took > 2500*time.Millisecond {
		t.Fatalf("took %v, want about 2s", took)
	}
}

func TestResumeReportStdinLeftOpen(t *testing.T) {
	ts, requests := reportServer(t, http.StatusNoContent)
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	go func() { _, _ = w.Write([]byte(sessionStart(reportUUID, "startup"))) }()
	start := time.Now()
	code, _ := runReport(t, ts, r, []string{"--agent", "claude"}, tabEnv)
	took := time.Since(start)
	if code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if took < 1500*time.Millisecond || took > 2500*time.Millisecond {
		t.Fatalf("took %v, want about 2s", took)
	}
	if got := requests(); len(got) != 0 {
		t.Fatalf("requests = %+v, want none: the input never ended", got)
	}
}

// Claude Code adds a SessionStart hook's standard output to the conversation,
// so the real command, run as a process, must print nothing there.
func TestResumeReportPrintsNothingAsAProcess(t *testing.T) {
	ts, requests := reportServer(t, http.StatusNoContent)
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"port":%s,"auth_token":"child-token"}`, u.Port())
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range []string{"resume-report --agent claude", "resume-report --agent codex", "resume-report"} {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), childEnvVar+"=1", childEnvVar+"_ARGS="+args, "HOME="+home,
			"TABGHOSTTY_SESSION_ID=s1", "WEBTABINAL_SESSION_ID=")
		cmd.Stdin = strings.NewReader(sessionStart(reportUUID, "startup"))
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s: %v (stderr %q)", args, err, stderr.String())
		}
		if stdout.String() != "" {
			t.Fatalf("%s: stdout = %q, want nothing", args, stdout.String())
		}
	}
	got := requests()
	if len(got) != 1 || got[0].auth != "Bearer child-token" || got[0].path != "/api/sessions/s1/resume" {
		t.Fatalf("requests = %+v, want the one report of the claude run", got)
	}
}
