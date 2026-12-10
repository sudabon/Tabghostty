//go:build !unix

package agentdetect

import (
	"errors"
	"syscall"
)

// PTYConn is the subset of *os.File used for foreground inspection.
type PTYConn interface {
	SyscallConn() (syscall.RawConn, error)
}

// SessionInspector is a no-op inspector on unsupported platforms.
type SessionInspector struct {
	PTY      PTYConn
	ShellPID int
	Screen   ScreenProvider
}

func (s SessionInspector) Inspect() ForegroundInfo {
	return ForegroundInfo{Failed: true}
}

// ForegroundPID is unsupported on this platform. Tabghostty:
// resume-keep-flags.
func ForegroundPID(pty PTYConn) (int, error) {
	return 0, errors.ErrUnsupported
}

// ParentPID is unsupported on this platform. Tabghostty:
// add-precise-agent-resume.
func ParentPID(pid int) (int, error) {
	return 0, errors.ErrUnsupported
}
