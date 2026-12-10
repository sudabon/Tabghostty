// Tabghostty: the session side of resume records — OSC 7577 report checking
// off the PTY path, ownership, owner exit, the hook record's lifetime, and the
// hook report entry point (openspec/changes/add-precise-agent-resume design
// D2, D4, D6, D7, D8, D9). Not part of upstream webtabinal.
package session

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/osc"
	"github.com/sudabon/webtabinal/internal/resume"
)

const (
	// maxAncestrySteps bounds the walk from a reporting process up to the shell.
	maxAncestrySteps = 64
	// resumeQueueCap bounds the OSC 7577 reports waiting to be checked.
	resumeQueueCap = 32
	// hookRecordGrace is how long a hook record outlives its agent once the
	// shell's prompt is back.
	hookRecordGrace = 1500 * time.Millisecond
	// ownerExitGrace is how long an OSC 7577 record outlives its process.
	ownerExitGrace = 1500 * time.Millisecond
)

// parentPIDFunc reads a process's parent. Tests swap it with setParentPID
// while check goroutines may be reading it, hence the atomic.
var parentPIDFunc atomic.Pointer[func(int) (int, error)]

func init() {
	f := agentdetect.ParentPID
	parentPIDFunc.Store(&f)
}

func parentPID(pid int) (int, error) { return (*parentPIDFunc.Load())(pid) }

// setParentPID replaces the parent lookup and returns a function that puts
// the previous one back. Intended for tests.
func setParentPID(f func(int) (int, error)) (restore func()) {
	prev := parentPIDFunc.Swap(&f)
	return func() { parentPIDFunc.Store(prev) }
}

// isDescendant reports whether pid descends from the shell process shellPID
// (a child, a grandchild, and so on). The shell itself does not count.
func isDescendant(shellPID, pid int) bool {
	return descends(shellPID, pid, parentPID)
}

func descends(shellPID, pid int, parent func(int) (int, error)) bool {
	if shellPID <= 0 || pid <= 0 || pid == shellPID {
		return false
	}
	cur := pid
	for range maxAncestrySteps {
		ppid, err := parent(cur)
		if err != nil || ppid <= 0 || ppid == cur {
			return false
		}
		if ppid == shellPID {
			return true
		}
		cur = ppid
	}
	return false
}

// processGone reports whether pid no longer exists. A process this user may
// not signal (EPERM) exists.
var processGone = func(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// Resume returns the session's resume records.
func (s *Session) Resume() *resume.Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.resume == nil {
		s.resume = resume.NewStore()
	}
	return s.resume
}

// startResumeWorker starts the goroutine that checks the session's OSC 7577
// reports one at a time, in the order they were read. A session without a
// token accepts no report, so it gets no worker.
func (s *Session) startResumeWorker(check func(*Session, osc.Event)) {
	if check == nil || s.resumeToken == "" {
		return
	}
	queue := make(chan osc.Event, resumeQueueCap)
	stop := make(chan struct{})
	s.mu.Lock()
	s.resumeQueue, s.resumeStop = queue, stop
	s.mu.Unlock()
	go func() {
		for {
			select {
			case <-stop:
				return
			case ev := <-queue:
				check(s, ev)
			}
		}
	}()
}

// stopResumeWorker ends the check goroutine; reports still queued are dropped.
func (s *Session) stopResumeWorker() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.resumeStop != nil && !s.resumeStopped {
		s.resumeStopped = true
		close(s.resumeStop)
	}
}

type enqueueResult int

const (
	enqueued enqueueResult = iota
	enqueueNoWorker
	enqueueFull
)

// enqueueProgramResume queues a report for checking without ever blocking the
// PTY reader.
func (s *Session) enqueueProgramResume(ev osc.Event) enqueueResult {
	s.mu.Lock()
	queue, stopped := s.resumeQueue, s.resumeStopped
	s.mu.Unlock()
	if queue == nil || stopped {
		return enqueueNoWorker
	}
	select {
	case queue <- ev:
		return enqueued
	default:
		return enqueueFull
	}
}

// ResumeRecord returns the session's resume record, with its own copy of
// Argv. Nothing that lists sessions carries it.
func (m *Manager) ResumeRecord(id string) (resume.Record, bool) {
	s, ok := m.Get(id)
	if !ok {
		return resume.Record{}, false
	}
	return s.Resume().Current()
}

func (m *Manager) restoreConfig() config.RestoreConfig {
	if m.cfg == nil {
		return config.Defaults().Restore
	}
	return m.cfg.Get().Restore
}

func (m *Manager) notifyChange() {
	m.mu.RLock()
	onChange := m.onChange
	m.mu.RUnlock()
	if onChange != nil {
		onChange()
	}
}

