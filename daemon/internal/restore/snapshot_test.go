package restore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/tabgroup"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	seen := time.Date(2026, 8, 19, 10, 30, 0, 0, time.UTC)
	want := Snapshot{
		UpdatedAt: seen,
		Sessions: []Entry{
			{Order: 0, Cwd: "/Users/me/proj", Memo: "レビュー", Agent: "claude", SeenAt: seen},
			{Order: 1, Cwd: "/Users/me/other", Agent: "codex", SeenAt: seen},
		},
	}

	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if got.Version != Version {
		t.Fatalf("version = %d, want %d", got.Version, Version)
	}
	if len(got.Sessions) != len(want.Sessions) {
		t.Fatalf("sessions = %+v, want %d entries", got.Sessions, len(want.Sessions))
	}
	for i, entry := range want.Sessions {
		if got.Sessions[i].Cwd != entry.Cwd || got.Sessions[i].Memo != entry.Memo ||
			got.Sessions[i].Agent != entry.Agent || got.Sessions[i].Order != entry.Order {
			t.Fatalf("entry %d = %+v, want %+v", i, got.Sessions[i], entry)
		}
		if !got.Sessions[i].SeenAt.Equal(entry.SeenAt) {
			t.Fatalf("entry %d seen_at = %v, want %v", i, got.Sessions[i].SeenAt, entry.SeenAt)
		}
	}
}

func TestSaveStampsVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")

	// Version 0 in, current version on disk: callers never set it themselves.
	if err := Save(path, Snapshot{}); err != nil {
		t.Fatal(err)
	}

	var raw map[string]any
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["version"] != float64(Version) {
		t.Fatalf("version on disk = %v, want %d", raw["version"], Version)
	}
}

func TestSaveIsOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	if err := Save(path, Snapshot{}); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("permissions = %04o, want 0600", perm)
	}
}

func TestSaveCreatesMissingParentDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "dir", "restore.json")

	if err := Save(path, Snapshot{}); err != nil {
		t.Fatalf("Save into a missing directory: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

// A reader must never see a half-written file, which is why Save renames into
// place instead of truncating the target.
func TestSaveNeverExposesAPartialSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "restore.json")
	big := strings.Repeat("x", 4096)
	first := Snapshot{Sessions: []Entry{{Cwd: "/first", Agent: "claude", Memo: big}}}
	if err := Save(path, first); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			// Every observation must parse and name exactly one of the two
			// complete snapshots.
			snap, err := Load(path)
			if err != nil {
				t.Errorf("reader saw an unloadable snapshot: %v", err)
				return
			}
			if len(snap.Sessions) != 1 {
				t.Errorf("reader saw %d entries, want 1", len(snap.Sessions))
				return
			}
			if cwd := snap.Sessions[0].Cwd; cwd != "/first" && cwd != "/second" {
				t.Errorf("reader saw cwd %q, want a complete snapshot", cwd)
				return
			}
		}
	}()

	for range 50 {
		next := Snapshot{Sessions: []Entry{{Cwd: "/second", Agent: "codex", Memo: big}}}
		if err := Save(path, next); err != nil {
			t.Fatal(err)
		}
		if err := Save(path, first); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
}

func TestSaveLeavesNoTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "restore.json")
	for range 3 {
		if err := Save(path, Snapshot{}); err != nil {
			t.Fatal(err)
		}
	}

	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0].Name() != "restore.json" {
		got := make([]string, 0, len(names))
		for _, n := range names {
			got = append(got, n.Name())
		}
		t.Fatalf("directory = %v, want only restore.json", got)
	}
}

func TestLoadTreatsUnusableFilesAsEmpty(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"corrupt json", "{not json", "parse restore snapshot"},
		{"truncated json", `{"version":1,"sessions":[{"cwd":"/a"`, "parse restore snapshot"},
		{"unknown version", `{"version":99,"sessions":[{"cwd":"/a","agent":"claude"}]}`, "version 99"},
		{"next version", `{"version":3,"sessions":[{"cwd":"/a","agent":"claude"}]}`, "version 3"},
		{"no version", `{"sessions":[{"cwd":"/a","agent":"claude"}]}`, "version 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".json")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}

			snap, err := Load(path)

			if err == nil {
				t.Fatal("Load returned no reason for an unusable snapshot")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reason = %q, want it to mention %q", err, tc.want)
			}
			if len(snap.Sessions) != 0 {
				t.Fatalf("sessions = %+v, want none", snap.Sessions)
			}
			if snap.Version != Version {
				t.Fatalf("version = %d, want the current %d", snap.Version, Version)
			}
		})
	}
}

