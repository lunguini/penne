package app

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/extension"
)

// harborVSIX zips the importer's VS Code fixture (a theme, Go snippets,
// a language's settings) into a .vsix.
func harborVSIX(t *testing.T) string {
	t.Helper()
	src := filepath.Join("..", "extension", "testdata", "vsix")
	out := filepath.Join(t.TempDir(), "harbor-1.4.2.vsix")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		w, err := z.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	})
	if err == nil {
		err = z.Close()
	}
	if err == nil {
		err = f.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// withPacks installs packs into the test's extensions folder before
// the first frame.
func withPacks(t *testing.T, packs ...extension.Built) testOption {
	return func(d *deps) {
		dir, err := d.extensionsDir()
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range packs {
			if _, err := extension.Install(dir, b); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func importedHarbor(t *testing.T) extension.Built {
	t.Helper()
	b, err := extension.Import(harborVSIX(t))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// packsLoaded waits for the startup read of the extensions folder.
func packsLoaded(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	waitFor(t, d, "the packs", func(s *State) bool { return s.settings.exts.loaded })
}

// File ▸ Install Extension from File… installs a .vsix: its theme joins
// the launcher's theme switch and applies, conformed to the floors.
func TestAnInstalledThemeShowsInThePickerAndApplies(t *testing.T) {
	t.Parallel()
	d := launch(t, t.TempDir())
	s := d.State()
	packsLoaded(t, d)
	d.Send(flatte.MenuEvent{ID: mInstallExtension})
	d.Settle()
	dlg, ok := d.Dialog()
	if !ok || dlg.Open == nil || !slices.Contains(dlg.Open.Types, "vsix") {
		t.Fatalf("no open dialog for extensions: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Paths: []string{harborVSIX(t)}})
	waitFor(t, d, "the install", func(s *State) bool { return len(s.settings.exts.packs) == 1 })
	if !strings.Contains(s.notice, "Installed Harbor Theme & Tools: 1 theme · 3 snippets · language settings") {
		t.Fatalf("notice %q", s.notice)
	}
	// The launcher lists it with the built-ins; choosing it applies it.
	d.Send(cmdKey('p'))
	typeText(d, "Harbor Night")
	d.Settle()
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Harbor Night") {
		t.Fatalf("the launcher does not offer the theme:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.settings.cfg.Appearance.Theme; got != "lunguini-fixtures.harbor/harbor-night" {
		t.Fatalf("theme = %q", got)
	}
	th := s.settings.frameTheme(true)
	if th == nil || th.Dark.Content != theme.Hex("#1e2533") || th.Light.Content != theme.Hex("#1e2533") {
		t.Fatalf("the frame is not in the pack's theme: %+v", th)
	}
	if got := s.termPalette().Content; got != theme.Hex("#1e2533") {
		t.Errorf("terminals draw on %v", got)
	}
	if problems := th.Check(); len(problems) > 0 {
		t.Errorf("the imported theme is below the floors: %v", problems)
	}
	// The Settings dropdown has it too.
	if i := s.choiceSelected(keyTheme); i < 0 || s.settings.themeChoices()[i].label != "Harbor Night" {
		t.Errorf("dropdown selection %d", i)
	}
}

// A pack's Go snippet is a live template: its abbreviation completes and
// expands with its stops; the user's own of that abbreviation wins.
func TestAPackSnippetExpands(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"main_test.go": "package main\n\nfunc TestX(t *testing.T) {\n\t\n}\n"})
	d := launch(t, root, withPacks(t, importedHarbor(t)))
	packsLoaded(t, d)
	openAll(t, d, "main_test.go")
	s := d.State()
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Line: 3, Col: 1}, false)
	typeText(d, "tt")
	d.Settle()
	if got := suggested(s); len(got) == 0 || got[0] != "tt" {
		t.Fatalf("after tt: %v", got)
	}
	d.Send(key(flatte.KeyTab))
	d.Settle()
	want := "\tfor _, tc := range cases {\n\t\tt.Run(tc.name, func(t *testing.T) {\n\t\t\t\n\t\t})\n\t}"
	if got := fileText(s); !strings.Contains(got, want) {
		t.Fatalf("expanded:\n%q\nwant it to hold\n%q", got, want)
	}
	if v := s.currentFile().doc; !hasSelection(v) {
		t.Fatal("the first stop is not selected")
	}
	// The user's template of the same abbreviation replaces the pack's.
	s.settings.cfg.Templates = map[string]map[string]string{"go": {"tt": "mine$0"}}
	s.settings.resolveTemplates()
	if i := slices.IndexFunc(s.liveTemplatesFor("go"), func(t codeTemplate) bool { return t.key == "tt" }); i < 0 || s.liveTemplatesFor("go")[i].body != "mine$0" {
		t.Errorf("templates = %v", s.liveTemplatesFor("go"))
	}
}

// A pack's language settings apply: its comments to Comment with Line
// and Block Comment, its pairs to Surround With.
func TestAPackLanguageSettingsApply(t *testing.T) {
	t.Parallel()
	pack := extension.Built{Manifest: extension.Manifest{ID: "test.sql-tools", Name: "SQL Tools", Source: extension.SourceVSCode,
		Contributes: extension.Contributes{Languages: []extension.Language{{
			ID: "sql", LineComment: "#", BlockComment: [2]string{"/**", "**/"},
			Brackets: [][2]string{{"(", ")"}}, SurroundingPairs: [][2]string{{"`", "`"}, {"(", ")"}},
		}}}}}
	root := restoreRoot(t, map[string]string{"q.sql": "select 1;\n"})
	d := launch(t, root, withPacks(t, pack))
	packsLoaded(t, d)
	openAll(t, d, "q.sql")
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mLineComment})
	d.Settle()
	if got := fileText(s); got != "# select 1;\n" {
		t.Fatalf("line comment: %q", got)
	}
	d.Send(cmdKey('z'))
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{}, false)
	f.doc.SetCursor(buffer.Pos{Col: 6}, true)
	d.Send(flatte.MenuEvent{ID: mBlockComment})
	d.Settle()
	if got := fileText(s); got != "/** select **/ 1;\n" {
		t.Fatalf("block comment: %q", got)
	}
	var labels []string
	for _, tpl := range s.surroundTemplates("sql") {
		labels = append(labels, tpl.label)
	}
	if !slices.Contains(labels, "pair ``") || slices.Contains(labels, "pair ()") || !slices.Contains(labels, "region comment") {
		t.Errorf("surround = %v", labels)
	}
	// Turned off, the built-in comment is back.
	s.openSettings(flatte.Effects[State]{})
	s.settings.group = "extensions"
	d.Resize(160, 60)
	clickTarget(t, d, setPrefix+keyExtEnable+":test.sql-tools")
	if s.settings.packEnabled("test.sql-tools") {
		t.Fatal("the switch did not turn the pack off")
	}
	if prefix, _ := s.lineComment("sql"); prefix != "--" {
		t.Errorf("line comment with the pack off = %q", prefix)
	}
}

