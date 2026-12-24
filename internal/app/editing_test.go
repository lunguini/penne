package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/penne/internal/editor"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/workspace"
)

func TestTypeSaveAndUndo(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "README.md")
	s := d.State()
	typeText(d, "Hi ")
	if got := s.currentFile().doc.Line(0); got != "Hi # Demo" {
		t.Fatalf("line 0 = %q", got)
	}
	frame := d.Frame()
	if !strings.HasPrefix(frame.Title, "● README.md") || !strings.Contains(frameText(frame), "README.md ●") {
		t.Fatalf("dirty marker missing: title %q\n%s", frame.Title, frameText(frame))
	}
	d.Send(cmdKey('s'))
	if !s.currentFile().saving {
		t.Fatal("save did not start")
	}
	d.Settle()
	disk, _ := os.ReadFile(filepath.Join(root, "README.md"))
	if string(disk) != "Hi # Demo\n\nA tiny fixture project.\n" {
		t.Fatalf("saved %q", disk)
	}
	if s.currentFile().doc.Dirty() || s.currentFile().saving || strings.HasPrefix(d.Frame().Title, "●") {
		t.Fatal("still dirty after save")
	}
	d.Send(cmdKey('z'))
	if got := s.currentFile().doc.Line(0); got != "# Demo" || !s.currentFile().doc.Dirty() {
		t.Fatalf("undo: %q dirty=%v", got, s.currentFile().doc.Dirty())
	}
	d.Send(cmdKey('z', flatte.ModShift))
	if got := s.currentFile().doc.Line(0); got != "Hi # Demo" || s.currentFile().doc.Dirty() {
		t.Fatalf("redo: %q dirty=%v", got, s.currentFile().doc.Dirty())
	}
	// The terminal spelling: Ctrl instead of ⌘.
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'z', Mod: flatte.ModCtrl})
	if got := s.currentFile().doc.Line(0); got != "# Demo" {
		t.Fatalf("ctrl+z: %q", got)
	}
}

func TestSaveCleanFileDoesNotWrite(t *testing.T) {
	t.Parallel()
	saves := 0
	d, _ := editing(t, "README.md", func(dep *deps) {
		save := dep.savePath
		dep.savePath = func(path, contents string, version workspace.Version, target workspace.FileTarget) (workspace.Saved, error) {
			saves++
			return save(path, contents, version, target)
		}
	})

	d.Send(flatte.MenuEvent{ID: mSave})
	d.Settle()
	if saves != 0 {
		t.Fatalf("clean file was written %d times", saves)
	}
}

func TestSavePreservesMixedLineEndings(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"mixed.txt": "one\ntwo\r\nthree\nfour\r\nfive\n"})
	d := launch(t, root)
	openAll(t, d, "mixed.txt")
	typeText(d, "new")
	d.Send(key(flatte.KeyEnter))
	d.Send(key(flatte.KeyDown))
	typeText(d, "edited ")
	d.Send(cmdKey('s'))
	d.Settle()
	got, err := os.ReadFile(filepath.Join(root, "mixed.txt"))
	if want := "new\none\nedited two\r\nthree\nfour\r\nfive\n"; err != nil || string(got) != want {
		t.Fatalf("saved %q, %v, want %q", got, err, want)
	}

	d.Send(cmdKey('z'))
	d.Send(cmdKey('s'))
	d.Settle()
	got, err = os.ReadFile(filepath.Join(root, "mixed.txt"))
	if want := "new\none\ntwo\r\nthree\nfour\r\nfive\n"; err != nil || string(got) != want {
		t.Fatalf("saved after undo %q, %v, want %q", got, err, want)
	}
}

func TestSaveRefusesRetargetedSymlink(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "aaaa\n", "b.txt": "bbbb\n"})
	stamp := time.Unix(1700000000, 0)
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.Chtimes(filepath.Join(root, name), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink("a.txt", link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	d := launch(t, root)
	openAll(t, d, "link.txt")
	typeText(d, "X")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b.txt", link); err != nil {
		t.Fatal(err)
	}
	d.Send(cmdKey('s'))
	d.Settle()
	for name, want := range map[string]string{"a.txt": "aaaa\n", "b.txt": "bbbb\n"} {
		if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(got) != want {
			t.Errorf("%s contains %q, %v, want %q", name, got, err, want)
		}
	}
	f := d.State().currentFile()
	if f.doc.Line(0) != "Xaaaa" || !f.doc.Dirty() || f.saveErr == nil {
		t.Fatalf("line=%q dirty=%v save error=%v", f.doc.Line(0), f.doc.Dirty(), f.saveErr)
	}
	// Asked, and kept asking; saved over the new target once chosen.
	d.Advance(time.Minute)
	d.Settle()
	if text := frameText(d.Frame()); !strings.Contains(text, "leads to another file") {
		t.Fatalf("not asked:\n%s", text)
	}
	press(t, d, idDiskKeep)
	d.Settle()
	if b, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(b) != "Xaaaa\n" || d.State().currentFile().doc.Dirty() {
		t.Fatalf("b.txt now %q", b)
	}
}

