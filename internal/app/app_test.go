package app

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

const fixture = "testdata/project"

func start(t *testing.T, width int) *flatest.Driver[State] {
	t.Helper()
	d := flatest.Start(App(testState(t, copyFixture(t))), width)
	t.Cleanup(d.Close)
	d.Settle()
	return d
}

// Kept serial: other terminal hosts install the shared cell palette.
func TestScanFillsTreeAndHeader(t *testing.T) {
	d := flatest.Start(App(testState(t, copyFixture(t))), 120)
	defer d.Close()
	if got := frameText(d.Frame()); strings.Count(got, "Scanning…") != 2 {
		t.Fatalf("pre-scan frame lacks scanning state:\n%s", got)
	}
	f := d.Settle()
	flatest.AssertGoldenFrame(t, "testdata/initial.golden", f)
	s := d.State()
	if s.scanning || s.scanErr != nil || len(s.quickFiles().all()()) != 6 || len(s.index.roots) != 0 {
		t.Fatalf("scan state: scanning=%v err=%v files=%d index=%v", s.scanning, s.scanErr, len(s.quickFiles().all()()), s.index.roots)
	}
}

// Kept serial: other terminal hosts install the shared cell palette.
func TestOpenFileShowsLinesWithGutter(t *testing.T) {
	d := start(t, 120)
	selectPath(t, d, "cmd/demo/main.go")
	if f := d.Send(key(flatte.KeyEnter)); strings.Contains(frameText(f), "Loading…") {
		t.Fatalf("open says at once that it loads:\n%s", frameText(f))
	}
	if d.State().focused() != PaneEditor {
		t.Fatalf("focus = %v, want editor", d.State().focused())
	}
	flatest.AssertGoldenFrame(t, "testdata/open.golden", d.Settle())
}

// Kept serial: other terminal hosts install the shared cell palette.
func TestNarrowFrameHidesSessions(t *testing.T) {
	d := start(t, 80)
	got := frameText(d.Frame())
	if strings.Contains(got, "Sessions") {
		t.Fatalf("80-col frame shows sessions pane:\n%s", got)
	}
	flatest.AssertGoldenFrame(t, "testdata/narrow.golden", d.Frame())
}

