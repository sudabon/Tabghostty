// Tabghostty: add-program-status — table tests for program-status「Program
// status report recognition」「Program status report validation」「Program
// status report limits」. Every row runs with both BEL and ESC \.
package osc_test

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"

	"github.com/sudabon/webtabinal/internal/osc"
)

type programExpect int

const (
	// acceptReport: the report is used as it is.
	acceptReport programExpect = iota
	// dropPair: the report is used without one malformed pair.
	dropPair
	// treatAbsent: the report is used, and one key is treated as absent.
	treatAbsent
	// dropReport: the whole report is ignored.
	dropReport
)

var programTerminators = []struct {
	name string
	st   string
}{
	{"BEL", "\x07"},
	{"ST", "\x1b\\"},
}

func b64(s string) string    { return base64.StdEncoding.EncodeToString([]byte(s)) }
func rawB64(s string) string { return base64.RawStdEncoding.EncodeToString([]byte(s)) }
func intp(v int) *int        { return &v }

// padSequence adds an unknown pair so the whole sequence, ESC ] through the
// terminator, is exactly total bytes long.
func padSequence(body string, total int, st string) string {
	const pairPrefix = ":pad="
	n := total - len("\x1b]7501;") - len(body) - len(pairPrefix) - len(st)
	return body + pairPrefix + strings.Repeat("a", n)
}

