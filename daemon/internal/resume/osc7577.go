// Tabghostty: OSC 7577 program resume report checks (Rex Program Resume
// Protocol; openspec/changes/add-precise-agent-resume design D5, spec
// agent-resume "Program resume report syntax" through "Program resume reports
// with need"). Not part of upstream webtabinal.
package resume

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Outcome is what applying a checked report does to a session's records.
type Outcome int

const (
	// Discard: the report failed the syntax, MAC, or freshness check. Every
	// record stays as it is.
	Discard Outcome = iota
	// RejectOwner: the report passed those three checks and then failed the
	// ownership, content (including need), or trust check. The reporting
	// process's records are removed; its last accepted time stays.
	RejectOwner
	// Clear: an accepted clear=1. The process's record is removed and its last
	// accepted time advances.
	Clear
	// Accept: an accepted argv. The process's record is replaced and its last
	// accepted time advances.
	Accept
)

func (o Outcome) String() string {
	switch o {
	case Discard:
		return "discard"
	case RejectOwner:
		return "reject"
	case Clear:
		return "clear"
	case Accept:
		return "accept"
	}
	return fmt.Sprintf("Outcome(%d)", int(o))
}

const (
	// MaxReportBody bounds the text after `7577;`. The protocol's minimum of
	// 2048 bytes covers the whole sequence, so every report within it passes.
	MaxReportBody = 2048
	// MaxReportArgv bounds the number of argv elements, the protocol minimum.
	MaxReportArgv = 64
	// FreshnessWindow is how far a report's time may be from the daemon clock.
	FreshnessWindow = 60 * time.Second

	maxPID = 2147483647
)

// implementedKeys are the keys this daemon understands; need may name only
// these.
var implementedKeys = map[string]bool{
	"pid": true, "time": true, "mac": true, "argv": true, "cwd": true, "clear": true, "need": true,
}

// CheckDeps carries what checking a report needs beyond its body.
type CheckDeps struct {
	// Token is the session's OSC7577_TOKEN. Empty means no report is accepted.
	Token string
	// LastTime returns the time of the last report accepted from pid.
	LastTime func(pid int) (int64, bool)
	// IsDescendant reports whether pid descends from the session's shell.
	IsDescendant func(pid int) bool
	// SessionCwd is the session's working directory, used when a report has
	// no cwd.
	SessionCwd func() string
	// Rules are the trust rules in force.
	Rules Rules
	// Env is passed to the trust rules.
	Env Env
}

// Result is the outcome of checking one report. PID and Time are set once the
// syntax check passes. Argv and Cwd are set for Accept. Reason says why a
// report was not accepted; it never holds the token, the MAC, the body, or
// any argv element, so it is safe to log.
type Result struct {
	Outcome Outcome
	PID     int
	Time    int64
	Argv    []string
	Cwd     string
	Reason  string
}

type pair struct{ key, value string }

// Check runs the checks of "Program resume report acceptance order" on the
// body of one report (the text after `7577;`) read at receivedAt, stopping at
// the first one that fails: syntax, MAC, freshness, ownership, content, and
// the trust rules for a report carrying argv.
func Check(body string, receivedAt time.Time, d CheckDeps) Result {
	// 1. Syntax: just enough structure to verify the MAC and the time.
	pairs, pid, ts, mac, reason := parseFrame(body)
	if reason != "" {
		return Result{Outcome: Discard, Reason: "syntax: " + reason}
	}
	res := Result{Outcome: Discard, PID: pid, Time: ts}

	// 2. MAC: SHA-256 of the bytes before the final ":mac=", then ":", then
	// the token. A plain hash with the token at the end, not an HMAC.
	if d.Token == "" {
		res.Reason = "the session has no token"
		return res
	}
	signed := body[:strings.LastIndex(body, ":mac=")]
	sum := sha256.Sum256([]byte(signed + ":" + d.Token))
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(mac)) != 1 {
		res.Reason = "mac does not match"
		return res
	}

	// 3. Freshness, against the time the report was read.
	if diff := ts - receivedAt.Unix(); diff > int64(FreshnessWindow/time.Second) || -diff > int64(FreshnessWindow/time.Second) {
		res.Reason = "time is outside the 60 second window"
		return res
	}
	if d.LastTime != nil {
		if last, ok := d.LastTime(pid); ok && ts < last {
			res.Reason = "time is earlier than the last accepted report"
			return res
		}
	}

	// From here on a failure removes the process's records.
	res.Outcome = RejectOwner

	// 4. Ownership.
	if d.IsDescendant == nil || !d.IsDescendant(pid) {
		res.Reason = "the process is not a descendant of the session's shell"
		return res
	}

	// 5. Content.
	content, reason := parseContent(pairs)
	if reason != "" {
		res.Reason = reason
		return res
	}
	if content.clear {
		res.Outcome = Clear
		res.Reason = ""
		return res
	}
	cwd := content.cwd
	if cwd == "" && d.SessionCwd != nil {
		cwd = d.SessionCwd()
	}

	// 6. Trust rules.
	if _, err := d.Rules.Match(content.argv, cwd, d.Env); err != nil {
		res.Reason = "trust rules: " + err.Error()
		return res
	}
	res.Outcome = Accept
	res.Reason = ""
	res.Argv = content.argv
	res.Cwd = cwd
	return res
}

