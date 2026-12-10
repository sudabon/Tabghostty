// Tabghostty: tests for agent-resume "Session resume record", "Resume record
// contents stay private", and the session wiring of design D2 and D4
// (openspec/changes/add-precise-agent-resume). Not part of upstream webtabinal.
package session

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/osc"
	"github.com/sudabon/webtabinal/internal/resume"
)

const (
	resumeUUID  = "6a7b8c9d-0000-4000-8000-000000000002"
	resumeUUID2 = "0f1c2d3e-0000-4000-8000-000000000001"
)

// lockedBuffer collects log output from several goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// resumeManager is a Manager on /bin/sh whose log is collected.
func resumeManager(t *testing.T) (*Manager, *lockedBuffer) {
	t.Helper()
	m := testManager(t)
	logs := &lockedBuffer{}
	m.logger = log.New(logs, "", 0)
	t.Cleanup(m.Close)
	return m, logs
}

// signedReport is an OSC 7577 sequence signed with token.
func signedReport(token, body string) string {
	sum := sha256.Sum256([]byte(body + ":" + token))
	return "\x1b]7577;" + body + ":mac=" + hex.EncodeToString(sum[:]) + "\x1b\\"
}

func argvField(argv ...string) string {
	enc := make([]string, len(argv))
	for i, a := range argv {
		enc[i] = base64.StdEncoding.EncodeToString([]byte(a))
	}
	return "argv=" + strings.Join(enc, ",")
}

func piReport(token string, pid int, extra string) string {
	body := fmt.Sprintf("pid=%d:time=%d:%s%s", pid, time.Now().Unix(), argvField("pi", "--session", resumeUUID), extra)
	return signedReport(token, body)
}

// printFile makes the session's shell print a file, so a report reaches the
// PTY exactly as a program would write it.
func printFile(t *testing.T, s *Session, content string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Write([]byte("cat '" + path + "'\n")); err != nil {
		t.Fatal(err)
	}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// fakeParent makes pid a child of the session's shell for the ownership check.
func fakeParent(t *testing.T, s *Session, pids ...int) {
	t.Helper()
	shell := s.CmdProcessPID()
	orig := agentdetect.ParentPID
	t.Cleanup(setParentPID(func(pid int) (int, error) {
		for _, p := range pids {
			if p == pid {
				return shell, nil
			}
		}
		return orig(pid)
	}))
}

func TestResumeInfoListsOnlyTheFlag(t *testing.T) {
	m, _ := resumeManager(t)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if m.SessionInfo(s).Resumable {
		t.Fatal("a new session is resumable")
	}
	data, _ := json.Marshal(m.List())
	if !strings.Contains(string(data), `"resumable":false`) {
		t.Fatalf("listing %s, want resumable:false", data)
	}

	s.Resume().SetHook([]string{"claude", "--resume", resumeUUID2}, nil, "/Users/me/proj", "hook:claude", time.Now())
	s.Resume().Apply(resume.Result{Outcome: resume.Accept, PID: 4242, Time: time.Now().Unix(),
		Argv: []string{"pi", "--session", resumeUUID}, Cwd: "/Users/me/secret-dir"}, time.Now())

	data, _ = json.Marshal(m.List())
	listing := string(data)
	if !strings.Contains(listing, `"resumable":true`) {
		t.Fatalf("listing %s, want resumable:true", listing)
	}
	for _, secret := range []string{resumeUUID, resumeUUID2, "--resume", "--session", "secret-dir", s.resumeToken} {
		if strings.Contains(listing, secret) {
			t.Fatalf("listing holds %q: %s", secret, listing)
		}
	}
}

func TestResumeRecordReturnsTheLatestCopy(t *testing.T) {
	m, _ := resumeManager(t)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.ResumeRecord(s.ID); ok {
		t.Fatal("a new session has a record")
	}
	if _, ok := m.ResumeRecord("missing"); ok {
		t.Fatal("a missing session has a record")
	}
	s.Resume().SetHook([]string{"claude", "--resume", resumeUUID2}, nil, "/Users/me/proj", "hook:claude", time.Now())
	r, ok := m.ResumeRecord(s.ID)
	if !ok || r.Source != "hook:claude" || strings.Join(r.Argv, " ") != "claude --resume "+resumeUUID2 {
		t.Fatalf("ResumeRecord = %+v, %v", r, ok)
	}
	r.Argv[0] = "tampered"
	if again, _ := m.ResumeRecord(s.ID); again.Argv[0] != "claude" {
		t.Fatal("the caller's write reached the record")
	}
}

// A report printed in a session goes through the checks and becomes the
// session's record; the change of resumable is broadcast once.
func TestResumeReportFromTheShellIsAccepted(t *testing.T) {
	m, logs := resumeManager(t)
	var mu sync.Mutex
	count := 0
	m.SetHooks(func() { mu.Lock(); count++; mu.Unlock() }, nil, nil, nil)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fakeParent(t, s, 4242)
	mu.Lock()
	count = 0
	mu.Unlock()

	printFile(t, s, piReport(s.resumeToken, 4242, ""))

	waitUntil(t, "the record", func() bool { return m.SessionInfo(s).Resumable })
	r, _ := m.ResumeRecord(s.ID)
	if r.Source != resume.SourceOSC7577 || r.OwnerPID != 4242 || strings.Join(r.Argv, " ") != "pi --session "+resumeUUID {
		t.Fatalf("record = %+v", r)
	}
	if r.Cwd != s.Info().Cwd {
		t.Fatalf("record cwd = %q, want the session's %q", r.Cwd, s.Info().Cwd)
	}
	waitUntil(t, "the log line", func() bool { return strings.Contains(logs.String(), "pid 4242): accepted") })
	mu.Lock()
	got := count
	mu.Unlock()
	if got < 1 {
		t.Fatal("onChange was not called when resumable turned true")
	}
}

// The ownership check runs ps; it must never hold up the session's output.
func TestResumeCheckDoesNotBlockOutput(t *testing.T) {
	m, _ := resumeManager(t)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	entered := make(chan struct{}, 1)
	restore := setParentPID(func(int) (int, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-block
		return 0, os.ErrNotExist
	})
	t.Cleanup(func() { close(block); restore() })

	printFile(t, s, piReport(s.resumeToken, 4242, "")+"AFTER-THE-REPORT\n")

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the ownership check never ran")
	}
	waitUntil(t, "output after the report", func() bool {
		return bytes.Contains(s.Ring.Bytes(), []byte("AFTER-THE-REPORT"))
	})
	if !bytes.Contains(s.Ring.Bytes(), []byte("\x1b]7577;")) {
		t.Fatal("the report itself did not reach the ring buffer")
	}
}

