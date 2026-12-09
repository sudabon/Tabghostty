// Tabghostty: tests for agent-resume "Program resume report syntax" through
// "Program resume reports with need" (openspec/changes/add-precise-agent-resume
// design D5). Not part of upstream webtabinal.
package resume

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/config"
)

const (
	testToken = "dummy-token-replace-me"
	testTime  = 1795543200
	testPID   = 74877
)

var testNow = time.Unix(testTime, 0)

// sign appends the mac pair to body, computed with token.
func sign(body, token string) string {
	sum := sha256.Sum256([]byte(body + ":" + token))
	return body + ":mac=" + hex.EncodeToString(sum[:])
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func argvPair(argv ...string) string {
	enc := make([]string, len(argv))
	for i, a := range argv {
		enc[i] = b64(a)
	}
	return "argv=" + strings.Join(enc, ",")
}

// deps is a passing set of dependencies: the pid is a descendant, there is no
// earlier report, and the session is at /Users/me/proj.
func deps() CheckDeps {
	rules, _ := BuildRules(config.RestoreConfig{})
	return CheckDeps{
		Token:        testToken,
		LastTime:     func(int) (int64, bool) { return 0, false },
		IsDescendant: func(int) bool { return true },
		SessionCwd:   func() string { return "/Users/me/proj" },
		Rules:        rules,
		Env:          fakeEnv(),
	}
}

func piBody(pid int, t int64) string {
	return fmt.Sprintf("pid=%d:time=%d:%s", pid, t, argvPair("pi", "--session", uuidA))
}

func TestOSC7577ReferenceMAC(t *testing.T) {
	body := sign("pid=74877:time=1795543200:clear=1", testToken)
	// The value the protocol page gives for this example.
	want := "pid=74877:time=1795543200:clear=1:mac=c30603369f98fef581a4098be889175b0c74f0641e49f8b25f4326cb38f97c93"
	if body != want {
		t.Fatalf("signed body = %q, want %q", body, want)
	}
	if got := Check(body, testNow, deps()); got.Outcome != Clear || got.PID != testPID {
		t.Fatalf("Check = %+v, want Clear for pid %d", got, testPID)
	}
}

func TestOSC7577MACMatchesShasum(t *testing.T) {
	shasum, err := exec.LookPath("shasum")
	if err != nil {
		t.Skip("shasum not available")
	}
	cmd := exec.Command("sh", "-c", `printf '%s' "$1" | "$2" -a 256`, "_", "pid=74877:time=1795543200:clear=1:"+testToken, shasum)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("shasum: %v", err)
	}
	fromShell := strings.TrimSpace(string(out))[:64]
	signed := sign("pid=74877:time=1795543200:clear=1", testToken)
	if got := signed[strings.LastIndex(signed, "=")+1:]; got != fromShell {
		t.Fatalf("Go mac = %s, shasum = %s", got, fromShell)
	}
}

func TestOSC7577WrongMAC(t *testing.T) {
	good := sign("pid=74877:time=1795543200:clear=1", testToken)
	last := good[len(good)-1]
	flipped := byte('0')
	if last == '0' {
		flipped = '1'
	}
	for name, body := range map[string]string{
		"one digit off": good[:len(good)-1] + string(flipped),
		"other token":   sign("pid=74877:time=1795543200:clear=1", "another-token-of-this-length"),
		"token prepended": "pid=74877:time=1795543200:clear=1:mac=" + hex.EncodeToString(func() []byte {
			s := sha256.Sum256([]byte(testToken + ":pid=74877:time=1795543200:clear=1"))
			return s[:]
		}()),
	} {
		if got := Check(body, testNow, deps()); got.Outcome != Discard {
			t.Errorf("%s: Check = %+v, want Discard", name, got)
		}
	}
	d := deps()
	d.Token = ""
	if got := Check(good, testNow, d); got.Outcome != Discard {
		t.Errorf("no token: Check = %+v, want Discard", got)
	}
}