func TestSaveResultLeavesReopenedBufferDirty(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root)
	openAll(t, d, "a.txt")
	typeText(d, "old ")
	d.Send(cmdKey('s'))
	old := d.State().currentFile().openFile
	if !old.saving {
		t.Fatal("save did not start")
	}
	d.Send(cmdKey('w'))
	d.Answer(flatte.DialogResult{Button: closeDiscard})
	// Reopen before the old save result arrives, with the same edit counter.
	s := d.State()
	l, err := loadFile(t.Context(), root, "a.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	s.setCurrentFile(l.openFile("a.txt", nil, editor.DefaultTabs))
	s.files["a.txt"] = s.currentFile().openFile
	s.setActiveTabs(append(s.activeTabs(), paneTab{path: "a.txt"}))
	s.focus.Select(int(PaneEditor))
	typeText(d, "new ")
	if s.showsFile(old) || s.currentFile().doc.Version() != old.doc.Version() || !s.currentFile().doc.Dirty() {
		t.Fatal("new buffer does not have a matching version")
	}
	d.Settle()
	if !s.currentFile().doc.Dirty() || s.currentFile().doc.Line(0) != "new a" {
		t.Fatalf("line=%q dirty=%v after old save", s.currentFile().doc.Line(0), s.currentFile().doc.Dirty())
	}
}

func TestSaveErrorIsShown(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "long.txt")
	if err := os.Chmod(root, 0o500); err != nil { // temp file cannot be created
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o755) })
	typeText(d, "x")
	d.Send(cmdKey('s'))
	d.Settle()
	s := d.State()
	if s.currentFile().saveErr == nil || !s.currentFile().doc.Dirty() {
		t.Fatalf("saveErr=%v dirty=%v", s.currentFile().saveErr, s.currentFile().doc.Dirty())
	}
	if !strings.Contains(frameText(d.Frame()), "Save failed") {
		t.Fatalf("no save error shown:\n%s", frameText(d.Frame()))
	}
}

func TestEditingKeys(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	// Line 4 is "func main() {": End then Enter opens line 5, indented one
	// level in the function.
	for range 4 {
		d.Send(key(flatte.KeyDown))
	}
	d.Send(key(flatte.KeyEnd))
	d.Send(key(flatte.KeyEnter))
	typeText(d, "x := 1")
	if got := s.currentFile().doc.Line(5); got != "\tx := 1" {
		t.Fatalf("new line = %q", got)
	}
	d.Send(key(flatte.KeyBackspace))
	d.Send(key(flatte.KeyHome))
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 5, Col: 1}) {
		t.Fatalf("home → %v, want first non-blank", c)
	}
	d.Send(key(flatte.KeyDelete))
	if got := s.currentFile().doc.Line(5); got != "\t := " {
		t.Fatalf("after delete = %q", got)
	}
	// Escape hands focus to the files; Tab there cycles panes again.
	d.Send(key(flatte.KeyEscape))
	if s.focused() != PaneTree {
		t.Fatalf("escape → %v", s.focused())
	}
	d.Send(key(flatte.KeyTab))
	if s.focused() != PaneEditor {
		t.Fatalf("tab from files → %v", s.focused())
	}
}

func TestEscapeFromEditorWhenFilesAreHidden(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Send(cmdKey('e', flatte.ModShift))
	if s.toolOn(toolFiles) {
		t.Fatal("⌘⇧E did not hide Files")
	}
	d.Send(key(flatte.KeyEscape))
	if s.focused() != PaneEditor {
		t.Fatalf("Escape focused %v while Files were hidden", s.focused())
	}
	typeText(d, "x")
	if got := s.currentFile().doc.Line(0); got != "x# Demo" {
		t.Fatalf("typing after Escape = %q", got)
	}
}