func TestResumeQueueOverflowIsLoggedAndDropped(t *testing.T) {
	m, logs := resumeManager(t)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	t.Cleanup(setParentPID(func(int) (int, error) { <-block; return 0, os.ErrNotExist }))

	var out strings.Builder
	for i := 0; i < resumeQueueCap+8; i++ {
		out.WriteString(piReport(s.resumeToken, 4242+i, ""))
	}
	printFile(t, s, out.String())

	waitUntil(t, "the overflow log", func() bool {
		return strings.Contains(logs.String(), "too many reports are waiting to be checked")
	})
	close(block)
	if s.Resume().Has() {
		t.Fatal("a report whose ownership check failed left a record")
	}
}

// Reports of a session without a token (running as root, say) are never
// checked.
func TestResumeSessionWithoutTokenIgnoresReports(t *testing.T) {
	orig := geteuid
	geteuid = func() int { return 0 }
	t.Cleanup(func() { geteuid = orig })
	m, logs := resumeManager(t)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fakeParent(t, s, 4242)

	printFile(t, s, piReport("", 4242, "")+"AFTER-THE-REPORT\n")

	waitUntil(t, "output after the report", func() bool {
		return bytes.Contains(s.Ring.Bytes(), []byte("AFTER-THE-REPORT"))
	})
	time.Sleep(100 * time.Millisecond)
	if s.Resume().Has() || strings.Contains(logs.String(), "resume report") {
		t.Fatalf("a report was checked without a token: %s", logs.String())
	}
}

