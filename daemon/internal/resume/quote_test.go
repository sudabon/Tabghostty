// Tabghostty: tests for session-restore "Typing a recorded argv"
// (openspec/changes/add-precise-agent-resume). Not part of upstream webtabinal.
package resume

import (
	"os/exec"
	"strings"
	"testing"
)

func TestQuoteTypedForm(t *testing.T) {
	got := Join([]string{"claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001"})
	want := `'claude' '--resume' '0f1c2d3e-0000-4000-8000-000000000001'`
	if got != want {
		t.Fatalf("Join = %q, want %q", got, want)
	}
}

func TestQuoteEscapesSingleQuote(t *testing.T) {
	if got, want := Join([]string{"it's"}), `'it'\''s'`; got != want {
		t.Fatalf("Join = %q, want %q", got, want)
	}
}

// The typed line is read by a shell as source, so the round trip passes it as
// part of the script and lets the shell split it, rather than handing the
// elements over as already-separate arguments.
func TestQuoteRoundTripsThroughShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}
	argv := []string{"a b", "it's", "日本語", "", `$HOME "x" \n`, "*", "--x=;|&"}
	script := `printf '%s\n' ` + Join(argv)
	out, err := exec.Command(sh, "-c", script).Output()
	if err != nil {
		t.Fatalf("sh -c: %v", err)
	}
	got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(got) != len(argv) {
		t.Fatalf("shell saw %d arguments %q, want %d", len(got), got, len(argv))
	}
	for i := range argv {
		if got[i] != argv[i] {
			t.Fatalf("argument %d = %q, want %q", i, got[i], argv[i])
		}
	}
}

// The form the spec names: the typed line handed to a shell that prints its
// positional parameters one per line.
func TestQuoteRoundTripsAsPositionalParameters(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}
	argv := []string{"a b", "it's", "日本語", ""}
	script := `sh -c 'printf "%s\n" "$@"' _ ` + Join(argv)
	out, err := exec.Command(sh, "-c", script).Output()
	if err != nil {
		t.Fatalf("sh -c: %v", err)
	}
	if got, want := string(out), "a b\nit's\n日本語\n\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}