func TestEditorScrollClamps(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	selectPath(t, d, "long.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	rows := s.editorRows
	if rows <= 0 || rows >= 60 {
		t.Fatalf("editorRows = %d, want the laid-out body height", rows)
	}

	cmd := func(k flatte.Key) flatte.KeyEvent { return flatte.KeyEvent{Key: k, Mod: flatte.ModSuper} }
	d.Send(key(flatte.KeyUp))
	if s.activePane().scroll != 0 || s.currentFile().doc.Cursor().Line != 0 {
		t.Fatalf("up at top: scroll %d cursor %v", s.activePane().scroll, s.currentFile().doc.Cursor())
	}
	d.Send(cmd(flatte.KeyDown)) // ⌘↓: end of file; the view follows
	if want := 60 - rows; s.activePane().scroll != want || s.currentFile().doc.Cursor().Line != 59 {
		t.Fatalf("⌘↓: scroll %d (want %d) cursor %v", s.activePane().scroll, want, s.currentFile().doc.Cursor())
	}
	d.Send(key(flatte.KeyDown))
	if want := 60 - rows; s.activePane().scroll != want {
		t.Fatalf("scroll past end = %d, want %d", s.activePane().scroll, want)
	}
	if got := frameText(d.Frame()); !strings.Contains(got, "line 60") || !strings.Contains(got, "Ln 60, Col 8") {
		t.Fatalf("bottom frame:\n%s", got)
	}
	d.Send(cmd(flatte.KeyUp))
	if s.activePane().scroll != 0 || s.currentFile().doc.Cursor() != (buffer.Pos{}) {
		t.Fatalf("⌘↑: scroll %d cursor %v", s.activePane().scroll, s.currentFile().doc.Cursor())
	}
	d.Send(key(flatte.KeyPageDown)) // the cursor moves a page; the view follows
	if c := s.currentFile().doc.Cursor().Line; c != rows-1 || s.activePane().scroll > c || c >= s.activePane().scroll+rows {
		t.Fatalf("page down: cursor line %d, scroll %d, rows %d", c, s.activePane().scroll, rows)
	}
	// Shrinking the frame keeps scroll valid.
	d.Send(flatte.ResizeEvent{Width: 120, Height: 80})
	if s.activePane().scroll != 0 {
		t.Fatalf("scroll after grow = %d, want 0 (everything fits)", s.activePane().scroll)
	}
}

func TestBinaryFileShowsMessage(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	selectPath(t, d, "logo.bin")
	d.Send(key(flatte.KeyEnter))
	if got := frameText(d.Settle()); !strings.Contains(got, "Binary file — not shown.") {
		t.Fatalf("binary frame:\n%s", got)
	}
}

func TestLatestOpenWins(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	selectPath(t, d, "README.md")
	d.Send(key(flatte.KeyEnter))
	d.Send(key(flatte.KeyTab)) // editor -> sessions
	d.Send(key(flatte.KeyTab)) // sessions -> tree
	d.Send(key(flatte.KeyUp))
	if id := d.State().tree.CursorID(); id != "long.txt" {
		t.Fatalf("cursor = %q", id)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if p := d.State().currentFile().path; p != "long.txt" || d.State().currentFile().doc.Lines() != 60 {
		t.Fatalf("open file = %q (%d lines), want long.txt", p, d.State().currentFile().doc.Lines())
	}
}

func TestTreeLeftCollapsesThenSelectsParent(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	selectPath(t, d, "cmd/demo/main.go")
	d.Send(key(flatte.KeyLeft))
	if id := d.State().tree.CursorID(); id != "cmd/demo" {
		t.Fatalf("left from file -> %q, want cmd/demo", id)
	}
	d.Send(key(flatte.KeyLeft))
	if row, _ := d.State().cursorRow(); row.Expanded {
		t.Fatal("left on expanded dir did not collapse it")
	}
	d.Send(key(flatte.KeyLeft))
	if id := d.State().tree.CursorID(); id != "cmd/demo" { // it has the row of cmd too, at the top
		t.Fatalf("left from a collapsed top folder -> %q, want cmd/demo", id)
	}
}

func TestFocusAndQuitBindings(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	s := d.State()
	for _, want := range []Pane{PaneEditor, PaneSessions, PaneTree} {
		d.Send(key(flatte.KeyTab))
		if s.focused() != want {
			t.Fatalf("focus = %v, want %v", s.focused(), want)
		}
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift})
	if s.focused() != PaneSessions {
		t.Fatalf("shift-tab focus = %v", s.focused())
	}
	d.Send(char('q'))
	if d.Quit() {
		t.Fatal("plain q quit the app")
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'q', Mod: flatte.ModCtrl})
	if !d.Quit() {
		t.Fatal("ctrl+q did not quit")
	}
}

func TestScanErrorIsShown(t *testing.T) {
	t.Parallel()
	d := flatest.Start(App(testState(t, filepath.Join(t.TempDir(), "missing"))), 120)
	defer d.Close()
	got := frameText(d.Settle())
	if !strings.Contains(got, "Scan failed") || !strings.Contains(got, "Cannot read folder:") || !strings.Contains(got, "directory") {
		t.Fatalf("scan error frame:\n%s", got)
	}
}

func TestViewIsPure(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	selectPath(t, d, "README.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	before := *s
	before.deps = deps{}
	a := View(s, flatte.RenderContext{Width: 120})
	b := View(s, flatte.RenderContext{Width: 120})
	if !reflect.DeepEqual(a, b) {
		t.Fatal("View is not deterministic")
	}
	after := *s
	after.deps = deps{}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("View mutated state")
	}
}

func TestTinyFramesDoNotPanic(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	for _, size := range [][2]int{{0, 0}, {1, 1}, {5, 2}, {20, 3}, {200, 4}} {
		d.Send(flatte.ResizeEvent{Width: size[0], Height: size[1]})
		_ = View(d.State(), flatte.RenderContext{Width: size[0]})
	}
}