func TestProgramStatusReportRules(t *testing.T) {
	seg32 := strings.Repeat("s", 32)
	id128 := seg32 + "/" + seg32 + "/" + seg32 + "/" + strings.Repeat("s", 29)

	cases := []struct {
		name   string
		body   func(st string) string
		expect programExpect
		want   osc.ProgramReport
		reason string // for dropReport
	}{
		// Recognition: accepted reports.
		{name: "state only", body: fixed("state=working"), expect: acceptReport, want: osc.ProgramReport{State: "working"}},
		{name: "idle", body: fixed("state=idle"), expect: acceptReport, want: osc.ProgramReport{State: "idle"}},
		{name: "done", body: fixed("state=done"), expect: acceptReport, want: osc.ProgramReport{State: "done"}},
		{name: "blocked", body: fixed("state=blocked"), expect: acceptReport, want: osc.ProgramReport{State: "blocked"}},
		{name: "error", body: fixed("state=error"), expect: acceptReport, want: osc.ProgramReport{State: "error"}},
		{name: "clear", body: fixed("state=clear:id=a/b"), expect: acceptReport, want: osc.ProgramReport{State: "clear", ID: "a/b"}},
		{
			name:   "every key",
			body:   fixed("state=blocked:kind=permission:progress=40:app=terraform:id=deploy/us-east:title=" + b64("Deploy") + ":msg=" + b64("Apply?")),
			expect: acceptReport,
			want:   osc.ProgramReport{State: "blocked", Kind: "permission", Progress: intp(40), App: "terraform", ID: "deploy/us-east", Title: "Deploy", Msg: "Apply?"},
		},
		{name: "spaces around keys and values", body: fixed(" state = working : progress = 40 "), expect: acceptReport, want: osc.ProgramReport{State: "working", Progress: intp(40)}},
		{name: "tabs around keys and values", body: fixed("\tstate\t=\tdone\t"), expect: acceptReport, want: osc.ProgramReport{State: "done"}},
		{name: "last value wins", body: fixed("state=working:state=blocked"), expect: acceptReport, want: osc.ProgramReport{State: "blocked"}},
		{name: "unknown key ignored", body: fixed("state=done:color=red"), expect: acceptReport, want: osc.ProgramReport{State: "done"}},
		{name: "padded base64", body: fixed("state=done:msg=" + b64("Built")), expect: acceptReport, want: osc.ProgramReport{State: "done", Msg: "Built"}},
		{name: "unpadded base64", body: fixed("state=done:msg=QnVpbHQ"), expect: acceptReport, want: osc.ProgramReport{State: "done", Msg: "Built"}},
		{name: "empty msg", body: fixed("state=done:msg="), expect: acceptReport, want: osc.ProgramReport{State: "done"}},
		{name: "progress 0", body: fixed("state=working:progress=0"), expect: acceptReport, want: osc.ProgramReport{State: "working", Progress: intp(0)}},
		{name: "progress 100", body: fixed("state=working:progress=100"), expect: acceptReport, want: osc.ProgramReport{State: "working", Progress: intp(100)}},
		{name: "id of 8 segments", body: fixed("state=working:id=a/b/c/d/e/f/g/h"), expect: acceptReport, want: osc.ProgramReport{State: "working", ID: "a/b/c/d/e/f/g/h"}},
		{name: "id segment of 32", body: fixed("state=working:id=" + seg32), expect: acceptReport, want: osc.ProgramReport{State: "working", ID: seg32}},
		{name: "id of 128 bytes", body: fixed("state=working:id=" + id128), expect: acceptReport, want: osc.ProgramReport{State: "working", ID: id128}},

		// Recognition: malformed pairs are dropped one by one.
		{name: "pair without =", body: fixed("state=working:progress"), expect: dropPair, want: osc.ProgramReport{State: "working"}},
		{name: "uppercase key", body: fixed("state=blocked:Kind=auth"), expect: dropPair, want: osc.ProgramReport{State: "blocked"}},
		{name: "empty key", body: fixed("state=done:=x"), expect: dropPair, want: osc.ProgramReport{State: "done"}},
		{name: "value outside the set", body: fixed("state=working:app=ca$h"), expect: dropPair, want: osc.ProgramReport{State: "working"}},
		{name: "space inside a value", body: fixed("state=working:app=terra form"), expect: dropPair, want: osc.ProgramReport{State: "working"}},
		{name: "space inside a key", body: fixed("state=working:pro gress=40"), expect: dropPair, want: osc.ProgramReport{State: "working"}},
		{name: "msg outside the value set", body: fixed("state=done:msg=@@@"), expect: dropPair, want: osc.ProgramReport{State: "done"}},
		{name: "dropped pair does not win", body: fixed("state=blocked:state=bl!cked"), expect: dropPair, want: osc.ProgramReport{State: "blocked"}},
		{name: "every malformed pair at once", body: fixed("state=working:progress:Kind=auth:app=ca$h"), expect: dropPair, want: osc.ProgramReport{State: "working"}},

		// Validation: keys treated as absent.
		{name: "unknown kind", body: fixed("state=blocked:kind=payment"), expect: treatAbsent, want: osc.ProgramReport{State: "blocked"}},
		{name: "progress over 100", body: fixed("state=working:progress=150"), expect: treatAbsent, want: osc.ProgramReport{State: "working"}},
		{name: "progress 101", body: fixed("state=working:progress=101"), expect: treatAbsent, want: osc.ProgramReport{State: "working"}},
		{name: "negative progress", body: fixed("state=working:progress=-5"), expect: treatAbsent, want: osc.ProgramReport{State: "working"}},
		{name: "signed progress", body: fixed("state=working:progress=+50"), expect: treatAbsent, want: osc.ProgramReport{State: "working"}},
		{name: "fractional progress", body: fixed("state=working:progress=50.5"), expect: treatAbsent, want: osc.ProgramReport{State: "working"}},
		{name: "progress not a number", body: fixed("state=working:progress=half"), expect: treatAbsent, want: osc.ProgramReport{State: "working"}},
		{name: "empty progress", body: fixed("state=working:progress="), expect: treatAbsent, want: osc.ProgramReport{State: "working"}},
		{name: "app with a slash", body: fixed("state=working:app=a/b"), expect: treatAbsent, want: osc.ProgramReport{State: "working"}},
		{name: "app with a comma", body: fixed("state=working:app=a,b"), expect: treatAbsent, want: osc.ProgramReport{State: "working"}},
		{name: "app with =", body: fixed("state=working:app=a=b"), expect: treatAbsent, want: osc.ProgramReport{State: "working"}},
		{name: "empty app", body: fixed("state=working:app="), expect: treatAbsent, want: osc.ProgramReport{State: "working"}},
		{name: "app of 32 bytes", body: fixed("state=working:app=" + seg32), expect: acceptReport, want: osc.ProgramReport{State: "working", App: seg32}},

		// Validation: the whole report is ignored.
		{name: "no state", body: fixed("progress=50"), expect: dropReport, reason: "no state"},
		{name: "unknown state", body: fixed("state=paused"), expect: dropReport, reason: "unknown state"},
		{name: "empty state", body: fixed("state="), expect: dropReport, reason: "unknown state"},
		{name: "malformed state pair", body: fixed("state=work!ng"), expect: dropReport, reason: "no state"},
		{name: "space inside the state", body: fixed("state=work ing"), expect: dropReport, reason: "no state"},
		{name: "id with an empty segment", body: fixed("state=error:id=a//b"), expect: dropReport, reason: "invalid id"},
		{name: "empty id", body: fixed("state=error:id="), expect: dropReport, reason: "invalid id"},
		{name: "id with a leading slash", body: fixed("state=error:id=/a"), expect: dropReport, reason: "invalid id"},
		{name: "id with a comma", body: fixed("state=error:id=a,b"), expect: dropReport, reason: "invalid id"},
		{name: "id segment of 33", body: fixed("state=error:id=" + seg32 + "s"), expect: dropReport, reason: "id segment too long"},
		{name: "id 9 deep", body: fixed("state=error:id=a/b/c/d/e/f/g/h/i"), expect: dropReport, reason: "id too deep"},
		{name: "id of 129 bytes", body: fixed("state=error:id=" + id128 + "s"), expect: dropReport, reason: "id too long"},
		{name: "broken base64", body: fixed("state=done:msg=A"), expect: dropReport, reason: "msg is not base64"},
		{name: "partial padding", body: fixed("state=done:msg=QQ="), expect: dropReport, reason: "msg is not base64"},
		{name: "broken title base64", body: fixed("state=done:title=A"), expect: dropReport, reason: "title is not base64"},
		{name: "invalid UTF-8", body: fixed("state=done:msg=" + base64.StdEncoding.EncodeToString([]byte{0xff, 0xfe})), expect: dropReport, reason: "msg is not UTF-8"},
		{name: "BEL in title", body: fixed("state=done:title=" + b64("a\x07b")), expect: dropReport, reason: "title has a control character"},
		{name: "CSI (U+009B) in title", body: fixed("state=done:title=" + b64("a\u009bb")), expect: dropReport, reason: "title has a control character"},
		{name: "newline in msg", body: fixed("state=done:msg=" + b64("a\nb")), expect: dropReport, reason: "msg has a control character"},
		{name: "tab in msg", body: fixed("state=done:msg=" + b64("a\tb")), expect: dropReport, reason: "msg has a control character"},
		{name: "DEL in msg", body: fixed("state=done:msg=" + b64("a\x7fb")), expect: dropReport, reason: "msg has a control character"},

		// Limits: exactly at, and one byte over.
		{name: "sequence of 4096", body: func(st string) string { return padSequence("state=working", 4096, st) }, expect: acceptReport, want: osc.ProgramReport{State: "working"}},
		{name: "sequence of 4097", body: func(st string) string { return padSequence("state=working", 4097, st) }, expect: dropReport, reason: "sequence too long"},
		{name: "key of 16", body: fixed("state=working:abcdefghijklmnop=1"), expect: acceptReport, want: osc.ProgramReport{State: "working"}},
		{name: "key of 17", body: fixed("state=working:abcdefghijklmnopq=1"), expect: dropReport, reason: "key too long"},
		{name: "malformed key of 17", body: fixed("state=working:ABCDEFGHIJKLMNOPQ=1"), expect: dropReport, reason: "key too long"},
		{name: "msg of 2048 (2732 encoded)", body: fixed("state=done:msg=" + b64(strings.Repeat("m", 2048))), expect: acceptReport, want: osc.ProgramReport{State: "done", Msg: strings.Repeat("m", 2048)}},
		{name: "msg of 2049 (2732 unpadded)", body: fixed("state=done:msg=" + rawB64(strings.Repeat("m", 2049))), expect: dropReport, reason: "msg too long"},
		{name: "msg of 2733 encoded", body: fixed("state=done:msg=" + strings.Repeat("A", 2733)), expect: dropReport, reason: "msg too long"},
		{name: "title of 192 (256 encoded)", body: fixed("state=done:title=" + b64(strings.Repeat("t", 192))), expect: acceptReport, want: osc.ProgramReport{State: "done", Title: strings.Repeat("t", 192)}},
		{name: "title of 193", body: fixed("state=done:title=" + b64(strings.Repeat("t", 193))), expect: dropReport, reason: "title too long"},
		{name: "title of 257 encoded", body: fixed("state=done:title=" + strings.Repeat("A", 257)), expect: dropReport, reason: "title too long"},
		{name: "app of 33", body: fixed("state=working:app=" + seg32 + "s"), expect: dropReport, reason: "app too long"},
		{name: "invalid app of 33", body: fixed("state=working:app=" + strings.Repeat("/", 33)), expect: dropReport, reason: "app too long"},
	}

	for _, tc := range cases {
		for _, term := range programTerminators {
			t.Run(tc.name+"/"+term.name, func(t *testing.T) {
				var p osc.Parser
				evs := p.Feed([]byte("\x1b]7501;" + tc.body(term.st) + term.st))
				if len(evs) != 1 {
					t.Fatalf("events = %#v, want one", evs)
				}
				ev := evs[0]
				if tc.expect == dropReport {
					if ev.Kind != osc.EventProgramStatusRejected || ev.Program != nil {
						t.Fatalf("event = %#v, want the whole report ignored", ev)
					}
					if ev.Reject != tc.reason {
						t.Fatalf("reason = %q, want %q", ev.Reject, tc.reason)
					}
					return
				}
				if ev.Kind != osc.EventProgramStatus || ev.Program == nil {
					t.Fatalf("event = %#v (%s), want a report", ev, ev.Reject)
				}
				if !reflect.DeepEqual(*ev.Program, tc.want) {
					t.Fatalf("report = %+v, want %+v", *ev.Program, tc.want)
				}
			})
		}
	}
}

