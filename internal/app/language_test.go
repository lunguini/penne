package app

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/syntax"
)

func hasLanguageSpan(f *openFile, line int, kind syntax.Kind, text string) bool {
	if f.colors == nil {
		return false
	}
	for _, span := range f.colors.Line(line) {
		if span.Kind == kind && f.doc.Line(line)[span.Start:span.End] == text {
			return true
		}
	}
	return false
}

func languageButton(n layout.Node) (layout.Button, bool) {
	if fit, ok := n.(layout.Fit); ok { // with room for everything
		n = fit.Preferred
	}
	if button, ok := n.(layout.Button); ok && button.ID == idLanguageStatus {
		return button, true
	}
	if children, ok := n.(interface{ GetChildren() []layout.Node }); ok {
		for _, child := range children.GetChildren() {
			if button, ok := languageButton(child); ok {
				return button, true
			}
		}
	}
	return layout.Button{}, false
}

func TestLanguageChoiceFiltersAndRehighlightsWithoutEditing(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"sample.go": "def f():\n    return 1\n"})
	d := launch(t, root)
	openAll(t, d, "sample.go")
	d.Send(cmdChord('\\'))
	d.Settle()
	s := d.State()
	f := s.currentFile().openFile
	if f.lang != "go" {
		t.Fatalf("initial language %q, want Go detection", f.lang)
	}
	before := strings.Join(f.doc.Text().LinesRange(nil, 0, f.doc.Lines()), "\n")
	version, dirty := f.doc.Version(), f.doc.Dirty()
	sels, primary := f.doc.SelsForView(editor.UnshownView)
	canUndo := f.doc.CanUndo()
	button, ok := languageButton(s.status(true, 140))
	if !ok || button.Label != "Go" || button.Chevron != layout.IconChevronDown || !button.Plain {
		t.Fatalf("status language control = %+v, found %v", button, ok)
	}

	s.mouse(flatte.MouseEvent{Target: idLanguageStatus, Button: flatte.MouseLeft, Action: flatte.MousePress}, flatte.Effects[State]{})
	if !s.language.open {
		t.Fatal("status language button did not open the picker")
	}
	typeText(d, "python")
	if len(s.language.hits) != 1 || s.language.items[s.language.hits[0].Index].name != "python" {
		t.Fatalf("filter hits = %+v", s.language.hits)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if f.lang != "python" || !hasLanguageSpan(f, 0, syntax.KindKeyword, "def") {
		t.Fatalf("Python override did not rehighlight: lang=%q spans=%v", f.lang, f.colors.Line(0))
	}
	if after := strings.Join(f.doc.Text().LinesRange(nil, 0, f.doc.Lines()), "\n"); after != before {
		t.Fatalf("language choice changed text: %q", after)
	}
	if f.doc.Version() != version || f.doc.Dirty() != dirty || f.doc.CanUndo() != canUndo {
		t.Fatal("language choice changed the edit history")
	}
	if got, gotPrimary := f.doc.SelsForView(editor.UnshownView); !reflect.DeepEqual(got, sels) || gotPrimary != primary {
		t.Fatalf("language choice changed selections: %v/%d, want %v/%d", got, gotPrimary, sels, primary)
	}
	if s.restore.languages["sample.go"] != "python" {
		t.Fatalf("file choice not in workspace state: %v", s.restore.languages)
	}
	if s.panes[0].shownPath() != "sample.go" || s.files[s.panes[0].shownPath()] != f {
		t.Fatal("split pane does not share the rehighlighted file")
	}
}

func TestLanguageResolutionPriorityAndStaleNames(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.settings.cfg.LanguageExtensions = map[string]string{".go": "c", ".bad": "missing-language"}
	s.restore.languages = map[string]string{"file.go": "python", "stale.go": "missing-language"}
	for _, tc := range []struct{ path, want, source string }{
		{"file.go", "python", "file"},
		{"other.go", "c", "extension"},
		{"stale.go", "c", "extension"},
		{"note.bad", syntax.PlainText, "detect"},
		{"plain.txt", syntax.PlainText, "detect"},
	} {
		if got, source := s.languageFor(tc.path); got != tc.want || source != tc.source {
			t.Errorf("languageFor(%q) = %q from %q, want %q from %q", tc.path, got, source, tc.want, tc.source)
		}
	}
}

// Configuration files are detected by Penne's own naming (a dotfile has no
// suffix to the grammars, Dockerfile.dev no name), and the status bar names
// them as the picker's language.
func TestConfigFilesDetectTheirLanguage(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	for path, want := range map[string]string{
		".env": "Properties", ".env.local": "Properties", "nginx.conf": "Nginx", "x.conf": "INI", ".npmrc": "INI",
		"Dockerfile.dev": "Dockerfile", "Containerfile": "Dockerfile", "Info.plist": "XML", "x.svg": "XML", "x.xsl": "XML",
		"x.tf": "Terraform", "x.jsonc": "JSON", "x.json5": "JSON5", "Makefile": "Makefile", "go.work": "Go Module",
		".gitconfig": "Git Config", ".editorconfig": "EditorConfig", ".gitignore": "Ignore", ".gitattributes": "Git Attributes",
	} {
		lang, source := s.languageFor(path)
		if source != "detect" || syntax.DisplayName(lang) != want {
			t.Errorf("languageFor(%q) = %q (%s) from %q, want %q from detect", path, lang, syntax.DisplayName(lang), source, want)
		}
	}
}

