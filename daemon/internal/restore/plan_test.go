package restore

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/resume"
)

var planNow = time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)

func restoreCfg() config.RestoreConfig {
	return config.RestoreConfig{
		Enabled: true, Commands: map[string]string{}, MaxSessions: 8, MaxAgeHours: 72,
		ShellTabs: true, MaxShellTabs: 32,
	}
}

// allDirsExist stands in for the filesystem so plan tests stay hermetic.
func allDirsExist(string) bool { return true }

func planOpts() PlanOpts {
	return PlanOpts{Now: planNow, DirExists: allDirsExist}
}

func entry(order int, cwd, agent string) Entry {
	return Entry{Order: order, Cwd: cwd, Agent: agent, SeenAt: planNow.Add(-time.Hour)}
}

func shellEntry(order int, cwd string) Entry {
	return Entry{Order: order, Cwd: cwd, Kind: KindShell, SeenAt: planNow.Add(-time.Hour)}
}

func skipFor(plan Plan, cwd string) (Skip, bool) {
	for _, skip := range plan.Skips {
		if skip.Entry.Cwd == cwd {
			return skip, true
		}
	}
	return Skip{}, false
}

func TestBuildPlanKeepsRecordedOrder(t *testing.T) {
	snap := Snapshot{Sessions: []Entry{
		entry(2, "/c", "codex"),
		entry(0, "/a", "claude"),
		entry(1, "/b", "cursor-agent"),
	}}

	plan := BuildPlan(snap, restoreCfg(), planOpts())

	if len(plan.Items) != 3 {
		t.Fatalf("items = %+v, want 3", plan.Items)
	}
	wantCwd := []string{"/a", "/b", "/c"}
	for i, want := range wantCwd {
		if plan.Items[i].Cwd != want {
			t.Fatalf("item %d cwd = %q, want %q", i, plan.Items[i].Cwd, want)
		}
	}
}

func TestBuildPlanCarriesMemoAndCommand(t *testing.T) {
	e := entry(0, "/proj", "codex")
	e.Memo = "リファクタ"
	snap := Snapshot{Sessions: []Entry{e}}

	plan := BuildPlan(snap, restoreCfg(), planOpts())

	if len(plan.Items) != 1 {
		t.Fatalf("items = %+v, want 1", plan.Items)
	}
	got := plan.Items[0]
	if got.Memo != "リファクタ" {
		t.Fatalf("memo = %q, want it carried through", got.Memo)
	}
	if got.Command != "codex resume --last" {
		t.Fatalf("command = %q, want the codex built-in", got.Command)
	}
	if !got.Autorun {
		t.Fatal("autorun = false, want the only tab for this directory to run")
	}
	if got.Input() != "codex resume --last\n" {
		t.Fatalf("input = %q, want a trailing newline", got.Input())
	}
}

func TestBuildPlanDisabledRestoreYieldsNothing(t *testing.T) {
	cfg := restoreCfg()
	cfg.Enabled = false
	snap := Snapshot{Sessions: []Entry{entry(0, "/a", "claude")}}

	plan := BuildPlan(snap, cfg, planOpts())

	if len(plan.Items) != 0 || len(plan.Skips) != 0 {
		t.Fatalf("plan = %+v, want nothing when restore is disabled", plan)
	}
}

func TestBuildPlanOverrideAndDisablingCommands(t *testing.T) {
	cfg := restoreCfg()
	cfg.Commands = map[string]string{"claude": "claude --resume", "cursor-agent": ""}
	snap := Snapshot{Sessions: []Entry{
		entry(0, "/a", "claude"),
		entry(1, "/b", "cursor-agent"),
	}}

	plan := BuildPlan(snap, cfg, planOpts())

	if len(plan.Items) != 1 || plan.Items[0].Command != "claude --resume" {
		t.Fatalf("items = %+v, want only the overridden claude entry", plan.Items)
	}
	if len(plan.Skips) != 1 || !strings.Contains(plan.Skips[0].Reason, "disabled") {
		t.Fatalf("skips = %+v, want the disabled cursor-agent skipped", plan.Skips)
	}
}

