package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/sudabon/webtabinal/internal/paths"
)

type NotificationConfig struct {
	Enabled       bool `json:"enabled"`
	Always        bool `json:"always"`
	MinDurationMs int  `json:"min_duration_ms"`
	Sound         bool `json:"sound"`
	// Commands whitelists the session commands that may raise a desktop
	// banner. Matching uses the basename of the command's first token. An
	// empty list disables the restriction; notification.enabled turns
	// everything off.
	Commands []string `json:"commands"`
}

// DefaultNotifyCommands is the bundled coding-agent command set.
func DefaultNotifyCommands() []string {
	return []string{"claude", "codex", "cursor-agent", "agent"}
}

type StateConfig struct {
	Enabled         bool `json:"enabled"`
	DebounceMs      int  `json:"debounce_ms"`
	QuiescenceMs    int  `json:"quiescence_ms"`
	BottomLines     int  `json:"bottom_lines"`
	NotifyOnBlocked bool `json:"notify_on_blocked"`
	// NotifyOnIdle turns on the screen-derived prompt-return notification. It
	// defaults off: output quiescence cannot tell a finished turn from an agent
	// that merely paused to think, and an agent's stop hook reports the same
	// thing exactly. It stays available for agents without a usable hook.
	NotifyOnIdle bool   `json:"notify_on_idle"`
	ManifestDir  string `json:"manifest_dir"`
	// ProgramStatus turns on Program Status (OSC 7501): answering support
	// queries and using reports for the agent state. Tabghostty:
	// add-program-status.
	ProgramStatus bool `json:"program_status"`
	// NotifyOnDone turns on the agent_done / agent_error notifications that
	// reported completion and failure send. Tabghostty: add-program-status.
	NotifyOnDone bool `json:"notify_on_done"`
}

// RestoreConfig controls bringing every tab back after the daemon stops: a
// coding-agent tab reruns its resume command, and any other tab reopens as a
// plain shell. Enabled switches both off. Commands maps an agent ID to the
// command a restored tab runs; an entry overrides the built-in for that agent
// and an explicit empty string disables restore for it. An empty map leaves
// every built-in in place.
type RestoreConfig struct {
	Enabled  bool              `json:"enabled"`
	Commands map[string]string `json:"commands"`
	// MaxSessions caps how many agent entries one restore pass recreates.
	MaxSessions int `json:"max_sessions"`
	// MaxAgeHours skips entries last observed longer ago than this. Zero
	// disables the age check, so it is never filled in from the default.
	MaxAgeHours int `json:"max_age_hours"`
	// ShellTabs turns restoring shell entries on. Shell tabs are recorded
	// either way, so turning it back on restores the ones recorded meanwhile.
	// Tabghostty: restore-all-tabs.
	ShellTabs bool `json:"shell_tabs"`
	// MaxShellTabs caps how many shell entries one restore pass recreates,
	// counted apart from MaxSessions. Tabghostty: restore-all-tabs.
	MaxShellTabs int `json:"max_shell_tabs"`
	// Scrollback turns saving each tab's screen and scrollback at shutdown,
	// and feeding it into the restored tab, on. Off by default: the saved
	// screens hold terminal contents in plain text on disk. It takes effect
	// only while Enabled is true, for agent and shell entries alike.
	// Tabghostty: restore-scrollback design D7.
	Scrollback bool `json:"scrollback"`
	// Trust adds resume trust rules by name; a rule named like a built-in one
	// replaces it. Not shown in the settings window. Tabghostty:
	// add-precise-agent-resume.
	Trust map[string]TrustRule `json:"trust"`
	// TrustDisabled names trust rules, built-in or not, that match nothing.
	// Tabghostty: add-precise-agent-resume.
	TrustDisabled []string `json:"trust_disabled"`
	// KeepFlags is the allow list of Claude Code flags a resumed
	// conversation keeps: each entry is "--name" or "--name <value>". A
	// missing key or null means DefaultKeepFlags; an explicit [] keeps none.
	// Not shown in the settings window. Tabghostty: resume-keep-flags
	// design D5.
	KeepFlags []string `json:"keep_flags"`
}

