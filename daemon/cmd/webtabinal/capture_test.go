// Tabghostty: tests for tabghostty-daemon capture (openspec/changes/add-automation-cli tasks 7.5,
// spec automation-cli「Capture a tab's screen」). Not part of upstream webtabinal; see
// daemon/UPSTREAM.md.

package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestCaptureMapsOptionsAndWritesTheText(t *testing.T) {
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "dev", "idle"))
	f.handle("GET /api/sessions/"+idA+"/screen", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(w, http.StatusOK, map[string]any{"sid": idA, "format": "text", "cols": 80, "rows": 24, "alternate": false, "source": "terminal", "text": "line 1\nline 2"})
	})
	cases := []struct {
		args []string
		want url.Values
	}{
		{nil, url.Values{"format": {"text"}}},
		{[]string{"--lines", "80"}, url.Values{"lines": {"80"}, "format": {"text"}}},
		{[]string{"--scrollback", "--format", "vt", "--trim", "--lines", "100000"}, url.Values{"lines": {"100000"}, "scrollback": {"true"}, "trim": {"true"}, "format": {"vt"}}},
	}
	for _, tc := range cases {
		te := f.env()
		if code := te.run("capture", append([]string{"dev"}, tc.args...)...); code != exitOK {
			t.Fatalf("%v: exit %d, stderr %q", tc.args, code, te.stderr)
		}
		if te.stdout.String() != "line 1\nline 2\n" {
			t.Fatalf("%v: stdout %q", tc.args, te.stdout)
		}
		reqs := f.requestsTo(http.MethodGet, "/api/sessions/"+idA+"/screen")
		got, _ := url.ParseQuery(reqs[len(reqs)-1].query)
		if got.Encode() != tc.want.Encode() {
			t.Fatalf("%v: query %q, want %q", tc.args, got.Encode(), tc.want.Encode())
		}
	}
}

func TestCaptureScreenUnavailable(t *testing.T) {
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "dev", "idle"))
	f.handle("GET /api/sessions/"+idA+"/screen", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(w, http.StatusConflict, map[string]any{"error": "screen_unavailable"})
	})
	te := f.env()
	if code := te.run("capture", "dev"); code != exitFailure {
		t.Fatalf("exit %d, want 1", code)
	}
	if got := te.stderr.String(); !strings.Contains(got, "screen_unavailable") {
		t.Fatalf("stderr %q", got)
	}
}

func TestCaptureRejectsBadOptions(t *testing.T) {
	for _, args := range [][]string{
		{"dev", "--lines", "0"}, {"dev", "--lines", "100001"}, {"dev", "--lines", "abc"}, {"dev", "--lines"},
		{"dev", "--format", "html"}, {"dev", "--nope"}, {}, {"--lines", "5"},
	} {
		f := newFakeDaemon(t)
		te := f.env()
		if code := te.run("capture", args...); code != exitUsage {
			t.Fatalf("capture %v: exit %d, want 2", args, code)
		}
		if len(f.requests) != 0 {
			t.Fatalf("capture %v sent requests: %+v", args, f.requests)
		}
	}
}
