package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestPatchRejectsInvalidConfig(t *testing.T) {
	store := newTestStore(t)
	nonExecutable := filepath.Join(t.TempDir(), "shell")
	if err := os.WriteFile(nonExecutable, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name  string
		patch map[string]any
	}{
		{name: "relative shell", patch: map[string]any{"shell": "bin/zsh"}},
		{name: "missing shell", patch: map[string]any{"shell": filepath.Join(t.TempDir(), "missing")}},
		{name: "non-executable shell", patch: map[string]any{"shell": nonExecutable}},
		{name: "port zero", patch: map[string]any{"port": 0}},
		{name: "port too large", patch: map[string]any{"port": 65536}},
		{name: "ring buffer", patch: map[string]any{"ring_buffer_bytes": 0}},
		{name: "scrollback", patch: map[string]any{"scrollback_lines": 0}},
		{name: "font size", patch: map[string]any{"font_size": 0}},
		{name: "sidebar width", patch: map[string]any{"sidebar_width": 0}},
		{name: "notification duration", patch: map[string]any{"notification": map[string]any{"min_duration_ms": -1}}},
		{name: "unknown color scheme", patch: map[string]any{"color_scheme": "solarized"}},
		{name: "empty color scheme", patch: map[string]any{"color_scheme": ""}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := store.Patch(tt.patch); err == nil {
				t.Fatal("Patch returned nil error")
			}
		})
	}
}

func TestCloseTabOnCleanExitDefaultsToTrue(t *testing.T) {
	if got := Defaults().CloseTabOnCleanExit; !got {
		t.Fatal("Defaults().CloseTabOnCleanExit = false, want true")
	}
}