// "Always for .zz" waits for a language: pressed first, it leaves the list
// open and nothing chosen, instead of making Plain Text .zz's for good.
func TestAlwaysWaitsForALanguage(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"first.zz": "def f():\n    return 1\n"}), settingsAt(freshSettings(t)))
	openAll(t, d, "first.zz")
	d.Send(flatte.MenuEvent{ID: mLanguage})
	s := d.State()
	always := func() {
		t.Helper()
		x, y := textAt(t, d, "Always for .zz")
		d.Send(flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
		d.Settle()
	}
	always()
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModAlt})
	if !s.language.open || len(s.settings.cfg.LanguageExtensions) != 0 {
		t.Fatalf("before a choice: open %v, extensions %v", s.language.open, s.settings.cfg.LanguageExtensions)
	}
	typeText(d, "python")
	d.Send(key(flatte.KeyEnter)) // for this file alone
	if s.currentFile().lang != "python" || len(s.settings.cfg.LanguageExtensions) != 0 {
		t.Fatalf("for the file: %q, extensions %v", s.currentFile().lang, s.settings.cfg.LanguageExtensions)
	}
	d.Send(flatte.MenuEvent{ID: mLanguage}) // on the file's language now: one press gives it to the rest
	x, y := textAt(t, d, "Always Python for .zz")
	d.Send(flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if s.settings.cfg.LanguageExtensions[".zz"] != "python" || s.language.open {
		t.Fatalf("for every .zz: %v, open %v", s.settings.cfg.LanguageExtensions, s.language.open)
	}
}

func TestAlwaysLanguageForExtensionAndSettingsRemoval(t *testing.T) {
	t.Parallel()
	settings := freshSettings(t)
	root := restoreRoot(t, map[string]string{
		"first.zz":  "def f():\n    return 1\n",
		"second.zz": "def g():\n    return 2\n",
	})
	d := launch(t, root, settingsAt(settings))
	openAll(t, d, "first.zz")
	d.Send(flatte.MenuEvent{ID: mLanguage})
	typeText(d, "python")
	x, y := textAt(t, d, "Always Python for .zz")
	d.Send(flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	s := d.State()
	if s.currentFile().lang != "python" || s.restore.languages["first.zz"] != "" {
		t.Fatalf("extension choice: lang=%q files=%v", s.currentFile().lang, s.restore.languages)
	}
	c, err := loadSettingsForTest(mustConfigPath(t, s))
	if err != nil || c.LanguageExtensions[".zz"] != "python" {
		t.Fatalf("saved extension setting = %v, %v", c.LanguageExtensions, err)
	}
	openAll(t, d, "second.zz")
	if s.currentFile().lang != "python" {
		t.Fatalf("extension choice not applied to another file: %q", s.currentFile().lang)
	}
	d.Send(cmdKey(','))
	s.settings.group = "languages"
	d.Resize(160, 80)
	d.Settle()
	if f := frameText(d.Frame()); !strings.Contains(f, "Always use Python for") || !strings.Contains(f, ".zz") {
		t.Fatalf("Settings does not show the extension choice:\n%s", frameText(d.Frame()))
	}
	x, y = textAt(t, d, "Remove")
	d.Send(flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	c, err = loadSettingsForTest(mustConfigPath(t, s))
	if err != nil || len(c.LanguageExtensions) != 0 {
		t.Fatalf("removed extension setting = %v, %v", c.LanguageExtensions, err)
	}
	if s.files["second.zz"].lang != syntax.PlainText {
		t.Fatalf("removing extension override did not redetect: %q", s.files["second.zz"].lang)
	}
}

func TestLanguageChoiceUpdatesExistingDiffColors(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"sample.go": "def f():\n    return 1\n"},
		map[string]string{"sample.go": "def f():\n    return 2\n"})
	d := openWorkspace(t, root, 160)
	openAll(t, d, "sample.go")
	dv := openForDiff(t, d, "sample.go")
	d.Send(showChangesKey) // back to the file
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mLanguage})
	typeText(d, "python")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s := d.State(); s.currentFile().lang != "python" || s.diffs["sample.go"] != dv {
		t.Fatalf("language choice changed the wrong view: %q", s.currentFile().lang)
	}
	d.Send(showChangesKey)
	d.Settle()
	if dv.colors[0] == nil {
		t.Fatalf("diff base was not rehighlighted as Python: %v", dv.colors[0])
	}
	base := dv.colors[0].Line(0)
	found := false
	for _, span := range base {
		if span.Kind == syntax.KindKeyword && dv.base.Lines[0][span.Start:span.End] == "def" {
			found = true
		}
	}
	if !found {
		t.Fatalf("diff base colors = %v", base)
	}
}