func TestRenderLineExpandsTabsByDisplayCells(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"\tx": "    x", "ab\tc": "ab  c", "none": "none", "a\t\tb": "a       b",
		"世\tx": "世  x", // a wide rune takes two cells before the tab stop
		"":     "",
	} {
		if got := renderLine(in, nil, lineSel{}, codeStyle{}); got != want {
			t.Errorf("renderLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenderLineStylesSpansAndIgnoresBadOnes(t *testing.T) {
	t.Parallel()
	styles := map[syntax.Kind]lipgloss.Style{syntax.KindKeyword: lipgloss.NewStyle().Bold(true)}
	line := "\tfunc x"
	got := renderLine(line, []syntax.Span{{Start: 1, End: 5, Kind: syntax.KindKeyword}, {Start: 3, End: 9, Kind: syntax.KindString}}, lineSel{}, codeStyle{kinds: styles})
	if flatest.CleanFrame(got) != "    func x" {
		t.Fatalf("text = %q", flatest.CleanFrame(got))
	}
	if !strings.Contains(got, lipgloss.NewStyle().Bold(true).Render("func")) {
		t.Fatalf("keyword not styled: %q", got)
	}
}

func TestBaseName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"/a/b": "b", "/a/b/": "b", "b": "b", "/": "/", `C:\x\y`: "y"} {
		if got := baseName(in); got != want {
			t.Fatalf("baseName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClickTreeRowOpensFileAndTogglesFolder(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	// Rows start below the header (0) and the section title (1): build 2,
	// cmd/demo 3, docs 4, .gitignore 5, logo.bin 6, long.txt 7, README.md 8.
	d.Send(click(8, 7))
	d.Settle()
	s := d.State()
	if s.currentFile().path != "long.txt" || s.tree.CursorID() != "long.txt" {
		t.Fatalf("click opened %q, cursor %q; want long.txt", s.currentFile().path, s.tree.CursorID())
	}
	if s.focused() != PaneEditor {
		t.Fatalf("focus after open = %v, want editor", s.focused())
	}
	d.Send(click(8, 3))
	if row, ok := s.cursorRow(); !ok || row.ID != "cmd/demo" || !row.Expanded {
		t.Fatalf("click on folder: row = %+v, want cmd/demo expanded", row)
	}
	if s.focused() != PaneTree {
		t.Fatalf("focus after folder click = %v, want files", s.focused())
	}
}

func TestWheelScrollsEditor(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	selectPath(t, d, "long.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	wheel := func(b flatte.MouseButton) {
		d.Send(flatte.MouseEvent{X: 60, Y: 10, Button: b, Action: flatte.MousePress})
	}
	wheel(flatte.MouseWheelDown)
	if got := d.State().currentFile().scroll; got != wheelLines {
		t.Fatalf("scroll after wheel down = %d, want %d", got, wheelLines)
	}
	wheel(flatte.MouseWheelUp)
	wheel(flatte.MouseWheelUp)
	if got := d.State().currentFile().scroll; got != 0 {
		t.Fatalf("scroll after wheel up = %d, want 0", got)
	}
}

func TestLayoutSetsPaneHeights(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	s := d.State()
	// 24 rows - header - status = 22 for the editor body (no file open, so
	// no file header); the tree loses one more row to its section title.
	if s.editorRows != 22 || s.treeRows != 21 {
		t.Fatalf("editorRows=%d treeRows=%d, want 22 and 21", s.editorRows, s.treeRows)
	}
	d.Send(flatte.ResizeEvent{Width: 120, Height: 40})
	d.Frame()
	if s.editorRows != 38 {
		t.Fatalf("after resize editorRows=%d, want 38", s.editorRows)
	}
}

func TestCodePaletteFollowsAppearance(t *testing.T) {
	t.Parallel()
	s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
	if s.currentFile().lang != "go" || len(s.currentFile().colors.Line(0)) == 0 {
		t.Fatalf("fixture not highlighted: lang=%q", s.currentFile().lang)
	}
	at := func(a flatte.Appearance) string {
		return s.codeLines(palette(flatte.RenderContext{Appearance: a}), false)
	}
	dark, unknown, light := at(flatte.AppearanceDark), at(flatte.AppearanceUnknown), at(flatte.AppearanceLight)
	if dark != unknown {
		t.Error("unknown appearance should use the dark palette")
	}
	if dark == light {
		t.Error("light and dark palettes render identically")
	}
	if flatest.CleanFrame(dark) != flatest.CleanFrame(light) {
		t.Error("palettes changed the text, not just its color")
	}
	// "import" is off the cursor's line, so it carries only its kind's style
	// (line 1, the cursor's, also has the current-line background).
	if !strings.Contains(dark, codePaletteOf(darkPalette()).kinds[syntax.KindKeyword].Render("import")) {
		t.Errorf("dark keyword not styled: %q", dark)
	}
	cl := darkPalette().CurrentLine
	if !strings.Contains(strings.Split(dark, "\n")[0], fmt.Sprintf("48;2;%d;%d;%d", cl.R, cl.G, cl.B)) {
		t.Errorf("the cursor's line has no current-line background: %q", strings.Split(dark, "\n")[0])
	}
}

func TestCodePaletteMapsEveryKindToItsSyntaxRole(t *testing.T) {
	t.Parallel()
	for _, p := range []*theme.Palette{darkPalette(), lightPalette()} {
		roles := map[syntax.Kind]color.NRGBA{
			syntax.KindKeyword: p.Syntax.Keyword, syntax.KindControl: p.Syntax.Control, syntax.KindLabel: p.Syntax.Label,
			syntax.KindType: p.Syntax.Type, syntax.KindTypeParameter: p.Syntax.TypeParameter,
			syntax.KindFunction: p.Syntax.Func, syntax.KindMethod: p.Syntax.Method,
			syntax.KindVariable: p.Syntax.Variable, syntax.KindParameter: p.Syntax.Parameter, syntax.KindProperty: p.Syntax.Property,
			syntax.KindConstant: p.Syntax.Constant, syntax.KindNumber: p.Syntax.Number,
			syntax.KindString: p.Syntax.String, syntax.KindEscape: p.Syntax.Escape, syntax.KindFormatVerb: p.Syntax.FormatVerb,
			syntax.KindComment: p.Syntax.Comment, syntax.KindDocComment: p.Syntax.DocComment,
			syntax.KindTodo:     p.Syntax.Todo,
			syntax.KindOperator: p.Syntax.Operator, syntax.KindPunctuation: p.Syntax.Punctuation,
			syntax.KindTag: p.Syntax.Tag, syntax.KindAttribute: p.Syntax.Attribute, syntax.KindStructTag: p.Syntax.StructTag,
			syntax.KindBuiltin:      p.Syntax.Builtin,
			syntax.KindPreprocessor: p.Syntax.Preprocessor, syntax.KindAnnotation: p.Syntax.Annotation,
			syntax.KindHeading: p.Syntax.Heading, syntax.KindLink: p.Syntax.Link,
			syntax.KindNamespace: p.Syntax.Namespace,
		}
		pal := codePaletteOf(p)
		if len(pal.kinds) != len(roles) {
			t.Fatalf("appearance palette has %d syntax kinds, want %d", len(pal.kinds), len(roles))
		}
		seen := make(map[color.NRGBA]syntax.Kind, len(roles))
		for kind, want := range roles {
			if other, exists := seen[want]; exists {
				t.Errorf("kinds %d and %d share syntax color %v", other, kind, want)
			}
			seen[want] = kind
			got, ok := pal.kinds[kind]
			if !ok {
				t.Errorf("kind %d has no style", kind)
				continue
			}
			fg, ok := got.GetForeground().(color.NRGBA)
			if !ok || fg != want {
				t.Errorf("kind %d foreground = %v, want %v", kind, got.GetForeground(), want)
			}
		}
		if !pal.kinds[syntax.KindTodo].GetItalic() {
			t.Error("TODO markers are not italic")
		}
		if pal.kinds[syntax.KindNamespace].GetItalic() {
			t.Error("package names should stay plain")
		}
	}
}

func TestIgnoredEntriesAreListedAndDimmed(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	s := d.State()
	if !s.ignored["logo.bin"] || !s.ignored["build"] || s.ignored["long.txt"] {
		t.Fatalf("ignored = %v", s.ignored)
	}
	if !s.pending["build"] {
		t.Fatal("ignored folder build should be pending (unread)")
	}
	got := frameText(d.Frame())
	for _, want := range []string{"logo.bin", "build", ".gitignore"} {
		if !strings.Contains(got, want) {
			t.Fatalf("frame lacks %q:\n%s", want, got)
		}
	}
	// Dimmed, by a text role (the host resolves it in either appearance),
	// in a color the plain files do not use.
	rows := s.treeRowNodes(false, true)
	if !rowHasStyle(rows, "tree:logo.bin", ignoredStyle()) || rowHasStyle(rows, "tree:long.txt", ignoredStyle()) {
		t.Fatal("ignored styling wrong")
	}
}

// rowHasStyle reports whether the tree row with id holds a label in st's
// foreground color or color role.
func rowHasStyle(rows []layout.Node, id string, st layout.TextStyle) bool {
	for _, n := range rows {
		r, ok := n.(layout.Row)
		if !ok || r.ID != id {
			continue
		}
		for _, k := range r.Children {
			if l, ok := k.(layout.Label); ok && l.Style.Fg == st.Fg && l.Style.Color == st.Color {
				return true
			}
		}
	}
	return false
}

func TestExpandingIgnoredFolderLoadsItLazily(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	selectPath(t, d, "build")
	d.Send(key(flatte.KeyRight))
	s := d.State()
	if !s.loading["build"] {
		t.Fatal("expanding a pending folder did not start loading")
	}
	if got := frameText(d.Frame()); !strings.Contains(got, "Loading…") {
		t.Fatalf("no placeholder while loading:\n%s", got)
	}
	// Enter on the placeholder does nothing (it is not a file).
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	if s.currentFile().path != "" {
		t.Fatalf("placeholder opened %q", s.currentFile().path)
	}
	d.Send(key(flatte.KeyUp))
	d.Settle()
	if s.pending["build"] || s.loading["build"] {
		t.Fatalf("after load: pending=%v loading=%v", s.pending["build"], s.loading["build"])
	}
	if s.tree.CursorID() != "build" {
		t.Fatalf("cursor moved to %q during load", s.tree.CursorID())
	}
	got := frameText(d.Frame())
	if strings.Contains(got, "Loading…") || !strings.Contains(got, "out") || !strings.Contains(got, "run.log") {
		t.Fatalf("loaded folder:\n%s", got)
	}
	// Everything inside an ignored folder is ignored; its subfolder is
	// pending in turn, and opening it loads one more level.
	if !s.ignored["build/run.log"] || !s.pending["build/out"] {
		t.Fatalf("children: ignored=%v pending=%v", s.ignored, s.pending)
	}
	selectPath(t, d, "build/out")
	d.Send(key(flatte.KeyRight))
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "a.txt") {
		t.Fatalf("nested pending folder did not load:\n%s", frameText(d.Frame()))
	}
	// Collapsing and re-expanding does not load again.
	d.Send(key(flatte.KeyLeft))
	d.Send(key(flatte.KeyRight))
	if s.loading["build/out"] {
		t.Fatal("re-expanding a loaded folder reloaded it")
	}
}

func TestGraftOfUnreadableFolderStopsLoading(t *testing.T) {
	t.Parallel()
	s := testScannedState(t, copyFixture(t), "")
	s.loading = map[string]bool{"build": true}
	s.graft("build", directoryListing{}, os.ErrPermission)
	if s.pending["build"] || s.loading["build"] {
		t.Fatalf("pending=%v loading=%v", s.pending["build"], s.loading["build"])
	}
	if e := findEntry(&s.entries, "build"); e == nil || e.Children != nil {
		t.Fatalf("entry = %+v", e)
	}
	if findEntry(&s.entries, "no/such") != nil {
		t.Fatal("found a missing path")
	}
}

// In a window the tree's visible rows are counted in row heights, not in
// lines of the font: kit rows are taller than a line.
func TestTreeRowsCountedInPoints(t *testing.T) {
	t.Parallel()
	s := testScannedState(t, copyFixture(t), "")
	first := s.tree.VisibleRows()[0].ID
	points := map[string]layout.PointRect{idTreeBody: {H: 240}, treeRowPrefix + first: {H: 24}}
	s.adoptLayout(map[string]layout.Rect{idTreeBody: {H: 12}}, points)
	if s.treeRows != 10 {
		t.Errorf("rows %d, want 240/24 = 10", s.treeRows)
	}
	s.adoptLayout(map[string]layout.Rect{idTreeBody: {H: 12}}, nil) // a terminal: one row a line
	if s.treeRows != 12 {
		t.Errorf("terminal rows %d, want 12", s.treeRows)
	}
}

// The Files tree moves as a native outline: Home and End go to the first
// and last rows, → on an open folder steps into it.
func TestTreeHomeEndAndRightIntoFolder(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	selectPath(t, d, "cmd/demo/main.go")
	s := d.State()
	rows := s.tree.VisibleRows()
	d.Send(key(flatte.KeyEnd))
	if id := s.tree.CursorID(); id != rows[len(rows)-1].ID {
		t.Fatalf("End -> %q, want %q", id, rows[len(rows)-1].ID)
	}
	d.Send(key(flatte.KeyHome))
	if id := s.tree.CursorID(); id != rows[0].ID {
		t.Fatalf("Home -> %q, want %q", id, rows[0].ID)
	}
	selectPath(t, d, "cmd/demo")
	d.Send(key(flatte.KeyRight))
	if id := s.tree.CursorID(); id != "cmd/demo/main.go" {
		t.Fatalf("→ on an open folder -> %q, want its first child", id)
	}
}
