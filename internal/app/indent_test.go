package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

const twoSpaces = "root = true\n[*]\nindent_style = space\nindent_size = 2\n"

// projectAt opens name of the files with the caret at line, col.
func projectAt(t *testing.T, files map[string]string, name string, line, col int, opts ...testOption) *flatest.Driver[State] {
	t.Helper()
	d := launch(t, restoreRoot(t, files), opts...)
	openAll(t, d, name)
	s := d.State()
	s.settings.cfg.Editor.Suggest = config.SuggestAsked
	s.currentFile().doc.SetCursor(buffer.Pos{Line: line, Col: col}, false)
	return d
}

var shiftTab = flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift}

// TestTypingIndentsAsTheFileOrTheProjectDoes walks Enter, Tab and ⇧Tab
// with the default settings (a tab) through what a Vue project says.
func TestTypingIndentsAsTheFileOrTheProjectDoes(t *testing.T) {
	t.Parallel()
	enter, tab := key(flatte.KeyEnter), key(flatte.KeyTab)
	nested := "<script setup lang=\"ts\">\nfunction onPick(name?: string) {\n  if (name) {\n  }\n}\n</script>\n"
	doc := "/**\n * What it does.\n *\n * More.\n */\nexport function f() {\n}\n\n/**\n * And this.\n */\nexport function g() {\n}\n"
	for _, c := range []struct {
		name, file, text, config string
		line, col                int
		press                    flatte.Event
		want                     string // the caret's line
	}{
		{"a new file, Enter", "a.ts", "interface Props {", twoSpaces, 0, 17, enter, "  "},
		{"a new file, Tab", "a.ts", "", twoSpaces, 0, 0, tab, "  "},
		{"Enter in an indented block", "a.vue", nested, "", 2, 13, enter, "    "},
		{"Tab at a line's start", "a.vue", nested, "", 4, 0, tab, "  }"},
		{"Tab in a line goes to the next stop", "a.vue", nested, "", 2, 5, tab, "  if  (name) {"},
		{"shift Tab takes a level back", "a.vue", nested, "", 3, 3, shiftTab, "}"},
		{"a doc comment is no indentation", "a.ts", doc, twoSpaces, 5, 21, enter, "  "},
		{"and says nothing without a project", "a.ts", doc, "root = true\n", 5, 21, enter, "\t"},
		{"the file's own over the project's", "a.ts", "function f() {\n    if (x) {\n        y()\n    }\n}\n", twoSpaces, 1, 12, enter, "        "},
		{"wrapped lines are no level", "a.ts", "const x = a +\n        b\nif (x) {\n  y()\n}\nif (x) {\n}\n", "", 5, 8, enter, "  "},
		{"Go keeps tabs", "a.go", "package a\n\nfunc f() {", twoSpaces, 2, 10, enter, "\t"},
		{"a Makefile too", "Makefile", "all:\n\n", twoSpaces, 1, 0, tab, "\t"},
		{"YAML never has one", "a.yml", "a:\n\n", "root = true\n", 1, 0, tab, "  "},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{c.file: c.text}
			if c.config != "" {
				files[".editorconfig"] = c.config
			}
			d := projectAt(t, files, c.file, c.line, c.col)
			d.Send(c.press)
			doc := d.State().currentFile().doc
			if got := doc.Line(doc.Cursor().Line); got != c.want {
				t.Fatalf("the line is %q, want %q in\n%s", got, c.want, bufferText(d))
			}
			if d.State().focused() != PaneEditor {
				t.Fatal("the keyboard left the editor")
			}
			d.Send(cmdKey('z'))
			if got := bufferText(d); got != c.text && got+"\n" != c.text {
				t.Fatalf("one undo leaves %q", got)
			}
		})
	}
}

