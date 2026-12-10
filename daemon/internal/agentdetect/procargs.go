// Tabghostty: parsing the KERN_PROCARGS2 record of a process's arguments
// (openspec/changes/resume-keep-flags design D2, spec agent-resume "Reading
// the foreground Claude Code arguments", assumption A17). Not part of
// upstream webtabinal. It carries no build tag, so the parser is tested on
// every platform with synthetic records; procargs_darwin.go reads the real
// one.
package agentdetect

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// maxProcArgc bounds the argument count a record may claim.
const maxProcArgc = 4096

// ParseProcArgs returns the argument list of a KERN_PROCARGS2 record: argc as
// a little-endian 32-bit integer (macOS on arm64 and amd64 is little-endian),
// the executable path ending in NUL, padding NULs, then argc arguments each
// ending in NUL. It stops after the argc-th argument and never looks at what
// follows, which is the process's environment (tokens and API keys live
// there). Errors never quote the record. It is exported so that the tests of
// the packages that read arguments can pass a synthetic record, environment
// included, through the same parser.
//
// The padding cannot be told apart from an empty first argument, so a process
// whose argv[0] is empty is read one element late; the count still bounds
// what is read.
func ParseProcArgs(buf []byte) ([]string, error) {
	if len(buf) < 4 {
		return nil, errors.New("procargs: record is too short to hold the argument count")
	}
	argc := int32(binary.LittleEndian.Uint32(buf[:4]))
	if argc < 1 || argc > maxProcArgc {
		return nil, fmt.Errorf("procargs: argument count %d is outside 1-%d", argc, maxProcArgc)
	}
	rest := buf[4:]
	end := bytes.IndexByte(rest, 0)
	if end < 0 {
		return nil, errors.New("procargs: executable path is not terminated")
	}
	rest = rest[end:]
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}
	args := make([]string, 0, argc)
	for len(args) < int(argc) {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			return nil, fmt.Errorf("procargs: record ends after %d of %d arguments", len(args), argc)
		}
		args = append(args, string(rest[:end]))
		rest = rest[end+1:]
	}
	return args, nil
}