func fixed(body string) func(string) string {
	return func(string) string { return body }
}

func TestProgramStatusSupportQuery(t *testing.T) {
	for _, term := range programTerminators {
		t.Run(term.name, func(t *testing.T) {
			var p osc.Parser
			evs := p.Feed([]byte("\x1b]7501;?" + term.st))
			if len(evs) != 1 || evs[0].Kind != osc.EventProgramStatusQuery {
				t.Fatalf("events = %#v, want one support query", evs)
			}
		})
	}
}

func TestProgramStatusQueryWithExtraTextIsNotAQuery(t *testing.T) {
	var p osc.Parser
	evs := p.Feed([]byte("\x1b]7501;?x\x1b\\"))
	if len(evs) != 1 || evs[0].Kind != osc.EventProgramStatusRejected {
		t.Fatalf("events = %#v, want an ignored report", evs)
	}
}

func TestProgramStatusReplyBytes(t *testing.T) {
	want := "\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth\x1b\\"
	if string(osc.ProgramStatusReply) != want {
		t.Fatalf("reply = %q, want %q", osc.ProgramStatusReply, want)
	}
}

func TestProgramStatusReportSplitAcrossFeeds(t *testing.T) {
	var p osc.Parser
	in := "\x1b]7501;state=blocked:kind=question\x1b\\"
	var evs []osc.Event
	for i := 0; i < len(in); i++ {
		evs = append(evs, p.Feed([]byte{in[i]})...)
	}
	if len(evs) != 1 || evs[0].Kind != osc.EventProgramStatus || evs[0].Program.Kind != "question" {
		t.Fatalf("events = %#v, want one blocked report", evs)
	}
}

