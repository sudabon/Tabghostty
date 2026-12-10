//go:build darwin

// Tabghostty: reading a process's arguments with sysctl KERN_PROCARGS2
// (openspec/changes/resume-keep-flags design D2, spec agent-resume "Reading
// the foreground Claude Code arguments", assumptions A17-A18). Not part of
// upstream webtabinal.
package agentdetect

import (
	"os"

	"golang.org/x/sys/unix"
)

// ProcessArgv returns the argument list the operating system records for
// pid. Only the arguments are returned; the environment that follows them in
// the record is never kept. A non-root daemon can read only its own user's
// processes.
func ProcessArgv(pid int) ([]string, error) {
	if pid <= 0 {
		return nil, os.ErrNotExist
	}
	buf, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, err
	}
	return ParseProcArgs(buf)
}