// parseFrame splits the body into pairs and reads pid, time, and mac. It
// fails on anything that keeps the MAC and the time from being checked.
func parseFrame(body string) (pairs []pair, pid int, ts int64, mac, reason string) {
	if len(body) > MaxReportBody {
		return nil, 0, 0, "", fmt.Sprintf("body is longer than %d bytes", MaxReportBody)
	}
	if body == "" {
		return nil, 0, 0, "", "body is empty"
	}
	parts := strings.Split(body, ":")
	pairs = make([]pair, 0, len(parts))
	var pidText, timeText string
	var pids, times, macs int
	for i, part := range parts {
		key, value, ok := strings.Cut(part, "=")
		if !ok || !isKey(key) || !isValue(value) {
			return nil, 0, 0, "", "malformed pair"
		}
		switch key {
		case "pid":
			pids++
			pidText = value
		case "time":
			times++
			timeText = value
		case "mac":
			macs++
			if i != len(parts)-1 {
				return nil, 0, 0, "", "mac is not the last pair"
			}
			mac = value
		}
		pairs = append(pairs, pair{key, value})
	}
	if macs != 1 || mac == "" {
		return nil, 0, 0, "", "mac must appear once, as the last pair"
	}
	if !isLowerHex64(mac) {
		return nil, 0, 0, "", "mac is not 64 lowercase hexadecimal digits"
	}
	if pids != 1 || times != 1 {
		return nil, 0, 0, "", "pid and time must each appear once"
	}
	if !isDecimal(pidText) || pidText[0] == '0' {
		return nil, 0, 0, "", "pid is not a positive decimal integer"
	}
	p, err := strconv.ParseInt(pidText, 10, 64)
	if err != nil || p > maxPID {
		return nil, 0, 0, "", "pid is out of range"
	}
	if !isDecimal(timeText) {
		return nil, 0, 0, "", "time is not a decimal integer"
	}
	t, err := strconv.ParseInt(timeText, 10, 64)
	if err != nil {
		return nil, 0, 0, "", "time is out of range"
	}
	return pairs, int(p), t, mac, ""
}

type reportContent struct {
	argv  []string
	cwd   string
	clear bool
}

// parseContent checks the structure and the values of the keys this daemon
// uses, after the MAC and the time have been verified.
func parseContent(pairs []pair) (reportContent, string) {
	values := map[string]string{}
	seen := map[string]bool{}
	for _, p := range pairs {
		switch p.key {
		case "pid", "time", "mac":
			continue
		}
		if seen[p.key] {
			return reportContent{}, "a key appears more than once"
		}
		seen[p.key] = true
		values[p.key] = p.value
	}
	if need, ok := values["need"]; ok {
		if reason := checkNeed(need); reason != "" {
			return reportContent{}, reason
		}
	}
	argvText, hasArgv := values["argv"]
	clearText, hasClear := values["clear"]
	if hasArgv == hasClear {
		return reportContent{}, "a report must carry exactly one of argv and clear"
	}
	if hasClear {
		if clearText != "1" {
			return reportContent{}, "clear must be 1"
		}
		// cwd means nothing for clear, so it is not checked.
		return reportContent{clear: true}, ""
	}
	elements := strings.Split(argvText, ",")
	if len(elements) > MaxReportArgv {
		return reportContent{}, fmt.Sprintf("argv has more than %d elements", MaxReportArgv)
	}
	argv := make([]string, len(elements))
	for i, e := range elements {
		s, ok := decodeText(e)
		if !ok {
			return reportContent{}, "an argv element is not base64 of text without control characters"
		}
		argv[i] = s
	}
	out := reportContent{argv: argv}
	if cwdText, ok := values["cwd"]; ok {
		cwd, ok := decodeText(cwdText)
		if !ok {
			return reportContent{}, "cwd is not base64 of text without control characters"
		}
		if !filepath.IsAbs(cwd) {
			return reportContent{}, "cwd is not an absolute path"
		}
		out.cwd = cwd
	}
	return out, ""
}

// checkNeed accepts a need that names only implemented keys. The reason for
// any other names them; key names are a–z only, so they are safe to log.
func checkNeed(need string) string {
	var missing []string
	seen := map[string]bool{}
	for _, name := range strings.Split(need, ",") {
		if !isKey(name) {
			return "need is not a list of key names"
		}
		if !implementedKeys[name] && !seen[name] {
			seen[name] = true
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return "need names keys this daemon does not implement: " + strings.Join(missing, ",")
	}
	return ""
}

// decodeText decodes standard base64, with or without padding, and accepts
// the result only when it is valid UTF-8 with no control character.
func decodeText(s string) (string, bool) {
	enc := base64.StdEncoding
	if len(s)%4 != 0 {
		enc = base64.RawStdEncoding
	}
	raw, err := enc.DecodeString(s)
	if err != nil || !utf8.Valid(raw) {
		return "", false
	}
	text := string(raw)
	if hasControlChar(text) {
		return "", false
	}
	return text, true
}

func isKey(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return true
}

// isValue reports whether s holds only characters from [A-Za-z0-9_.,+/=-].
func isValue(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' ||
			c == '_' || c == '.' || c == ',' || c == '+' || c == '/' || c == '=' || c == '-') {
			return false
		}
	}
	return true
}

func isDecimal(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}