// DefaultKeepFlags is the allow list a configuration without
// restore.keep_flags gets. It never holds --dangerously-skip-permissions,
// which the user must list. Tabghostty: resume-keep-flags design D5.
func DefaultKeepFlags() []string {
	return []string{"--model <value>", "--permission-mode <value>", "--add-dir <value>"}
}

// Shape of restore.keep_flags entries. Tabghostty: resume-keep-flags design
// D5, assumption A13.
const (
	// KeepFlagValue is the placeholder of a flag that takes one value.
	KeepFlagValue = "<value>"
	// MaxKeepFlagNameLen bounds a flag name, its leading -- included.
	MaxKeepFlagNameLen = 64
)

// forbiddenKeepFlags may never be kept: each would pick another conversation
// than the recorded one, or turn the resumed tab into a print run.
var forbiddenKeepFlags = map[string]bool{
	"--continue":   true,
	"--resume":     true,
	"--print":      true,
	"--session-id": true,
}

// ParseKeepFlag checks one restore.keep_flags entry and returns the flag name
// and whether the flag takes a value. The name is -- followed by a lowercase
// ASCII letter or digit and then lowercase ASCII letters, digits and -, at
// most MaxKeepFlagNameLen characters in all; a flag that takes a value is
// written "--name <value>". Tabghostty: resume-keep-flags design D5.
func ParseKeepFlag(entry string) (name string, takesValue bool, err error) {
	name, placeholder, takesValue := strings.Cut(entry, " ")
	if takesValue && placeholder != KeepFlagValue {
		return "", false, fmt.Errorf("restore.keep_flags entry %.80q must be --name or --name %s", entry, KeepFlagValue)
	}
	if !validKeepFlagName(name) {
		return "", false, fmt.Errorf("restore.keep_flags entry %.80q must name a flag as -- and lowercase letters, digits and -, at most %d characters", entry, MaxKeepFlagNameLen)
	}
	if forbiddenKeepFlags[name] {
		return "", false, fmt.Errorf("restore.keep_flags must not list %s", name)
	}
	return name, takesValue, nil
}

func validKeepFlagName(name string) bool {
	if len(name) < 3 || len(name) > MaxKeepFlagNameLen || !strings.HasPrefix(name, "--") {
		return false
	}
	for i := 2; i < len(name); i++ {
		c := name[i]
		lowerOrDigit := ('a' <= c && c <= 'z') || ('0' <= c && c <= '9')
		if !lowerOrDigit && (i == 2 || c != '-') {
			return false
		}
	}
	return true
}

// ValidateKeepFlags checks restore.keep_flags as PATCH /api/config does: every
// entry has the shape ParseKeepFlag accepts, and no two entries name the same
// flag. Tabghostty: resume-keep-flags design D5.
func ValidateKeepFlags(entries []string) error {
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		name, _, err := ParseKeepFlag(entry)
		if err != nil {
			return err
		}
		if seen[name] {
			return fmt.Errorf("restore.keep_flags names %s more than once", name)
		}
		seen[name] = true
	}
	return nil
}

// AutomationConfig controls the automation APIs behind tabghostty-daemon's
// new, send, capture, wait, events, and focus (automation-cli「Automation
// setting」). Enabled defaults to true, and a config file without the key gets
// true because the file is unmarshalled over Defaults(). It is the user's way
// to refuse these APIs, not protection against a program that can read this
// file. Tabghostty: add-automation-cli design D10.
type AutomationConfig struct {
	Enabled bool `json:"enabled"`
}

// Bounds of undo_close.grace_seconds. Tabghostty: add-undo-close-tab design D10.
const (
	MinUndoCloseGraceSeconds = 0
	MaxUndoCloseGraceSeconds = 300
)