func TestBuildPlanSkipsUnmappedAgent(t *testing.T) {
	snap := Snapshot{Sessions: []Entry{entry(0, "/a", "generic")}}

	plan := BuildPlan(snap, restoreCfg(), planOpts())

	if len(plan.Items) != 0 {
		t.Fatalf("items = %+v, want none", plan.Items)
	}
	if len(plan.Skips) != 1 || !strings.Contains(plan.Skips[0].Reason, "no resume command") {
		t.Fatalf("skips = %+v, want a reason naming the missing command", plan.Skips)
	}
}

func TestBuildPlanSkipsMissingDirectoryAgainstTheRealFilesystem(t *testing.T) {
	live := t.TempDir()
	gone := filepath.Join(live, "deleted")
	notADir := filepath.Join(live, "file.txt")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{Sessions: []Entry{
		entry(0, live, "claude"),
		entry(1, gone, "codex"),
		entry(2, notADir, "cursor-agent"),
	}}

	// No DirExists override: this exercises the production stat.
	plan := BuildPlan(snap, restoreCfg(), PlanOpts{Now: planNow})

	if len(plan.Items) != 1 || plan.Items[0].Cwd != live {
		t.Fatalf("items = %+v, want only the surviving directory", plan.Items)
	}
	if len(plan.Skips) != 2 {
		t.Fatalf("skips = %+v, want the deleted path and the plain file skipped", plan.Skips)
	}
	for _, skip := range plan.Skips {
		if !strings.Contains(skip.Reason, "no longer exists") {
			t.Fatalf("reason = %q, want it to name the missing directory", skip.Reason)
		}
	}
}

func TestBuildPlanSkipsStaleEntries(t *testing.T) {
	fresh := Entry{Order: 0, Cwd: "/fresh", Agent: "claude", SeenAt: planNow.Add(-71 * time.Hour)}
	stale := Entry{Order: 1, Cwd: "/stale", Agent: "codex", SeenAt: planNow.Add(-100 * time.Hour)}
	snap := Snapshot{Sessions: []Entry{fresh, stale}}

	plan := BuildPlan(snap, restoreCfg(), planOpts())

	if len(plan.Items) != 1 || plan.Items[0].Cwd != "/fresh" {
		t.Fatalf("items = %+v, want only the fresh entry", plan.Items)
	}
	if len(plan.Skips) != 1 || !strings.Contains(plan.Skips[0].Reason, "72h limit") {
		t.Fatalf("skips = %+v, want the stale entry skipped with the limit named", plan.Skips)
	}
}

func TestBuildPlanZeroMaxAgeDisablesTheAgeCheck(t *testing.T) {
	cfg := restoreCfg()
	cfg.MaxAgeHours = 0
	ancient := Entry{Order: 0, Cwd: "/old", Agent: "claude", SeenAt: planNow.Add(-10000 * time.Hour)}

	plan := BuildPlan(Snapshot{Sessions: []Entry{ancient}}, cfg, planOpts())

	if len(plan.Items) != 1 {
		t.Fatalf("items = %+v, want the age check disabled by max_age_hours=0", plan.Items)
	}
}

func TestBuildPlanCapsSessionCount(t *testing.T) {
	cfg := restoreCfg()
	cfg.MaxSessions = 8
	var sessions []Entry
	for i := range 12 {
		sessions = append(sessions, entry(i, fmt.Sprintf("/proj%02d", i), "claude"))
	}

	plan := BuildPlan(Snapshot{Sessions: sessions}, cfg, planOpts())

	if len(plan.Items) != 8 {
		t.Fatalf("items = %d, want the cap of 8", len(plan.Items))
	}
	if plan.Items[0].Cwd != "/proj00" || plan.Items[7].Cwd != "/proj07" {
		t.Fatalf("items = %+v, want the first 8 in recorded order", plan.Items)
	}
	if len(plan.Skips) != 4 {
		t.Fatalf("skips = %d, want the remaining 4 logged", len(plan.Skips))
	}
	for _, skip := range plan.Skips {
		if !strings.Contains(skip.Reason, "restore limit of 8") {
			t.Fatalf("reason = %q, want it to name the limit", skip.Reason)
		}
	}
}