// The report body carries the MAC, so the event stops at the manager and
// never reaches the server's hooks.
func TestResumeEventIsNotForwarded(t *testing.T) {
	m, _ := resumeManager(t)
	var mu sync.Mutex
	var kinds []osc.EventKind
	m.SetHooks(nil, nil, func(_ *Session, ev osc.Event) {
		mu.Lock()
		kinds = append(kinds, ev.Kind)
		mu.Unlock()
	}, nil)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	printFile(t, s, piReport(s.resumeToken, 4242, "")+"\x1b]133;A\x1b\\")

	waitUntil(t, "the prompt event", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, k := range kinds {
			if k == osc.EventPrompt {
				return true
			}
		}
		return false
	})
	mu.Lock()
	defer mu.Unlock()
	for _, k := range kinds {
		if k == osc.EventProgramResume {
			t.Fatal("the program resume event reached the server's hooks")
		}
	}
}

func acceptFor(pid int, argv ...string) resume.Result {
	return resume.Result{Outcome: resume.Accept, PID: pid, Time: time.Now().Unix(), Argv: argv, Cwd: "/tmp"}
}

// agent-resume「Program resume record clearing」(design D7): the manager's
// once-a-second pass notices an exited owner and drops its record 1.5 seconds
// later. A process the daemon may not signal (pid 1) counts as alive.
func TestResumeOwnerExitRemovesOnlyThatRecord(t *testing.T) {
	m, logs := resumeManager(t)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	store := s.Resume()
	store.Apply(acceptFor(os.Getpid(), "pi", "--session", resumeUUID2), time.Now())
	store.Apply(acceptFor(1, "pi", "--session", resumeUUID2), time.Now())
	store.Apply(acceptFor(child.Process.Pid, "pi", "--session", resumeUUID), time.Now())

	// Reaped, so the pid is gone rather than a zombie.
	_ = child.Process.Kill()
	_ = child.Wait()
	exited := time.Now()

	waitUntil(t, "the record of the exited process to go", func() bool {
		for _, pid := range store.OwnerPIDs() {
			if pid == child.Process.Pid {
				return false
			}
		}
		return true
	})
	if took := time.Since(exited); took > 3*time.Second {
		t.Fatalf("the record went %v after the exit, want within about 3s", took)
	}
	if took := time.Since(exited); took < ownerExitGrace {
		t.Fatalf("the record went %v after the exit, want the %v grace first", took, ownerExitGrace)
	}
	if got := fmt.Sprint(store.OwnerPIDs()); got != fmt.Sprint([]int{1, os.Getpid()}) {
		t.Fatalf("OwnerPIDs = %s, want the live processes kept", got)
	}
	if _, ok := store.LastTime(child.Process.Pid); ok {
		t.Fatal("the exited process's last accepted time was kept")
	}
	// The timer removes the record before it writes the log line.
	waitUntil(t, "the removal log line", func() bool {
		return strings.Contains(logs.String(), fmt.Sprintf("pid %d): the process exited", child.Process.Pid))
	})
}

// hookLifetimeManager is a Manager with no PTY and no fallback loop, whose
// agent detection and grace timers run on a manual clock.
func hookLifetimeManager(t *testing.T) (*Manager, *Session, *agentdetect.ManualClock, *int) {
	t.Helper()
	clock := agentdetect.NewManualClock(time.Unix(1_800_000_000, 0))
	eng := agentdetect.New(agentdetect.Options{
		Registry:  agentdetect.Load(agentdetect.LoadOptions{DisableLocal: true}),
		Clock:     clock,
		Scheduler: clock,
	})
	changes := new(int)
	m := &Manager{sessions: map[string]*Session{}, logger: log.New(&lockedBuffer{}, "", 0)}
	m.onChange = func() { *changes++ }
	m.SetEngine(eng)
	m.SetResumeScheduler(clock)
	s := &Session{ID: "s1", State: StateRunning, Cwd: "/Users/me/proj", resume: resume.NewStore()}
	m.sessions[s.ID] = s
	m.order = []string{s.ID}
	m.openDetector(s)
	t.Cleanup(func() { eng.Close(s.ID) })
	return m, s, clock, changes
}

func startClaude(t *testing.T, m *Manager, s *Session, id string) {
	t.Helper()
	m.observeEvent(s, osc.Event{Kind: osc.EventCmdStart, Command: "claude"})
	if snap, _ := m.AgentSnapshot(s.ID); snap.AgentID != agentdetect.IDClaude {
		t.Fatalf("agent = %+v, want claude detected", snap)
	}
	reportHook(t, m, s, id)
}