// UndoCloseConfig controls how long a tab the user closed stays alive but
// hidden, so it can be reopened as the same session (undo-close-tab「Undo
// close grace period setting」). GraceSeconds defaults to 10; 0 ends a closed
// session at once. A config file without the key gets the default because the
// file is unmarshalled over Defaults(), and an explicit 0 survives.
// Tabghostty: add-undo-close-tab design D10.
type UndoCloseConfig struct {
	GraceSeconds int `json:"grace_seconds"`
}

// TrustRule is one user resume trust rule: the words a recorded resume
// command must match one for one, where a word may be one of the placeholders
// <uuid>, <path>, or <id>, and optionally the directory the command must
// resume in or under (a leading ~/ stands for the home directory).
// Tabghostty: add-precise-agent-resume design D12.
type TrustRule struct {
	Command []string `json:"command"`
	Dir     string   `json:"dir,omitempty"`
}

// Trust rule placeholders. A command word of the form <…> must be one of them.
const (
	PlaceholderUUID = "<uuid>"
	PlaceholderPath = "<path>"
	PlaceholderID   = "<id>"
)

// ValidateTrustRule checks the shape of one trust rule. PATCH /api/config
// rejects a rule that fails it, and the daemon ignores (and logs) one read from
// config.json, so a hand-written mistake never stops the daemon from starting.
func ValidateTrustRule(name string, rule TrustRule) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("restore.trust keys must not be blank")
	}
	if len(rule.Command) == 0 {
		return fmt.Errorf("restore.trust[%s].command must not be empty", name)
	}
	for _, word := range rule.Command {
		if hasControlChar(word) {
			return fmt.Errorf("restore.trust[%s].command must not contain control characters", name)
		}
		if isPlaceholderWord(word) {
			switch word {
			case PlaceholderUUID, PlaceholderPath, PlaceholderID:
			default:
				return fmt.Errorf("restore.trust[%s].command uses an unknown placeholder (use <uuid>, <path>, or <id>)", name)
			}
		}
	}
	// The first word names the program. A placeholder there would let any
	// program through, and a path would make the rule depend on where it is
	// run from, so it must be a plain name.
	first := rule.Command[0]
	if strings.TrimSpace(first) == "" {
		return fmt.Errorf("restore.trust[%s].command must start with a program name", name)
	}
	if isPlaceholderWord(first) || strings.Contains(first, "/") {
		return fmt.Errorf("restore.trust[%s].command must start with a plain program name, not a placeholder or a path", name)
	}
	if rule.Dir != "" && !filepath.IsAbs(rule.Dir) && !strings.HasPrefix(rule.Dir, "~/") {
		return fmt.Errorf("restore.trust[%s].dir must be an absolute path or start with ~/", name)
	}
	if hasControlChar(rule.Dir) {
		return fmt.Errorf("restore.trust[%s].dir must not contain control characters", name)
	}
	return nil
}

func isPlaceholderWord(word string) bool {
	return len(word) >= 2 && strings.HasPrefix(word, "<") && strings.HasSuffix(word, ">")
}

// hasControlChar reports whether s holds a C0 control, DEL, or a C1 control.
func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return true
		}
	}
	return false
}

type KeyBindingsConfig struct {
	Enabled       bool   `json:"enabled"`
	Prefix        string `json:"prefix"`
	NextTab       string `json:"next_tab"`
	PrevTab       string `json:"prev_tab"`
	ToggleSidebar string `json:"toggle_sidebar"`
	// Attention jumps to the tab that has waited longest (Tabghostty:
	// add-attention-switcher). Empty means the action has no key; it is the
	// only binding that may be empty.
	Attention string `json:"attention"`
}

// defaultAttentionKey is the attention key a configuration without one gets,
// unless another action key already uses it.
const defaultAttentionKey = "a"

// Color scheme values accepted by Config.ColorScheme.
const (
	ColorSchemeLight  = "light"
	ColorSchemeDark   = "dark"
	ColorSchemeSystem = "system"
)