// An ineligible entry must not consume the session budget: the cap counts what
// is actually restored.
func TestBuildPlanCapCountsOnlyRestoredEntries(t *testing.T) {
	cfg := restoreCfg()
	cfg.MaxSessions = 2
	snap := Snapshot{Sessions: []Entry{
		entry(0, "/a", "generic"), // skipped, must not use a slot
		entry(1, "/b", "claude"),
		entry(2, "/c", "codex"),
		entry(3, "/d", "claude"),
	}}

	plan := BuildPlan(snap, cfg, planOpts())

	if len(plan.Items) != 2 {
		t.Fatalf("items = %+v, want 2", plan.Items)
	}
	if plan.Items[0].Cwd != "/b" || plan.Items[1].Cwd != "/c" {
		t.Fatalf("items = %+v, want /b and /c", plan.Items)
	}
}

// A kind this daemon has no restore rule for is skipped with its kind named,
// and it must not take a slot from the agent entries after it.
func TestBuildPlanSkipsAnUnrestorableKind(t *testing.T) {
	cfg := restoreCfg()
	cfg.MaxSessions = 1
	pane := entry(0, "/p", "claude")
	pane.Kind = "pane"
	agent := entry(1, "/a", "claude")
	agent.Kind = KindAgent
	snap := Snapshot{Sessions: []Entry{pane, agent}}

	plan := BuildPlan(snap, cfg, planOpts())

	if len(plan.Items) != 1 || plan.Items[0].Cwd != "/a" {
		t.Fatalf("items = %+v, want only the claude tab at /a", plan.Items)
	}
	if plan.Items[0].Input() != "claude --continue\n" {
		t.Fatalf("input = %q, want the claude tab to run", plan.Items[0].Input())
	}
	if len(plan.Skips) != 1 || plan.Skips[0].Entry.Cwd != "/p" {
		t.Fatalf("skips = %+v, want only the pane entry", plan.Skips)
	}
	if !strings.Contains(plan.Skips[0].Reason, `kind "pane"`) {
		t.Fatalf("reason = %q, want it to name the kind", plan.Skips[0].Reason)
	}
}

func TestBuildPlanStagesDuplicateAgentAndDirectory(t *testing.T) {
	snap := Snapshot{Sessions: []Entry{
		entry(0, "/Users/me/proj", "claude"),
		entry(1, "/Users/me/proj", "claude"),
		entry(2, "/Users/me/proj", "claude"),
	}}

	plan := BuildPlan(snap, restoreCfg(), planOpts())

	if len(plan.Items) != 3 {
		t.Fatalf("items = %+v, want all three tabs restored", plan.Items)
	}
	if !plan.Items[0].Autorun {
		t.Fatal("first tab should execute the resume command")
	}
	if plan.Items[0].Input() != "claude --continue\n" {
		t.Fatalf("first input = %q, want a trailing newline", plan.Items[0].Input())
	}
	for _, item := range plan.Items[1:] {
		if item.Autorun {
			t.Fatalf("item %+v should be staged, not executed", item)
		}
		if item.Input() != "claude --continue" {
			t.Fatalf("staged input = %q, want no trailing newline", item.Input())
		}
	}
}

func TestBuildPlanDuplicateDirectoryWithDifferentAgentsBothRun(t *testing.T) {
	snap := Snapshot{Sessions: []Entry{
		entry(0, "/Users/me/proj", "claude"),
		entry(1, "/Users/me/proj", "codex"),
	}}

	plan := BuildPlan(snap, restoreCfg(), planOpts())

	if len(plan.Items) != 2 {
		t.Fatalf("items = %+v, want 2", plan.Items)
	}
	for _, item := range plan.Items {
		if !item.Autorun {
			t.Fatalf("item %+v should run: a different agent is a different conversation", item)
		}
	}
}

func TestBuildPlanSameAgentDifferentDirectoriesBothRun(t *testing.T) {
	snap := Snapshot{Sessions: []Entry{
		entry(0, "/a", "claude"),
		entry(1, "/b", "claude"),
	}}

	plan := BuildPlan(snap, restoreCfg(), planOpts())

	for _, item := range plan.Items {
		if !item.Autorun {
			t.Fatalf("item %+v should run: a different directory is a different conversation", item)
		}
	}
}