func TestLoadMissingFileIsEmptyWithReason(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.json")

	snap, err := Load(path)

	if err == nil {
		t.Fatal("Load returned no reason for a missing snapshot")
	}
	if !strings.Contains(err.Error(), "no restore snapshot") {
		t.Fatalf("reason = %q, want it to say the snapshot is missing", err)
	}
	if len(snap.Sessions) != 0 {
		t.Fatalf("sessions = %+v, want none", snap.Sessions)
	}
}

// writeRaw puts body on disk as-is, so a test can present a snapshot in a
// shape Save would never write (an older version, or hand-edited keys).
func writeRaw(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "restore.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A daemon from before version 2 wrote only these keys. The first start after
// an update must still read them, or the recorded agent tabs are lost.
func TestLoadReadsAVersion1SnapshotAsAgentEntries(t *testing.T) {
	path := writeRaw(t, `{
  "version": 1,
  "updated_at": "2026-08-19T10:30:00Z",
  "sessions": [
    {"order": 0, "cwd": "/Users/me/proj", "memo": "レビュー", "agent": "claude", "seen_at": "2026-08-19T10:30:00Z"},
    {"order": 1, "cwd": "/Users/me/other", "memo": "", "agent": "codex", "seen_at": "2026-08-19T10:30:00Z"}
  ]
}
`)

	snap, err := Load(path)

	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if snap.Version != 2 {
		t.Fatalf("version = %d, want 2: the caller only ever sees the current shape", snap.Version)
	}
	if len(snap.Sessions) != 2 {
		t.Fatalf("sessions = %+v, want 2", snap.Sessions)
	}
	seen := time.Date(2026, 8, 19, 10, 30, 0, 0, time.UTC)
	first := snap.Sessions[0]
	if first.Order != 0 || first.Cwd != "/Users/me/proj" || first.Memo != "レビュー" || first.Agent != "claude" || !first.SeenAt.Equal(seen) {
		t.Fatalf("entry 0 = %+v, want the version 1 fields kept", first)
	}
	if snap.Sessions[1].Agent != "codex" || snap.Sessions[1].Order != 1 {
		t.Fatalf("entry 1 = %+v", snap.Sessions[1])
	}
	for i, e := range snap.Sessions {
		if e.Kind != KindAgent {
			t.Fatalf("entry %d kind = %q, want %q", i, e.Kind, KindAgent)
		}
		if e.Argv != nil {
			t.Fatalf("entry %d argv = %q, want nil", i, e.Argv)
		}
	}
}

// Version 1 never had these keys, so any found there were added by hand. argv
// in particular may later be typed into a tab, so it must not ride in on an old
// file.
func TestLoadDropsVersion2KeysFromAVersion1Snapshot(t *testing.T) {
	path := writeRaw(t, `{
  "version": 1,
  "sessions": [
    {"order": 0, "cwd": "/a", "agent": "claude", "seen_at": "2026-08-19T10:30:00Z",
     "kind": "shell", "argv": ["claude", "--resume", "0f1c"], "resume_source": "hook:claude", "notifications_muted": true}
  ]
}
`)

	snap, err := Load(path)

	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Sessions) != 1 {
		t.Fatalf("sessions = %+v, want 1", snap.Sessions)
	}
	got := snap.Sessions[0]
	if got.Kind != KindAgent {
		t.Fatalf("kind = %q, want %q whatever the file says", got.Kind, KindAgent)
	}
	if got.Argv != nil || got.ResumeSource != "" || got.NotificationsMuted {
		t.Fatalf("entry = %+v, want argv, resume_source and notifications_muted dropped", got)
	}
	if got.Cwd != "/a" || got.Agent != "claude" {
		t.Fatalf("entry = %+v, want the version 1 fields kept", got)
	}
}