func reportHook(t *testing.T, m *Manager, s *Session, id string) {
	t.Helper()
	err := m.ReportHookResume(s.ID, HookResumeReport{
		Agent: "claude", Argv: []string{"claude", "--resume", id}, Cwd: "/Users/me/proj", Source: "hook:claude",
	})
	if err != nil {
		t.Fatal(err)
	}
}

// promptReturns is Claude Code exiting: the shell prints its prompt and the
// agent is no longer detected.
func promptReturns(t *testing.T, m *Manager, s *Session) {
	t.Helper()
	m.observeEvent(s, osc.Event{Kind: osc.EventPrompt})
	if snap, _ := m.AgentSnapshot(s.ID); snap.AgentID != "" {
		t.Fatalf("agent = %+v, want none after the prompt", snap)
	}
}

func TestHookRecordGoesAfterTheGracePeriod(t *testing.T) {
	m, s, clock, changes := hookLifetimeManager(t)
	startClaude(t, m, s, resumeUUID2)
	*changes = 0

	promptReturns(t, m, s)
	clock.Advance(hookRecordGrace - time.Millisecond)
	if !s.Resume().HasHook() || !m.SessionInfo(s).Resumable {
		t.Fatal("the hook record went before the grace period ended")
	}
	clock.Advance(time.Millisecond)
	if s.Resume().HasHook() || m.SessionInfo(s).Resumable {
		t.Fatal("the hook record outlived the grace period")
	}
	if *changes != 1 {
		t.Fatalf("onChange ran %d times, want once for resumable turning false", *changes)
	}
}

func TestHookRecordAcceptedDuringTheGracePeriodGoesToo(t *testing.T) {
	m, s, clock, _ := hookLifetimeManager(t)
	startClaude(t, m, s, resumeUUID2)

	promptReturns(t, m, s)
	clock.Advance(500 * time.Millisecond)
	reportHook(t, m, s, resumeUUID)
	clock.Advance(hookRecordGrace - 500*time.Millisecond)
	if s.Resume().HasHook() {
		t.Fatal("a hook record accepted during the grace period outlived it")
	}
}

func TestHookRecordKeptWhenTheAgentIsBack(t *testing.T) {
	m, s, clock, _ := hookLifetimeManager(t)
	startClaude(t, m, s, resumeUUID2)

	promptReturns(t, m, s)
	clock.Advance(time.Second)
	m.observeEvent(s, osc.Event{Kind: osc.EventCmdStart, Command: "claude"})
	clock.Advance(2 * hookRecordGrace)
	if !s.Resume().HasHook() {
		t.Fatal("the hook record went although the agent was detected again")
	}
}

func TestHookRecordNeedsThePrompt(t *testing.T) {
	m, s, clock, _ := hookLifetimeManager(t)
	reportHook(t, m, s, resumeUUID2)

	// No agent detected, but no prompt since the record was accepted.
	clock.Advance(10 * hookRecordGrace)
	if !s.Resume().HasHook() {
		t.Fatal("the hook record went without the prompt coming back")
	}
}

func TestHookRecordLifetimeLeavesOSC7577Records(t *testing.T) {
	m, s, clock, _ := hookLifetimeManager(t)
	startClaude(t, m, s, resumeUUID2)
	s.Resume().Apply(acceptFor(4242, "pi", "--session", resumeUUID), time.Now())

	promptReturns(t, m, s)
	clock.Advance(hookRecordGrace)
	if s.Resume().HasHook() {
		t.Fatal("the hook record outlived the grace period")
	}
	r, ok := s.Resume().Current()
	if !ok || r.OwnerPID != 4242 {
		t.Fatalf("record = %+v, %v; want process 4242's kept", r, ok)
	}
}