func TestBuildPlanEmptySnapshotYieldsNothing(t *testing.T) {
	plan := BuildPlan(Snapshot{}, restoreCfg(), planOpts())

	if len(plan.Items) != 0 || len(plan.Skips) != 0 {
		t.Fatalf("plan = %+v, want nothing", plan)
	}
}

// Shell and agent entries are restored together in one recorded order, and a
// shell entry carries nothing to type.
func TestBuildPlanMixesShellAndAgentEntriesInRecordedOrder(t *testing.T) {
	a := shellEntry(0, "/a")
	a.Memo = "ビルド"
	snap := Snapshot{Sessions: []Entry{
		shellEntry(2, "/c"),
		a,
		entry(1, "/b", "claude"),
	}}

	plan := BuildPlan(snap, restoreCfg(), planOpts())

	if len(plan.Items) != 3 || len(plan.Skips) != 0 {
		t.Fatalf("plan = %+v, want all three restored", plan)
	}
	wantCwd := []string{"/a", "/b", "/c"}
	wantKind := []string{KindShell, KindAgent, KindShell}
	for i := range wantCwd {
		if plan.Items[i].Cwd != wantCwd[i] || plan.Items[i].Kind != wantKind[i] {
			t.Fatalf("item %d = %+v, want %s at %s", i, plan.Items[i], wantKind[i], wantCwd[i])
		}
	}
	shell := plan.Items[0]
	if shell.Memo != "ビルド" {
		t.Fatalf("shell memo = %q, want it carried through", shell.Memo)
	}
	for _, i := range []int{0, 2} {
		item := plan.Items[i]
		if item.Command != "" || item.Autorun || item.Agent != "" || item.Input() != "" {
			t.Fatalf("shell item %d = %+v (input %q), want nothing to type", i, item, item.Input())
		}
	}
	if plan.Items[1].Input() != "claude --continue\n" {
		t.Fatalf("agent input = %q, want the claude command run", plan.Items[1].Input())
	}
}

// Each kind has its own limit and only counts its own restored entries.
func TestBuildPlanLimitsEachKindSeparately(t *testing.T) {
	cfg := restoreCfg()
	cfg.MaxSessions = 1
	cfg.MaxShellTabs = 2
	var sessions []Entry
	for i := range 6 {
		cwd := fmt.Sprintf("/p%d", i)
		if i%2 == 0 {
			sessions = append(sessions, shellEntry(i, cwd))
		} else {
			sessions = append(sessions, entry(i, cwd, "claude"))
		}
	}

	plan := BuildPlan(Snapshot{Sessions: sessions}, cfg, planOpts())

	wantCwd := []string{"/p0", "/p1", "/p2"}
	if len(plan.Items) != len(wantCwd) {
		t.Fatalf("items = %+v, want %v", plan.Items, wantCwd)
	}
	for i, want := range wantCwd {
		if plan.Items[i].Cwd != want {
			t.Fatalf("item %d cwd = %q, want %q", i, plan.Items[i].Cwd, want)
		}
	}
	wantReason := map[string]string{
		"/p3": "restore limit of 1 sessions reached",
		"/p4": "restore limit of 2 shell tabs reached",
		"/p5": "restore limit of 1 sessions reached",
	}
	if len(plan.Skips) != len(wantReason) {
		t.Fatalf("skips = %+v, want %d", plan.Skips, len(wantReason))
	}
	for cwd, reason := range wantReason {
		skip, ok := skipFor(plan, cwd)
		if !ok || !strings.Contains(skip.Reason, reason) {
			t.Fatalf("skip for %s = %+v, want reason %q", cwd, skip, reason)
		}
	}
}