// Settings ▸ Extensions lists a pack with what it gives; turning it off
// takes its theme away (the theme falls back to Flatte's) and is saved;
// Remove deletes it.
func TestExtensionsPageTurnsOffAndRemoves(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d := launch(t, t.TempDir(), settingsAt(path), withPacks(t, importedHarbor(t)))
	s := d.State()
	packsLoaded(t, d)
	d.Send(cmdKey(','))
	d.Resize(160, 60)
	clickText(t, d, "Extensions", 0, 0, flatte.MouseLeft, 1)
	frame := frameText(d.Frame())
	for _, want := range []string{"Harbor Theme & Tools", "v1.4.2", "1 theme", "Install from a file", "Search Open VSX"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the page does not say %q:\n%s", want, frame)
		}
	}
	// The notes open under the pack's lines, the skipped theme said plainly.
	if strings.Contains(frame, "was skipped") || !strings.Contains(frame, "4 notes") {
		t.Fatalf("notes shown before asked, or no toggle:\n%s", frame)
	}
	clickTarget(t, d, setPrefix+keyExtNotes+":lunguini-fixtures.harbor")
	if frame := frameText(d.Frame()); !strings.Contains(frame, "was skipped:") || !strings.Contains(frame, "are left out.") {
		t.Fatalf("the notes did not open:\n%s", frame)
	}
	if !s.chooseSetting(keyTheme, len(themeOptions)) {
		t.Fatal("the pack's theme is not a choice")
	}
	clickTarget(t, d, setPrefix+keyExtEnable+":lunguini-fixtures.harbor")
	if s.settings.packEnabled("lunguini-fixtures.harbor") || s.settings.knownTheme(s.settings.cfg.Appearance.Theme) {
		t.Fatal("the pack is still on")
	}
	if th := s.settings.frameTheme(true); th.Dark.Content == theme.Hex("#1e2533") {
		t.Error("the frame keeps the turned-off pack's theme")
	}
	d.Settle()
	if c, _ := loadSettingsForTest(path); !slices.Equal(c.DisabledExtensions, []string{"lunguini-fixtures.harbor"}) {
		t.Fatalf("not saved: %v", c.DisabledExtensions)
	}
	clickTarget(t, d, setPrefix+keyExtRemove+":lunguini-fixtures.harbor")
	waitFor(t, d, "the removal", func(s *State) bool { return len(s.settings.exts.packs) == 0 })
	dir, _ := s.deps.extensionsDir()
	if _, err := os.Stat(filepath.Join(dir, "lunguini-fixtures.harbor")); err == nil {
		t.Fatal("the pack's folder is still there")
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "None yet.") {
		t.Fatalf("the page does not say none are installed:\n%s", frame)
	}
}