func TestOSC7577Syntax(t *testing.T) {
	mac64 := strings.Repeat("a", 64)
	for name, body := range map[string]string{
		"mac not last":    "pid=4242:mac=" + mac64 + ":time=1795543200:clear=1",
		"no mac":          "pid=4242:time=1795543200:clear=1",
		"repeated pid":    sign("pid=4242:pid=4242:time=1795543200:clear=1", testToken),
		"repeated time":   sign("pid=4242:time=1795543200:time=1795543200:clear=1", testToken),
		"repeated mac":    sign("pid=4242:mac="+mac64+":time=1795543200:clear=1", testToken),
		"no pid":          sign("time=1795543200:clear=1", testToken),
		"no time":         sign("pid=4242:clear=1", testToken),
		"uppercase mac":   upperMAC(sign("pid=4242:time=1795543200:clear=1", testToken)),
		"pid zero":        sign("pid=0:time=1795543200:clear=1", testToken),
		"pid negative":    sign("pid=-1:time=1795543200:clear=1", testToken),
		"pid too large":   sign("pid=2147483648:time=1795543200:clear=1", testToken),
		"pid leading 0":   sign("pid=04242:time=1795543200:clear=1", testToken),
		"time not number": sign("pid=4242:time=soon:clear=1", testToken),
		"pair without =":  sign("pid=4242:time=1795543200:clear", testToken),
		"uppercase key":   sign("pid=4242:time=1795543200:Clear=1", testToken),
		"bad value char":  sign("pid=4242:time=1795543200:clear=1:x=a;b", testToken),
		"empty pair":      sign("pid=4242::time=1795543200:clear=1", testToken),
		"reserved query":  "?",
		"empty":           "",
	} {
		if got := Check(body, testNow, deps()); got.Outcome != Discard {
			t.Errorf("%s: Check = %+v, want Discard", name, got)
		}
	}
}

// upperMAC upper-cases the hex digits of a signed body's mac.
func upperMAC(signed string) string {
	i := strings.LastIndex(signed, "=") + 1
	return signed[:i] + strings.ToUpper(signed[i:])
}

func TestOSC7577BodyLength(t *testing.T) {
	// The mac pair is 4+1+64 characters after a ':'.
	prefix := "pid=4242:time=1795543200:clear=1:x="
	pad := 2048 - len(prefix) - len(":mac=") - 64
	fits := sign(prefix+strings.Repeat("a", pad), testToken)
	if len(fits) != 2048 {
		t.Fatalf("test setup: body is %d bytes, want 2048", len(fits))
	}
	if got := Check(fits, testNow, deps()); got.Outcome != Clear {
		t.Fatalf("2048 bytes: Check = %+v, want Clear", got)
	}
	over := sign(prefix+strings.Repeat("a", pad+1), testToken)
	if got := Check(over, testNow, deps()); got.Outcome != Discard {
		t.Fatalf("2049 bytes: Check = %+v, want Discard", got)
	}
}

// A key the daemon does not use is ignored, but the MAC covers it.
func TestOSC7577UnknownKey(t *testing.T) {
	body := sign("pid=4242:time=1795543200:color=red:clear=1", testToken)
	if got := Check(body, testNow, deps()); got.Outcome != Clear {
		t.Fatalf("Check = %+v, want Clear", got)
	}
	stripped := strings.Replace(body, ":color=red", "", 1)
	if got := Check(stripped, testNow, deps()); got.Outcome != Discard {
		t.Fatalf("Check without the signed key = %+v, want Discard", got)
	}
	empty := sign("pid=4242:time=1795543200:color=:clear=1", testToken)
	if got := Check(empty, testNow, deps()); got.Outcome != Clear {
		t.Fatalf("empty value: Check = %+v, want Clear", got)
	}
}

func TestOSC7577Freshness(t *testing.T) {
	for offset, want := range map[int64]Outcome{
		-61: Discard, -60: Accept, -59: Accept, 0: Accept, 59: Accept, 60: Accept, 61: Discard,
	} {
		body := sign(piBody(4242, testTime+offset), testToken)
		if got := Check(body, testNow, deps()); got.Outcome != want {
			t.Errorf("offset %+d: Check = %+v, want %v", offset, got, want)
		}
	}
}

// The window is measured from when the report was read, not when it is checked.
func TestOSC7577FreshnessUsesReceivedAt(t *testing.T) {
	body := sign(piBody(4242, testTime), testToken)
	if got := Check(body, testNow.Add(59*time.Second), deps()); got.Outcome != Accept {
		t.Fatalf("read 59s later: Check = %+v, want Accept", got)
	}
	if got := Check(body, testNow.Add(61*time.Second), deps()); got.Outcome != Discard {
		t.Fatalf("read 61s later: Check = %+v, want Discard", got)
	}
}