func TestBuildPlanShellLimitCountsOnlyRestoredShells(t *testing.T) {
	cfg := restoreCfg()
	cfg.MaxShellTabs = 1
	cfg.MaxSessions = 1
	snap := Snapshot{Sessions: []Entry{
		shellEntry(0, "/gone"),
		shellEntry(1, "/kept"),
		entry(2, "/agent", "claude"),
		shellEntry(3, "/over"),
	}}
	opts := planOpts()
	opts.DirExists = func(path string) bool { return path != "/gone" }

	plan := BuildPlan(snap, cfg, opts)

	if len(plan.Items) != 2 || plan.Items[0].Cwd != "/kept" || plan.Items[1].Cwd != "/agent" {
		t.Fatalf("items = %+v, want /kept and the claude tab at /agent", plan.Items)
	}
	if skip, ok := skipFor(plan, "/over"); !ok || !strings.Contains(skip.Reason, "1 shell tabs") {
		t.Fatalf("skips = %+v, want /over skipped by the shell limit", plan.Skips)
	}
}

func TestBuildPlanSkipsShellEntriesWhenShellTabsAreOff(t *testing.T) {
	cfg := restoreCfg()
	cfg.ShellTabs = false
	snap := Snapshot{Sessions: []Entry{
		shellEntry(0, "/a"),
		entry(1, "/b", "claude"),
	}}

	plan := BuildPlan(snap, cfg, planOpts())

	if len(plan.Items) != 1 || plan.Items[0].Cwd != "/b" || plan.Items[0].Kind != KindAgent {
		t.Fatalf("items = %+v, want only the claude tab", plan.Items)
	}
	if len(plan.Skips) != 1 || plan.Skips[0].Entry.Cwd != "/a" {
		t.Fatalf("skips = %+v, want the shell entry skipped", plan.Skips)
	}
	if !strings.Contains(plan.Skips[0].Reason, "restore.shell_tabs") {
		t.Fatalf("reason = %q, want it to name restore.shell_tabs", plan.Skips[0].Reason)
	}
}

func TestBuildPlanSkipsAShellWhoseDirectoryIsGone(t *testing.T) {
	snap := Snapshot{Sessions: []Entry{shellEntry(0, "/gone"), shellEntry(1, "")}}
	opts := planOpts()
	opts.DirExists = func(path string) bool { return path != "/gone" }

	plan := BuildPlan(snap, restoreCfg(), opts)

	if len(plan.Items) != 0 {
		t.Fatalf("items = %+v, want no tab opened anywhere in place of a missing directory", plan.Items)
	}
	if len(plan.Skips) != 2 {
		t.Fatalf("skips = %+v, want both entries skipped", plan.Skips)
	}
	if skip, _ := skipFor(plan, "/gone"); !strings.Contains(skip.Reason, `"/gone"`) || !strings.Contains(skip.Reason, "no longer exists") {
		t.Fatalf("reason = %q, want it to name /gone", skip.Reason)
	}
}

func TestBuildPlanAppliesTheAgeLimitToShells(t *testing.T) {
	stale := shellEntry(0, "/stale")
	stale.SeenAt = planNow.Add(-80 * time.Hour)

	plan := BuildPlan(Snapshot{Sessions: []Entry{stale}}, restoreCfg(), planOpts())

	if len(plan.Items) != 0 || len(plan.Skips) != 1 || !strings.Contains(plan.Skips[0].Reason, "72h limit") {
		t.Fatalf("plan = %+v, want the 80h-old shell skipped with the limit named", plan)
	}

	cfg := restoreCfg()
	cfg.MaxAgeHours = 0
	ancient := shellEntry(0, "/old")
	ancient.SeenAt = planNow.Add(-365 * 24 * time.Hour)

	plan = BuildPlan(Snapshot{Sessions: []Entry{ancient}}, cfg, planOpts())

	if len(plan.Items) != 1 {
		t.Fatalf("items = %+v, want the age check disabled by max_age_hours=0", plan.Items)
	}
}

func TestBuildPlanCarriesNotificationMute(t *testing.T) {
	mutedShell := shellEntry(0, "/a")
	mutedShell.NotificationsMuted = true
	mutedAgent := entry(1, "/b", "claude")
	mutedAgent.NotificationsMuted = true
	snap := Snapshot{Sessions: []Entry{mutedShell, mutedAgent, shellEntry(2, "/c")}}

	plan := BuildPlan(snap, restoreCfg(), planOpts())

	want := []bool{true, true, false}
	if len(plan.Items) != len(want) {
		t.Fatalf("items = %+v, want %d", plan.Items, len(want))
	}
	for i := range want {
		if plan.Items[i].NotificationsMuted != want[i] {
			t.Fatalf("item %d muted = %v, want %v", i, plan.Items[i].NotificationsMuted, want[i])
		}
	}
}