// The RIS tests below cover design D1's reset detection in Parser.Feed.

func kinds(evs []osc.Event) []osc.EventKind {
	out := make([]osc.EventKind, 0, len(evs))
	for _, ev := range evs {
		out = append(out, ev.Kind)
	}
	return out
}

func countResets(evs []osc.Event) int {
	n := 0
	for _, ev := range evs {
		if ev.Kind == osc.EventTerminalReset {
			n++
		}
	}
	return n
}

func TestTerminalResetOutsideOSC(t *testing.T) {
	var p osc.Parser
	evs := p.Feed([]byte("before\x1bcafter"))
	if got := kinds(evs); !reflect.DeepEqual(got, []osc.EventKind{osc.EventTerminalReset}) {
		t.Fatalf("events = %v, want one reset", got)
	}
	if evs = p.Feed([]byte("more output")); len(evs) != 0 {
		t.Fatalf("later output = %v, want no repeat of the reset", kinds(evs))
	}
}

func TestTerminalResetSplitAcrossChunks(t *testing.T) {
	var p osc.Parser
	if evs := p.Feed([]byte("text\x1b")); len(evs) != 0 {
		t.Fatalf("first chunk = %v, want nothing yet", kinds(evs))
	}
	evs := p.Feed([]byte("crest"))
	if got := kinds(evs); !reflect.DeepEqual(got, []osc.EventKind{osc.EventTerminalReset}) {
		t.Fatalf("second chunk = %v, want one reset", got)
	}
}