func TestColorSchemeDefaultsToSystem(t *testing.T) {
	if got := Defaults().ColorScheme; got != ColorSchemeSystem {
		t.Fatalf("Defaults().ColorScheme = %q, want %q", got, ColorSchemeSystem)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(`{"port":8643}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Public().ColorScheme; got != ColorSchemeSystem {
		t.Fatalf("stored config without color_scheme resolved to %q, want %q", got, ColorSchemeSystem)
	}
}

func TestLoadNormalizesInvalidColorScheme(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(`{"color_scheme":"solarized"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Public().ColorScheme; got != ColorSchemeSystem {
		t.Fatalf("invalid stored color_scheme resolved to %q, want %q", got, ColorSchemeSystem)
	}
	if _, err := store.Patch(map[string]any{"sidebar_width": 300}); err != nil {
		t.Fatalf("Patch unrelated field after loading invalid color_scheme: %v", err)
	}
}

func TestPatchColorScheme(t *testing.T) {
	for _, scheme := range []string{ColorSchemeLight, ColorSchemeDark, ColorSchemeSystem} {
		t.Run(scheme, func(t *testing.T) {
			store := newTestStore(t)
			got, err := store.Patch(map[string]any{"color_scheme": scheme})
			if err != nil {
				t.Fatal(err)
			}
			if got.ColorScheme != scheme {
				t.Fatalf("patched color_scheme = %q, want %q", got.ColorScheme, scheme)
			}
			if stored := store.Public().ColorScheme; stored != scheme {
				t.Fatalf("stored color_scheme = %q, want %q", stored, scheme)
			}
		})
	}
}

func TestResolvedThemeUsesExplicitScheme(t *testing.T) {
	if got := (Config{ColorScheme: ColorSchemeLight}).ResolvedTheme(); got != ColorSchemeLight {
		t.Fatalf("light = %q", got)
	}
	if got := (Config{ColorScheme: ColorSchemeDark}).ResolvedTheme(); got != ColorSchemeDark {
		t.Fatalf("dark = %q", got)
	}
}

func TestResolvedThemeSystemUsesAppearance(t *testing.T) {
	t.Cleanup(func() { systemAppearance = macOSAppearance })
	systemAppearance = func() string { return ColorSchemeDark }
	if got := (Config{ColorScheme: ColorSchemeSystem}).ResolvedTheme(); got != ColorSchemeDark {
		t.Fatalf("system = %q, want dark", got)
	}
	systemAppearance = func() string { return ColorSchemeLight }
	if got := (Config{ColorScheme: ColorSchemeSystem}).ResolvedTheme(); got != ColorSchemeLight {
		t.Fatalf("system = %q, want light", got)
	}
}

func TestPatchInvalidColorSchemeKeepsStoredValue(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.Patch(map[string]any{"color_scheme": ColorSchemeLight}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Patch(map[string]any{"color_scheme": "solarized"}); err == nil {
		t.Fatal("Patch returned nil error for invalid color_scheme")
	}
	if got := store.Public().ColorScheme; got != ColorSchemeLight {
		t.Fatalf("color_scheme = %q after rejected patch, want %q", got, ColorSchemeLight)
	}
}

func TestPatchPreservesUnspecifiedNestedNotificationFields(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.Patch(map[string]any{
		"notification": map[string]any{
			"enabled":         true,
			"always":          true,
			"min_duration_ms": 5000,
			"sound":           true,
		},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := store.Patch(map[string]any{
		"notification": map[string]any{"enabled": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Notification.Enabled {
		t.Fatal("notification.enabled = true, want false")
	}
	if !got.Notification.Always || got.Notification.MinDurationMs != 5000 || !got.Notification.Sound {
		t.Fatalf("unspecified notification fields changed: %#v", got.Notification)
	}
}

func TestPatchIgnoresAuthTokenRegardlessOfValueType(t *testing.T) {
	store := newTestStore(t)
	token := store.AuthToken()

	got, err := store.Patch(map[string]any{
		"auth_token": 123,
		"font_size":  15,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.FontSize != 15 {
		t.Fatalf("font_size = %d, want 15", got.FontSize)
	}
	if store.AuthToken() != token {
		t.Fatal("auth_token changed")
	}
}

func TestKeyBindingsDefaultsToDisabledChord(t *testing.T) {
	got := Defaults().KeyBindings
	if got.Enabled {
		t.Fatal("Defaults().KeyBindings.Enabled = true, want false")
	}
	if got.Prefix != "ctrl+j" || got.NextTab != "n" || got.PrevTab != "p" || got.ToggleSidebar != "j" {
		t.Fatalf("Defaults().KeyBindings = %+v", got)
	}

	store := newTestStore(t)
	stored := store.Public().KeyBindings
	if stored.Enabled || stored.Prefix != "ctrl+j" || stored.NextTab != "n" || stored.PrevTab != "p" || stored.ToggleSidebar != "j" {
		t.Fatalf("first-launch key_bindings = %+v", stored)
	}
}

func TestOlderConfigGainsKeyBindingDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(`{"port":8643,"font_size":16}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	got := store.Public()
	if got.FontSize != 16 {
		t.Fatalf("font_size = %d, want 16", got.FontSize)
	}
	if got.KeyBindings.Enabled {
		t.Fatal("migrated key_bindings.enabled = true, want false")
	}
	if got.KeyBindings.Prefix != "ctrl+j" || got.KeyBindings.NextTab != "n" || got.KeyBindings.PrevTab != "p" || got.KeyBindings.ToggleSidebar != "j" {
		t.Fatalf("migrated key_bindings = %+v", got.KeyBindings)
	}
}

func TestOlderConfigGainsToggleSidebarDefault(t *testing.T) {
	store := storeWithConfig(t, `{"key_bindings":{"enabled":true,"prefix":"ctrl+k","next_tab":"n","prev_tab":"p"}}`)

	got := store.Public().KeyBindings
	if !got.Enabled || got.Prefix != "ctrl+k" || got.NextTab != "n" || got.PrevTab != "p" {
		t.Fatalf("stored key_bindings not preserved: %+v", got)
	}
	if got.ToggleSidebar != "j" {
		t.Fatalf("toggle_sidebar = %q, want the default j", got.ToggleSidebar)
	}
}

func TestPatchRejectsInvalidKeyBindings(t *testing.T) {
	store := newTestStore(t)
	valid := map[string]any{
		"enabled":        true,
		"prefix":         "ctrl+j",
		"next_tab":       "n",
		"prev_tab":       "p",
		"toggle_sidebar": "j",
	}
	if _, err := store.Patch(map[string]any{"key_bindings": valid}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		patch   map[string]any
		wantErr string
	}{
		{name: "prefix without modifier", patch: map[string]any{"prefix": "j"}},
		{name: "equal next and prev", patch: map[string]any{"next_tab": "n", "prev_tab": "n"}, wantErr: "key_bindings.next_tab, prev_tab, toggle_sidebar, and attention must differ"},
		{name: "toggle equal to next", patch: map[string]any{"toggle_sidebar": "n"}, wantErr: "key_bindings.next_tab, prev_tab, toggle_sidebar, and attention must differ"},
		{name: "toggle equal to prev", patch: map[string]any{"toggle_sidebar": "p"}, wantErr: "key_bindings.next_tab, prev_tab, toggle_sidebar, and attention must differ"},
		{name: "escape prefix", patch: map[string]any{"prefix": "escape"}},
		{name: "escape next", patch: map[string]any{"next_tab": "escape"}},
		{name: "escape toggle", patch: map[string]any{"toggle_sidebar": "escape"}},
		{name: "unparsable prefix", patch: map[string]any{"prefix": "Ctrl+J"}},
		{name: "empty prefix", patch: map[string]any{"prefix": ""}},
		{name: "wrong modifier order", patch: map[string]any{"prefix": "shift+ctrl+j"}},
		{name: "reserved meta+n", patch: map[string]any{"prefix": "meta+n"}},
		{name: "reserved meta+1", patch: map[string]any{"prefix": "meta+1"}},
		{name: "reserved meta+c", patch: map[string]any{"prefix": "meta+c"}},
		{name: "reserved meta+v", patch: map[string]any{"prefix": "meta+v"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := map[string]any{
				"enabled":        true,
				"prefix":         "ctrl+j",
				"next_tab":       "n",
				"prev_tab":       "p",
				"toggle_sidebar": "j",
			}
			for k, v := range tt.patch {
				body[k] = v
			}
			_, err := store.Patch(map[string]any{"key_bindings": body})
			if err == nil {
				t.Fatal("Patch returned nil error")
			}
			if tt.wantErr != "" && err.Error() != tt.wantErr {
				t.Fatalf("error = %q, want %q", err.Error(), tt.wantErr)
			}
			got := store.Public().KeyBindings
			if !got.Enabled || got.Prefix != "ctrl+j" || got.NextTab != "n" || got.PrevTab != "p" || got.ToggleSidebar != "j" {
				t.Fatalf("stored key_bindings changed after rejection: %+v", got)
			}
		})
	}
}

func TestPatchKeyBindingsAcceptsValidChord(t *testing.T) {
	store := newTestStore(t)
	got, err := store.Patch(map[string]any{
		"key_bindings": map[string]any{
			"enabled":        true,
			"prefix":         "ctrl+shift+a",
			"next_tab":       "n",
			"prev_tab":       "k",
			"toggle_sidebar": "b",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.KeyBindings.Enabled || got.KeyBindings.Prefix != "ctrl+shift+a" || got.KeyBindings.NextTab != "n" || got.KeyBindings.PrevTab != "k" || got.KeyBindings.ToggleSidebar != "b" {
		t.Fatalf("patched key_bindings = %+v", got.KeyBindings)
	}
}

func TestStateConfigDefaults(t *testing.T) {
	got := Defaults().State
	if !got.Enabled || got.DebounceMs != 120 || got.QuiescenceMs != 1500 || got.BottomLines != 15 || !got.NotifyOnBlocked || got.ManifestDir != "" {
		t.Fatalf("Defaults().State = %+v", got)
	}
	// Screen quiescence cannot tell a finished turn from a thinking pause, so
	// the prompt-return notification stays off until asked for.
	if got.NotifyOnIdle {
		t.Fatalf("Defaults().State.NotifyOnIdle = true, want false")
	}

	store := newTestStore(t)
	stored := store.Public().State
	if !reflect.DeepEqual(stored, got) {
		t.Fatalf("first-launch state = %+v, want %+v", stored, got)
	}
}

func TestNotificationCommandsDefaults(t *testing.T) {
	want := []string{"claude", "codex", "cursor-agent", "agent"}
	if got := Defaults().Notification.Commands; !reflect.DeepEqual(got, want) {
		t.Fatalf("Defaults().Notification.Commands = %v, want %v", got, want)
	}
	if got := newTestStore(t).Public().Notification.Commands; !reflect.DeepEqual(got, want) {
		t.Fatalf("first-launch commands = %v, want %v", got, want)
	}
}

func TestOlderConfigGainsNotificationCommandsDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"notification":{"enabled":true,"always":true,"min_duration_ms":4000,"sound":true}}`
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	got := store.Public().Notification
	if want := []string{"claude", "codex", "cursor-agent", "agent"}; !reflect.DeepEqual(got.Commands, want) {
		t.Fatalf("migrated commands = %v, want %v", got.Commands, want)
	}
	if !got.Always || got.MinDurationMs != 4000 || !got.Sound {
		t.Fatalf("other stored notification values changed: %+v", got)
	}
}

func TestExplicitEmptyNotificationCommandsIsPreserved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(`{"notification":{"commands":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Public().Notification.Commands; len(got) != 0 {
		t.Fatalf("explicit empty commands = %v, want empty", got)
	}
}

func TestPatchNotificationCommands(t *testing.T) {
	store := newTestStore(t)

	got, err := store.Patch(map[string]any{"notification": map[string]any{"commands": []any{" claude ", "make"}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"claude", "make"}; !reflect.DeepEqual(got.Notification.Commands, want) {
		t.Fatalf("commands = %v, want %v", got.Notification.Commands, want)
	}

	got, err = store.Patch(map[string]any{"notification": map[string]any{"commands": []any{}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Notification.Commands) != 0 {
		t.Fatalf("commands = %v, want empty", got.Notification.Commands)
	}
}

func TestPatchRejectsBlankNotificationCommand(t *testing.T) {
	store := newTestStore(t)
	before := store.Public()

	for _, entry := range []string{"", "   "} {
		if _, err := store.Patch(map[string]any{"notification": map[string]any{"commands": []any{"claude", entry}}}); err == nil {
			t.Fatalf("Patch(%q) returned nil error", entry)
		}
		if got := store.Public(); !reflect.DeepEqual(got, before) {
			t.Fatalf("stored config changed after rejection: %+v", got.Notification)
		}
	}
}

// A rejected patch must not write through the stored slice's backing array,
// which encoding/json reuses when the replacement fits in existing capacity.
func TestRejectedCommandsPatchDoesNotAliasStoredSlice(t *testing.T) {
	store := newTestStore(t)
	before := store.Public()

	if _, err := store.Patch(map[string]any{
		"notification": map[string]any{"commands": []any{"", "codex", "cursor-agent", "agent"}},
	}); err == nil {
		t.Fatal("Patch returned nil error")
	}
	if got := store.Public(); !reflect.DeepEqual(got, before) {
		t.Fatalf("stored config changed after rejection: %v, want %v", got.Notification.Commands, before.Notification.Commands)
	}
}

func TestGetDoesNotShareNotificationCommandsBacking(t *testing.T) {
	store := newTestStore(t)
	got := store.Get()
	if len(got.Notification.Commands) == 0 {
		t.Fatal("expected default notification commands")
	}
	got.Notification.Commands[0] = "mutated"
	if store.Get().Notification.Commands[0] == "mutated" {
		t.Fatal("caller mutation leaked into stored config")
	}
}

func TestOlderConfigGainsAgentStateDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(`{"port":8643,"font_size":16,"notification":{"enabled":false,"always":true,"min_duration_ms":4000,"sound":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	got := store.Public()
	if got.FontSize != 16 {
		t.Fatalf("font_size = %d, want 16", got.FontSize)
	}
	if got.Notification.Enabled || !got.Notification.Always || got.Notification.MinDurationMs != 4000 || !got.Notification.Sound {
		t.Fatalf("unrelated notification changed: %+v", got.Notification)
	}
	d := Defaults().State
	if !reflect.DeepEqual(got.State, d) {
		t.Fatalf("migrated state = %+v, want %+v", got.State, d)
	}
}

func TestOlderConfigPreservesExplicitStateFalseAndZero(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"state":{"enabled":false,"notify_on_blocked":false,"quiescence_ms":0}}`
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	got := store.Public().State
	if got.Enabled || got.NotifyOnBlocked {
		t.Fatalf("explicit false not preserved: %+v", got)
	}
	if got.QuiescenceMs != 0 {
		t.Fatalf("explicit zero quiescence = %d, want 0", got.QuiescenceMs)
	}
	if got.DebounceMs != 120 || got.BottomLines != 15 {
		t.Fatalf("missing timing defaults not filled: %+v", got)
	}
}

func TestPatchRejectsInvalidState(t *testing.T) {
	store := newTestStore(t)
	before := store.Public()

	tests := []struct {
		name  string
		patch map[string]any
	}{
		{name: "debounce low", patch: map[string]any{"debounce_ms": 19}},
		{name: "debounce high", patch: map[string]any{"debounce_ms": 5001}},
		{name: "quiescence negative", patch: map[string]any{"quiescence_ms": -1}},
		{name: "quiescence high", patch: map[string]any{"quiescence_ms": 60001}},
		{name: "bottom lines low", patch: map[string]any{"bottom_lines": 0}},
		{name: "bottom lines high", patch: map[string]any{"bottom_lines": 201}},
		{name: "relative manifest dir", patch: map[string]any{"manifest_dir": "manifests"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := map[string]any{
				"enabled":           true,
				"debounce_ms":       120,
				"quiescence_ms":     1500,
				"bottom_lines":      15,
				"notify_on_blocked": true,
				"manifest_dir":      "",
			}
			for k, v := range tt.patch {
				body[k] = v
			}
			if _, err := store.Patch(map[string]any{"state": body}); err == nil {
				t.Fatal("Patch returned nil error")
			}
			if got := store.Public(); !reflect.DeepEqual(got, before) {
				t.Fatalf("stored config changed after rejection: %+v", got)
			}
		})
	}
}

func TestPatchStatePreservesUnspecifiedFields(t *testing.T) {
	store := newTestStore(t)
	abs := t.TempDir()
	if _, err := store.Patch(map[string]any{
		"state": map[string]any{
			"enabled":           true,
			"debounce_ms":       200,
			"quiescence_ms":     0,
			"bottom_lines":      20,
			"notify_on_blocked": false,
			"manifest_dir":      abs,
		},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := store.Patch(map[string]any{"state": map[string]any{"enabled": false}})
	if err != nil {
		t.Fatal(err)
	}
	if got.State.Enabled {
		t.Fatal("state.enabled = true, want false")
	}
	if got.State.DebounceMs != 200 || got.State.QuiescenceMs != 0 || got.State.BottomLines != 20 || got.State.NotifyOnBlocked || got.State.ManifestDir != abs {
		t.Fatalf("unspecified state fields changed: %+v", got.State)
	}
}

func TestShiftEnterNewlineDefaultsToTrue(t *testing.T) {
	if got := Defaults().ShiftEnterNewline; !got {
		t.Fatal("Defaults().ShiftEnterNewline = false, want true")
	}
}

func TestShiftEnterNewlineSurvivesConfigWrittenBeforeTheOption(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(`{"port":8643}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Public().ShiftEnterNewline; !got {
		t.Fatal("config.json written before the option resolved shift_enter_newline to false, want true")
	}
}

func TestShiftEnterNewlineCanBeTurnedOff(t *testing.T) {
	store := newTestStore(t)

	next, err := store.Patch(map[string]any{"shift_enter_newline": false})
	if err != nil {
		t.Fatal(err)
	}
	if next.ShiftEnterNewline {
		t.Fatal("Patch returned ShiftEnterNewline = true, want false")
	}
	if store.Get().ShiftEnterNewline {
		t.Fatal("store kept ShiftEnterNewline = true after patching it off")
	}
}

func TestOlderConfigDefaultsNotifyOnIdleToOff(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"state":{"enabled":true,"notify_on_blocked":false,"bottom_lines":20}}`
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	got := store.Public().State
	if got.NotifyOnIdle {
		t.Fatalf("notify_on_idle = true, want false for a config that never set it")
	}
	if !got.Enabled || got.NotifyOnBlocked || got.BottomLines != 20 {
		t.Fatalf("other stored state values not preserved: %+v", got)
	}
}

func TestConfigPreservesExplicitNotifyOnIdle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"state":{"notify_on_idle":true}}`
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if !store.Public().State.NotifyOnIdle {
		t.Fatal("explicit notify_on_idle=true was not preserved")
	}
}

func TestPatchEnablesNotifyOnIdle(t *testing.T) {
	store := newTestStore(t)
	got, err := store.Patch(map[string]any{"state": map[string]any{"notify_on_idle": true}})
	if err != nil {
		t.Fatal(err)
	}
	if !got.State.NotifyOnIdle {
		t.Fatalf("patched state = %+v", got.State)
	}

	reloaded, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Public().State.NotifyOnIdle {
		t.Fatal("notify_on_idle did not survive a reload")
	}
}

func TestRestoreDefaults(t *testing.T) {
	got := newTestStore(t).Public().Restore

	want := RestoreConfig{
		Enabled: true, Commands: map[string]string{}, MaxSessions: 8, MaxAgeHours: 72,
		ShellTabs: true, MaxShellTabs: 32,
		Trust: map[string]TrustRule{}, TrustDisabled: []string{},
		KeepFlags: DefaultKeepFlags(),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restore = %+v, want %+v", got, want)
	}
}

func TestOlderConfigGainsRestoreDefaults(t *testing.T) {
	store := storeWithConfig(t, `{"port":8643,"font_size":16,"state":{"enabled":false}}`)

	got := store.Public()
	if !reflect.DeepEqual(got.Restore, Defaults().Restore) {
		t.Fatalf("restore = %+v, want defaults %+v", got.Restore, Defaults().Restore)
	}
	if got.FontSize != 16 || got.State.Enabled {
		t.Fatalf("unrelated values changed: font_size=%d state.enabled=%v", got.FontSize, got.State.Enabled)
	}
}

func TestOlderConfigPreservesExplicitRestoreValues(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"enabled":false,"max_age_hours":0}}`)

	got := store.Public().Restore
	if got.Enabled {
		t.Fatal("explicit restore.enabled=false was not preserved")
	}
	// Zero means "no age limit", so it must not be refilled from the default.
	if got.MaxAgeHours != 0 {
		t.Fatalf("max_age_hours = %d, want the explicit 0 preserved", got.MaxAgeHours)
	}
	if got.MaxSessions != 8 {
		t.Fatalf("max_sessions = %d, want the missing key filled with 8", got.MaxSessions)
	}
}

func TestExplicitEmptyResumeCommandIsPreserved(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"commands":{"cursor-agent":""}}}`)

	got := store.Public().Restore.Commands
	command, ok := got["cursor-agent"]
	if !ok {
		t.Fatalf("commands = %v, want a cursor-agent entry", got)
	}
	if command != "" {
		t.Fatalf("cursor-agent = %q, want the empty string preserved", command)
	}
}

func TestPatchRejectsInvalidRestore(t *testing.T) {
	store := newTestStore(t)
	before := store.Public()

	tests := []struct {
		name  string
		patch map[string]any
	}{
		{"max_sessions zero", map[string]any{"restore": map[string]any{"max_sessions": 0}}},
		{"max_sessions too large", map[string]any{"restore": map[string]any{"max_sessions": 33}}},
		{"negative max_age_hours", map[string]any{"restore": map[string]any{"max_age_hours": -1}}},
		{"command with a line feed", map[string]any{"restore": map[string]any{"commands": map[string]any{"claude": "claude --continue\nrm -rf /"}}}},
		{"command with a carriage return", map[string]any{"restore": map[string]any{"commands": map[string]any{"claude": "claude\r"}}}},
		{"command too long", map[string]any{"restore": map[string]any{"commands": map[string]any{"claude": strings.Repeat("a", MaxResumeCommandLen+1)}}}},
		{"blank agent key", map[string]any{"restore": map[string]any{"commands": map[string]any{"  ": "claude --continue"}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := store.Patch(tc.patch); err == nil {
				t.Fatal("Patch accepted an invalid restore config")
			}
			if !reflect.DeepEqual(store.Public().Restore, before.Restore) {
				t.Fatalf("stored restore changed to %+v, want %+v", store.Public().Restore, before.Restore)
			}
		})
	}
}

func TestPatchRestoreEnabled(t *testing.T) {
	store := newTestStore(t)

	got, err := store.Patch(map[string]any{"restore": map[string]any{"enabled": false}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Restore.Enabled {
		t.Fatal("restore.enabled = true after patching it off")
	}
	// The other restore fields must survive a partial patch.
	if got.Restore.MaxSessions != 8 || got.Restore.MaxAgeHours != 72 {
		t.Fatalf("unspecified restore fields changed: %+v", got.Restore)
	}
}

// A config written before shell tab restore existed has neither key, and must
// land on the defaults: shell tabs restored, up to 32 of them.
func TestOlderConfigGainsShellTabRestoreDefaults(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"enabled":true,"max_sessions":4}}`)

	got := store.Public().Restore
	if !got.ShellTabs {
		t.Fatal("restore.shell_tabs = false, want a missing key to mean true")
	}
	if got.MaxShellTabs != 32 {
		t.Fatalf("max_shell_tabs = %d, want a missing key filled with 32", got.MaxShellTabs)
	}
	if got.MaxSessions != 4 {
		t.Fatalf("max_sessions = %d, want the explicit 4 kept", got.MaxSessions)
	}
}

func TestOlderConfigPreservesExplicitShellTabsFalse(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"shell_tabs":false,"max_shell_tabs":0}}`)

	got := store.Public().Restore
	if got.ShellTabs {
		t.Fatal("explicit restore.shell_tabs=false was not preserved")
	}
	if got.MaxShellTabs != 32 {
		t.Fatalf("max_shell_tabs = %d, want 0 filled with the default 32", got.MaxShellTabs)
	}
}

func TestPatchRestoreMaxShellTabsRange(t *testing.T) {
	store := newTestStore(t)
	before := store.Public().Restore

	for _, bad := range []int{0, 65} {
		if _, err := store.Patch(map[string]any{"restore": map[string]any{"max_shell_tabs": bad}}); err == nil {
			t.Fatalf("Patch accepted restore.max_shell_tabs=%d", bad)
		}
		if got := store.Public().Restore; !reflect.DeepEqual(got, before) {
			t.Fatalf("stored restore changed to %+v after a rejected %d, want %+v", got, bad, before)
		}
	}
	for _, ok := range []int{1, 64} {
		got, err := store.Patch(map[string]any{"restore": map[string]any{"max_shell_tabs": ok}})
		if err != nil {
			t.Fatalf("Patch rejected restore.max_shell_tabs=%d: %v", ok, err)
		}
		if got.Restore.MaxShellTabs != ok {
			t.Fatalf("max_shell_tabs = %d, want %d", got.Restore.MaxShellTabs, ok)
		}
	}
}

// The app sends restore.shell_tabs on its own; every other restore key must
// survive that partial patch.
func TestPatchShellTabsKeepsTheOtherRestoreFields(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"enabled":true,"commands":{"claude":"claude --resume"},
		"max_sessions":4,"max_age_hours":0,"max_shell_tabs":10}}`)

	got, err := store.Patch(map[string]any{"restore": map[string]any{"shell_tabs": false}})
	if err != nil {
		t.Fatal(err)
	}
	want := RestoreConfig{
		Enabled: true, Commands: map[string]string{"claude": "claude --resume"},
		MaxSessions: 4, MaxAgeHours: 0, ShellTabs: false, MaxShellTabs: 10,
		Trust: map[string]TrustRule{}, TrustDisabled: []string{},
		KeepFlags: DefaultKeepFlags(),
	}
	if !reflect.DeepEqual(got.Restore, want) {
		t.Fatalf("restore = %+v, want %+v", got.Restore, want)
	}
}

// An older app knows only restore.enabled and patches it on its own; the shell
// tab keys it has never heard of must survive.
func TestPatchRestoreEnabledKeepsTheShellTabKeys(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"shell_tabs":false,"max_shell_tabs":5}}`)

	got, err := store.Patch(map[string]any{"restore": map[string]any{"enabled": false}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Restore.Enabled {
		t.Fatal("restore.enabled = true after patching it off")
	}
	if got.Restore.ShellTabs || got.Restore.MaxShellTabs != 5 {
		t.Fatalf("restore = %+v, want shell_tabs=false and max_shell_tabs=5 kept", got.Restore)
	}
}

func TestPatchAcceptsResumeCommandOverride(t *testing.T) {
	store := newTestStore(t)

	got, err := store.Patch(map[string]any{"restore": map[string]any{"commands": map[string]any{"claude": "claude --resume"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Restore.Commands["claude"] != "claude --resume" {
		t.Fatalf("commands = %v, want the claude override stored", got.Restore.Commands)
	}
}

func TestGetDoesNotShareResumeCommandsBacking(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.Patch(map[string]any{"restore": map[string]any{"commands": map[string]any{"claude": "claude --resume"}}}); err != nil {
		t.Fatal(err)
	}

	store.Get().Restore.Commands["claude"] = "tampered"

	if got := store.Get().Restore.Commands["claude"]; got != "claude --resume" {
		t.Fatalf("stored command = %q, want the caller's write not to reach it", got)
	}
}

// storeWithConfig writes raw config JSON into an isolated HOME and loads it.
func storeWithConfig(t *testing.T, raw string) *Store {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// Tabghostty: add-program-status — program-status「Program status settings」.

func writeTestConfig(t *testing.T, body string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProgramStatusSettingsDefaultToTrue(t *testing.T) {
	d := Defaults().State
	if !d.ProgramStatus || !d.NotifyOnDone {
		t.Fatalf("Defaults().State = %+v, want program_status and notify_on_done true", d)
	}
}

func TestConfigWithoutProgramStatusKeysGetsTrue(t *testing.T) {
	writeTestConfig(t, `{"state":{"enabled":true,"notify_on_blocked":false}}`)
	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	got := store.Public().State
	if !got.ProgramStatus || !got.NotifyOnDone {
		t.Fatalf("state = %+v, want missing program_status and notify_on_done to be true", got)
	}
	if got.NotifyOnBlocked {
		t.Fatalf("state = %+v, explicit notify_on_blocked=false was lost", got)
	}
}

func TestExplicitProgramStatusFalseSurvivesLoadAndPatch(t *testing.T) {
	writeTestConfig(t, `{"state":{"program_status":false,"notify_on_done":false}}`)
	store, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Public().State; got.ProgramStatus || got.NotifyOnDone {
		t.Fatalf("loaded state = %+v, want explicit false kept", got)
	}

	got, err := store.Patch(map[string]any{"state": map[string]any{"debounce_ms": 200}})
	if err != nil {
		t.Fatal(err)
	}
	if got.State.ProgramStatus || got.State.NotifyOnDone {
		t.Fatalf("patched state = %+v, want explicit false kept", got.State)
	}

	reloaded, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Public().State; got.ProgramStatus || got.NotifyOnDone || got.DebounceMs != 200 {
		t.Fatalf("reloaded state = %+v, want explicit false kept after saving", got)
	}
}

func TestPatchProgramStatusSettings(t *testing.T) {
	store := newTestStore(t)
	got, err := store.Patch(map[string]any{"state": map[string]any{"notify_on_done": false}})
	if err != nil {
		t.Fatal(err)
	}
	if got.State.NotifyOnDone || !got.State.ProgramStatus {
		t.Fatalf("state = %+v, want only notify_on_done turned off", got.State)
	}
	got, err = store.Patch(map[string]any{"state": map[string]any{"program_status": false, "notify_on_done": true}})
	if err != nil {
		t.Fatal(err)
	}
	if got.State.ProgramStatus || !got.State.NotifyOnDone {
		t.Fatalf("state = %+v, want program_status off and notify_on_done on", got.State)
	}
}

// Tabghostty: add-precise-agent-resume — agent-resume「User resume trust
// configuration」(design D12, D15).

func TestTrustKeysDefaultToEmpty(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"enabled":true}}`)

	got := store.Public().Restore
	if got.Trust == nil || len(got.Trust) != 0 {
		t.Fatalf("trust = %#v, want an empty non-nil map", got.Trust)
	}
	if got.TrustDisabled == nil || len(got.TrustDisabled) != 0 {
		t.Fatalf("trust_disabled = %#v, want an empty non-nil slice", got.TrustDisabled)
	}
}

func TestTrustKeysAreReadFromTheFile(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{
		"trust":{"nvim":{"command":["nvim","-S","<path>"],"dir":"~/src"}},
		"trust_disabled":["codex"]}}`)

	got := store.Public().Restore
	want := map[string]TrustRule{"nvim": {Command: []string{"nvim", "-S", "<path>"}, Dir: "~/src"}}
	if !reflect.DeepEqual(got.Trust, want) {
		t.Fatalf("trust = %#v, want %#v", got.Trust, want)
	}
	if !reflect.DeepEqual(got.TrustDisabled, []string{"codex"}) {
		t.Fatalf("trust_disabled = %#v, want [codex]", got.TrustDisabled)
	}
}

// A hand-written mistake must not stop the daemon from starting; the rule is
// checked again, and ignored, where the trust rules are built.
func TestInvalidTrustRuleInTheFileDoesNotFailLoad(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"trust":{
		"bad":{"command":["nvim","<name>"]},
		"good":{"command":["nvim","-S","<path>"]}},
		"trust_disabled":[""]}}`)

	got := store.Public().Restore
	if len(got.Trust) != 2 {
		t.Fatalf("trust = %#v, want both rules kept as written", got.Trust)
	}
}

func TestPatchRejectsInvalidTrust(t *testing.T) {
	rule := func(r map[string]any) map[string]any {
		return map[string]any{"restore": map[string]any{"trust": map[string]any{"x": r}}}
	}
	tests := []struct {
		name  string
		patch map[string]any
	}{
		{"blank name", map[string]any{"restore": map[string]any{"trust": map[string]any{"  ": map[string]any{"command": []any{"nvim"}}}}}},
		{"no command", rule(map[string]any{})},
		{"empty command", rule(map[string]any{"command": []any{}})},
		{"blank first word", rule(map[string]any{"command": []any{" ", "-S"}})},
		{"placeholder first word", rule(map[string]any{"command": []any{"<path>", "-S"}})},
		{"first word with a slash", rule(map[string]any{"command": []any{"bin/nvim", "-S"}})},
		{"absolute first word", rule(map[string]any{"command": []any{"/usr/bin/nvim"}})},
		{"unknown placeholder", rule(map[string]any{"command": []any{"nvim", "<name>"}})},
		{"control character", rule(map[string]any{"command": []any{"nvim", "-S\n"}})},
		{"control character in first word", rule(map[string]any{"command": []any{"nv\u0007im"}})},
		{"relative dir", rule(map[string]any{"command": []any{"nvim"}, "dir": "src"})},
		{"bare tilde dir", rule(map[string]any{"command": []any{"nvim"}, "dir": "~"})},
		{"blank trust_disabled", map[string]any{"restore": map[string]any{"trust_disabled": []any{"codex", " "}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)
			before := store.Public().Restore
			if _, err := store.Patch(tc.patch); err == nil {
				t.Fatal("Patch accepted an invalid trust config")
			}
			if got := store.Public().Restore; !reflect.DeepEqual(got, before) {
				t.Fatalf("stored restore changed to %+v, want %+v", got, before)
			}
		})
	}
}

func TestPatchAcceptsTrustRules(t *testing.T) {
	store := newTestStore(t)

	got, err := store.Patch(map[string]any{"restore": map[string]any{
		"trust": map[string]any{
			"nvim":   map[string]any{"command": []any{"nvim", "-S", "<path>"}, "dir": "~/src"},
			"claude": map[string]any{"command": []any{"claude", "--resume", "<uuid>"}, "dir": "/Users/me/work"},
			"tool":   map[string]any{"command": []any{"tool", "--id", "<id>"}},
		},
		"trust_disabled": []any{"codex"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Restore.Trust) != 3 || got.Restore.Trust["nvim"].Dir != "~/src" {
		t.Fatalf("trust = %#v, want the three rules stored", got.Restore.Trust)
	}
	if !reflect.DeepEqual(got.Restore.TrustDisabled, []string{"codex"}) {
		t.Fatalf("trust_disabled = %#v, want [codex]", got.Restore.TrustDisabled)
	}

	// Like restore.commands, a later patch adds or replaces rules by name.
	got, err = store.Patch(map[string]any{"restore": map[string]any{
		"trust": map[string]any{"tool": map[string]any{"command": []any{"tool", "<id>"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Restore.Trust) != 3 || !reflect.DeepEqual(got.Restore.Trust["tool"], TrustRule{Command: []string{"tool", "<id>"}}) {
		t.Fatalf("trust = %#v, want tool replaced and the others kept", got.Restore.Trust)
	}
}

// The app patches restore.enabled on its own; the trust keys it never shows
// must survive.
func TestPatchRestoreEnabledKeepsTheTrustKeys(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"trust":{"nvim":{"command":["nvim","-S","<path>"]}},"trust_disabled":["codex"]}}`)

	got, err := store.Patch(map[string]any{"restore": map[string]any{"enabled": false}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Restore.Trust) != 1 || !reflect.DeepEqual(got.Restore.TrustDisabled, []string{"codex"}) {
		t.Fatalf("restore = %+v, want the trust keys kept", got.Restore)
	}
}

func TestGetDoesNotShareTrustBacking(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"trust":{"nvim":{"command":["nvim","-S","<path>"]}},"trust_disabled":["codex"]}}`)

	cfg := store.Get()
	cfg.Restore.Trust["nvim"].Command[0] = "tampered"
	cfg.Restore.Trust["other"] = TrustRule{Command: []string{"x"}}
	cfg.Restore.TrustDisabled[0] = "tampered"

	got := store.Get().Restore
	if got.Trust["nvim"].Command[0] != "nvim" || len(got.Trust) != 1 {
		t.Fatalf("trust = %#v, want the caller's writes not to reach it", got.Trust)
	}
	if got.TrustDisabled[0] != "codex" {
		t.Fatalf("trust_disabled = %#v, want the caller's write not to reach it", got.TrustDisabled)
	}
}

func TestValidateTrustRule(t *testing.T) {
	if err := ValidateTrustRule("nvim", TrustRule{Command: []string{"nvim", "-S", "<path>"}, Dir: "~/src"}); err != nil {
		t.Fatalf("valid rule rejected: %v", err)
	}
	if err := ValidateTrustRule("x", TrustRule{Command: []string{"nvim", "<name>"}}); err == nil {
		t.Fatal("rule with <name> accepted")
	}
}

// Tabghostty: add-attention-switcher — keyboard-shortcuts「Key binding notation and validation」.

func TestAttentionKeyDefaultsToA(t *testing.T) {
	if got := Defaults().KeyBindings.Attention; got != "a" {
		t.Fatalf("Defaults().KeyBindings.Attention = %q, want a", got)
	}
	store := newTestStore(t)
	if got := store.Public().KeyBindings.Attention; got != "a" {
		t.Fatalf("first-launch key_bindings.attention = %q, want a", got)
	}
}

func TestLoadFillsTheAttentionKey(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "no key_bindings", raw: `{"port":8643}`, want: "a"},
		{name: "key_bindings without attention", raw: `{"key_bindings":{"enabled":true,"prefix":"ctrl+j","next_tab":"n","prev_tab":"p","toggle_sidebar":"j"}}`, want: "a"},
		{name: "empty attention", raw: `{"key_bindings":{"attention":""}}`, want: "a"},
		{name: "explicit attention", raw: `{"key_bindings":{"attention":"b"}}`, want: "b"},
		{name: "toggle_sidebar already a", raw: `{"key_bindings":{"enabled":true,"prefix":"ctrl+j","next_tab":"n","prev_tab":"p","toggle_sidebar":"a"}}`, want: ""},
		{name: "next_tab already a", raw: `{"key_bindings":{"next_tab":"a"}}`, want: ""},
		{name: "prev_tab already a", raw: `{"key_bindings":{"prev_tab":"a"}}`, want: ""},
		{name: "attention equal to next_tab", raw: `{"key_bindings":{"attention":"n"}}`, want: "a"},
		{name: "attention equal to toggle_sidebar a", raw: `{"key_bindings":{"toggle_sidebar":"a","attention":"a"}}`, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := storeWithConfig(t, tt.raw)
			if got := store.Public().KeyBindings.Attention; got != tt.want {
				t.Fatalf("key_bindings.attention = %q, want %q", got, tt.want)
			}
			// The filled configuration stays valid, so unrelated changes still save.
			if _, err := store.Patch(map[string]any{"sidebar_width": 300}); err != nil {
				t.Fatalf("Patch unrelated field: %v", err)
			}
		})
	}
}

func TestPatchAttentionKey(t *testing.T) {
	bindings := func(overrides map[string]any) map[string]any {
		body := map[string]any{
			"enabled":        true,
			"prefix":         "ctrl+j",
			"next_tab":       "n",
			"prev_tab":       "p",
			"toggle_sidebar": "j",
			"attention":      "a",
		}
		for k, v := range overrides {
			body[k] = v
		}
		return body
	}

	t.Run("accepts a new key", func(t *testing.T) {
		store := newTestStore(t)
		got, err := store.Patch(map[string]any{"key_bindings": bindings(map[string]any{"attention": "b"})})
		if err != nil {
			t.Fatal(err)
		}
		if got.KeyBindings.Attention != "b" || store.Public().KeyBindings.Attention != "b" {
			t.Fatalf("key_bindings.attention = %q, want b", got.KeyBindings.Attention)
		}
	})

	t.Run("empty returns to a when a is free", func(t *testing.T) {
		store := newTestStore(t)
		if _, err := store.Patch(map[string]any{"key_bindings": bindings(map[string]any{"attention": "b"})}); err != nil {
			t.Fatal(err)
		}
		got, err := store.Patch(map[string]any{"key_bindings": bindings(map[string]any{"attention": ""})})
		if err != nil {
			t.Fatal(err)
		}
		if got.KeyBindings.Attention != "a" {
			t.Fatalf("key_bindings.attention = %q, want a", got.KeyBindings.Attention)
		}
	})

	t.Run("empty stays empty when a is taken", func(t *testing.T) {
		store := newTestStore(t)
		got, err := store.Patch(map[string]any{"key_bindings": bindings(map[string]any{"toggle_sidebar": "a", "attention": ""})})
		if err != nil {
			t.Fatal(err)
		}
		if got.KeyBindings.Attention != "" || got.KeyBindings.ToggleSidebar != "a" {
			t.Fatalf("key_bindings = %+v, want toggle_sidebar a and no attention key", got.KeyBindings)
		}
	})

	t.Run("patch without attention keeps the current value", func(t *testing.T) {
		store := newTestStore(t)
		if _, err := store.Patch(map[string]any{"key_bindings": bindings(map[string]any{"attention": "b"})}); err != nil {
			t.Fatal(err)
		}
		older := bindings(map[string]any{"prev_tab": "k"})
		delete(older, "attention")
		got, err := store.Patch(map[string]any{"key_bindings": older})
		if err != nil {
			t.Fatal(err)
		}
		if got.KeyBindings.Attention != "b" || got.KeyBindings.PrevTab != "k" {
			t.Fatalf("key_bindings = %+v, want attention b kept and prev_tab k", got.KeyBindings)
		}
	})

	rejected := []struct {
		name    string
		patch   map[string]any
		wantErr string
	}{
		{name: "equal to next_tab", patch: map[string]any{"attention": "n"}, wantErr: "key_bindings.next_tab, prev_tab, toggle_sidebar, and attention must differ"},
		{name: "equal to prev_tab", patch: map[string]any{"attention": "p"}, wantErr: "key_bindings.next_tab, prev_tab, toggle_sidebar, and attention must differ"},
		{name: "equal to toggle_sidebar", patch: map[string]any{"attention": "j"}, wantErr: "key_bindings.next_tab, prev_tab, toggle_sidebar, and attention must differ"},
		{name: "toggle_sidebar onto attention", patch: map[string]any{"toggle_sidebar": "a"}, wantErr: "key_bindings.next_tab, prev_tab, toggle_sidebar, and attention must differ"},
		{name: "unparsable", patch: map[string]any{"attention": "Ctrl+A"}, wantErr: "key_bindings.attention is invalid"},
		{name: "wrong modifier order", patch: map[string]any{"attention": "shift+ctrl+a"}, wantErr: "key_bindings.attention is invalid"},
		{name: "escape", patch: map[string]any{"attention": "escape"}, wantErr: "key_bindings must not use escape"},
	}
	for _, tt := range rejected {
		t.Run("rejects "+tt.name, func(t *testing.T) {
			store := newTestStore(t)
			_, err := store.Patch(map[string]any{"key_bindings": bindings(tt.patch)})
			if err == nil {
				t.Fatal("Patch returned nil error")
			}
			if err.Error() != tt.wantErr {
				t.Fatalf("error = %q, want %q", err.Error(), tt.wantErr)
			}
			if got := store.Public().KeyBindings; got.Attention != "a" || got.ToggleSidebar != "j" || got.NextTab != "n" {
				t.Fatalf("stored key_bindings changed after rejection: %+v", got)
			}
		})
	}
}

// Tabghostty: add-automation-cli — automation-cli「Automation setting」(design D10).

func TestAutomationEnabledDefaultsToTrue(t *testing.T) {
	if !Defaults().Automation.Enabled {
		t.Fatal("Defaults().Automation.Enabled = false, want true")
	}
	if !newTestStore(t).Public().Automation.Enabled {
		t.Fatal("new config has automation.enabled = false, want true")
	}
}

func TestConfigWithoutAutomationKeyGetsTrue(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"enabled":false}}`)
	if !store.Public().Automation.Enabled {
		t.Fatal("automation.enabled = false for a config file without the key, want true")
	}
}

func TestExplicitAutomationFalseSurvivesLoadAndPatch(t *testing.T) {
	store := storeWithConfig(t, `{"automation":{"enabled":false}}`)
	if store.Public().Automation.Enabled {
		t.Fatal("explicit automation.enabled=false was not preserved on load")
	}
	got, err := store.Patch(map[string]any{"font_size": 15})
	if err != nil {
		t.Fatal(err)
	}
	if got.Automation.Enabled {
		t.Fatal("automation.enabled = true after patching another key")
	}
	reloaded, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Public(); got.Automation.Enabled || got.FontSize != 15 {
		t.Fatalf("reloaded config = automation %+v font_size %d, want false kept after saving", got.Automation, got.FontSize)
	}
}

func TestPatchAutomationEnabled(t *testing.T) {
	store := newTestStore(t)
	got, err := store.Patch(map[string]any{"automation": map[string]any{"enabled": false}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Automation.Enabled || store.Get().Automation.Enabled {
		t.Fatal("automation.enabled = true after patching it off")
	}
	got, err = store.Patch(map[string]any{"automation": map[string]any{"enabled": true}})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Automation.Enabled {
		t.Fatal("automation.enabled = false after patching it back on")
	}
}

func TestPatchRejectsNonBooleanAutomationEnabled(t *testing.T) {
	store := storeWithConfig(t, `{"automation":{"enabled":false}}`)
	for _, value := range []any{"x", 1, map[string]any{}} {
		if _, err := store.Patch(map[string]any{"automation": map[string]any{"enabled": value}}); err == nil {
			t.Fatalf("Patch(automation.enabled=%#v) succeeded, want an error", value)
		}
	}
	if store.Get().Automation.Enabled {
		t.Fatal("a rejected patch changed automation.enabled")
	}
}

func TestPublicConfigCarriesAutomationEnabled(t *testing.T) {
	store := newTestStore(t)
	raw, err := json.Marshal(store.Public())
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	automation, ok := decoded["automation"].(map[string]any)
	if !ok || automation["enabled"] != true {
		t.Fatalf("public config automation = %#v, want {\"enabled\": true}", decoded["automation"])
	}
}

// Tabghostty: add-undo-close-tab — undo-close-tab「Undo close grace period
// setting」(design D10).

func TestUndoCloseGraceSecondsDefaultsToTen(t *testing.T) {
	if got := Defaults().UndoClose.GraceSeconds; got != 10 {
		t.Fatalf("Defaults().UndoClose.GraceSeconds = %d, want 10", got)
	}
	if got := newTestStore(t).Public().UndoClose.GraceSeconds; got != 10 {
		t.Fatalf("new config has undo_close.grace_seconds = %d, want 10", got)
	}
	store := storeWithConfig(t, `{"port":8643,"restore":{"enabled":false}}`)
	if got := store.Public().UndoClose.GraceSeconds; got != 10 {
		t.Fatalf("config file without undo_close has grace_seconds = %d, want 10", got)
	}
}

func TestExplicitZeroUndoCloseGraceSurvivesLoadAndPatch(t *testing.T) {
	store := storeWithConfig(t, `{"undo_close":{"grace_seconds":0}}`)
	if got := store.Public().UndoClose.GraceSeconds; got != 0 {
		t.Fatalf("explicit grace_seconds=0 loaded as %d", got)
	}
	got, err := store.Patch(map[string]any{"font_size": 15})
	if err != nil {
		t.Fatal(err)
	}
	if got.UndoClose.GraceSeconds != 0 {
		t.Fatalf("grace_seconds = %d after patching another key, want 0", got.UndoClose.GraceSeconds)
	}
	reloaded, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Public(); got.UndoClose.GraceSeconds != 0 || got.FontSize != 15 {
		t.Fatalf("reloaded config = grace_seconds %d font_size %d, want 0 kept after saving", got.UndoClose.GraceSeconds, got.FontSize)
	}
}

func TestOutOfRangeUndoCloseGraceInFileIsClamped(t *testing.T) {
	for _, tt := range []struct {
		raw  string
		want int
	}{
		{`{"undo_close":{"grace_seconds":-1}}`, 0},
		{`{"undo_close":{"grace_seconds":301}}`, 300},
		{`{"undo_close":{"grace_seconds":300}}`, 300},
	} {
		store := storeWithConfig(t, tt.raw)
		if got := store.Public().UndoClose.GraceSeconds; got != tt.want {
			t.Fatalf("%s loaded as grace_seconds %d, want %d", tt.raw, got, tt.want)
		}
		// A clamped value must not make an unrelated patch fail validation.
		if _, err := store.Patch(map[string]any{"font_size": 15}); err != nil {
			t.Fatalf("%s: unrelated patch failed: %v", tt.raw, err)
		}
	}
}

func TestPatchUndoCloseGraceSeconds(t *testing.T) {
	store := newTestStore(t)
	for _, value := range []int{0, 300, 25} {
		got, err := store.Patch(map[string]any{"undo_close": map[string]any{"grace_seconds": value}})
		if err != nil {
			t.Fatalf("Patch(grace_seconds=%d): %v", value, err)
		}
		if got.UndoClose.GraceSeconds != value || store.Get().UndoClose.GraceSeconds != value {
			t.Fatalf("grace_seconds = %d, want %d", got.UndoClose.GraceSeconds, value)
		}
	}
}

func TestPatchRejectsOutOfRangeUndoCloseGrace(t *testing.T) {
	store := newTestStore(t)
	const wantErr = "undo_close.grace_seconds must be between 0 and 300"
	for _, value := range []int{301, -1} {
		_, err := store.Patch(map[string]any{"undo_close": map[string]any{"grace_seconds": value}})
		if err == nil {
			t.Fatalf("Patch(grace_seconds=%d) succeeded, want an error", value)
		}
		if err.Error() != wantErr {
			t.Fatalf("Patch(grace_seconds=%d) error = %q, want %q", value, err.Error(), wantErr)
		}
		if got := store.Get().UndoClose.GraceSeconds; got != 10 {
			t.Fatalf("a rejected patch changed grace_seconds to %d", got)
		}
	}
}

// Tabghostty: resume-keep-flags — agent-resume「Resume flag configuration」
// (design D5, assumption A13).

func TestKeepFlagsDefaults(t *testing.T) {
	want := []string{"--model <value>", "--permission-mode <value>", "--add-dir <value>"}
	if got := DefaultKeepFlags(); !reflect.DeepEqual(got, want) {
		t.Fatalf("DefaultKeepFlags() = %q, want %q", got, want)
	}
	if got := Defaults().Restore.KeepFlags; !reflect.DeepEqual(got, want) {
		t.Fatalf("Defaults().Restore.KeepFlags = %q, want %q", got, want)
	}
	if got := newTestStore(t).Public().Restore.KeepFlags; !reflect.DeepEqual(got, want) {
		t.Fatalf("new config keep_flags = %q, want %q", got, want)
	}
}

func TestKeepFlagsAbsentOrNullGetsDefaults(t *testing.T) {
	for name, raw := range map[string]string{
		"absent": `{"restore":{"enabled":true}}`,
		"null":   `{"restore":{"keep_flags":null}}`,
	} {
		t.Run(name, func(t *testing.T) {
			got := storeWithConfig(t, raw).Public().Restore.KeepFlags
			if !reflect.DeepEqual(got, DefaultKeepFlags()) {
				t.Fatalf("keep_flags = %q, want the defaults", got)
			}
		})
	}
}

func TestExplicitEmptyKeepFlagsIsPreserved(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"keep_flags":[]}}`)
	got := store.Public().Restore.KeepFlags
	if got == nil || len(got) != 0 {
		t.Fatalf("keep_flags = %#v, want an empty non-nil slice", got)
	}
	// A patch of another key must not refill it.
	patched, err := store.Patch(map[string]any{"restore": map[string]any{"enabled": false}})
	if err != nil {
		t.Fatal(err)
	}
	if patched.Restore.KeepFlags == nil || len(patched.Restore.KeepFlags) != 0 {
		t.Fatalf("keep_flags after patch = %#v, want it still empty", patched.Restore.KeepFlags)
	}
	reloaded, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Public().Restore.KeepFlags; got == nil || len(got) != 0 {
		t.Fatalf("keep_flags after reload = %#v, want it still empty", got)
	}
}

func TestPatchRejectsInvalidKeepFlags(t *testing.T) {
	store := newTestStore(t)
	before := store.Public()

	tests := []struct {
		name    string
		entries []any
	}{
		{"resume", []any{"--resume <value>"}},
		{"continue", []any{"--continue"}},
		{"print", []any{"--print"}},
		{"session id", []any{"--session-id <value>"}},
		{"short form", []any{"-m <value>"}},
		{"other placeholder", []any{"--model <id>"}},
		{"upper case", []any{"--Model"}},
		{"name of 65 characters", []any{"--" + strings.Repeat("a", 63)}},
		{"same name twice", []any{"--model <value>", "--model"}},
		{"blank", []any{""}},
		{"no dashes", []any{"model <value>"}},
		{"trailing space", []any{"--model "}},
		{"value with an equals sign", []any{"--model=<value>"}},
		{"leading dash after the dashes", []any{"---model"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := store.Patch(map[string]any{"restore": map[string]any{"keep_flags": tc.entries}}); err == nil {
				t.Fatalf("Patch accepted keep_flags %q", tc.entries)
			}
			if !reflect.DeepEqual(store.Public().Restore, before.Restore) {
				t.Fatalf("stored restore changed to %+v, want %+v", store.Public().Restore, before.Restore)
			}
		})
	}
}

func TestPatchAcceptsValidKeepFlags(t *testing.T) {
	store := newTestStore(t)
	entries := []string{"--model <value>", "--dangerously-skip-permissions", "--add-dir <value>", "--" + strings.Repeat("a", 62), "--x1-2"}
	got, err := store.Patch(map[string]any{"restore": map[string]any{"keep_flags": entries}})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if !reflect.DeepEqual(got.Restore.KeepFlags, entries) {
		t.Fatalf("keep_flags = %q, want %q", got.Restore.KeepFlags, entries)
	}
	got, err = store.Patch(map[string]any{"restore": map[string]any{"keep_flags": []any{}}})
	if err != nil {
		t.Fatalf("Patch with []: %v", err)
	}
	if got.Restore.KeepFlags == nil || len(got.Restore.KeepFlags) != 0 {
		t.Fatalf("keep_flags = %#v, want an empty non-nil slice", got.Restore.KeepFlags)
	}
	got, err = store.Patch(map[string]any{"restore": map[string]any{"keep_flags": nil}})
	if err != nil {
		t.Fatalf("Patch with null: %v", err)
	}
	if !reflect.DeepEqual(got.Restore.KeepFlags, DefaultKeepFlags()) {
		t.Fatalf("keep_flags = %q, want null to bring back the defaults", got.Restore.KeepFlags)
	}
}

func TestLoadKeepsInvalidKeepFlagsInTheFile(t *testing.T) {
	// Loading never validates: the daemon starts, and the resume package
	// logs and drops the invalid entry (resume.ParseAllow).
	store := storeWithConfig(t, `{"restore":{"keep_flags":["--model <value>","--continue"]}}`)
	got := store.Public().Restore.KeepFlags
	if !reflect.DeepEqual(got, []string{"--model <value>", "--continue"}) {
		t.Fatalf("keep_flags = %q, want the file's entries", got)
	}
}

func TestGetDoesNotShareKeepFlagsBacking(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"keep_flags":["--model <value>"]}}`)

	cfg := store.Get()
	cfg.Restore.KeepFlags[0] = "tampered"

	if got := store.Get().Restore.KeepFlags; !reflect.DeepEqual(got, []string{"--model <value>"}) {
		t.Fatalf("keep_flags = %q, want the caller's write not to reach it", got)
	}
	// The defaults handed out must not share storage either.
	d := DefaultKeepFlags()
	d[0] = "tampered"
	if got := DefaultKeepFlags()[0]; got != "--model <value>" {
		t.Fatalf("DefaultKeepFlags()[0] = %q after a caller's write", got)
	}
}

func TestParseKeepFlag(t *testing.T) {
	tests := []struct {
		entry      string
		name       string
		takesValue bool
		ok         bool
	}{
		{"--model <value>", "--model", true, true},
		{"--dangerously-skip-permissions", "--dangerously-skip-permissions", false, true},
		{"--0", "--0", false, true},
		{"--" + strings.Repeat("a", 62), "--" + strings.Repeat("a", 62), false, true},
		{"--" + strings.Repeat("a", 63), "", false, false},
		{"--resume", "", false, false},
		{"--session-id <value>", "", false, false},
		{"--", "", false, false},
		{"--model  <value>", "", false, false},
		{"--model <value> <value>", "", false, false},
		{"--mo_del", "", false, false},
		{"--modèle", "", false, false},
	}
	for _, tc := range tests {
		name, takesValue, err := ParseKeepFlag(tc.entry)
		if (err == nil) != tc.ok || name != tc.name || takesValue != tc.takesValue {
			t.Errorf("ParseKeepFlag(%q) = %q, %v, %v; want %q, %v, ok=%v", tc.entry, name, takesValue, err, tc.name, tc.takesValue, tc.ok)
		}
	}
}

// Tabghostty: restore-scrollback — restore.scrollback is off by default and a
// configuration without the key means off (spec session-restore「Scrollback
// restore is off by default」, design D7, D8).

func TestRestoreScrollbackDefaultsToFalse(t *testing.T) {
	if Defaults().Restore.Scrollback {
		t.Fatal("Defaults().Restore.Scrollback = true, want false")
	}
	if newTestStore(t).Public().Restore.Scrollback {
		t.Fatal("a new configuration has restore.scrollback = true, want false")
	}
}

func TestOlderConfigRestoreScrollbackIsFalse(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"enabled":true,"shell_tabs":true}}`)

	if store.Public().Restore.Scrollback {
		t.Fatal("restore.scrollback = true for a configuration without the key, want false")
	}
}

func TestExplicitRestoreScrollbackIsKept(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"scrollback":true}}`)

	got := store.Public().Restore
	if !got.Scrollback {
		t.Fatal("explicit restore.scrollback=true was not kept")
	}
	if !got.Enabled || !got.ShellTabs || got.MaxSessions != 8 {
		t.Fatalf("restore = %+v, want the other keys at their defaults", got)
	}
}

func TestPatchRejectsANonBooleanRestoreScrollback(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"scrollback":true}}`)
	before := store.Public().Restore

	for _, bad := range []any{"yes", 1, nil} {
		if _, err := store.Patch(map[string]any{"restore": map[string]any{"scrollback": bad}}); err == nil && bad != nil {
			t.Fatalf("Patch accepted restore.scrollback=%#v", bad)
		}
		if got := store.Public().Restore; !reflect.DeepEqual(got, before) {
			t.Fatalf("stored restore changed to %+v after restore.scrollback=%#v, want %+v", got, bad, before)
		}
	}
}

// The app sends restore.scrollback on its own; every other restore key must
// survive that partial patch.
func TestPatchRestoreScrollbackKeepsTheOtherRestoreFields(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"enabled":false,"commands":{"claude":"claude --resume"},
		"max_sessions":4,"max_age_hours":0,"shell_tabs":false,"max_shell_tabs":10}}`)

	got, err := store.Patch(map[string]any{"restore": map[string]any{"scrollback": true}})
	if err != nil {
		t.Fatal(err)
	}
	want := RestoreConfig{
		Enabled: false, Commands: map[string]string{"claude": "claude --resume"},
		MaxSessions: 4, MaxAgeHours: 0, ShellTabs: false, MaxShellTabs: 10, Scrollback: true,
		Trust: map[string]TrustRule{}, TrustDisabled: []string{},
		KeepFlags: DefaultKeepFlags(),
	}
	if !reflect.DeepEqual(got.Restore, want) {
		t.Fatalf("restore = %+v, want %+v", got.Restore, want)
	}
	if reloaded := store.Public().Restore; !reflect.DeepEqual(reloaded, want) {
		t.Fatalf("stored restore = %+v, want %+v", reloaded, want)
	}
}

// An older app knows only restore.enabled and patches it on its own;
// restore.scrollback, which it has never heard of, must survive.
func TestPatchRestoreEnabledKeepsRestoreScrollback(t *testing.T) {
	store := storeWithConfig(t, `{"restore":{"scrollback":true}}`)

	got, err := store.Patch(map[string]any{"restore": map[string]any{"enabled": false}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Restore.Enabled || !got.Restore.Scrollback {
		t.Fatalf("restore = %+v, want enabled=false and scrollback=true kept", got.Restore)
	}
}