// withOpenVSX points the registry at a server of the recorded search
// and the fixture's download.
func withOpenVSX(t *testing.T) testOption {
	t.Helper()
	vsix, err := os.ReadFile(harborVSIX(t))
	if err != nil {
		t.Fatal(err)
	}
	search, err := os.ReadFile(filepath.Join("..", "extension", "testdata", "openvsx", "search.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(vsix)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/-/search" && r.URL.Query().Get("query") != "harbor":
			_, _ = w.Write([]byte(`{"extensions":[],"offset":0,"totalSize":0}`))
		case r.URL.Path == "/-/search":
			_, _ = w.Write([]byte(strings.ReplaceAll(string(search), "{{BASE}}", srv.URL)))
		case strings.HasSuffix(r.URL.Path, ".vsix"):
			_, _ = w.Write(vsix)
		case strings.HasSuffix(r.URL.Path, "harbor-1.4.2.sha256"):
			_, _ = w.Write([]byte(hex.EncodeToString(sum[:])))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return func(d *deps) { d.openVSX = &extension.OpenVSX{Base: srv.URL} }
}

// Searching Open VSX lists extensions; Install downloads, checks and
// installs one, and its row then says it is installed.
func TestOpenVSXSearchInstalls(t *testing.T) {
	t.Parallel()
	d := launch(t, t.TempDir(), withOpenVSX(t))
	s := d.State()
	packsLoaded(t, d)
	d.Send(cmdKey(','))
	d.Resize(160, 60)
	clickText(t, d, "Extensions", 0, 0, flatte.MouseLeft, 1)
	clickTarget(t, d, setPrefix+keyExtQuery)
	typeText(d, "harbor")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the search", func(s *State) bool { return !s.settings.exts.searching && len(s.settings.exts.results) > 0 })
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "Harbor Theme & Tools") || !strings.Contains(frame, "A dark harbor") || !strings.Contains(frame, "Other Highlighting") {
		t.Fatalf("the results are not listed:\n%s", frame)
	}
	clickTarget(t, d, setPrefix+keyExtGet+":0")
	waitFor(t, d, "the install", func(s *State) bool { return len(s.settings.exts.packs) == 1 })
	if p := s.settings.exts.packs[0]; p.Source != extension.SourceOpenVSX || p.ID != "lunguini-fixtures.harbor" {
		t.Fatalf("pack = %+v", p.Manifest)
	}
	waitFor(t, d, "the row", func(s *State) bool { return strings.Contains(frameText(d.Frame()), "Reinstall") })
	// A search that finds nothing says so, on the row.
	typeInto(d, keyExtQuery, "nothing-here")
	waitFor(t, d, "the second search", func(s *State) bool { return !s.settings.exts.searching })
	if !strings.Contains(frameText(d.Frame()), "Nothing on Open VSX matches") {
		t.Errorf("no word about the empty search:\n%s", frameText(d.Frame()))
	}
}

// A pack's language configuration drives typing: its auto-closing pairs
// (angle brackets here, no quotes), its surrounding pairs for a selection,
// and its increase-indent pattern for Enter; with it off the built-in
// rules are back.
func TestAPackLanguageConfigurationDrivesTyping(t *testing.T) {
	t.Parallel()
	pack := extension.Built{Manifest: extension.Manifest{ID: "test.angle", Name: "Angle", Source: extension.SourceVSCode,
		Contributes: extension.Contributes{Languages: []extension.Language{{
			ID: "sql", AutoClosingPairs: [][2]string{{"<", ">"}, {"(", ")"}}, SurroundingPairs: [][2]string{{"<", ">"}},
			IncreaseIndent: `(?i)\bbegin\s*$`,
		}}}}}
	root := restoreRoot(t, map[string]string{"q.sql": "select \nbegin\nx"})
	d := launch(t, root, withPacks(t, pack))
	packsLoaded(t, d)
	openAll(t, d, "q.sql")
	s := d.State()
	s.settings.cfg.Editor.Suggest = config.SuggestAsked
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Col: len("select ")}, false)
	typeText(d, "<")
	if got := f.doc.Line(0); got != "select <>" {
		t.Fatalf("a pack's pair: %q", got)
	}
	typeText(d, `"`) // the pack has no quote pair
	if got := f.doc.Line(0); got != `select <">` {
		t.Fatalf("a quote the pack does not close: %q", got)
	}
	f.doc.Select(buffer.Pos{Col: 0}, buffer.Pos{Col: 6})
	typeText(d, "<")
	if got := f.doc.Line(0); got != `<select> <">` {
		t.Fatalf("a pack's surrounding pair: %q", got)
	}
	f.doc.SetCursor(buffer.Pos{Line: 1, Col: len("begin")}, false)
	d.Send(key(flatte.KeyEnter))
	if got := f.doc.Line(2); got != "\t" {
		t.Fatalf("the pack's increase-indent pattern: %q", got)
	}
	clickPackOff(t, d, "test.angle")
	f = s.currentFile()
	f.doc.SetCursor(buffer.Pos{Line: 3, Col: 1}, false)
	typeText(d, "(")
	if got := f.doc.Line(3); got != "x()" {
		t.Fatalf("the built-in pair with the pack off: %q", got)
	}
}