type Config struct {
	Port                int                `json:"port"`
	Shell               string             `json:"shell"`
	ScrollbackLines     int                `json:"scrollback_lines"`
	RingBufferBytes     int                `json:"ring_buffer_bytes"`
	FontFamily          string             `json:"font_family"`
	FontSize            int                `json:"font_size"`
	SidebarWidth        int                `json:"sidebar_width"`
	ColorScheme         string             `json:"color_scheme"`
	Notification        NotificationConfig `json:"notification"`
	State               StateConfig        `json:"state"`
	Restore             RestoreConfig      `json:"restore"`
	ConfirmCloseRunning bool               `json:"confirm_close_running"`
	CopyOnSelect        bool               `json:"copy_on_select"`
	QuitWhenNoTabs      bool               `json:"quit_when_no_tabs"`
	CloseTabOnCleanExit bool               `json:"close_tab_on_clean_exit"`
	ShiftEnterNewline   bool               `json:"shift_enter_newline"`
	KeyBindings         KeyBindingsConfig  `json:"key_bindings"`
	Automation          AutomationConfig   `json:"automation"` // Tabghostty: add-automation-cli
	UndoClose           UndoCloseConfig    `json:"undo_close"` // Tabghostty: add-undo-close-tab
	AuthToken           string             `json:"auth_token"`
}

func Defaults() Config {
	return Config{
		Port:            8643,
		Shell:           "/bin/zsh",
		ScrollbackLines: 10000,
		RingBufferBytes: 5 * 1024 * 1024,
		FontFamily:      "Menlo, Monaco, 'Courier New', monospace",
		FontSize:        14,
		SidebarWidth:    240,
		ColorScheme:     ColorSchemeSystem,
		Notification: NotificationConfig{
			Enabled:       true,
			Always:        false,
			MinDurationMs: 0,
			Sound:         false,
			Commands:      DefaultNotifyCommands(),
		},
		State: StateConfig{
			Enabled:         true,
			DebounceMs:      120,
			QuiescenceMs:    1500,
			BottomLines:     15,
			NotifyOnBlocked: true,
			NotifyOnIdle:    false,
			ManifestDir:     "",
			ProgramStatus:   true,
			NotifyOnDone:    true,
		},
		Restore: RestoreConfig{
			Enabled:       true,
			Commands:      map[string]string{},
			MaxSessions:   8,
			MaxAgeHours:   72,
			ShellTabs:     true,
			MaxShellTabs:  32,
			Scrollback:    false,
			Trust:         map[string]TrustRule{},
			TrustDisabled: []string{},
			KeepFlags:     DefaultKeepFlags(),
		},
		ConfirmCloseRunning: true,
		CopyOnSelect:        false,
		QuitWhenNoTabs:      true,
		CloseTabOnCleanExit: true,
		ShiftEnterNewline:   true,
		KeyBindings: KeyBindingsConfig{
			Enabled:       false,
			Prefix:        "ctrl+j",
			NextTab:       "n",
			PrevTab:       "p",
			ToggleSidebar: "j",
			Attention:     defaultAttentionKey,
		},
		Automation: AutomationConfig{Enabled: true},
		UndoClose:  UndoCloseConfig{GraceSeconds: 10},
	}
}

type Store struct {
	mu   sync.RWMutex
	cfg  Config
	path string
}

func LoadOrCreate() (*Store, error) {
	path, err := paths.ConfigPath()
	if err != nil {
		return nil, err
	}
	support, err := paths.SupportDir()
	if err != nil {
		return nil, err
	}
	if err := paths.EnsureDir(support); err != nil {
		return nil, err
	}

	s := &Store{path: path, cfg: Defaults()}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		token, err := randomToken()
		if err != nil {
			return nil, err
		}
		s.cfg.AuthToken = token
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.cfg); err != nil {
		return nil, err
	}
	if s.cfg.AuthToken == "" {
		token, err := randomToken()
		if err != nil {
			return nil, err
		}
		s.cfg.AuthToken = token
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
	}
	s.applyDefaults()
	return s, nil
}