func (m *Manager) scheduler() agentdetect.Scheduler {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.resumeSched != nil {
		return m.resumeSched
	}
	return agentdetect.SystemScheduler{}
}

// SetResumeScheduler replaces the timers behind the resume record grace
// periods. Intended for tests.
func (m *Manager) SetResumeScheduler(sched agentdetect.Scheduler) {
	m.mu.Lock()
	m.resumeSched = sched
	m.mu.Unlock()
}

// logResume writes one line about a resume report. Callers pass only the
// source, the process ID, and a reason: never the token, the MAC, the body,
// or argv.
func (m *Manager) logResume(s *Session, source string, pid int, what string) {
	if m.logger == nil {
		return
	}
	if pid > 0 {
		m.logger.Printf("session %s resume report (%s, pid %d): %s", s.ID, source, pid, what)
		return
	}
	m.logger.Printf("session %s resume report (%s): %s", s.ID, source, what)
}

// observeProgramResume hands an OSC 7577 report to the session's checker.
func (m *Manager) observeProgramResume(s *Session, ev osc.Event) {
	if s.enqueueProgramResume(ev) == enqueueFull {
		m.logResume(s, resume.SourceOSC7577, 0, "dropped: too many reports are waiting to be checked")
	}
}

// checkProgramResume checks one OSC 7577 report and applies the result. It
// runs on the session's check goroutine, never on the PTY reader.
func (m *Manager) checkProgramResume(s *Session, ev osc.Event) {
	store := s.Resume()
	rules, _ := resume.BuildRules(m.restoreConfig())
	shell := s.CmdProcessPID()
	res := resume.Check(ev.Raw, ev.ReceivedAt, resume.CheckDeps{
		Token:        s.resumeToken,
		LastTime:     store.LastTime,
		IsDescendant: func(pid int) bool { return isDescendant(shell, pid) },
		SessionCwd:   func() string { return s.Info().Cwd },
		Rules:        rules,
	})
	before := store.Has()
	store.Apply(res, time.Now())
	switch res.Outcome {
	case resume.Accept:
		m.logResume(s, resume.SourceOSC7577, res.PID, "accepted")
	case resume.Clear:
		m.logResume(s, resume.SourceOSC7577, res.PID, "accepted clear, the process's record was removed")
	case resume.RejectOwner:
		m.logResume(s, resume.SourceOSC7577, res.PID, "rejected, the process's records were removed: "+res.Reason)
	default:
		m.logResume(s, resume.SourceOSC7577, res.PID, "discarded: "+res.Reason)
	}
	if before != store.Has() {
		m.notifyChange()
	}
}

// checkResumeOwners looks for exited processes among those the session's
// OSC 7577 records remember, and forgets each one a grace period later.
func (m *Manager) checkResumeOwners(s *Session) {
	store := s.Resume()
	for _, pid := range store.OwnerPIDs() {
		s.mu.Lock()
		_, pending := s.ownerGone[pid]
		s.mu.Unlock()
		if pending || !processGone(pid) {
			continue
		}
		cancel := m.scheduler().AfterFunc(ownerExitGrace, func() {
			s.mu.Lock()
			delete(s.ownerGone, pid)
			s.mu.Unlock()
			before := store.Has()
			store.OwnerGone(pid)
			m.logResume(s, resume.SourceOSC7577, pid, "the process exited, its record was removed")
			if before != store.Has() {
				m.notifyChange()
			}
		})
		s.mu.Lock()
		if s.ownerGone == nil {
			s.ownerGone = map[int]func(){}
		}
		s.ownerGone[pid] = cancel
		s.mu.Unlock()
	}
}

// HookResumeReport is a resume command reported by an agent hook through
// PUT /api/sessions/{id}/resume.
type HookResumeReport struct {
	Agent  string
	Argv   []string
	Cwd    string
	Source string
}

// ResumeRejectedError is a hook report the daemon refused. Reason never
// quotes argv.
type ResumeRejectedError struct{ Reason string }

func (e *ResumeRejectedError) Error() string { return "resume report rejected: " + e.Reason }

