// Tabghostty: reading the foreground Claude Code arguments when a hook report
// is accepted, and the flags its record keeps (openspec/changes/resume-keep-flags
// design D1, D2, D4, spec agent-resume "Reading the foreground Claude Code
// arguments", "Kept resume flags", "Print runs are not resumed", "Kept resume
// flags stay private"). Not part of upstream webtabinal.
package session

import (
	"errors"
	"fmt"
	"strings"

	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/resume"
)

const (
	// claudeHookAgent is the agent whose hook reports have their foreground
	// arguments read.
	claudeHookAgent = "claude"
	// printRunReason is why a report from a print run is refused. It is
	// handled as a report that fails the trust rules (design A10).
	printRunReason = "the report came from a print run (-p/--print), which is not resumed"
)

// errForegroundIsShell is a read refused because the shell itself is in the
// foreground: no program is running to have arguments.
var errForegroundIsShell = errors.New("the foreground is the shell")

// SetForegroundArgvReader replaces how a session's foreground process
// arguments are read; nil puts the operating system's record back. Intended
// for tests.
func (m *Manager) SetForegroundArgvReader(read func(*Session) ([]string, error)) {
	m.mu.Lock()
	m.readForegroundArgv = read
	m.mu.Unlock()
}

func (m *Manager) foregroundArgv(s *Session) ([]string, error) {
	m.mu.RLock()
	read := m.readForegroundArgv
	m.mu.RUnlock()
	if read == nil {
		read = readForegroundArgv
	}
	return read(s)
}

// readForegroundArgv reads, once, the argument list of the process whose ID
// is the foreground process group ID of the session's terminal (design A2).
// The environment in the same record is never kept (agentdetect.ProcessArgv).
func readForegroundArgv(s *Session) ([]string, error) {
	pty := s.PTY()
	if pty == nil {
		return nil, errors.New("the session has no terminal")
	}
	fg, err := agentdetect.ForegroundPID(pty)
	if err != nil {
		return nil, err
	}
	if fg <= 0 {
		return nil, errors.New("the terminal has no foreground process")
	}
	if fg == s.CmdProcessPID() {
		return nil, errForegroundIsShell
	}
	return agentdetect.ProcessArgv(fg)
}

// keptHookFlags reads the session's foreground Claude Code arguments for a
// hook report whose argv passed the trust rules, and returns the flags its
// record keeps, whether the arguments mark a print run, and a note for the
// log. Arguments that cannot be read, or are not Claude Code's, give no flags
// and are never a print run (design A3). The note names at most allow-listed
// flags, never a value or another argument.
func (m *Manager) keptHookFlags(s *Session, argv []string) (flags []string, printRun bool, note string) {
	read, err := m.foregroundArgv(s)
	switch {
	case errors.Is(err, errForegroundIsShell):
		return nil, false, "no kept flags: the foreground is the shell"
	case err != nil:
		return nil, false, "no kept flags: the foreground arguments could not be read"
	}
	args, ok := resume.ClaudeArgs(read)
	if !ok {
		return nil, false, "no kept flags: the foreground is not claude"
	}
	if resume.IsPrintRun(args) {
		return nil, true, ""
	}
	allow, _ := resume.ParseAllow(m.restoreConfig().KeepFlags)
	flags = resume.KeepFlags(args, allow)
	switch {
	case len(flags) == 0:
		return nil, false, "no kept flags"
	case !resume.FitsLine(argv, flags):
		return nil, false, fmt.Sprintf("no kept flags: the typed line would be longer than %d characters", config.MaxResumeCommandLen)
	}
	return flags, false, "kept flags " + strings.Join(resume.FlagNames(flags), ", ")
}