func (s *Store) applyDefaults() {
	d := Defaults()
	if s.cfg.Port == 0 {
		s.cfg.Port = d.Port
	}
	if s.cfg.Shell == "" {
		s.cfg.Shell = d.Shell
	}
	if s.cfg.ScrollbackLines == 0 {
		s.cfg.ScrollbackLines = d.ScrollbackLines
	}
	if s.cfg.RingBufferBytes == 0 {
		s.cfg.RingBufferBytes = d.RingBufferBytes
	}
	if s.cfg.FontFamily == "" {
		s.cfg.FontFamily = d.FontFamily
	}
	if s.cfg.FontSize == 0 {
		s.cfg.FontSize = d.FontSize
	}
	if s.cfg.SidebarWidth == 0 {
		s.cfg.SidebarWidth = d.SidebarWidth
	}
	switch s.cfg.ColorScheme {
	case ColorSchemeLight, ColorSchemeDark, ColorSchemeSystem:
	default:
		s.cfg.ColorScheme = d.ColorScheme
	}
	if s.cfg.KeyBindings.Prefix == "" {
		s.cfg.KeyBindings.Prefix = d.KeyBindings.Prefix
	}
	if s.cfg.KeyBindings.NextTab == "" {
		s.cfg.KeyBindings.NextTab = d.KeyBindings.NextTab
	}
	if s.cfg.KeyBindings.PrevTab == "" {
		s.cfg.KeyBindings.PrevTab = d.KeyBindings.PrevTab
	}
	if s.cfg.KeyBindings.ToggleSidebar == "" {
		s.cfg.KeyBindings.ToggleSidebar = d.KeyBindings.ToggleSidebar
	}
	fillAttentionKey(&s.cfg.KeyBindings)
	if s.cfg.State.DebounceMs == 0 {
		s.cfg.State.DebounceMs = d.State.DebounceMs
	}
	if s.cfg.State.BottomLines == 0 {
		s.cfg.State.BottomLines = d.State.BottomLines
	}
	// state.notify_on_idle needs no fill-in: its default is false, which is
	// also what a missing key unmarshals to, so an older config lands on the
	// default and an explicit true survives untouched.

	if s.cfg.Restore.MaxSessions == 0 {
		s.cfg.Restore.MaxSessions = d.Restore.MaxSessions
	}
	if s.cfg.Restore.MaxShellTabs == 0 {
		s.cfg.Restore.MaxShellTabs = d.Restore.MaxShellTabs
	}
	if s.cfg.Restore.Commands == nil {
		s.cfg.Restore.Commands = map[string]string{}
	}
	if s.cfg.Restore.Trust == nil {
		s.cfg.Restore.Trust = map[string]TrustRule{}
	}
	if s.cfg.Restore.TrustDisabled == nil {
		s.cfg.Restore.TrustDisabled = []string{}
	}
	// Like notification.commands: a missing key or null is nil and gets the
	// default list, an explicit [] survives. Tabghostty: resume-keep-flags.
	if s.cfg.Restore.KeepFlags == nil {
		s.cfg.Restore.KeepFlags = DefaultKeepFlags()
	}
	// automation.enabled needs no fill-in either: a missing key stays at the
	// default true and an explicit false survives (add-automation-cli D10).
	// undo_close.grace_seconds likewise keeps an explicit 0. A value outside
	// 0–300 read from the file is clamped rather than rejected, because loading
	// never validates; a negative value is taken as "no grace period".
	// Tabghostty: add-undo-close-tab design D10.
	s.cfg.UndoClose.GraceSeconds = min(max(s.cfg.UndoClose.GraceSeconds, MinUndoCloseGraceSeconds), MaxUndoCloseGraceSeconds)
	// restore.enabled, restore.shell_tabs and restore.max_age_hours need no
	// fill-in. Unmarshalling over Defaults() leaves a missing key at its
	// default, so an absent key lands on true / true / 72 while an explicit
	// false / false / 0 survives — and 0 is a meaningful age, not "unset".
	// Filling shell_tabs here would turn an explicit false back on.
	// restore.scrollback needs none either: its default is false, which is
	// also what a missing key leaves, and filling it could only turn an
	// explicit choice around. A value of another type than a boolean fails
	// to unmarshal, so Patch rejects it. Tabghostty: restore-scrollback D7.

	// A missing key unmarshals to nil, while an explicit [] unmarshals to an
	// empty non-nil slice. Only the former gets the default list.
	if s.cfg.Notification.Commands == nil {
		s.cfg.Notification.Commands = d.Notification.Commands
	} else {
		for i, name := range s.cfg.Notification.Commands {
			s.cfg.Notification.Commands[i] = strings.TrimSpace(name)
		}
	}
}