// ReportHookResume replaces the session's hook record with rep when it has
// the right shape and passes the trust rules in force. It returns ErrNotFound
// for a session that does not exist or has exited, and a
// *ResumeRejectedError, leaving every record as it was, otherwise.
func (m *Manager) ReportHookResume(id string, rep HookResumeReport) error {
	// Tabghostty: add-undo-close-tab design D7. A hidden session keeps
	// running, so its record keeps following its agent (/clear and so on).
	s, ok := m.lookup(id)
	if !ok {
		return ErrNotFound
	}
	info := s.Info()
	if info.State == StateExited {
		return ErrNotFound
	}
	cwd := rep.Cwd
	if cwd == "" {
		cwd = info.Cwd
	}
	var reason string
	switch {
	case strings.TrimSpace(rep.Agent) == "":
		reason = "agent is empty"
	case rep.Source != "hook:"+rep.Agent:
		reason = "source is not hook:<agent>"
	case len(rep.Argv) == 0:
		reason = "argv is empty"
	case !filepath.IsAbs(cwd):
		reason = "cwd is not an absolute path"
	}
	if reason == "" {
		rules, _ := resume.BuildRules(m.restoreConfig())
		if _, err := rules.Match(rep.Argv, cwd, resume.Env{}); err != nil {
			reason = "trust rules: " + err.Error()
		}
	}
	logSource := fmt.Sprintf("hook %.40q", rep.Agent)
	if reason != "" {
		m.logResume(s, logSource, 0, "rejected: "+reason)
		return &ResumeRejectedError{Reason: reason}
	}
	// Tabghostty: resume-keep-flags design D4. Only a Claude Code report
	// that passed the trust rules has its foreground arguments read.
	var flags []string
	accepted := "accepted"
	if rep.Agent == claudeHookAgent {
		var printRun bool
		var note string
		flags, printRun, note = m.keptHookFlags(s, rep.Argv)
		if printRun {
			m.logResume(s, logSource, 0, "rejected: "+printRunReason)
			return &ResumeRejectedError{Reason: printRunReason}
		}
		accepted += ", " + note
	}

	store := s.Resume()
	s.mu.Lock()
	// A record accepted during the grace period goes with it (design D8).
	if s.hookExpiry == nil {
		s.hookPromptSeen = false
	}
	s.mu.Unlock()
	before := store.Has()
	store.SetHook(rep.Argv, flags, cwd, rep.Source, time.Now())
	m.logResume(s, logSource, 0, accepted)
	if !before {
		m.notifyChange()
	}
	return nil
}

// noteHookPrompt records that the shell's prompt came back while the session
// holds a hook record, and starts the grace period if no agent is detected.
func (m *Manager) noteHookPrompt(s *Session) {
	if !s.Resume().HasHook() {
		return
	}
	s.mu.Lock()
	s.hookPromptSeen = true
	s.mu.Unlock()
	snap, _ := m.AgentSnapshot(s.ID)
	m.evaluateHookLifetime(s, snap.AgentID)
}

// evaluateHookLifetime starts the hook record's grace period once no agent is
// detected and the prompt has come back, and stops it if an agent is detected
// again.
func (m *Manager) evaluateHookLifetime(s *Session, agentID string) {
	s.mu.Lock()
	running := s.hookExpiry != nil
	promptSeen := s.hookPromptSeen
	s.mu.Unlock()
	switch {
	case agentID != "" && running:
		s.mu.Lock()
		if s.hookExpiry != nil {
			s.hookExpiry()
			s.hookExpiry = nil
		}
		s.mu.Unlock()
	case agentID == "" && promptSeen && !running:
		cancel := m.scheduler().AfterFunc(hookRecordGrace, func() { m.expireHookRecord(s) })
		s.mu.Lock()
		if s.hookExpiry == nil {
			s.hookExpiry = cancel
			cancel = nil
		}
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
}

// expireHookRecord ends the grace period: unless an agent is detected again,
// the hook record held at this moment goes.
func (m *Manager) expireHookRecord(s *Session) {
	s.mu.Lock()
	s.hookExpiry = nil
	s.mu.Unlock()
	if snap, _ := m.AgentSnapshot(s.ID); snap.AgentID != "" {
		return
	}
	s.mu.Lock()
	s.hookPromptSeen = false
	s.mu.Unlock()
	store := s.Resume()
	before := store.Has()
	if store.ClearHook() {
		m.logResume(s, "hook", 0, "the agent exited, the hook record was removed")
	}
	if before != store.Has() {
		m.notifyChange()
	}
}

// subscribeResume follows agent identity changes for the hook record's grace
// period. The callback uses only the snapshot it is given, because the engine
// may call it from inside its own work.
func (m *Manager) subscribeResume(e *agentdetect.Engine) func() {
	if e == nil {
		return func() {}
	}
	return e.Subscribe(func(snap agentdetect.Snapshot) {
		// lookup: a hidden session's hook record keeps its lifetime
		// (add-undo-close-tab design D7).
		if s, ok := m.lookup(snap.SessionID); ok {
			m.evaluateHookLifetime(s, snap.AgentID)
		}
	})
}

// stopResume ends the session's resume work: the check goroutine and the
// pending timers. The records themselves stay until the session goes.
func (s *Session) stopResume() {
	s.stopResumeWorker()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hookExpiry != nil {
		s.hookExpiry()
		s.hookExpiry = nil
	}
	for pid, cancel := range s.ownerGone {
		cancel()
		delete(s.ownerGone, pid)
	}
}