// An unknown kind uses neither limit, so the shell after it still fits.
func TestBuildPlanUnknownKindTakesNoShellSlot(t *testing.T) {
	cfg := restoreCfg()
	cfg.MaxShellTabs = 1
	pane := shellEntry(0, "/p")
	pane.Kind = "pane"
	snap := Snapshot{Sessions: []Entry{pane, shellEntry(1, "/s")}}

	plan := BuildPlan(snap, cfg, planOpts())

	if len(plan.Items) != 1 || plan.Items[0].Cwd != "/s" {
		t.Fatalf("items = %+v, want only the shell at /s", plan.Items)
	}
	if len(plan.Skips) != 1 || !strings.Contains(plan.Skips[0].Reason, `kind "pane"`) {
		t.Fatalf("skips = %+v, want the pane entry skipped by kind", plan.Skips)
	}
}

// Tabghostty: add-precise-agent-resume — session-restore「Restoring entries
// from recorded argv」「Entries with the same recorded argv run once」(design
// D13, D16).

const (
	planUUID  = "0f1c2d3e-0000-4000-8000-000000000001"
	planUUID2 = "9e8d7c6b-0000-4000-8000-000000000003"
)

func resumeEntry(order int, cwd, agent string, argv ...string) Entry {
	e := entry(order, cwd, agent)
	e.Argv = argv
	e.ResumeSource = "hook:" + agent
	return e
}

// trustedOpts adds the trust rules cfg configures, with ~ at /Users/me and
// the listed paths as the only files.
func trustedOpts(cfg config.RestoreConfig, files ...string) PlanOpts {
	rules, _ := resume.BuildRules(cfg)
	opts := planOpts()
	opts.Trust = rules
	set := map[string]bool{}
	for _, f := range files {
		set[f] = true
	}
	opts.FileExists = func(p string) bool { return set[p] }
	opts.HomeDir = func() (string, error) { return "/Users/me", nil }
	return opts
}

func quotedClaude(id string) string { return "'claude' '--resume' '" + id + "'" }

func TestBuildPlanRunsEachRecordedConversation(t *testing.T) {
	cfg := restoreCfg()
	snap := Snapshot{Sessions: []Entry{
		resumeEntry(0, "/Users/me/proj", "claude", "claude", "--resume", planUUID),
		resumeEntry(1, "/Users/me/proj", "claude", "claude", "--resume", planUUID2),
	}}

	plan := BuildPlan(snap, cfg, trustedOpts(cfg))

	if len(plan.Items) != 2 {
		t.Fatalf("items = %+v", plan.Items)
	}
	for i, id := range []string{planUUID, planUUID2} {
		item := plan.Items[i]
		if item.Command != quotedClaude(id) || !item.Autorun || !item.FromArgv || item.ArgvRejected != "" {
			t.Fatalf("item %d = %+v, want its own conversation run", i, item)
		}
		if item.Input() != quotedClaude(id)+"\n" {
			t.Fatalf("input %d = %q", i, item.Input())
		}
	}
}

func TestBuildPlanStagesAnIdenticalRecordedArgv(t *testing.T) {
	cfg := restoreCfg()
	snap := Snapshot{Sessions: []Entry{
		resumeEntry(0, "/Users/me/a", "claude", "claude", "--resume", planUUID),
		resumeEntry(1, "/Users/me/b", "claude", "claude", "--resume", planUUID),
	}}

	plan := BuildPlan(snap, cfg, trustedOpts(cfg))

	if !plan.Items[0].Autorun || plan.Items[1].Autorun {
		t.Fatalf("items = %+v, want the second identical argv staged", plan.Items)
	}
	if plan.Items[1].Input() != quotedClaude(planUUID) {
		t.Fatalf("staged input = %q, want no newline", plan.Items[1].Input())
	}
}