func TestEscapeFromPageWhenFilesAreHidden(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Send(cmdKey('e', flatte.ModShift))
	d.Send(cmdKey(','))
	if s.toolOn(toolFiles) || s.currentFile().ready() {
		t.Fatalf("setup: hidden Files %v, ready file %v", !s.toolOn(toolFiles), s.currentFile().ready())
	}
	d.Send(key(flatte.KeyEscape))
	if s.focused() != PaneEditor {
		t.Fatalf("Escape from page focused %v while Files were hidden", s.focused())
	}
}

func TestCommandArrowsAndDeleteToLineEnd(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	f := s.currentFile().openFile
	f.doc = editor.New(buffer.FromString("abcdef\nuvwxyz"))
	f.doc.SetTabs(editor.Tabs(s.settings.cfg.Editor.Tabs()))
	s.ensureViewsForFile(f)
	v := s.currentFile().doc
	v.SetCursor(buffer.Pos{Line: 0, Col: 3}, false)

	d.Send(flatte.KeyEvent{Key: flatte.KeyLeft, Mod: flatte.ModSuper})
	if got := v.Cursor(); got != (buffer.Pos{Line: 0}) {
		t.Fatalf("⌘← cursor = %v, want line start", got)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyRight, Mod: flatte.ModSuper})
	if got := v.Cursor(); got != (buffer.Pos{Line: 0, Col: 6}) {
		t.Fatalf("⌘→ cursor = %v, want line end", got)
	}
	v.SetCursor(buffer.Pos{Line: 1, Col: 2}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyDelete, Mod: flatte.ModSuper})
	if got := v.Text().String(); got != "abcdef\nuv" || v.Cursor() != (buffer.Pos{Line: 1, Col: 2}) {
		t.Fatalf("⌘⌦: text %q cursor %v", got, v.Cursor())
	}
}

func TestTabIndentsAndOutdentsMultilineSelections(t *testing.T) {
	for _, tc := range []struct {
		name, indent string
		spaces       bool
		width        int
	}{
		{name: "spaces", indent: "  ", spaces: true, width: 2},
		{name: "tabs", indent: "\t", width: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := editing(t, "cmd/demo/main.go")
			s := d.State()
			s.settings.cfg.Editor.SpacesForTab = tc.spaces
			s.settings.cfg.Editor.TabWidth = tc.width
			f := s.currentFile().openFile
			f.doc = editor.New(buffer.FromString("alpha\nbeta\ngamma"))
			f.doc.SetTabs(editor.Tabs(tc.width))
			s.ensureViewsForFile(f)
			v := s.currentFile().doc
			v.Select(buffer.Pos{Line: 0}, buffer.Pos{Line: 1, Col: 4})

			d.Send(key(flatte.KeyTab))
			wantIndented := tc.indent + "alpha\n" + tc.indent + "beta\ngamma"
			if got := v.Text().String(); got != wantIndented || !hasSelection(v) {
				t.Fatalf("Tab: text %q, selection=%v; want %q and selection", got, hasSelection(v), wantIndented)
			}
			d.Send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift})
			if got := v.Text().String(); got != "alpha\nbeta\ngamma" || !hasSelection(v) || s.focused() != PaneEditor {
				t.Fatalf("Shift+Tab: text %q, selection=%v focus=%v", got, hasSelection(v), s.focused())
			}
			d.Send(cmdKey('z'))
			if got := v.Text().String(); got != wantIndented {
				t.Fatalf("one undo after outdent = %q, want %q", got, wantIndented)
			}
			d.Send(cmdKey('z'))
			if got := v.Text().String(); got != "alpha\nbeta\ngamma" {
				t.Fatalf("second undo = %q", got)
			}
		})
	}
}