// clone returns a Config whose slice fields do not share storage with the
// receiver, so callers and json.Unmarshal cannot write through into it.
func (c Config) clone() Config {
	if c.Notification.Commands != nil {
		c.Notification.Commands = append([]string(nil), c.Notification.Commands...)
	}
	if c.Restore.Commands != nil {
		commands := make(map[string]string, len(c.Restore.Commands))
		for agent, command := range c.Restore.Commands {
			commands[agent] = command
		}
		c.Restore.Commands = commands
	}
	if c.Restore.Trust != nil {
		trust := make(map[string]TrustRule, len(c.Restore.Trust))
		for name, rule := range c.Restore.Trust {
			rule.Command = slices.Clone(rule.Command)
			trust[name] = rule
		}
		c.Restore.Trust = trust
	}
	if c.Restore.TrustDisabled != nil {
		c.Restore.TrustDisabled = slices.Clone(c.Restore.TrustDisabled)
	}
	if c.Restore.KeepFlags != nil {
		c.Restore.KeepFlags = slices.Clone(c.Restore.KeepFlags)
	}
	return c
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.clone()
}

func (s *Store) Public() Config {
	c := s.Get()
	c.AuthToken = ""
	return c
}

func (s *Store) AuthToken() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.AuthToken
}

func (s *Store) Patch(patch map[string]any) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cleanPatch := make(map[string]any, len(patch))
	for key, value := range patch {
		if key != "auth_token" {
			cleanPatch[key] = value
		}
	}
	updated, err := json.Marshal(cleanPatch)
	if err != nil {
		return Config{}, err
	}
	next := s.cfg.clone()
	if err := json.Unmarshal(updated, &next); err != nil {
		return Config{}, err
	}
	next.AuthToken = s.cfg.AuthToken
	if err := validate(next); err != nil {
		return Config{}, err
	}
	s.cfg = next
	s.applyDefaults()
	if err := s.saveLocked(); err != nil {
		return Config{}, err
	}
	out := s.cfg.clone()
	out.AuthToken = ""
	return out, nil
}