func TestTabOverLinesTakesTheFilesLevel(t *testing.T) {
	t.Parallel()
	text := "function f() {\n  a()\n\n  b()\n}\n"
	d := projectAt(t, map[string]string{"a.ts": text}, "a.ts", 0, 0)
	d.State().currentFile().doc.Select(buffer.Pos{Line: 1}, buffer.Pos{Line: 3, Col: 5})
	d.Send(key(flatte.KeyTab))
	if got := bufferText(d); got != "function f() {\n    a()\n\n    b()\n}" && got != "function f() {\n    a()\n\n    b()\n}\n" {
		t.Fatalf("Tab over lines: %q", got)
	}
	d.Send(shiftTab)
	d.Send(shiftTab)
	if got := d.State().currentFile().doc.Line(3); got != "b()" {
		t.Fatalf("back twice: %q", got)
	}
}

// A block copied from a file of another indentation takes this one's.
func TestPasteTakesTheFilesIndentation(t *testing.T) {
	t.Parallel()
	text := "function f() {\n  a()\n  \n}\n"
	for name, pasted := range map[string]string{
		"tabs": "if (x) {\n\tif (y) {\n\t\tb()\n\t}\n}\n",
		"four": "if (x) {\n    if (y) {\n        b()\n    }\n}\n",
		"two":  "if (x) {\n  if (y) {\n    b()\n  }\n}\n",
	} {
		d := projectAt(t, map[string]string{"a.ts": text}, "a.ts", 2, 2)
		d.Send(flatte.PasteEvent{Text: pasted})
		if got := bufferText(d); !strings.HasPrefix(got, "function f() {\n  a()\n  if (x) {\n    if (y) {\n      b()\n    }\n  }\n") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestIndentGuidesPassOverDocComments(t *testing.T) {
	t.Parallel()
	d := projectAt(t, map[string]string{"a.ts": "/**\n * What.\n */\nfunction f() {\n  if (x) {\n    y();\n  }\n}\n"}, "a.ts", 5, 4)
	if frame := frameText(d.Frame()); !strings.Contains(frame, "▏ ▏ y();") {
		t.Fatalf("guides are not every two columns:\n%s", frame)
	}
}

func TestReformatAsksForTheFilesIndentation(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Formats = true
	var asked []protocol.FormattingOptions
	fake.Formatting = func(_ context.Context, params *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
		asked = append(asked, params.Options)
		return nil, nil
	}
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	d.State().settings.cfg.Editor.SpacesForTab = true // Go has tabs whatever is set
	d.Send(flatte.MenuEvent{ID: mReformat})
	waitFor(t, d, "the notice", func(s *State) bool { return s.notice == "Already formatted" })
	if len(asked) != 1 || asked[0].InsertSpaces || asked[0].TabSize != 4 {
		t.Fatalf("asked for %+v", asked)
	}
}

// What .editorconfig says of a save goes over the settings; a change to it
// is seen by open files.
func TestEditorConfigSaysHowAFileIsSaved(t *testing.T) {
	t.Parallel()
	d := projectAt(t, map[string]string{
		"a.ts": "a", "a.md": "b  \n", ".editorconfig": twoSpaces + "trim_trailing_whitespace = true\ninsert_final_newline = true\n[*.md]\ntrim_trailing_whitespace = false\n",
	}, "a.ts", 0, 1)
	root := d.State().root
	typeText(d, "  ")
	d.Send(cmdKey('s'))
	d.Settle()
	if got := readFile(t, root, "a.ts"); got != "a\n" {
		t.Fatalf("saved %q", got)
	}
	openAll(t, d, "a.md")
	d.State().settings.cfg.Editor.TrimTrailingWhitespace = true
	typeText(d, "x")
	d.Send(cmdKey('s'))
	d.Settle()
	if got := readFile(t, root, "a.md"); got != "xb  \n" {
		t.Fatalf("saved %q", got)
	}
	openAll(t, d, "a.ts")
	if err := os.WriteFile(filepath.Join(root, ".editorconfig"), []byte("root = true\n[*]\nindent_style = space\nindent_size = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Advance(2 * checkEvery)
	d.Settle()
	d.State().currentFile().doc.SetCursor(buffer.Pos{}, false)
	d.Send(key(flatte.KeyTab))
	if got := d.State().currentFile().doc.Line(0); got != "   a" {
		t.Fatalf("after .editorconfig changed Tab gives %q", got)
	}
}

// The status bar says the level, by where the language is; pressing it, or
// View ▸ Indentation…, chooses one for the file, which is kept.
func TestIndentationIsShownAndChosen(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.ts": "function f() {\n  a()\n}\n", "b.ts": "", ".editorconfig": "root = true\n[*]\nindent_style = space\nindent_size = 3\n"})
	d := launch(t, root, stateAt(dir))
	openAll(t, d, "a.ts")
	s := d.State()
	if frame := frameText(d.Frame()); !strings.Contains(frame, "TypeScript   2 spaces") {
		t.Fatalf("the terminal's status bar has no level:\n%s", frame)
	}
	d.Send(flatte.MenuEvent{ID: mIndentation})
	frame := frameText(d.Frame())
	for _, want := range []string{"Detect automatically  ·  2 spaces", "Tabs", "4 spaces", "8 spaces"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the list lacks %q:\n%s", want, frame)
		}
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	if s.activeOverlay() != overlayNone || s.indentOf(s.currentFile().openFile) != "    " {
		t.Fatalf("chosen by keyboard: %q, overlay %v", s.indentOf(s.currentFile().openFile), s.activeOverlay())
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "TypeScript   4 spaces") {
		t.Fatalf("the status bar does not follow:\n%s", frame)
	}
	if got := bufferText(d); !strings.Contains(got, "\n  a()") {
		t.Fatalf("choosing changed the text: %q", got)
	}
	if !s.keepState() {
		t.Fatal("could not save the state")
	}
	again := launch(t, root, stateAt(dir))
	openAll(t, again, "a.ts")
	s = again.State()
	if got := s.indentOf(s.currentFile().openFile); got != "    " {
		t.Fatalf("after a relaunch: %q", got)
	}
	again.Send(flatte.MenuEvent{ID: mIndentation})
	x, y := textAt(t, again, "Detect automatically")
	again.Send(flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	if got := s.indentOf(s.currentFile().openFile); got != "  " || s.indent.open || len(s.restore.indents) != 0 {
		t.Fatalf("detecting again: %q, %v", got, s.restore.indents)
	}
	openAll(t, again, "b.ts")
	if frame := frameText(again.Frame()); !strings.Contains(frame, "TypeScript   3 spaces") {
		t.Fatalf("an empty file does not say the project's:\n%s", frame)
	}
	// Turned off, the settings alone count.
	s.flipSetting(keyProjectStyle)
	if got := s.indentOf(s.currentFile().openFile); got != "\t" {
		t.Fatalf("with the setting off: %q", got)
	}
}

func TestIndentationIsPressedInAWindow(t *testing.T) {
	t.Parallel()
	d := launchWindow(t, restoreRoot(t, map[string]string{"a.ts": "function f() {\n  a()\n}\n"}))
	d.Settle()
	openAll(t, d, "a.ts")
	s := d.State()
	pressID(t, d, idIndentStatus)
	if s.activeOverlay() != overlayIndent || !strings.Contains(frameText(d.Frame()), "Detect automatically") {
		t.Fatalf("a press on the level opens %v", s.activeOverlay())
	}
	d.Send(key(flatte.KeyEscape))
	if s.activeOverlay() != overlayNone || s.focused() != PaneEditor {
		t.Fatal("Escape does not go back to the code")
	}
}

// .editorconfig's tab_width is how wide a tab shows.
func TestTabWidthOfTheProject(t *testing.T) {
	t.Parallel()
	d := projectAt(t, map[string]string{"a.go": "package a\n\nfunc f() {\n\tif x {\n\t\ty()\n\t}\n}\n", ".editorconfig": "root = true\n[*]\nindent_style = tab\ntab_width = 2\n"}, "a.go", 0, 0)
	if frame := frameText(d.Frame()); !strings.Contains(frame, "▏ ▏ y()") {
		t.Fatalf("tabs are not two columns wide:\n%s", frame)
	}
}

// Where a file is shown without being open, a tab is as wide as in the
// editor: a diff, the Find window's preview and a merge, before and after
// .editorconfig says so.
func TestTabWidthOfTheProjectOutsideTheEditor(t *testing.T) {
	t.Parallel()
	const conf = "root = true\n[*]\nindent_style = tab\ntab_width = 2\n"
	root := gitWorkspace(t,
		map[string]string{"a.go": "package a\n\nfunc f() {\n\tif x {\n\t\told()\n\t}\n}\n", ".editorconfig": conf},
		map[string]string{"a.go": "package a\n\nfunc f() {\n\tif x {\n\t\tfresh()\n\t}\n}\n"})
	d := openWorkspace(t, root, 160)
	d.Send(changedFilesKey)
	d.Settle()
	clickText(t, d, "a.go", 20, 160, flatte.MouseLeft, 1)
	d.Settle()
	s := d.State()
	if dv := s.shownDiff(); dv == nil || dv.from != nil {
		t.Fatalf("the diff: %+v", dv)
	}
	tabbed := func(where, text string) {
		t.Helper()
		frame := frameText(d.Frame())
		for line := range strings.SplitSeq(frame, "\n") {
			if before, _, ok := strings.Cut(line, text); ok && strings.HasSuffix(before, "    ") && !strings.HasSuffix(before, "       ") {
				return
			}
		}
		t.Fatalf("%s: %q is not two tabs of two columns in:\n%s", where, text, frame)
	}
	tabbed("a diff", "fresh()")
	tabbed("a diff's old side", "old()")
	s.settings.cfg.Editor.NoProjectStyle = true
	if s.diffTabs(s.shownDiff()) != s.tabStops() {
		t.Fatal("with the setting off, a diff still asks the project")
	}
	s.settings.cfg.Editor.NoProjectStyle = false

	d.Send(cmdKey('f', flatte.ModShift))
	typeText(d, "fresh")
	d.Settle()
	if p := &s.findWin.preview; !p.whole || p.hit.leadCol > 4 {
		t.Fatalf("the preview: %+v", p.hit)
	}
	tabbed("the Find preview", "fresh()")
}

// In a merge's own text, Tab is a level of the file's indentation.
func TestTabInAMergeIsTheFilesLevel(t *testing.T) {
	t.Parallel()
	for conf, want := range map[string]string{
		"root = true\n[*]\nindent_style = space\nindent_size = 3\n": "   ",
		"root = true\n[*]\nindent_style = tab\n":                    "\t",
	} {
		root := conflictRepo(t, "merge")
		if err := os.WriteFile(filepath.Join(root, ".editorconfig"), []byte(conf), 0o600); err != nil {
			t.Fatal(err)
		}
		d := launch(t, root)
		d.Resize(170, 50)
		mv := openConflict(t, d)
		s := d.State()
		s.startMergeEdit(mv)
		mv.edit.SetValue("a")
		mv.edit.MoveTo(0)
		d.Send(key(flatte.KeyTab))
		if got := mv.edit.Value(); got != want+"a" {
			t.Errorf("%q: Tab made %q", conf, got)
		}
	}
}

// A setting that the project overrides says so.
func TestSettingsSayWhatGoesFirst(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	said := map[string]string{}
	for _, d := range s.settingDefinitions() {
		said[d.key] = d.about
	}
	for _, key := range []string{keySpacesForTab, keyTabWidth, keyTrimSpace, keyFinalNewline, keyProjectStyle} {
		if about := said[key]; !strings.Contains(about, ".editorconfig") {
			t.Errorf("%s: %q", key, about)
		}
	}
}