func TestToggleLineCommentAcrossSelectionsAndCarets(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	f := s.currentFile().openFile
	f.doc = editor.New(buffer.FromString("  alpha\n    beta\nx"))
	f.doc.SetTabs(editor.Tabs(s.settings.cfg.Editor.Tabs()))
	s.ensureViewsForFile(f)
	v := s.currentFile().doc
	v.SetSels([]editor.Sel{
		{Anchor: buffer.Pos{Line: 0, Col: 2}, Cursor: buffer.Pos{Line: 1, Col: 8}},
		{Anchor: buffer.Pos{Line: 2}, Cursor: buffer.Pos{Line: 2}},
	}, 0)

	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '_', Mod: flatte.ModCtrl})
	commented := "  // alpha\n    // beta\n// x"
	if got := v.Text().String(); got != commented || !hasSelection(v) {
		t.Fatalf("comment: text %q, selection=%v; want %q and selection", got, hasSelection(v), commented)
	}
	d.Send(cmdKey('/'))
	if got := v.Text().String(); got != "  alpha\n    beta\nx" || !hasSelection(v) {
		t.Fatalf("uncomment: text %q, selection=%v", got, hasSelection(v))
	}
	d.Send(cmdKey('z'))
	if got := v.Text().String(); got != commented {
		t.Fatalf("one undo after uncomment = %q, want %q", got, commented)
	}
	d.Send(cmdKey('z'))
	if got := v.Text().String(); got != "  alpha\n    beta\nx" {
		t.Fatalf("second undo = %q", got)
	}
}

func TestPasteInsertsAtCursor(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	d.Send(flatte.PasteEvent{Text: "one\r\ntwo\n"})
	s := d.State()
	if got := s.currentFile().doc.Text().Slice(buffer.Pos{}, buffer.Pos{Line: 3}); got != "one\ntwo\n# Demo\n" {
		t.Fatalf("after paste: %q", got)
	}
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 2}) {
		t.Fatalf("cursor after paste = %v", c)
	}
	// Paste with the files focused does nothing.
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.PasteEvent{Text: "zzz"})
	if strings.Contains(s.currentFile().doc.Text().String(), "zzz") {
		t.Fatal("paste reached the editor while the files had focus")
	}
}

func TestSwitchingFilesKeepsEdits(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	typeText(d, "edited ")
	d.Send(key(flatte.KeyEscape))
	selectPath(t, d, "long.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if d.State().currentFile().path != "long.txt" {
		t.Fatal("did not switch")
	}
	d.Send(key(flatte.KeyEscape))
	selectPath(t, d, "README.md")
	d.Send(key(flatte.KeyEnter)) // already open: no reload, edits intact
	s := d.State()
	if s.currentFile().path != "README.md" || s.currentFile().doc.Line(0) != "edited # Demo" || !s.currentFile().doc.Dirty() {
		t.Fatalf("edits lost on switch: %q", s.currentFile().doc.Line(0))
	}
}

func TestCaretFollowsCursorAndFocus(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	caret := func() *layoutCaret {
		x, y, ok := d.State().caretCell()
		if !ok {
			return nil
		}
		return &layoutCaret{x, y}
	}
	g := gutterWidth(d.State().currentFile().doc.Lines())
	if c := caret(); c == nil || *c != (layoutCaret{g, 0}) {
		t.Fatalf("caret at open = %v, want {%d 0}", c, g)
	}
	for range 5 {
		d.Send(key(flatte.KeyDown))
	}
	d.Send(key(flatte.KeyEnd)) // line 6 is "\tfmt.Println(...)": tab = 4 cells
	line := d.State().currentFile().doc.Line(5)
	want := layoutCaret{g + 4 + len(line) - 1, 5}
	if c := caret(); c == nil || *c != want {
		t.Fatalf("caret = %v, want %v", c, want)
	}
	// The frame's cursor is the caret while the editor has focus, and gone
	// when it does not.
	if f := d.Frame(); f.Cursor == nil {
		t.Fatal("no cursor in the composed frame while editing")
	}
	d.Send(key(flatte.KeyEscape))
	if f := d.Frame(); f.Cursor != nil {
		t.Fatalf("cursor shown while the files have focus: %+v", f.Cursor)
	}
}

type layoutCaret struct{ X, Y int }

func TestClickPlacesCursor(t *testing.T) {
	t.Parallel()
	fx := flatte.Effects[State]{}
	d, _ := editing(t, "cmd/demo/main.go")
	r := d.State()
	g := gutterWidth(r.currentFile().doc.Lines())
	r.clickCode(g+4+3, 5, 1, 0, flatte.Effects[State]{}) // line 6 "\tfmt...": tab is 4 cells, then "fmt" → after "fmt"
	if c := r.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 5, Col: 4}) {
		t.Fatalf("click → %v, want 5:4", c)
	}
	r.clickCode(1, 2, 1, 0, flatte.Effects[State]{}) // inside the gutter: line start
	if c := r.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 2, Col: 0}) {
		t.Fatalf("gutter click → %v", c)
	}
	r.clickCode(g, 50, 1, 0, fx) // below the last line: end of text
	if c := r.currentFile().doc.Cursor(); c.Line != r.currentFile().doc.Lines()-1 {
		t.Fatalf("click below text → %v", c)
	}
}