// agent-resume「Resume record contents stay private」: every way a report is
// handled is logged with the session, the process, and the reason, and never
// with the token, a MAC, a body, or an argv element.
func TestResumeLogsHoldNoSecrets(t *testing.T) {
	m, logs := resumeManager(t)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fakeParent(t, s, 4242, 5151)
	now := time.Now().Unix()
	yolo := fmt.Sprintf("pid=5151:time=%d:%s", now, argvField("pi", "--session", resumeUUID2, "--yolo"))
	reports := []string{
		piReport(s.resumeToken, 4242, ""),                                         // accepted
		piReport("not-the-session-token", 4242, ""),                               // discarded: MAC
		signedReport(s.resumeToken, yolo),                                         // rejected: trust rules
		piReport(s.resumeToken, 4242, ":need=later"),                              // rejected: need
		signedReport(s.resumeToken, fmt.Sprintf("pid=4242:time=%d:clear=1", now)), // clear
	}
	printFile(t, s, strings.Join(reports, ""))
	waitUntil(t, "five report log lines", func() bool { return strings.Count(logs.String(), "resume report (osc7577") >= 5 })

	if err := m.ReportHookResume(s.ID, HookResumeReport{
		Agent: "claude", Argv: []string{"claude", "--resume", resumeUUID2, "--dangerously-skip-permissions"},
		Source: "hook:claude",
	}); err == nil {
		t.Fatal("an untrusted hook report was accepted")
	}
	if err := m.ReportHookResume(s.ID, HookResumeReport{
		Agent: "claude", Argv: []string{"claude", "--resume", resumeUUID2}, Source: "hook:claude",
	}); err != nil {
		t.Fatal(err)
	}

	out := logs.String()
	for _, want := range []string{
		"session " + s.ID, "pid 4242): accepted", "pid 4242): discarded: mac does not match",
		"pid 5151): rejected", "trust rules", "need names keys this daemon does not implement: later",
		"pid 4242): accepted clear", `hook "claude"): rejected: trust rules`, `hook "claude"): accepted`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	secrets := []string{s.resumeToken, resumeUUID, resumeUUID2, "--yolo", "--dangerously", "--session",
		"--resume", "argv=", base64.StdEncoding.EncodeToString([]byte(resumeUUID)), "\x1b]7577"}
	for _, r := range reports {
		secrets = append(secrets, r[strings.LastIndex(r, "mac=")+4:len(r)-2])
	}
	for _, secret := range secrets {
		if strings.Contains(out, secret) {
			t.Errorf("log holds %q:\n%s", secret, out)
		}
	}
}

// The resume-wrap helper run in a real bash session: its report is accepted
// as the wrapped program's, and goes when that program exits.
func TestResumeWrapInARealSession(t *testing.T) {
	for _, tool := range []string{"shasum", "base64", "paste"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	script, err := filepath.Abs("../resume/testdata/resume-wrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	store := newManagerConfig(t, `{"shell":"/bin/bash","auth_token":"test"}`)
	logs := &lockedBuffer{}
	m := NewManager(store, log.New(logs, "", 0))
	t.Cleanup(m.Close)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	quoted := "'" + script + "'"

	started := time.Now()
	if err := s.Write([]byte(quoted + " sleep 2\n")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the wrapped program's record", func() bool { _, ok := m.ResumeRecord(s.ID); return ok })
	r, _ := m.ResumeRecord(s.ID)
	if r.Source != resume.SourceOSC7577 || strings.Join(r.Argv, " ") != "pi --session "+resumeUUID || r.OwnerPID <= 0 {
		t.Fatalf("record = %+v, want pi --session %s from osc7577", r, resumeUUID)
	}
	deadline := time.Now().Add(10 * time.Second)
	for m.SessionInfo(s).Resumable && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	gone := time.Since(started)
	if m.SessionInfo(s).Resumable {
		t.Fatal("the record outlived the wrapped program")
	}
	// sleep 2, then up to a second to notice and 1.5 seconds of grace.
	if gone < 2*time.Second || gone > 2*time.Second+3500*time.Millisecond {
		t.Fatalf("the record went %v after the start, want about 2s + up to 3s", gone)
	}

	if err := s.Write([]byte("OSC7577_TOKEN=not-the-session-token " + quoted + " sleep 1\n")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the wrong token report", func() bool { return strings.Contains(logs.String(), "discarded: mac does not match") })

	if err := s.Write([]byte("RESUME_WRAP_EXTRA=:need=x " + quoted + " sleep 1\n")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the need report", func() bool {
		return strings.Contains(logs.String(), "need names keys this daemon does not implement: x")
	})
	if _, ok := m.ResumeRecord(s.ID); ok {
		t.Fatal("a report with a wrong token or an unimplemented need left a record")
	}
}
