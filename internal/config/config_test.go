package config

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDefaultsAndRoundTrip(t *testing.T) {
	s, err := Parse([]byte(`{}`))
	if err != nil || !reflect.DeepEqual(s, Settings{}) {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	if s.Terminal.ScrollbackLines() != DefaultScrollback || s.Agents.AgentCommand() != "claude" {
		t.Fatal("defaults")
	}
	s.Agents.Worktree, s.Agents.Command, s.Terminal.Scrollback, s.Editor.SpacesForTab = true, "codex", 500, true
	s.LanguageExtensions = map[string]string{".foo": "python", ".txt": "plain"}
	s.LanguageServerChoices = map[string]string{"python": "pyright-langserver"}
	s.Keymap = Keymap{Preset: "intellij", Bindings: map[string][]string{"review.changes": {"cmd+d"}, "edit.addNext": {}}}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(b)
	if err != nil || !reflect.DeepEqual(got, s) {
		t.Fatalf("round trip %+v %v", got, err)
	}
}

func TestBadFileIsAnErrorWithDefaults(t *testing.T) {
	s, err := Parse([]byte(`{"agents": {"worktree": "yes"}}`))
	if err == nil || !reflect.DeepEqual(s, Settings{}) {
		t.Fatalf("bad file: %+v %v", s, err)
	}
}

func TestTerminalFontRoundTrip(t *testing.T) {
	s := Settings{Terminal: Terminal{Font: "Hack", FontSize: 13.5, LineSpacing: 1.2}}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(b)
	if err != nil || !reflect.DeepEqual(got, s) {
		t.Fatalf("round trip %+v %v", got, err)
	}
}

func TestTerminalPointsAndSpacing(t *testing.T) {
	for _, tc := range []struct {
		t       Terminal
		pt, gap float64
	}{
		{Terminal{}, 0, 1},
		{Terminal{FontSize: 13, LineSpacing: 1.3}, 13, 1.3},
		{Terminal{FontSize: 4, LineSpacing: 0.5}, MinFontSize, 1},
		{Terminal{FontSize: 99, LineSpacing: 9}, MaxFontSize, MaxLineSpacing},
		{Terminal{FontSize: -1, LineSpacing: -1}, 0, 1},
	} {
		if pt, gap := tc.t.Points(), tc.t.Spacing(); pt != tc.pt || gap != tc.gap {
			t.Errorf("%+v: %v pt, spacing %v; want %v, %v", tc.t, pt, gap, tc.pt, tc.gap)
		}
	}
}

func TestEditorFilesAndTerminalRoundTrip(t *testing.T) {
	s := Settings{
		Appearance: Appearance{Mode: ModeLight},
		Editor: Editor{TabWidth: 8, HideLineNumbers: true, NoLineHighlight: true, Cursor: CursorBlock, SteadyCursor: true,
			TrimTrailingWhitespace: true, FinalNewline: true, AutoSave: AutoSaveFocus},
		Terminal: Terminal{Cursor: CursorUnderline, SteadyCursor: true, Bell: BellVisual, StartIn: StartHome},
		Files:    Files{Hide: []string{"*.log", "build/out"}, HideIgnored: true, NoGitColors: true, Icons: "plain", NoFollow: true, NoJoinFolders: true},
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(b)
	if err != nil || !reflect.DeepEqual(got, s) {
		t.Fatalf("round trip %+v %v", got, err)
	}
}

func TestTabs(t *testing.T) {
	for in, want := range map[int]int{0: 4, 1: 1, 2: 2, 8: 8, 16: 16, 17: 4, -3: 4} {
		if got := (Editor{TabWidth: in}).Tabs(); got != want {
			t.Errorf("Tabs(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestFormatsOnSaveByLanguageThenSetting(t *testing.T) {
	t.Parallel()
	e := Editor{}
	if e.FormatsOnSave("go") {
		t.Fatal("formats by default")
	}
	e.FormatOnSave = true
	if !e.FormatsOnSave("go") || !e.FormatsOnSave("python") {
		t.Fatal("the setting formats every language")
	}
	e.FormatOnSaveLanguages = map[string]bool{"python": false}
	if !e.FormatsOnSave("go") || e.FormatsOnSave("python") {
		t.Fatal("a language's own choice wins over the setting")
	}
	e = Editor{FormatOnSaveLanguages: map[string]bool{"go": true}}
	if !e.FormatsOnSave("go") || e.FormatsOnSave("rust") {
		t.Fatal("a language can be on alone")
	}
}

// TestTranslucencyLevel: the chosen level, as written or in any case; the
// old switch reads as the strongest only while no level is chosen.
func TestTranslucencyLevel(t *testing.T) {
	for _, tc := range []struct {
		a    Appearance
		want string
	}{
		{Appearance{}, ""},
		{Appearance{Translucent: true}, TranslucencyStrong},
		{Appearance{Translucency: TranslucencySubtle}, TranslucencySubtle},
		{Appearance{Translucency: " Medium "}, TranslucencyMedium},
		{Appearance{Translucent: true, Translucency: TranslucencyFaint}, TranslucencyFaint},
	} {
		if got := tc.a.TranslucencyLevel(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.a, got, tc.want)
		}
	}
}
