// Tabghostty: tests for parsing the KERN_PROCARGS2 record of a process's
// arguments (openspec/changes/resume-keep-flags design D2, assumption A17).
// Not part of upstream webtabinal.
package agentdetect

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"
)

// procArgsBuf lays out a KERN_PROCARGS2 record the way macOS returns it: argc
// as a little-endian 32-bit integer, the executable path ending in NUL, pad
// more NULs, then each argument and each environment string ending in NUL.
func procArgsBuf(argc int32, exe string, pad int, args, env []string) []byte {
	buf := binary.LittleEndian.AppendUint32(nil, uint32(argc))
	buf = append(buf, exe...)
	buf = append(buf, 0)
	buf = append(buf, make([]byte, pad)...)
	for _, s := range append(slices.Clone(args), env...) {
		buf = append(buf, s...)
		buf = append(buf, 0)
	}
	return buf
}

func TestParseProcArgs(t *testing.T) {
	env := []string{"SECRET=xyz", "PATH=/usr/bin:/bin"}
	manyArgs := make([]string, maxProcArgc)
	for i := range manyArgs {
		manyArgs[i] = "a"
	}
	tests := []struct {
		name string
		buf  []byte
		want []string
	}{
		{
			name: "arguments without the environment",
			buf:  procArgsBuf(3, "/Users/me/.local/bin/claude", 5, []string{"claude", "--model", "opus"}, env),
			want: []string{"claude", "--model", "opus"},
		},
		{
			name: "no padding",
			buf:  procArgsBuf(2, "/bin/sleep", 0, []string{"/bin/sleep", "30"}, env),
			want: []string{"/bin/sleep", "30"},
		},
		{
			name: "no environment",
			buf:  procArgsBuf(2, "/bin/sleep", 3, []string{"/bin/sleep", "30"}, nil),
			want: []string{"/bin/sleep", "30"},
		},
		{
			name: "elements with spaces and an empty element",
			buf:  procArgsBuf(4, "/usr/local/bin/node", 2, []string{"node", "", "fix the bug", "日本語"}, env),
			want: []string{"node", "", "fix the bug", "日本語"},
		},
		{
			name: "argc at the limit",
			buf:  procArgsBuf(maxProcArgc, "/bin/echo", 1, manyArgs, env),
			want: manyArgs,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseProcArgs(tc.buf)
			if err != nil {
				t.Fatalf("ParseProcArgs: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("ParseProcArgs = %q, want %q", got, tc.want)
			}
			for _, arg := range got {
				if strings.Contains(arg, "SECRET") || strings.Contains(arg, "PATH=") {
					t.Fatalf("ParseProcArgs returned an environment string: %q", got)
				}
			}
		})
	}
}

func TestParseProcArgsRejects(t *testing.T) {
	env := []string{"SECRET=xyz"}
	noTrailingNUL := procArgsBuf(2, "/bin/sleep", 2, []string{"/bin/sleep", "30"}, nil)
	noTrailingNUL = noTrailingNUL[:len(noTrailingNUL)-1]
	tests := []struct {
		name string
		buf  []byte
	}{
		{name: "empty buffer", buf: nil},
		{name: "shorter than argc", buf: []byte{1, 0}},
		{name: "argc 0", buf: procArgsBuf(0, "/bin/sleep", 2, nil, env)},
		{name: "argc negative", buf: procArgsBuf(-1, "/bin/sleep", 2, []string{"/bin/sleep"}, env)},
		{name: "argc 4097", buf: procArgsBuf(maxProcArgc+1, "/bin/sleep", 2, []string{"/bin/sleep"}, env)},
		{name: "executable path without NUL", buf: binary.LittleEndian.AppendUint32(nil, 1)[:4:4]},
		{name: "executable path runs to the end", buf: append(binary.LittleEndian.AppendUint32(nil, 1), "/bin/sleep"...)},
		{name: "buffer runs out before argc arguments", buf: procArgsBuf(3, "/bin/sleep", 2, []string{"/bin/sleep", "30"}, nil)},
		{name: "last argument without NUL", buf: noTrailingNUL},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseProcArgs(tc.buf)
			if err == nil {
				t.Fatalf("ParseProcArgs = %q, want an error", got)
			}
			if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "/bin/sleep") {
				t.Fatalf("error quotes the buffer: %v", err)
			}
		})
	}
}
