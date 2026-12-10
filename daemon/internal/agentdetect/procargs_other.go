//go:build !darwin

// Tabghostty: process arguments are not read outside macOS
// (openspec/changes/resume-keep-flags design D2, D7, assumption A19). Not
// part of upstream webtabinal.
package agentdetect

import "errors"

// ProcessArgv is unsupported on this platform: a hook report is then accepted
// with no kept flags.
func ProcessArgv(pid int) ([]string, error) {
	return nil, errors.ErrUnsupported
}
