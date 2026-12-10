// Tabghostty: tests for tabghostty-daemon send (openspec/changes/add-automation-cli tasks 7.4, spec
// automation-cli「Send input to a tab」). Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// sendDaemon accepts input for idA and returns the bytes of each request.
func sendDaemon(t *testing.T) (*fakeDaemon, func() [][]byte) {
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "dev", "idle"))
	f.handle("POST /api/sessions/"+idA+"/input", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	return f, func() [][]byte {
		var out [][]byte
		for _, r := range f.requestsTo(http.MethodPost, "/api/sessions/"+idA+"/input") {
			var body map[string]any
			if err := json.Unmarshal(r.body, &body); err != nil {
				t.Fatal(err)
			}
			if _, hasText := body["text"]; hasText || body["submit"] != nil || len(body) != 1 {
				t.Fatalf("input body = %s, want data only", r.body)
			}
			data, err := base64.StdEncoding.DecodeString(body["data"].(string))
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, data)
		}
		return out
	}
}

// Scenario: Submit a line.
func TestSendTextAndSubmit(t *testing.T) {
	f, sent := sendDaemon(t)
	te := f.env()
	if code := te.run("send", "dev", "npm test", "--submit"); code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, te.stderr)
	}
	if got := sent(); len(got) != 1 || string(got[0]) != "npm test\r" {
		t.Fatalf("sent %q", got)
	}
}

// Scenario: Interrupt. Nothing is read from standard input.
func TestSendKeyCtrlCOnlyAndDoesNotReadStdin(t *testing.T) {
	f, sent := sendDaemon(t)
	te := f.env()
	te.in = failingReader{t}
	if code := te.run("send", "dev", "--key", "CTRL+C"); code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, te.stderr)
	}
	if got := sent(); len(got) != 1 || !bytes.Equal(got[0], []byte{0x03}) {
		t.Fatalf("sent %q, want 0x03", got)
	}
}

type failingReader struct{ t *testing.T }

func (r failingReader) Read([]byte) (int, error) {
	r.t.Error("standard input was read")
	return 0, nil
}

// TEXT, then every --key in order, then the carriage return.
func TestSendOrderAndKeyTable(t *testing.T) {
	f, sent := sendDaemon(t)
	te := f.env()
	args := []string{"dev", "x", "--key", "up", "--submit", "--key", "Tab", "--key", "esc", "--key", "backspace",
		"--key", "down", "--key", "right", "--key", "left", "--key", "home", "--key", "end",
		"--key", "pageup", "--key", "pagedown", "--key", "enter", "--key", "ctrl+a", "--key", "ctrl+z"}
	if code := te.run("send", args...); code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, te.stderr)
	}
	want := "x\x1b[A\t\x1b\x7f\x1b[B\x1b[C\x1b[D\x1b[H\x1b[F\x1b[5~\x1b[6~\r\x01\x1a\r"
	if got := sent(); len(got) != 1 || string(got[0]) != want {
		t.Fatalf("sent %q, want %q", got, want)
	}
}

// Scenario: Usage error. An unknown key sends nothing.
func TestSendUnknownKeyIsAUsageError(t *testing.T) {
	f, _ := sendDaemon(t)
	te := f.env()
	if code := te.run("send", "dev", "--key", "nosuchkey"); code != exitUsage {
		t.Fatalf("exit %d, want 2", code)
	}
	if len(f.requests) != 0 {
		t.Fatalf("requests sent: %+v", f.requests)
	}
}

// Scenario: Text from standard input. Line feeds are kept as they are.
func TestSendStdinKeepsLineFeeds(t *testing.T) {
	f, sent := sendDaemon(t)
	te := f.env()
	te.in = strings.NewReader("a\nb")
	if code := te.run("send", "dev"); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	if got := sent(); len(got) != 1 || string(got[0]) != "a\nb" {
		t.Fatalf("sent %q", got)
	}
}

func TestSendLargeStdinInChunks(t *testing.T) {
	f, sent := sendDaemon(t)
	te := f.env()
	input := bytes.Repeat([]byte("0123456789abcdef"), 70<<10/16)
	te.in = bytes.NewReader(input)
	if code := te.run("send", "dev", "--submit"); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	got := sent()
	if len(got) != 2 || len(got[0]) != 64<<10 {
		t.Fatalf("sent %d chunks (first %d bytes), want 2 with 65536 first", len(got), len(got[0]))
	}
	if joined := bytes.Join(got, nil); !bytes.Equal(joined, append(input, '\r')) {
		t.Fatal("the chunks do not add up to the input in order")
	}
}

// Scenario: Exited session.
func TestSendToAnExitedTab(t *testing.T) {
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "dev", "exited"))
	f.handle("POST /api/sessions/"+idA+"/input", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(w, http.StatusConflict, map[string]any{"error": "session_exited"})
	})
	te := f.env()
	if code := te.run("send", "dev", "hello"); code != exitFailure {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(te.stderr.String(), "has exited") {
		t.Fatalf("stderr %q", te.stderr)
	}
}

func TestSendRejectsBadUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"--submit"}, {"dev", "a", "b"}, {"dev", "--key"}, {"dev", "--nope"}} {
		f, _ := sendDaemon(t)
		if code := f.env().run("send", args...); code != exitUsage {
			t.Fatalf("send %v: exit %d, want 2", args, code)
		}
		if len(f.requests) != 0 {
			t.Fatalf("send %v sent requests", args)
		}
	}
	// TEXT that starts with - goes after --.
	f, sent := sendDaemon(t)
	if code := f.env().run("send", "dev", "--", "-n"); code != exitOK {
		t.Fatalf("send dev -- -n: exit %d", code)
	}
	if got := sent(); len(got) != 1 || string(got[0]) != "-n" {
		t.Fatalf("sent %q", got)
	}
}