func TestTerminalResetByteByByte(t *testing.T) {
	var p osc.Parser
	var evs []osc.Event
	for _, b := range []byte("a\x1bcb\x1bc") {
		evs = append(evs, p.Feed([]byte{b})...)
	}
	if n := countResets(evs); n != 2 {
		t.Fatalf("resets = %d, want 2", n)
	}
}

func TestEscapeBeforeOSCStartIsNotAReset(t *testing.T) {
	var p osc.Parser
	evs := p.Feed([]byte("x\x1b"))
	evs = append(evs, p.Feed([]byte("]7501;state=done\x07"))...)
	if got := kinds(evs); !reflect.DeepEqual(got, []osc.EventKind{osc.EventProgramStatus}) {
		t.Fatalf("events = %v, want only the report", got)
	}
}

func TestTerminalResetNotReportedInsideOSC(t *testing.T) {
	var p osc.Parser
	evs := p.Feed([]byte("\x1b]0;title \x1bc inside\x07\x1b]7501;state=done:msg=\x1bc\x1b\\"))
	if n := countResets(evs); n != 0 {
		t.Fatalf("events = %v, want no reset from bytes inside an OSC", kinds(evs))
	}
}

func TestTerminalResetNotReportedAfterDCSTerminator(t *testing.T) {
	var p osc.Parser
	// DECRQSS reply-shaped DCS, then a literal "c" right after its ESC \.
	evs := p.Feed([]byte("\x1bP1$r0m\x1b\\c and \x1b[c"))
	if n := countResets(evs); n != 0 {
		t.Fatalf("events = %v, want no reset", kinds(evs))
	}
}

func TestTerminalResetReportedOnceWhenTailIsKept(t *testing.T) {
	var p osc.Parser
	// No OSC start: past 8192 bytes Feed keeps the last 4096 bytes, which
	// hold the reset, and scans them again for an OSC start next time.
	chunk := append(repeatByte(8000, 'x'), "\x1bc"...)
	chunk = append(chunk, repeatByte(998, 'y')...)
	evs := p.Feed(chunk)
	evs = append(evs, p.Feed([]byte("next"))...)
	evs = append(evs, p.Feed(repeatByte(9000, 'z'))...)
	evs = append(evs, p.Feed([]byte("\x1b]7501;state=idle\x07"))...)
	if n := countResets(evs); n != 1 {
		t.Fatalf("resets = %d, want 1 (events %v)", n, kinds(evs))
	}
}

func TestTerminalResetOrderAmongReports(t *testing.T) {
	var p osc.Parser
	evs := p.Feed([]byte("\x1b]7501;state=working\x07out\x1bc\x1b]7501;state=done\x1b\\"))
	want := []osc.EventKind{osc.EventProgramStatus, osc.EventTerminalReset, osc.EventProgramStatus}
	if got := kinds(evs); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if evs[0].Program.State != "working" || evs[2].Program.State != "done" {
		t.Fatalf("reports = %+v / %+v, want working then done", evs[0].Program, evs[2].Program)
	}
}

func repeatByte(n int, c byte) []byte {
	return []byte(strings.Repeat(string(c), n))
}