func TestOSC7577Monotonic(t *testing.T) {
	d := deps()
	d.LastTime = func(pid int) (int64, bool) {
		if pid == 4242 {
			return testTime, true
		}
		return 0, false
	}
	if got := Check(sign(piBody(4242, testTime-10), testToken), testNow, d); got.Outcome != Discard {
		t.Fatalf("older time: Check = %+v, want Discard", got)
	}
	if got := Check(sign(piBody(4242, testTime), testToken), testNow, d); got.Outcome != Accept {
		t.Fatalf("same time: Check = %+v, want Accept", got)
	}
	if got := Check(sign(piBody(5151, testTime-10), testToken), testNow, d); got.Outcome != Accept {
		t.Fatalf("other pid: Check = %+v, want Accept", got)
	}
}

func TestOSC7577Ownership(t *testing.T) {
	d := deps()
	d.IsDescendant = func(int) bool { return false }
	got := Check(sign(piBody(4242, testTime), testToken), testNow, d)
	if got.Outcome != RejectOwner || got.PID != 4242 {
		t.Fatalf("Check = %+v, want RejectOwner for 4242", got)
	}
}

func TestOSC7577Content(t *testing.T) {
	pi := argvPair("pi", "--session", uuidA)
	many := make([]string, 65)
	for i := range many {
		many[i] = "x"
	}
	for name, rest := range map[string]string{
		"line feed in argv":      argvPair("pi", "--session", "abc\n"),
		"invalid utf-8":          "argv=" + b64("pi") + "," + base64.StdEncoding.EncodeToString([]byte{0xff, 0xfe}),
		"invalid base64":         "argv=" + b64("pi") + ",a",
		"misplaced padding":      "argv=" + b64("pi") + ",a=bc",
		"wrong padding":          "argv=" + b64("pi") + ",YQ=",
		"relative cwd":           pi + ":cwd=" + b64("proj"),
		"cwd with control":       pi + ":cwd=" + b64("/Users/me/\x1bproj"),
		"repeated argv":          pi + ":" + pi,
		"repeated unknown key":   "x=1:x=2:" + pi,
		"argv and clear":         pi + ":clear=1",
		"neither argv nor clear": "cwd=" + b64("/Users/me"),
		"clear=2":                "clear=2",
		"empty clear":            "clear=",
		"65 argv elements":       argvPair(many...),
		"untrusted argv":         argvPair("pi", "--session", uuidA, "--yolo"),
	} {
		body := sign(fmt.Sprintf("pid=4242:time=%d:%s", testTime, rest), testToken)
		got := Check(body, testNow, deps())
		if got.Outcome != RejectOwner || got.PID != 4242 {
			t.Errorf("%s: Check = %+v, want RejectOwner for 4242", name, got)
		}
	}
}

func TestOSC7577AcceptDecodesArgvAndCwd(t *testing.T) {
	unpadded := strings.TrimRight(b64("pi"), "=") + "," + strings.TrimRight(b64("--session"), "=") + "," + strings.TrimRight(b64(uuidA), "=")
	for name, rest := range map[string]string{
		"padded":   argvPair("pi", "--session", uuidA),
		"unpadded": "argv=" + unpadded,
	} {
		got := Check(sign(fmt.Sprintf("pid=4242:time=%d:%s", testTime, rest), testToken), testNow, deps())
		if got.Outcome != Accept || strings.Join(got.Argv, " ") != "pi --session "+uuidA {
			t.Errorf("%s: Check = %+v, want Accept of pi --session", name, got)
		}
		if got.Cwd != "/Users/me/proj" {
			t.Errorf("%s: cwd = %q, want the session's /Users/me/proj", name, got.Cwd)
		}
	}
	got := Check(sign(piBody(4242, testTime)+":cwd="+b64("/Users/me/other"), testToken), testNow, deps())
	if got.Outcome != Accept || got.Cwd != "/Users/me/other" {
		t.Fatalf("with cwd: Check = %+v, want Accept at /Users/me/other", got)
	}
}