func TestSaveLoadRoundTripsEveryVersion2Field(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	seen := time.Date(2026, 8, 19, 10, 30, 0, 0, time.UTC)
	want := Entry{
		Order:              3,
		Cwd:                "/Users/me/proj",
		Memo:               "レビュー",
		Agent:              "claude",
		SeenAt:             seen,
		Kind:               KindAgent,
		Argv:               []string{"claude", "--resume", "0f1c"},
		ResumeSource:       "hook:claude",
		NotificationsMuted: true,
	}

	if err := Save(path, Snapshot{UpdatedAt: seen, Sessions: []Entry{want}}); err != nil {
		t.Fatal(err)
	}
	snap, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if len(snap.Sessions) != 1 {
		t.Fatalf("sessions = %+v, want 1", snap.Sessions)
	}
	got := snap.Sessions[0]
	if !got.SeenAt.Equal(want.SeenAt) {
		t.Fatalf("seen_at = %v, want %v", got.SeenAt, want.SeenAt)
	}
	got.SeenAt, want.SeenAt = time.Time{}, time.Time{}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entry = %+v, want %+v", got, want)
	}
}

func TestSaveLeavesEmptyOptionalFieldsOutOfTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	e := Entry{Order: 0, Cwd: "/a", Agent: "claude", Kind: KindAgent, SeenAt: time.Now()}

	if err := Save(path, Snapshot{Sessions: []Entry{e}}); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Sessions []map[string]json.RawMessage `json:"sessions"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.Sessions) != 1 {
		t.Fatalf("sessions on disk = %s, want 1", data)
	}
	for _, key := range []string{"argv", "resume_source", "notifications_muted"} {
		if _, ok := raw.Sessions[0][key]; ok {
			t.Fatalf("file has %q for an empty value:\n%s", key, data)
		}
	}
	if string(raw.Sessions[0]["kind"]) != `"agent"` {
		t.Fatalf("kind on disk = %s, want \"agent\"", raw.Sessions[0]["kind"])
	}
}

func TestLoadReadsAVersion2EntryWithoutKindAsAgent(t *testing.T) {
	path := writeRaw(t, `{"version":2,"sessions":[{"order":0,"cwd":"/a","agent":"claude","seen_at":"2026-08-19T10:30:00Z"}]}`)

	snap, err := Load(path)

	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Sessions) != 1 || snap.Sessions[0].Kind != KindAgent {
		t.Fatalf("sessions = %+v, want one entry of kind %q", snap.Sessions, KindAgent)
	}
}

// Tabghostty: resume-keep-flags — session-restore「Recording kept resume
// flags」(design D6).

func TestSnapshotRoundTripsResumeFlags(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	want := Entry{
		Order: 0, Cwd: "/Users/me/proj", Agent: "claude", Kind: KindAgent, SeenAt: time.Now(),
		Argv:         []string{"claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001"},
		ResumeSource: "hook:claude",
		ResumeFlags:  []string{"--model", "opus", "--add-dir", "/Users/me/my proj"},
	}
	if err := Save(path, Snapshot{Sessions: []Entry{want}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"resume_flags": [`) {
		t.Fatalf("file has no resume_flags:\n%s", data)
	}
	snap, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Sessions) != 1 || !reflect.DeepEqual(snap.Sessions[0].ResumeFlags, want.ResumeFlags) {
		t.Fatalf("sessions = %+v, want resume_flags %q back", snap.Sessions, want.ResumeFlags)
	}
}

func TestSnapshotLeavesEmptyResumeFlagsOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	entries := []Entry{
		{Order: 0, Cwd: "/a", Agent: "claude", Kind: KindAgent, SeenAt: time.Now(),
			Argv: []string{"claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001"}, ResumeSource: "hook:claude"},
		{Order: 1, Cwd: "/b", Agent: "claude", Kind: KindAgent, SeenAt: time.Now(),
			Argv: []string{"claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000002"}, ResumeSource: "hook:claude", ResumeFlags: []string{}},
	}
	if err := Save(path, Snapshot{Sessions: entries}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "resume_flags") {
		t.Fatalf("file has resume_flags for an empty value:\n%s", data)
	}
}