func validate(cfg Config) error {
	if !filepath.IsAbs(cfg.Shell) {
		return fmt.Errorf("shell must be an absolute path")
	}
	info, err := os.Stat(cfg.Shell)
	if err != nil {
		return fmt.Errorf("shell: %w", err)
	}
	if info.Mode()&0o111 == 0 {
		return fmt.Errorf("shell is not executable")
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	if cfg.RingBufferBytes <= 0 {
		return fmt.Errorf("ring_buffer_bytes must be positive")
	}
	if cfg.ScrollbackLines <= 0 {
		return fmt.Errorf("scrollback_lines must be positive")
	}
	if cfg.FontSize <= 0 {
		return fmt.Errorf("font_size must be positive")
	}
	if cfg.SidebarWidth <= 0 {
		return fmt.Errorf("sidebar_width must be positive")
	}
	switch cfg.ColorScheme {
	case ColorSchemeLight, ColorSchemeDark, ColorSchemeSystem:
	default:
		return fmt.Errorf("color_scheme must be one of %q, %q, %q", ColorSchemeLight, ColorSchemeDark, ColorSchemeSystem)
	}
	if cfg.Notification.MinDurationMs < 0 {
		return fmt.Errorf("notification.min_duration_ms must be non-negative")
	}
	for _, name := range cfg.Notification.Commands {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("notification.commands entries must not be blank")
		}
	}
	if err := validateKeyBindings(cfg.KeyBindings); err != nil {
		return err
	}
	if err := validateState(cfg.State); err != nil {
		return err
	}
	if err := validateRestore(cfg.Restore); err != nil {
		return err
	}
	// Tabghostty: add-undo-close-tab design D10.
	if g := cfg.UndoClose.GraceSeconds; g < MinUndoCloseGraceSeconds || g > MaxUndoCloseGraceSeconds {
		return fmt.Errorf("undo_close.grace_seconds must be between %d and %d", MinUndoCloseGraceSeconds, MaxUndoCloseGraceSeconds)
	}
	return nil
}

// MaxResumeCommandLen bounds a resume command, which is typed into a live
// shell; the limit keeps a stray value from becoming a huge injected line.
const MaxResumeCommandLen = 512

func validateRestore(r RestoreConfig) error {
	if r.MaxSessions < 1 || r.MaxSessions > 32 {
		return fmt.Errorf("restore.max_sessions must be between 1 and 32")
	}
	if r.MaxAgeHours < 0 {
		return fmt.Errorf("restore.max_age_hours must be non-negative")
	}
	if r.MaxShellTabs < 1 || r.MaxShellTabs > 64 {
		return fmt.Errorf("restore.max_shell_tabs must be between 1 and 64")
	}
	for agent, command := range r.Commands {
		if strings.TrimSpace(agent) == "" {
			return fmt.Errorf("restore.commands keys must not be blank")
		}
		// An empty command is how a user disables one agent, so only the
		// shape of a non-empty command is checked here.
		if strings.ContainsAny(command, "\r\n") {
			return fmt.Errorf("restore.commands[%s] must not contain a line break", agent)
		}
		if len(command) > MaxResumeCommandLen {
			return fmt.Errorf("restore.commands[%s] must be at most %d characters", agent, MaxResumeCommandLen)
		}
	}
	for name, rule := range r.Trust {
		if err := ValidateTrustRule(name, rule); err != nil {
			return err
		}
	}
	for _, name := range r.TrustDisabled {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("restore.trust_disabled entries must not be blank")
		}
	}
	// Tabghostty: resume-keep-flags design D5.
	if err := ValidateKeepFlags(r.KeepFlags); err != nil {
		return err
	}
	return nil
}

func validateState(s StateConfig) error {
	if s.DebounceMs < 20 || s.DebounceMs > 5000 {
		return fmt.Errorf("state.debounce_ms must be between 20 and 5000")
	}
	if s.QuiescenceMs < 0 || s.QuiescenceMs > 60000 {
		return fmt.Errorf("state.quiescence_ms must be between 0 and 60000")
	}
	if s.BottomLines < 1 || s.BottomLines > 200 {
		return fmt.Errorf("state.bottom_lines must be between 1 and 200")
	}
	if s.ManifestDir != "" && !filepath.IsAbs(s.ManifestDir) {
		return fmt.Errorf("state.manifest_dir must be empty or an absolute path")
	}
	return nil
}

var reservedPrefixes = map[string]struct{}{
	"meta+1": {}, "meta+2": {}, "meta+3": {}, "meta+4": {}, "meta+5": {},
	"meta+6": {}, "meta+7": {}, "meta+8": {}, "meta+9": {},
	"meta+n": {}, "meta+c": {}, "meta+v": {},
}