// A trust rule's dir is checked against the report's cwd, or the session's
// when the report has none.
func TestOSC7577TrustUsesTheResumeDirectory(t *testing.T) {
	d := deps()
	d.Rules, _ = BuildRules(config.RestoreConfig{Trust: map[string]config.TrustRule{
		"pi": {Command: []string{"pi", "--session", "<uuid>"}, Dir: "~/work"},
	}})
	if got := Check(sign(piBody(4242, testTime), testToken), testNow, d); got.Outcome != RejectOwner {
		t.Fatalf("session outside ~/work: Check = %+v, want RejectOwner", got)
	}
	inside := sign(piBody(4242, testTime)+":cwd="+b64("/Users/me/work/app"), testToken)
	if got := Check(inside, testNow, d); got.Outcome != Accept {
		t.Fatalf("cwd inside ~/work: Check = %+v, want Accept", got)
	}
}

func TestOSC7577ClearIgnoresCwd(t *testing.T) {
	body := sign(fmt.Sprintf("pid=4242:time=%d:clear=1:cwd=%s", testTime, b64("relative")), testToken)
	if got := Check(body, testNow, deps()); got.Outcome != Clear {
		t.Fatalf("Check = %+v, want Clear", got)
	}
}

func TestOSC7577EarliestFailureDecides(t *testing.T) {
	d := deps()
	d.IsDescendant = func(int) bool { return false }
	body := sign(piBody(4242, testTime), "another-token")
	if got := Check(body, testNow, d); got.Outcome != Discard {
		t.Fatalf("Check = %+v, want Discard", got)
	}
}

func TestOSC7577Need(t *testing.T) {
	later := Check(sign(piBody(4242, testTime)+":need=later", testToken), testNow, deps())
	if later.Outcome != RejectOwner || !strings.Contains(later.Reason, "later") {
		t.Fatalf("need=later: Check = %+v, want RejectOwner naming later", later)
	}
	mixed := Check(sign(piBody(4242, testTime)+":need=argv,later,zz,later", testToken), testNow, deps())
	if mixed.Outcome != RejectOwner || !strings.Contains(mixed.Reason, "later,zz") || strings.Contains(mixed.Reason, "argv") {
		t.Fatalf("need=argv,later,zz: Check = %+v, want RejectOwner naming only later,zz", mixed)
	}
	for _, bad := range []string{"need=", "need=Argv", "need=argv,", "need=a-b"} {
		got := Check(sign(piBody(4242, testTime)+":"+bad, testToken), testNow, deps())
		if got.Outcome != RejectOwner {
			t.Errorf("%s: Check = %+v, want RejectOwner", bad, got)
		}
	}
	ok := Check(sign(piBody(4242, testTime)+":need=argv,cwd", testToken), testNow, deps())
	if ok.Outcome != Accept {
		t.Fatalf("need=argv,cwd: Check = %+v, want Accept", ok)
	}
	clear := Check(sign(fmt.Sprintf("pid=4242:time=%d:need=clear:clear=1", testTime), testToken), testNow, deps())
	if clear.Outcome != Clear {
		t.Fatalf("need=clear: Check = %+v, want Clear", clear)
	}
}

// A reason is written to the daemon log, so it never carries the token, the
// mac, the body, or an argv element.
func TestOSC7577ReasonsHoldNoSecrets(t *testing.T) {
	d := deps()
	bodies := []string{
		sign(piBody(4242, testTime), "another-token"),
		sign(piBody(4242, testTime-120), testToken),
		sign(piBody(4242, testTime)+":"+argvPair("x"), testToken),
		sign(fmt.Sprintf("pid=4242:time=%d:%s", testTime, argvPair("pi", "--session", uuidA, "--yolo")), testToken),
		sign(piBody(4242, testTime)+":need=later", testToken),
		sign(piBody(4242, testTime)+":cwd="+b64("secret-dir"), testToken),
	}
	for _, body := range bodies {
		got := Check(body, testNow, d)
		mac := body[strings.LastIndex(body, "=")+1:]
		for _, secret := range []string{testToken, mac, body, uuidA, b64(uuidA), "--yolo", "secret-dir"} {
			if strings.Contains(got.Reason, secret) {
				t.Errorf("reason %q holds %q", got.Reason, secret)
			}
		}
		if got.Reason == "" && got.Outcome != Accept && got.Outcome != Clear {
			t.Errorf("Check = %+v, want a reason", got)
		}
	}
}