func TestRestoreDropsLanguageChoiceForMissingFile(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"present.go": "package p\n"})
	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := restore.Save(dir, abs, restore.Workspace{Languages: map[string]string{
		"present.go": "python", "gone.go": "rust",
	}}); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	if got := d.State().restore.languages; got["present.go"] != "python" || got["gone.go"] != "" {
		t.Fatalf("restored languages = %v", got)
	}
	openAll(t, d, "present.go")
	if d.State().currentFile().lang != "python" {
		t.Fatalf("restored file language = %q", d.State().currentFile().lang)
	}
	d.Send(flatte.MenuEvent{ID: mLanguage})
	typeText(d, "detect automatically")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if _, ok := d.State().restore.languages["present.go"]; ok || d.State().currentFile().lang != "go" {
		t.Fatalf("automatic choice retained an override: %v, %q", d.State().restore.languages, d.State().currentFile().lang)
	}
	if !d.State().keepState() {
		t.Fatal("could not save workspace state")
	}
	w, ok, err := restore.Load(dir, abs)
	if err != nil || !ok || len(w.Languages) != 0 {
		t.Fatalf("saved automatic choice = %v, %v, %v", w.Languages, ok, err)
	}
}

func TestSwitchingWorkspacesKeepsLanguageChoicesLocal(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a := restoreRoot(t, map[string]string{"note.txt": "first\n"})
	b := restoreRoot(t, map[string]string{"note.txt": "second\n"})
	d := launch(t, a, stateAt(dir))
	openAll(t, d, "note.txt")
	d.Send(flatte.MenuEvent{ID: mLanguage})
	typeText(d, "python")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	if s.currentFile().lang != "python" {
		t.Fatalf("first workspace language = %q, want python", s.currentFile().lang)
	}

	d.Send(flatte.MenuEvent{ID: mOpenFolder})
	d.Send(flatte.MenuEvent{ID: mLanguage})
	if !s.language.open {
		t.Fatal("language picker did not open")
	}
	d.Answer(flatte.DialogResult{Paths: []string{b}})
	d.Settle()
	if s.rootAbs() != b {
		t.Fatalf("workspace = %q, want %q", s.rootAbs(), b)
	}
	if s.language.open {
		t.Error("language picker stayed open after the workspace switch")
		d.Send(key(flatte.KeyEscape))
	}
	openAll(t, d, "note.txt")
	if s.currentFile().lang != syntax.PlainText {
		t.Errorf("fresh workspace language = %q, want %q", s.currentFile().lang, syntax.PlainText)
	}

	openVia(t, d, true, a) // its own tab comes back, with its language
	if s.currentFile().path != "note.txt" || s.currentFile().lang != "python" {
		t.Errorf("reopened %q with language %q, want note.txt with python", s.currentFile().path, s.currentFile().lang)
	}
	w, ok, err := restore.Load(dir, b)
	if err != nil || !ok || len(w.Languages) != 0 {
		t.Fatalf("saved languages for the second workspace = %v, found %v, error %v", w.Languages, ok, err)
	}
}

func TestLanguageMenuAndTerminalShortcut(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.go": "package p\n"})
	d := launch(t, root)
	openAll(t, d, "a.go")
	var languageItem flatte.MenuItem
	for _, menu := range Menus(d.State()) {
		for _, item := range menu.Items {
			if item.ID == mLanguage {
				languageItem = item
			}
		}
	}
	if languageItem.ID == "" || languageItem.Disabled {
		t.Fatal("View > Language is disabled for an open file")
	}
	d.Send(key(flatte.KeyF6))
	if !d.State().language.open {
		t.Fatal("F6 did not open the language picker in the terminal UI")
	}
}

func mustConfigPath(t *testing.T, s *State) string {
	t.Helper()
	p, err := s.deps.configPath()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLanguageListScrolls(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mLanguage})
	top := s.language.top
	s.languageMouse(flatte.MouseEvent{Button: flatte.MouseWheelDown, Action: flatte.MousePress}, flatte.Effects[State]{})
	if s.language.top != top+wheelLines {
		t.Fatalf("wheel moved the list from %d to %d", top, s.language.top)
	}
	for range 200 {
		s.languageMouse(flatte.MouseEvent{Button: flatte.MouseWheelDown, Action: flatte.MousePress}, flatte.Effects[State]{})
	}
	if want := len(s.language.hits) - languageRows; s.language.top != want {
		t.Fatalf("scrolled to %d, want the end %d", s.language.top, want)
	}
}