func TestSnapshotVersion1DropsResumeFlags(t *testing.T) {
	path := writeRaw(t, `{"version":1,"sessions":[{"order":0,"cwd":"/a","agent":"claude","seen_at":"2026-08-19T10:30:00Z",
	  "argv":["claude","--resume","0f1c2d3e-0000-4000-8000-000000000001"],"resume_source":"hook:claude",
	  "resume_flags":["--model","opus"]}]}`)

	snap, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Sessions) != 1 || snap.Sessions[0].ResumeFlags != nil {
		t.Fatalf("sessions = %+v, want resume_flags dropped from a version 1 entry", snap.Sessions)
	}
}

func TestSnapshotVersion2ReadsResumeFlags(t *testing.T) {
	path := writeRaw(t, `{"version":2,"sessions":[{"order":0,"cwd":"/a","agent":"claude","kind":"agent","seen_at":"2026-08-19T10:30:00Z",
	  "argv":["claude","--resume","0f1c2d3e-0000-4000-8000-000000000001"],"resume_source":"hook:claude",
	  "resume_flags":["--model","opus"]}]}`)

	snap, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Sessions) != 1 || !reflect.DeepEqual(snap.Sessions[0].ResumeFlags, []string{"--model", "opus"}) {
		t.Fatalf("sessions = %+v, want resume_flags read", snap.Sessions)
	}
}