func clickPackOff(t *testing.T, d *flatest.Driver[State], id string) {
	t.Helper()
	s := d.State()
	s.openSettings(flatte.Effects[State]{})
	s.settings.group = "extensions"
	d.Resize(160, 60)
	clickTarget(t, d, setPrefix+keyExtEnable+":"+id)
	if s.settings.packEnabled(id) {
		t.Fatal("the switch did not turn the pack off")
	}
	d.Send(cmdKey('w'))
	openAll(t, d, "q.sql")
}

// An installed pack joins the list in Load's order (name, case ignored),
// replacing an older install of it, without touching a list another
// window shares.
func TestPackInstalledKeepsLoadOrder(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	pack := func(id, name string) installedPack {
		return installedPack{Pack: extension.Pack{Manifest: extension.Manifest{ID: id, Name: name}}}
	}
	shared := []installedPack{pack("x.a", "alpha"), pack("x.c", "Charlie")}
	s.settings.exts.packs = shared
	s.packInstalled(pack("x.b", "Bravo"))
	s.packInstalled(pack("x.a", "Delta")) // renamed on reinstall
	var got []string
	for _, p := range s.settings.exts.packs {
		got = append(got, p.Name)
	}
	if strings.Join(got, ",") != "Bravo,Charlie,Delta" {
		t.Fatalf("packs %v", got)
	}
	if shared[0].Name != "alpha" || shared[1].Name != "Charlie" {
		t.Fatalf("the shared list changed: %+v", shared)
	}
}
