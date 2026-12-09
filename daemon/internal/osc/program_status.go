// Tabghostty: add-program-status — reads Program Status reports and support
// queries (OSC 7501, Rex Program Status Protocol Rev 0.4). Requirements:
// program-status「Program status report recognition」「Program status report
// validation」「Program status report limits」「Program status support query」.
package osc

import (
	"encoding/base64"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ProgramReport is one validated program status report. Fields the report
// did not carry, or carried with a value the protocol treats as absent, are
// empty (Progress is nil).
type ProgramReport struct {
	ID       string // "" is the root record
	State    string // idle | working | done | blocked | error | clear
	Kind     string // permission | question | auth | ""
	Progress *int
	App      string
	Title    string // decoded
	Msg      string // decoded
}

// ProgramStatusReply is the daemon's answer to `ESC ] 7501 ; ? ST`.
var ProgramStatusReply = []byte("\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth\x1b\\")

const (
	programStatusPrefix = "7501;"
	programStatusQuery  = "7501;?"

	programMaxSequence     = 4096 // ESC ] through the terminator
	programMaxKey          = 16
	programMaxMsgEncoded   = 2732
	programMaxMsgDecoded   = 2048
	programMaxTitleEncoded = 256
	programMaxTitleDecoded = 192
	programMaxApp          = 32
	programMaxID           = 128
	programMaxSegment      = 32
	programMaxDepth        = 8
)

// parseProgramStatus validates the text after `7501;`. It returns the report,
// or nil and the reason the whole report is ignored. The checks run in the
// order of design D1 so that each table-test row exercises one rule.
func parseProgramStatus(body string, seqLen int) (*ProgramReport, string) {
	// 1. Whole sequence length.
	if seqLen > programMaxSequence {
		return nil, "sequence too long"
	}

	// 2–5. Split into pairs, trim spaces and tabs around each key and value,
	// enforce the key length limit, drop malformed pairs, keep the last value
	// of each known key.
	values := map[string]string{}
	for _, pair := range strings.Split(body, ":") {
		rawKey, rawValue, hasEq := strings.Cut(pair, "=")
		if !hasEq {
			// No `=`: the pair has no key, so only the pair is dropped.
			continue
		}
		key := trimBlanks(rawKey)
		value := trimBlanks(rawValue)
		if len(key) > programMaxKey {
			return nil, "key too long"
		}
		if !isProgramKey(key) || !isProgramValue(value) {
			continue
		}
		switch key {
		case "state", "kind", "progress", "app", "title", "msg", "id":
			values[key] = value
		}
	}

	// 6. state is required.
	state, ok := values["state"]
	if !ok {
		return nil, "no state"
	}
	switch state {
	case "idle", "working", "done", "blocked", "error", "clear":
	default:
		return nil, "unknown state"
	}
	r := &ProgramReport{State: state}

	// 7. Limits and grammar that ignore the whole report.
	if id, ok := values["id"]; ok {
		if reason := checkProgramID(id); reason != "" {
			return nil, reason
		}
		r.ID = id
	}
	app := values["app"]
	if len(app) > programMaxApp {
		return nil, "app too long"
	}
	if v, ok := values["title"]; ok {
		text, reason := decodeProgramText("title", v, programMaxTitleEncoded, programMaxTitleDecoded)
		if reason != "" {
			return nil, reason
		}
		r.Title = text
	}
	if v, ok := values["msg"]; ok {
		text, reason := decodeProgramText("msg", v, programMaxMsgEncoded, programMaxMsgDecoded)
		if reason != "" {
			return nil, reason
		}
		r.Msg = text
	}

	// 8. Values treated as absent.
	switch k := values["kind"]; k {
	case "permission", "question", "auth":
		r.Kind = k
	}
	if p, ok := parseProgramProgress(values["progress"]); ok {
		r.Progress = &p
	}
	if isProgramIDSegment(app) {
		r.App = app
	}
	return r, ""
}

func trimBlanks(s string) string {
	return strings.Trim(s, " \t")
}

func isProgramKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 'a' || key[i] > 'z' {
			return false
		}
	}
	return true
}

// isProgramValue reports whether every byte is in the value set
// `A-Za-z0-9_.,+/=-`. An empty value is allowed.
func isProgramValue(v string) bool {
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case isAlnum(c):
		case c == '_' || c == '.' || c == ',' || c == '+' || c == '/' || c == '=' || c == '-':
		default:
			return false
		}
	}
	return true
}

func isAlnum(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

// isProgramIDSegment reports whether s is 1–32 characters from
// `A-Za-z0-9_.+-`. The `app` value uses the same set.
func isProgramIDSegment(s string) bool {
	if s == "" || len(s) > programMaxSegment {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !isAlnum(c) && c != '_' && c != '.' && c != '+' && c != '-' {
			return false
		}
	}
	return true
}

func checkProgramID(id string) string {
	if len(id) > programMaxID {
		return "id too long"
	}
	segments := strings.Split(id, "/")
	if len(segments) > programMaxDepth {
		return "id too deep"
	}
	for _, seg := range segments {
		if len(seg) > programMaxSegment {
			return "id segment too long"
		}
		if !isProgramIDSegment(seg) {
			return "invalid id"
		}
	}
	return ""
}

// decodeProgramText checks the encoded size, decodes standard base64 with
// optional padding, then checks the decoded size, UTF-8, and control
// characters.
func decodeProgramText(key, encoded string, maxEncoded, maxDecoded int) (string, string) {
	if len(encoded) > maxEncoded {
		return "", key + " too long"
	}
	var raw []byte
	var err error
	if strings.HasSuffix(encoded, "=") {
		raw, err = base64.StdEncoding.DecodeString(encoded)
	} else {
		raw, err = base64.RawStdEncoding.DecodeString(encoded)
	}
	if err != nil {
		return "", key + " is not base64"
	}
	if len(raw) > maxDecoded {
		return "", key + " too long"
	}
	if !utf8.Valid(raw) {
		return "", key + " is not UTF-8"
	}
	text := string(raw)
	for _, r := range text {
		if r <= 0x1f || (r >= 0x7f && r <= 0x9f) {
			return "", key + " has a control character"
		}
	}
	return text, ""
}

// parseProgramProgress accepts 0–100 written with decimal digits only.
func parseProgramProgress(v string) (int, bool) {
	if v == "" {
		return 0, false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(v)
	if err != nil || n > 100 {
		return 0, false
	}
	return n, true
}