// A daemon with this change reverted has an Entry without ResumeFlags (the
// shape of restore-snapshot-v2 and add-precise-agent-resume). It must read a
// version 2 file that has resume_flags without an error and with argv intact,
// as Load's json.Unmarshal ignores unknown keys (design D7, tasks 7.4).
func TestSnapshotWithResumeFlagsReadsWithoutTheField(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	argv := []string{"claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001"}
	if err := Save(path, Snapshot{Sessions: []Entry{{
		Order: 0, Cwd: "/a", Agent: "claude", Kind: KindAgent, SeenAt: time.Now(),
		Argv: argv, ResumeSource: "hook:claude", ResumeFlags: []string{"--model", "opus"},
	}}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Version  int `json:"version"`
		Sessions []struct {
			Order              int       `json:"order"`
			Cwd                string    `json:"cwd"`
			Memo               string    `json:"memo"`
			Agent              string    `json:"agent"`
			SeenAt             time.Time `json:"seen_at"`
			Kind               string    `json:"kind,omitempty"`
			Argv               []string  `json:"argv,omitempty"`
			ResumeSource       string    `json:"resume_source,omitempty"`
			NotificationsMuted bool      `json:"notifications_muted,omitempty"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(data, &old); err != nil {
		t.Fatalf("an Entry without ResumeFlags fails to read the file: %v", err)
	}
	if old.Version != 2 || len(old.Sessions) != 1 || !reflect.DeepEqual(old.Sessions[0].Argv, argv) || old.Sessions[0].ResumeSource != "hook:claude" {
		t.Fatalf("read %+v, want version 2 with argv %q", old, argv)
	}
}

// Tabghostty: restore-tab-size — session-restore「Recording tab size」(design
// D1).

func TestSnapshotRoundTripsTabSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	e := Entry{Order: 0, Cwd: "/a", Agent: "claude", Kind: KindAgent, SeenAt: time.Now(), Cols: 176, Rows: 63}
	if err := Save(path, Snapshot{Sessions: []Entry{e}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"cols": 176`) || !strings.Contains(string(data), `"rows": 63`) {
		t.Fatalf("file has no cols and rows:\n%s", data)
	}

	snap, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Sessions) != 1 || snap.Sessions[0].Cols != 176 || snap.Sessions[0].Rows != 63 {
		t.Fatalf("sessions = %+v, want cols 176 and rows 63 back", snap.Sessions)
	}
}

func TestSnapshotLeavesAnUnknownTabSizeOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	e := Entry{Order: 0, Cwd: "/a", Kind: KindShell, SeenAt: time.Now()}
	if err := Save(path, Snapshot{Sessions: []Entry{e}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Sessions []map[string]json.RawMessage `json:"sessions"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.Sessions) != 1 {
		t.Fatalf("sessions on disk = %s, want 1", data)
	}
	for _, key := range []string{"cols", "rows"} {
		if _, ok := raw.Sessions[0][key]; ok {
			t.Fatalf("file has %q for an unknown size:\n%s", key, data)
		}
	}
}

func TestSnapshotVersion1DropsTabSize(t *testing.T) {
	path := writeRaw(t, `{"version":1,"sessions":[{"order":0,"cwd":"/a","agent":"claude","seen_at":"2026-08-19T10:30:00Z",
	  "cols":176,"rows":63}]}`)

	snap, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Sessions) != 1 || snap.Sessions[0].Cols != 0 || snap.Sessions[0].Rows != 0 {
		t.Fatalf("sessions = %+v, want cols and rows dropped from a version 1 entry", snap.Sessions)
	}
}

// A hand-edited size out of any usable range must not make the whole snapshot
// unreadable: Load keeps the values, and restoring checks the range.
func TestSnapshotReadsAnOutOfRangeTabSize(t *testing.T) {
	path := writeRaw(t, `{"version":2,"sessions":[{"order":0,"cwd":"/a","kind":"shell","seen_at":"2026-08-19T10:30:00Z",
	  "cols":70000,"rows":-1}]}`)

	snap, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Sessions) != 1 || snap.Sessions[0].Cols != 70000 || snap.Sessions[0].Rows != -1 {
		t.Fatalf("sessions = %+v, want cols 70000 and rows -1 read as they are", snap.Sessions)
	}
}

const groupA = "556359ef-8d51-4bfb-8d6a-17b2eb01cfb1"
const groupB = "556359ef-8d51-4bfb-8d6a-17b2eb01cfb2"

func TestSnapshotTabGroups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	snap := Snapshot{TabGroups: []tabgroup.Definition{{ID: groupA, Name: "empty"}, {ID: groupB, Name: "B"}}, Sessions: []Entry{{Cwd: "/a", TabGroupID: groupB}, {Cwd: "/b", Kind: KindShell}}}
	if err := Save(path, snap); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || !reflect.DeepEqual(got.TabGroups, snap.TabGroups) || got.Sessions[0].TabGroupID != groupB || got.Sessions[1].TabGroupID != "" {
		t.Fatal(got, err)
	}
	data, _ := os.ReadFile(path)
	if strings.Count(string(data), "tab_group_id") != 1 || strings.Contains(string(data), "members") {
		t.Fatal(string(data))
	}
	snap.TabGroups = nil
	snap.Sessions = snap.Sessions[1:]
	if err := Save(path, snap); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if strings.Contains(string(data), "tab_group") {
		t.Fatal(string(data))
	}
}

func TestLoadToleratesBrokenGroups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	a := `{"id":"` + groupA + `","name":"A"}`
	b := `{"id":"` + groupB + `","name":"B"}`
	for _, tc := range []struct{ version, groups, want string }{
		{"1", `[` + a + `]`, ""},
		{"2", `{}`, ""},
		{"2", `[` + a + `,` + a + `]`, ""},
		{"2", `[` + a + `,{"id":"` + groupA + `","name":3}]`, ""},
		{"2", `[1,` + a + `,` + b + `,` + b + `,{"id":"bad","name":"C"}]`, groupA},
	} {
		raw := `{"version":` + tc.version + `,"tab_groups":` + tc.groups + `,"sessions":[{"cwd":"/a","tab_group_id":"` + groupA + `"},{"tab_group_id":{}},{"tab_group_id":"` + groupB + `"}]}`
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil || len(got.Sessions) != 3 || got.Sessions[0].Cwd != "/a" || got.Sessions[0].TabGroupID != tc.want || got.Sessions[1].TabGroupID != "" || got.Sessions[2].TabGroupID != "" || (len(got.TabGroups) == 0) != (tc.want == "") {
			t.Fatal(raw, got, err)
		}
	}
}
