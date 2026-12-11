package app

import (
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/config"
)

// toggleTranslucent opens Settings and sets Translucency to Strong.
func toggleTranslucent(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	openAppearance(t, d)
	pressGlassAt(t, d, 1)
}

// A setting changed in Penne lands on the file as it is now: what was
// written in it by hand since Penne read it stays, and Penne takes it too.
func TestSettingChangeKeepsTheFileEditedMeanwhile(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	writeSettings(t, path, `{"editor": {"tabWidth": 8, "softWrap": true}}`)
	d, _ := editing(t, "long.txt", settingsAt(path))
	if s := d.State(); s.settings.cfg.Editor.TabWidth != 8 {
		t.Fatalf("not loaded: %+v", s.settings.cfg.Editor)
	}
	writeSettings(t, path, `{"editor": {"tabWidth": 8, "softWrap": true}, "agents": {"command": "codex"}}`)
	toggleTranslucent(t, d)
	c, err := loadSettingsForTest(path)
	if err != nil || c.Appearance.Translucency != config.TranslucencyStrong || c.Editor.TabWidth != 8 || !c.Editor.SoftWrap || c.Agents.Command != "codex" {
		t.Fatalf("file %s (%v)", readFile(t, "", path), err)
	}
	if got := d.State().settings.cfg; got.Agents.Command != "codex" || got.Appearance.Translucency != config.TranslucencyStrong {
		t.Fatalf("Penne's settings %+v", got)
	}
}

func TestSettingsPathIsResolvedOnce(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	dir := withState(t)
	path := freshSettings(t)
	otherDir := t.TempDir()
	var calls atomic.Int32
	pathOption := func(d *deps) {
		d.configPath = func() (string, error) {
			switch calls.Add(1) {
			case 1:
				return path, nil
			case 2:
				return filepath.Join(otherDir, "load.json"), nil
			default:
				return filepath.Join(otherDir, "save.json"), nil
			}
		}
	}
	writeSettings(t, path, `{"appearance":{"theme":"gruvbox"}}`)
	d := launch(t, root, stateAt(dir), pathOption)
	if got := calls.Load(); got != 1 {
		t.Fatalf("settings path resolved %d times during launch, want 1", got)
	}
	if d.State().settings.cfg.Appearance.Theme != "gruvbox" {
		t.Fatalf("loaded settings from the wrong path: %+v", d.State().settings.cfg.Appearance)
	}
	toggleTranslucent(t, d)
	if got := calls.Load(); got != 1 {
		t.Fatalf("settings path resolved %d times after save, want 1", got)
	}
	if c, err := loadSettingsForTest(path); err != nil || c.Appearance.Translucency != config.TranslucencyStrong {
		t.Fatalf("save missed the resolved path: %+v", c.Appearance)
	}
}

// A file with comments, keys Penne does not know and a layout of its
// own is edited in place: a change adds its key (and its object), a reset
// removes it, and nothing else in the file moves.
func TestSettingsFileWithCommentsKeepsThemWhenSaved(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	src := "{\n\t// wide tabs\n\t\"editor\": {\"tabWidth\": 8}, // mine\n\t\"future\": {\"key\": [1, 2]},\n}\n"
	writeSettings(t, path, src)
	d, _ := editing(t, "long.txt", settingsAt(path))
	s := d.State()
	if s.settings.cfg.Editor.TabWidth != 8 || s.settings.fileErr != "" {
		t.Fatalf("not loaded: %+v %q", s.settings.cfg.Editor, s.settings.fileErr)
	}
	toggleTranslucent(t, d)
	want := "{\n\t// wide tabs\n\t\"editor\": {\"tabWidth\": 8}, // mine\n\t\"future\": {\"key\": [1, 2]},\n\t\"appearance\": {\n\t\t\"translucency\": \"strong\"\n\t},\n}\n"
	if got := readFile(t, "", path); got != want {
		t.Fatalf("file:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(frameText(d.Frame()), "Not saved") {
		t.Fatal("the page says Not saved")
	}
	clickText(t, d, "↺", treeCols, 0, flatte.MouseLeft, 1) // the switch's reset
	d.Settle()
	if got := readFile(t, "", path); got != src {
		t.Fatalf("after the reset:\n%s", got)
	}
	if s.settings.cfg.Appearance.Translucency != "" {
		t.Fatal("still translucent")
	}
}

// A file that does not parse is never written over: the change is kept
// in memory, and once the file is fixed it is read again, the change
// still on top, and the next change saves both.
func TestUnparsableSettingsFileIsNotWrittenOver(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	bad := "{\"editor\": {\"tabWidth\": 8\n"
	writeSettings(t, path, bad)
	d, _ := editing(t, "long.txt", settingsAt(path))
	s := d.State()
	if s.settings.fileErr == "" {
		t.Fatal("the file's error is not kept")
	}
	toggleTranslucent(t, d)
	if got := readFile(t, "", path); got != bad {
		t.Fatalf("written over:\n%s", got)
	}
	if s.settings.cfg.Appearance.Translucency != config.TranslucencyStrong || !strings.Contains(s.notice, "error") || !strings.Contains(s.notice, "settings.json") {
		t.Fatalf("translucency %q notice %q", s.settings.cfg.Appearance.Translucency, s.notice)
	}
	writeSettings(t, path, `{"editor": {"tabWidth": 8}}`)
	tick(d)
	if c := s.settings.cfg; c.Editor.TabWidth != 8 || c.Appearance.Translucency != config.TranslucencyStrong || s.settings.fileErr != "" {
		t.Fatalf("fixed file: %+v (error %q)", c, s.settings.fileErr)
	}
	clickText(t, d, "Compact", treeCols, 0, flatte.MouseLeft, 1) // the next change saves both
	d.Settle()
	c, err := loadSettingsForTest(path)
	if err != nil || c.Editor.TabWidth != 8 || c.Appearance.Translucency != config.TranslucencyStrong || c.Appearance.Density != config.DensityCompact {
		t.Fatalf("file %s (%v)", readFile(t, "", path), err)
	}
}

// The file changed on disk, or saved in Penne's own editor, applies at
// once.
func TestSettingsFileChangesApplyLive(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	writeSettings(t, path, `{"editor": {"tabWidth": 8}}`)
	d, _ := editing(t, "long.txt", settingsAt(path))
	s := d.State()
	external := `{"editor": {"tabWidth": 8, "softWrap": true}}`
	writeSettings(t, path, external)
	tick(d)
	if !s.settings.cfg.Editor.SoftWrap {
		t.Fatal("an edit on disk did not apply")
	}
	// In Penne: open it from the Settings page, replace it, save.
	d.Send(cmdKey(','))
	d.Resize(120, 50)
	clickText(t, d, "Open settings", treeCols, 0, flatte.MouseLeft, 1)
	d.Settle()
	if got := readFile(t, "", path); got != external {
		t.Fatalf("opening settings wrote to the file: %q", got)
	}
	if realPath(s.currentFile().path) != realPath(path) {
		t.Fatalf("shown %q", s.currentFile().path)
	}
	d.Send(cmdKey('a'))
	typeText(d, `{"editor": {"tabWidth": 3}}`)
	d.Send(cmdKey('s'))
	d.Settle()
	if got := readFile(t, "", path); got != `{"editor": {"tabWidth": 3}}` {
		t.Fatalf("file %q", got)
	}
	if c := s.settings.cfg.Editor; c.TabWidth != 3 || c.SoftWrap {
		t.Fatalf("saved in the editor: %+v", c)
	}
}