var modifierOrder = []string{"ctrl", "alt", "shift", "meta"}

func parseBinding(spec string) (mods []string, key string, ok bool) {
	if spec == "" || spec != strings.ToLower(spec) {
		return nil, "", false
	}
	parts := strings.Split(spec, "+")
	for _, part := range parts {
		if part == "" {
			return nil, "", false
		}
	}
	key = parts[len(parts)-1]
	mods = parts[:len(parts)-1]
	last := -1
	seen := make(map[string]struct{}, len(mods))
	for _, mod := range mods {
		idx := -1
		for i, name := range modifierOrder {
			if mod == name {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil, "", false
		}
		if _, dup := seen[mod]; dup {
			return nil, "", false
		}
		if idx <= last {
			return nil, "", false
		}
		seen[mod] = struct{}{}
		last = idx
	}
	for _, name := range modifierOrder {
		if key == name {
			return nil, "", false
		}
	}
	return mods, key, true
}

// fillAttentionKey gives a configuration written before key_bindings.attention
// existed (or one whose attention key is empty or clashes with another action
// key) the default key when no other action key uses it, and no key
// otherwise. Without this, an older config with toggle_sidebar "a" would
// clash with the default and fail validation on every later Patch.
// Patch validates before this runs, so a clash the user asks for is rejected
// rather than filled.
func fillAttentionKey(kb *KeyBindingsConfig) {
	others := []string{kb.NextTab, kb.PrevTab, kb.ToggleSidebar}
	if kb.Attention != "" && !slices.Contains(others, kb.Attention) {
		return
	}
	if slices.Contains(others, defaultAttentionKey) {
		kb.Attention = ""
	} else {
		kb.Attention = defaultAttentionKey
	}
}

func validateKeyBindings(kb KeyBindingsConfig) error {
	type slot struct {
		name string
		spec string
	}
	slots := []slot{
		{name: "prefix", spec: kb.Prefix},
		{name: "next_tab", spec: kb.NextTab},
		{name: "prev_tab", spec: kb.PrevTab},
		{name: "toggle_sidebar", spec: kb.ToggleSidebar},
	}
	// An empty attention key means the action is unassigned.
	if kb.Attention != "" {
		slots = append(slots, slot{name: "attention", spec: kb.Attention})
	}
	for _, s := range slots {
		mods, key, ok := parseBinding(s.spec)
		if !ok {
			return fmt.Errorf("key_bindings.%s is invalid", s.name)
		}
		if key == "escape" {
			return fmt.Errorf("key_bindings must not use escape")
		}
		if s.name == "prefix" && len(mods) == 0 {
			return fmt.Errorf("key_bindings.prefix must include a modifier")
		}
	}
	actions := []string{kb.NextTab, kb.PrevTab, kb.ToggleSidebar}
	if kb.Attention != "" {
		actions = append(actions, kb.Attention)
	}
	seen := make(map[string]struct{}, len(actions))
	for _, spec := range actions {
		if _, dup := seen[spec]; dup {
			return fmt.Errorf("key_bindings.next_tab, prev_tab, toggle_sidebar, and attention must differ")
		}
		seen[spec] = struct{}{}
	}
	if _, hit := reservedPrefixes[kb.Prefix]; hit {
		return fmt.Errorf("key_bindings.prefix conflicts with an existing shortcut")
	}
	return nil
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, append(data, '\n'), 0o600)
}

func (c Config) ResolvedTheme() string {
	switch c.ColorScheme {
	case ColorSchemeLight, ColorSchemeDark:
		return c.ColorScheme
	default:
		return systemAppearance()
	}
}

var systemAppearance = macOSAppearance

func macOSAppearance() string {
	out, err := exec.Command("defaults", "read", "-g", "AppleInterfaceStyle").Output()
	if err == nil && strings.EqualFold(strings.TrimSpace(string(out)), "Dark") {
		return ColorSchemeDark
	}
	return ColorSchemeLight
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