func TestBuildPlanRecordedAndResolvedInOneDirectory(t *testing.T) {
	cfg := restoreCfg()
	snap := Snapshot{Sessions: []Entry{
		resumeEntry(0, "/Users/me/proj", "claude", "claude", "--resume", planUUID),
		entry(1, "/Users/me/proj", "claude"),
	}}

	plan := BuildPlan(snap, cfg, trustedOpts(cfg))

	if plan.Items[0].Command != quotedClaude(planUUID) || !plan.Items[0].Autorun {
		t.Fatalf("item 0 = %+v, want the recorded conversation run", plan.Items[0])
	}
	if plan.Items[1].Command != "claude --continue" || !plan.Items[1].Autorun || plan.Items[1].FromArgv {
		t.Fatalf("item 1 = %+v, want claude --continue run", plan.Items[1])
	}
}

func TestBuildPlanUntrustedArgvJoinsTheDirectoryRule(t *testing.T) {
	cfg := restoreCfg()
	snap := Snapshot{Sessions: []Entry{
		entry(0, "/Users/me/proj", "claude"),
		resumeEntry(1, "/Users/me/proj", "claude", "claude", "--resume", planUUID, "--model", "opus"),
	}}

	plan := BuildPlan(snap, cfg, trustedOpts(cfg))

	if plan.Items[0].Command != "claude --continue" || !plan.Items[0].Autorun {
		t.Fatalf("item 0 = %+v", plan.Items[0])
	}
	second := plan.Items[1]
	if second.Command != "claude --continue" || second.Autorun || second.FromArgv {
		t.Fatalf("item 1 = %+v, want claude --continue staged", second)
	}
	if second.ArgvRejected == "" || strings.Contains(second.ArgvRejected, planUUID) {
		t.Fatalf("reason = %q, want one that does not quote argv", second.ArgvRejected)
	}
}

func TestBuildPlanTrustDisabledFallsBack(t *testing.T) {
	cfg := restoreCfg()
	cfg.TrustDisabled = []string{"claude"}
	snap := Snapshot{Sessions: []Entry{resumeEntry(0, "/Users/me/proj", "claude", "claude", "--resume", planUUID)}}

	plan := BuildPlan(snap, cfg, trustedOpts(cfg))

	if item := plan.Items[0]; item.Command != "claude --continue" || item.FromArgv || item.ArgvRejected == "" {
		t.Fatalf("item = %+v, want claude --continue with a reason", item)
	}
}

// A trusted conversation ID wins over a restore.commands override (A15).
func TestBuildPlanTrustedArgvBeatsTheCommandOverride(t *testing.T) {
	cfg := restoreCfg()
	cfg.Commands = map[string]string{"claude": "claude --continue --model opus"}
	snap := Snapshot{Sessions: []Entry{resumeEntry(0, "/Users/me/proj", "claude", "claude", "--resume", planUUID)}}

	plan := BuildPlan(snap, cfg, trustedOpts(cfg))

	if plan.Items[0].Command != quotedClaude(planUUID) {
		t.Fatalf("item = %+v, want the recorded conversation", plan.Items[0])
	}
}

func TestBuildPlanDisabledAgentSkipsEvenWithArgv(t *testing.T) {
	cfg := restoreCfg()
	cfg.Commands = map[string]string{"claude": ""}
	snap := Snapshot{Sessions: []Entry{resumeEntry(0, "/Users/me/proj", "claude", "claude", "--resume", planUUID)}}

	plan := BuildPlan(snap, cfg, trustedOpts(cfg))

	if len(plan.Items) != 0 {
		t.Fatalf("items = %+v, want none", plan.Items)
	}
	if skip, ok := skipFor(plan, "/Users/me/proj"); !ok || !strings.Contains(skip.Reason, "disabled") {
		t.Fatalf("skip = %+v, want the disabled reason", plan.Skips)
	}
}

func TestBuildPlanArgvEntriesCountTowardMaxSessions(t *testing.T) {
	cfg := restoreCfg()
	cfg.MaxSessions = 2
	snap := Snapshot{Sessions: []Entry{
		resumeEntry(0, "/a", "claude", "claude", "--resume", planUUID),
		entry(1, "/b", "codex"),
		resumeEntry(2, "/c", "claude", "claude", "--resume", planUUID2),
	}}

	plan := BuildPlan(snap, cfg, trustedOpts(cfg))

	if len(plan.Items) != 2 {
		t.Fatalf("items = %+v, want two", plan.Items)
	}
	if skip, ok := skipFor(plan, "/c"); !ok || !strings.Contains(skip.Reason, "limit") {
		t.Fatalf("skips = %+v, want /c over the limit", plan.Skips)
	}
}

