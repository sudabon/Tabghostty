//go:build ghostty

// Tabghostty: memory and encoding time of snapshot attach with 30 sessions (openspec/changes/
// snapshot-attach design D8, spec bundled-daemon "libghostty-vt screen model" and "Attach boundary
// consistency"; results in docs/performance.md and docs/adr/0002-snapshot-attach.md). Not part of
// upstream webtabinal; see daemon/UPSTREAM.md.
//
// It takes half a minute, so it runs only when asked:
//
//	TABGHOSTTY_BENCH=1 go test -tags ghostty -count=1 -run TestSnapshotAttachMemoryBench -v ./internal/session/
//
// TABGHOSTTY_BENCH_SCROLLBACK sets the screen model's scrollback (default 10000); 0 measures the
// daemon as it was before snapshot attach. Results are printed on lines starting with BENCH.

package session

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/vtscreen"
)

// benchAgentLikeOutput mirrors Tabghostty's SnapshotReplayMeasurementTests.agentLikeOutput: SGR
// colors, Japanese text, long wrapped lines and a spinner rewriting one line.
func benchAgentLikeOutput(size int) []byte {
	var b bytes.Buffer
	step := 0
	for b.Len() < size {
		step++
		for tick := 0; tick < 8; tick++ {
			fmt.Fprintf(&b, "\x1b[?25l\r\x1b[2K\x1b[33m✻\x1b[0m Thinking… (%ds · %d) \x1b[2mesc to interrupt\x1b[0m", step, tick)
		}
		b.WriteString("\r\x1b[2K\x1b[?25h")
		fmt.Fprintf(&b, "\x1b[32m⏺\x1b[0m \x1b[1mRead\x1b[0m(Sources/TerminalCore/ScreenNormalizer.swift) — %d 行目を読みました\r\n", step)
		fmt.Fprintf(&b, "  \x1b[38;5;245m⎿  Found %d files in 日本語のディレクトリ\x1b[0m\r\n", step%7)
		for line := 0; line < 6; line++ {
			fmt.Fprintf(&b, "\x1b[2m%4d │\x1b[0m let value%d = compute(\"日本語のテキスト %d\", count: %d)\r\n", line+1, line, step, line*step)
		}
		b.WriteString("\x1b[36m" + strings.Repeat(fmt.Sprintf("wrap-%d ", step%10), 30) + "\x1b[0m\r\n")
	}
	return b.Bytes()
}

// processFootprint returns this process's physical footprint in bytes (macOS footprint(1), the
// figure Activity Monitor shows as Memory). Unlike the resident set size, it drops when
// libghostty-vt releases compressed pages with MADV_FREE.
func processFootprint(t *testing.T) uint64 {
	t.Helper()
	out, err := exec.Command("footprint", "-f", "bytes", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if _, rest, ok := strings.Cut(line, "Footprint: "); ok {
			n, err := strconv.ParseUint(strings.Fields(rest)[0], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Fatalf("no footprint in %q", out)
	return 0
}

// settle returns freed Go memory to the system before a reading.
func settle() {
	runtime.GC()
	debug.FreeOSMemory()
}

// processRSS returns this process's resident set size in bytes.
func processRSS(t *testing.T) uint64 {
	t.Helper()
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		t.Fatal(err)
	}
	kib, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return kib * 1024
}

func terminalMemory(t *testing.T, sessions []*Session) uint64 {
	t.Helper()
	var total uint64
	for _, s := range sessions {
		reporter, ok := s.screen.(vtscreen.TerminalMemoryReporter)
		if !ok {
			t.Fatalf("session %s: %T reports no terminal memory", s.ID, s.screen)
		}
		n, err := reporter.TerminalMemoryBytes()
		if err != nil {
			t.Fatal(err)
		}
		total += n
	}
	return total
}

func medianEncode(t *testing.T, s *Session, runs int) (time.Duration, int) {
	t.Helper()
	var samples []time.Duration
	size := 0
	for i := 0; i < runs; i++ {
		start := time.Now()
		got := s.BeginAttach(true, nil)
		samples = append(samples, time.Since(start))
		if got.Snapshot == nil {
			t.Fatal("no snapshot")
		}
		size = len(got.Snapshot)
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	return samples[len(samples)/2], size
}

func mb(n uint64) string { return fmt.Sprintf("%.2f MB", float64(n)/1_048_576) }

func TestSnapshotAttachMemoryBench(t *testing.T) {
	if os.Getenv("TABGHOSTTY_BENCH") != "1" {
		t.Skip("set TABGHOSTTY_BENCH=1 to measure")
	}
	const (
		sessionCount  = 30
		outputBytes   = 5 << 20
		ringBytes     = 5 << 20
		compressAfter = 20 * time.Second
	)
	scrollback := 10000
	if v := os.Getenv("TABGHOSTTY_BENCH_SCROLLBACK"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			t.Fatal(err)
		}
		scrollback = n
	}
	output := filepath.Join(t.TempDir(), "agent.out")
	if err := os.WriteFile(output, benchAgentLikeOutput(outputBytes), 0o600); err != nil {
		t.Fatal(err)
	}

	settle()
	rssBefore, footBefore := processRSS(t), processFootprint(t)
	var sessions []*Session
	for i := 0; i < sessionCount; i++ {
		s, err := Create(CreateOpts{
			Shell:           "/bin/sh",
			Cwd:             t.TempDir(),
			Cols:            120,
			Rows:            40,
			RingBufferBytes: ringBytes,
			ScreenFactory: func(c, r int) (vtscreen.Screen, error) {
				return vtscreen.Open(vtscreen.Options{Cols: c, Rows: r, ScrollbackLines: scrollback, CompressAfter: compressAfter})
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		sessions = append(sessions, s)
	}
	for _, s := range sessions {
		if err := s.Write([]byte("cat " + output + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(compressAfter - 2*time.Second)
	for _, s := range sessions {
		for s.Ring.Len() < ringBytes {
			if time.Now().After(deadline) {
				t.Fatalf("session %s holds %d bytes; the output did not finish before compression", s.ID, s.Ring.Len())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	time.Sleep(500 * time.Millisecond) // the shells print their prompts
	outputDone := time.Now()

	encodeFull, size := medianEncode(t, sessions[0], 9)
	settle()
	rssFull, footFull := processRSS(t), processFootprint(t)
	memFull := terminalMemory(t, sessions)
	t.Logf("BENCH scrollback=%d sessions=%d output=%s ring=%s", scrollback, sessionCount, mb(outputBytes), mb(ringBytes))
	t.Logf("BENCH before compression: footprint +%s, rss +%s, libghostty terminals %s (%s each), encode median %v, snapshot %s",
		mb(footFull-footBefore), mb(rssFull-rssBefore), mb(memFull), mb(memFull/sessionCount), encodeFull, mb(uint64(size)))

	time.Sleep(time.Until(outputDone.Add(compressAfter + 5*time.Second)))
	memIdle := terminalMemory(t, sessions)
	settle()
	rssIdle, footIdle := processRSS(t), processFootprint(t)
	encodeIdle, size := medianEncode(t, sessions[0], 9)
	t.Logf("BENCH after compression:  footprint +%s, rss +%s, libghostty terminals %s (%s each), encode median %v, snapshot %s",
		mb(footIdle-footBefore), mb(rssIdle-rssBefore), mb(memIdle), mb(memIdle/sessionCount), encodeIdle, mb(uint64(size)))
	t.Logf("BENCH ring buffers: %s (%s each)", mb(uint64(ringBytes*sessionCount)), mb(ringBytes))
}