func TestEditRehighlights(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	d.Send(key(flatte.KeyEnter)) // new line 0 shifts everything down
	c := s.currentFile().colors
	if len(c.Line(0)) != 0 || len(c.Line(1)) != 0 {
		t.Fatal("edited lines kept stale spans")
	}
	// "package" moved to line 1; its spans moved with it before rehighlight?
	// It was the edited line, so it lost them; line 3 ("import") kept its own.
	if len(c.Line(3)) == 0 {
		t.Fatal("untouched line lost its spans")
	}
	d.Settle()
	if len(c.Line(1)) == 0 {
		t.Fatal("rehighlight did not restore the edited line's spans")
	}
}

// A no-op edit (here: a two-line paste spread over two cursors as two
// empty pieces) must leave the highlight spans aligned.
func TestNoOpEditKeepsSpansAligned(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	spans := func() [][]syntax.Span {
		var out [][]syntax.Span
		for i := range s.currentFile().doc.Lines() {
			out = append(out, s.currentFile().colors.Line(i))
		}
		return out
	}
	before := spans()
	if len(before[0]) == 0 {
		t.Fatal("no spans")
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModAlt | flatte.ModSuper}) // a second cursor
	d.Send(flatte.PasteEvent{Text: "\n\n"})
	if s.currentFile().doc.Dirty() {
		t.Fatal("the paste changed the text")
	}
	if after := spans(); !reflect.DeepEqual(after, before) {
		t.Fatalf("spans moved:\nbefore %v\nafter  %v", before[:2], after[:2])
	}
}

// A long file is highlighted in chunks off the loop; after the passes
// settle every line has its chunk's colors, and edits keep them exact.
func TestLongFileHighlightsInChunks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "big.go"), []byte(genLines(6000)), 0o644); err != nil {
		t.Fatal(err)
	}
	d := flatest.Start(App(testState(t, root)), 120)
	t.Cleanup(d.Close)
	d.Settle()
	selectPath(t, d, "big.go")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	check := func(when string) {
		t.Helper()
		lines := s.currentFile().doc.Text().LinesRange(nil, 0, s.currentFile().doc.Lines())
		cs := syntax.Chunks(lines)
		if len(cs) < 3 {
			t.Fatalf("%s: %d chunks", when, len(cs))
		}
		for _, c := range cs {
			want, _ := syntax.Highlight("big.go", lines[c.Start:c.End])
			for i := c.Start; i < c.End; i++ {
				if !reflect.DeepEqual(s.currentFile().colors.Line(i), want.Lines[i-c.Start]) {
					t.Fatalf("%s: line %d colors differ", when, i)
				}
			}
		}
	}
	check("after open")
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 3000}, false)
	typeText(d, "var x = \"s\"")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	check("after typing")
	d.Send(cmdKey('z'))
	d.Settle()
	check("after undo")
}

// A huge file colors only near the view: jumping to the end colors the
// end and lets the top go, so memory follows the view.
func TestHugeFileColorsFollowTheView(t *testing.T) {
	t.Parallel()
	const n = 210_000 // over the lazy threshold (and large-file mode, turned on anyway below)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "huge.go"), []byte(genLines(n)), 0o644); err != nil {
		t.Fatal(err)
	}
	d := flatest.Start(App(testState(t, root)), 120)
	t.Cleanup(d.Close)
	d.Settle()
	selectPath(t, d, "huge.go")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	if !s.currentFile().light() || s.currentFile().colors != nil {
		t.Fatal("a file this long should open in large-file mode, uncolored")
	}
	clickTarget(t, d, idLargeOn)
	d.Settle()
	colored := func(line int) bool { // some line near line has colors
		for i := line; i < line+10; i++ {
			if len(s.currentFile().colors.Line(i)) > 0 {
				return true
			}
		}
		return false
	}
	if !colored(0) || colored(n/2) || colored(n-20) {
		t.Fatalf("after open: top=%v middle=%v end=%v", colored(0), colored(n/2), colored(n-20))
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModSuper}) // to the end
	d.Settle()
	if !colored(n-20) || colored(0) {
		t.Fatalf("after ⌘↓: end=%v top=%v", colored(n-20), colored(0))
	}
}