func TestBuildPlanSkipsArgvEntriesForTheUsualReasons(t *testing.T) {
	cfg := restoreCfg()
	stale := resumeEntry(1, "/stale", "claude", "claude", "--resume", planUUID2)
	stale.SeenAt = planNow.Add(-100 * time.Hour)
	snap := Snapshot{Sessions: []Entry{
		resumeEntry(0, "/gone", "claude", "claude", "--resume", planUUID),
		stale,
	}}
	opts := trustedOpts(cfg)
	opts.DirExists = func(p string) bool { return p != "/gone" }

	plan := BuildPlan(snap, cfg, opts)

	if len(plan.Items) != 0 || len(plan.Skips) != 2 {
		t.Fatalf("plan = %+v, want both skipped", plan)
	}
}

// A trust rule's dir is checked against the entry's cwd, with the plan's
// file and home lookups.
func TestBuildPlanChecksTrustAgainstTheEntryDirectory(t *testing.T) {
	cfg := restoreCfg()
	cfg.Commands = map[string]string{"nvim": "nvim"}
	cfg.Trust = map[string]config.TrustRule{"nvim": {Command: []string{"nvim", "-S", "<path>"}, Dir: "~/src"}}
	session := "/Users/me/src/app/Session.vim"
	snap := Snapshot{Sessions: []Entry{
		resumeEntry(0, "/Users/me/src/app", "nvim", "nvim", "-S", session),
		resumeEntry(1, "/Users/me/srcold", "nvim", "nvim", "-S", session),
		resumeEntry(2, "/Users/me/src/app", "nvim", "nvim", "-S", "/Users/me/src/app/Missing.vim"),
	}}

	plan := BuildPlan(snap, cfg, trustedOpts(cfg, session))

	if got := plan.Items[0].Command; got != "'nvim' '-S' '"+session+"'" {
		t.Fatalf("item 0 command = %q, want the recorded command", got)
	}
	for _, i := range []int{1, 2} {
		if got := plan.Items[i]; got.Command != "nvim" || got.FromArgv {
			t.Fatalf("item %d = %+v, want the resolved command", i, got)
		}
	}
}

// Without trust rules (as a daemon without this change), argv is never typed
// and the entry takes part in the directory rule (D16, tasks 7.3).
func TestBuildPlanWithoutTrustIgnoresArgv(t *testing.T) {
	snap := Snapshot{Sessions: []Entry{
		resumeEntry(0, "/Users/me/proj", "claude", "claude", "--resume", planUUID),
		resumeEntry(1, "/Users/me/proj", "claude", "claude", "--resume", planUUID2),
	}}

	plan := BuildPlan(snap, restoreCfg(), planOpts())

	if plan.Items[0].Command != "claude --continue" || !plan.Items[0].Autorun || plan.Items[0].FromArgv {
		t.Fatalf("item 0 = %+v, want claude --continue run", plan.Items[0])
	}
	if plan.Items[1].Command != "claude --continue" || plan.Items[1].Autorun || plan.Items[1].FromArgv {
		t.Fatalf("item 1 = %+v, want claude --continue staged", plan.Items[1])
	}
}

func TestBuildPlanVersion1EntryResumesWithTheBuiltin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	raw := fmt.Sprintf(`{"version":1,"updated_at":"2026-08-19T11:00:00Z","sessions":[
		{"order":0,"cwd":"/Users/me/proj","memo":"","agent":"claude","seen_at":"2026-08-19T11:00:00Z",
		 "argv":["claude","--resume",%q],"resume_source":"hook:claude"}]}`, planUUID)
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := restoreCfg()

	plan := BuildPlan(snap, cfg, trustedOpts(cfg))

	if len(plan.Items) != 1 || plan.Items[0].Command != "claude --continue" || plan.Items[0].FromArgv {
		t.Fatalf("items = %+v, want claude --continue", plan.Items)
	}
}
