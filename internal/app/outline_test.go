package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/symbols"
)

// outlineFixture's definitions (0-based lines): Store 2-5 with fields
// Value and Name, its method Get 7, Count 9, Label 10, main 12.
const outlineFixture = `package demo

type Store struct {
	Value int
	Name  string
}

func (s *Store) Get() int { return s.Value }

const Count = 2
var Label = "demo"

func main() {}
`

// outlineApp opens path with the Outline pane showing its symbols.
func outlineApp(t *testing.T, path, source string) *flatest.Driver[State] {
	t.Helper()
	root := restoreRoot(t, map[string]string{path: source})
	s := testScannedState(t, root, path)
	d := flatest.Start(App(s), 120)
	t.Cleanup(d.Close)
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mToggleOutline})
	d.Send(key(flatte.KeyEscape)) // the keyboard back to the editor
	d.Settle()
	if !s.toolOn(toolOutline) || !s.currentFile().structure.loaded {
		t.Fatalf("the Outline did not open with symbols: hidden=%v structure=%+v", !s.toolOn(toolOutline), s.currentFile().structure)
	}
	return d
}

// outlineNames are the rows' names, a child's indented.
func outlineNames(rows []outlineRow) []string {
	var names []string
	for _, row := range rows {
		names = append(names, strings.Repeat(" ", row.depth)+row.symbol.Name)
	}
	return names
}

func TestBuildOutlineRowsGroupsTypesAndFilters(t *testing.T) {
	t.Parallel()
	syms := symbols.Extract("go", outlineFixture)
	rows := buildOutlineRows(buildScopes(syms), "", nil)
	if got, want := outlineNames(rows), []string{"Store", " Value", " Name", " Get", "Count", "Label", "main"}; !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}
	if !rows[0].children || !rows[0].open || rows[1].children {
		t.Fatalf("the type's row: %+v", rows[0])
	}
	// The filter keeps a matching child under its type, and a matching type
	// with all its children.
	if got, want := outlineNames(buildOutlineRows(buildScopes(syms), "get", nil)), []string{"Store", " Get"}; !slices.Equal(got, want) {
		t.Fatalf("filtered %q, want %q", got, want)
	}
	if got := outlineNames(buildOutlineRows(buildScopes(syms), "stor", nil)); len(got) != 4 {
		t.Fatalf("a matching type keeps its children: %q", got)
	}
	// Methods of a type declared in another file gather under its name.
	other := symbols.Extract("go", "package demo\n\nfunc New() {}\n\nfunc (v *View) A() {}\n\nfunc (v *View) B() {}\n")
	if got, want := outlineNames(buildOutlineRows(buildScopes(other), "", nil)), []string{"New", "View", " A", " B"}; !slices.Equal(got, want) {
		t.Fatalf("methods of another file's type: %q, want %q", got, want)
	}
	shut := buildOutlineRows(buildScopes(syms), "", map[string]bool{rows[0].key: true})
	if got, want := outlineNames(shut), []string{"Store", "Count", "Label", "main"}; !slices.Equal(got, want) || shut[0].open {
		t.Fatalf("a shut type: %q", got)
	}
}

func TestOutlineMarksTheCaretsDefinition(t *testing.T) {
	t.Parallel()
	d := outlineApp(t, "main.go", outlineFixture)
	s := d.State()
	f := s.currentFile()
	for _, tc := range []struct {
		line int
		want string
	}{{7, "Get"}, {3, "Value"}, {5, "Store"}, {12, "main"}} {
		f.doc.SetCursor(buffer.Pos{Line: tc.line}, false)
		d.Send(key(flatte.KeyEnd)) // any event: the pane follows the caret
		rows := s.outlineRows()
		if i := outlineRowIndex(rows, s.outline.selected); i < 0 || rows[i].symbol.Name != tc.want {
			t.Fatalf("caret on line %d marks %q, want %s", tc.line, s.outline.selected, tc.want)
		}
	}
	// The pane keeps the marked row in view as the caret moves.
	many := "package demo\n\n"
	for i := range 60 {
		many += "func F" + string(rune('A'+i%26)) + string(rune('a'+i/26)) + "() {}\n"
	}
	d = outlineApp(t, "many.go", many)
	s = d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 61}, false)
	d.Send(key(flatte.KeyEnd))
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "FHc") || strings.Contains(frameText(d.Frame()), "ƒ FAa") {
		t.Fatalf("the caret's row is not scrolled into view:\n%s", frameText(d.Frame()))
	}
}

// The rows of a new filter nest by the parse's scopes, the ones breadcrumbs
// read; each symbol's parent is not found again for every key.
func TestOutlineRowsReadTheParsesScopes(t *testing.T) {
	t.Parallel()
	s := outlineApp(t, "main.go", outlineFixture).State()
	syms := []symbols.Symbol{
		{Name: "Outer", Kind: symbols.KindFunction, Line: 2, EndLine: 3},
		{Name: "Inner", Kind: symbols.KindFunction, Container: "Outer", Line: 6, EndLine: 6},
	}
	// As a parse of a language that nests Inner in Outer would say, though
	// these lines alone do not: tells reading the scopes from finding them.
	s.currentFile().structure.symbols = syms
	s.currentFile().structure.scopes = scopeIndex{syms: syms, parent: []int{-1, 0}}
	for _, query := range []string{"", "inner"} {
		s.outline.filter.Value = query
		if got, want := outlineNames(s.outlineRows()), []string{"Outer", " Inner"}; !slices.Equal(got, want) {
			t.Errorf("filter %q: rows %q, want %q", query, got, want)
		}
	}
}

func TestOutlineKeysFilterAndJump(t *testing.T) {
	t.Parallel()
	d := outlineApp(t, "main.go", outlineFixture)
	s := d.State()
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Line: 9}, false) // Count
	d.Send(key(flatte.KeyEnd))

	// Tab reaches the Outline as it does the other panes.
	s.focus.Select(int(PaneEditor))
	d.Send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift})
	d.Send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift})
	if s.focused() != PaneOutline {
		t.Fatalf("Tab focus = %v, want the Outline", s.focused())
	}
	selected := func() string {
		rows := s.outlineRows()
		return rows[outlineRowIndex(rows, s.outline.selected)].symbol.Name
	}
	// Up from Count is Get; Left from a child goes to its type, and again
	// shuts it; Right opens it.
	d.Send(key(flatte.KeyUp))
	if got := selected(); got != "Get" {
		t.Fatalf("Up: %s", got)
	}
	d.Send(key(flatte.KeyLeft))
	d.Send(key(flatte.KeyLeft))
	if got := selected(); got != "Store" || len(s.outlineRows()) != 4 {
		t.Fatalf("Left twice: %s rows %q", got, outlineNames(s.outlineRows()))
	}
	d.Send(key(flatte.KeyRight))
	if len(s.outlineRows()) != 7 {
		t.Fatalf("Right did not open the type: %q", outlineNames(s.outlineRows()))
	}
	d.Send(key(flatte.KeyDown))
	if got := selected(); got != "Value" {
		t.Fatalf("Down: %s", got)
	}
	d.Send(key(flatte.KeyEnter))
	if s.focused() != PaneEditor || f.doc.Cursor() != (buffer.Pos{Line: 3, Col: 1}) {
		t.Fatalf("Enter: focus %v cursor %+v", s.focused(), f.doc.Cursor())
	}

	// / types in the filter, where the arrows still move the pick.
	s.focus.Select(int(PaneOutline))
	d.Send(char('/'))
	typeText(d, "get")
	if got := outlineNames(s.outlineRows()); !slices.Equal(got, []string{"Store", " Get"}) || s.outline.filter.Value != "get" {
		t.Fatalf("filter %q: %q", s.outline.filter.Value, got)
	}
	d.Send(key(flatte.KeyUp))
	if got := selected(); got != "Store" || !s.outline.filterFocused {
		t.Fatalf("Up in the filter: %s", got)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	if f.doc.Cursor().Line != 7 || s.focused() != PaneEditor {
		t.Fatalf("filtered jump: cursor %+v focus %v", f.doc.Cursor(), s.focused())
	}
	// A click on the filter focuses it.
	r := s.rects[idOutlineFilter]
	clickXY(d, r.X+1, r.Y)
	if s.focused() != PaneOutline || !s.outline.filterFocused {
		t.Fatalf("filter click: focus %v filter %v", s.focused(), s.outline.filterFocused)
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(key(flatte.KeyEscape))
	if s.focused() != PaneEditor {
		t.Fatalf("Escape twice: focus %v", s.focused())
	}
}

func TestOutlineClickJumpsIntoFoldedText(t *testing.T) {
	t.Parallel()
	d := outlineApp(t, "main.go", outlineFixture)
	d.Advance(structureDelay)
	s := d.State()
	f := s.currentFile()
	foldAtCaret(d, 2) // the struct, its fields hidden
	if !f.doc.Folded(4) {
		t.Fatalf("the struct did not fold: %+v", f.doc.Folds())
	}
	name := symbols.Symbol{Name: "Name", Kind: "field", Container: "Store", Line: 4, Col: 1, EndLine: 4}
	r, ok := s.rects[outlineRowPrefix+outlineSymbolKey(name)]
	if !ok {
		t.Fatalf("no row for the field: %q", outlineNames(s.outlineRows()))
	}
	clickXY(d, r.X+3, r.Y)
	if got := f.doc.Cursor(); got != (buffer.Pos{Line: 4, Col: 1}) || s.focused() != PaneEditor || f.doc.Folded(4) {
		t.Fatalf("click jump: cursor %+v focus %v folds %+v", got, s.focused(), f.doc.Folds())
	}
}

func TestOutlineEmptyStates(t *testing.T) {
	t.Parallel()
	d := outlineApp(t, "notes.txt", "plain text\nwithout symbols\n")
	if text := frameText(d.Frame()); !strings.Contains(text, "No symbols") {
		t.Fatalf("no empty state for a file without symbols:\n%s", text)
	}
	d = outlineApp(t, "main.go", outlineFixture)
	s := d.State()
	s.focus.Select(int(PaneOutline))
	d.Send(char('/'))
	typeText(d, "zzz")
	if text := frameText(d.Frame()); !strings.Contains(text, "No matching symbols.") {
		t.Fatalf("no state for a filter without matches:\n%s", text)
	}
}

func TestOutlineTerminalGolden(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	selectPath(t, d, "cmd/demo/main.go")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mToggleOutline})
	d.Send(key(flatte.KeyEscape))                                             // the keyboard back to the editor
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 5, Col: 1}, false) // in main
	d.Send(key(flatte.KeyEnd))
	d.Settle()
	flatest.AssertGoldenFrame(t, "testdata/outline.golden", d.Frame())
}

// The Outline's view reads what Handle prepared: drawing it writes no
// state (its rows' memo is built before View), and the rows it draws and
// a page's size come from the pane's height Handle recorded.
func TestOutlineViewWritesNoState(t *testing.T) {
	t.Parallel()
	d := outlineApp(t, "main.go", outlineFixture)
	s := d.State()
	memo := s.outline.memo
	if memo == nil {
		t.Fatal("no rows were prepared before the frame")
	}
	s.outline.memo = nil
	_ = View(s, flatte.RenderContext{Width: 120})
	if s.outline.memo != nil {
		t.Fatal("View built the Outline's rows memo")
	}
	s.outline.memo = memo
	if s.outline.lines.view <= 0 {
		t.Fatalf("the pane's height was not recorded: %v", s.outline.lines.view)
	}
}

// Typing in the Outline narrows it, and Enter goes to the first match, not
// the type it is listed under.
func TestOutlineNarrowsAsANameIsTyped(t *testing.T) {
	t.Parallel()
	d := outlineApp(t, "main.go", outlineFixture)
	s := d.State()
	f := s.currentFile()
	pick := func() string {
		rows := s.outlineRows()
		if i := outlineRowIndex(rows, s.outline.selected); i >= 0 {
			return rows[i].symbol.Name
		}
		return ""
	}
	for _, tc := range []struct {
		typed, pick string
		line        int
	}{
		{"get", "Get", 7},
		{"la", "Label", 10}, // l and j were moves once
		{"st", "Store", 2},
		{"NAME", "Name", 4},
	} {
		s.focus.Select(int(PaneOutline))
		typeText(d, tc.typed)
		if s.outline.filter.Value != tc.typed || pick() != tc.pick {
			t.Fatalf("typed %q: filter %q, picked %q", tc.typed, s.outline.filter.Value, pick())
		}
		d.Send(key(flatte.KeyEnter))
		if s.focused() != PaneEditor || f.doc.Cursor().Line != tc.line {
			t.Fatalf("Enter on %q: focus %v, line %d", tc.pick, s.focused(), f.doc.Cursor().Line)
		}
		if s.outline.filter.Value != "" || len(s.outlineRows()) != 7 {
			t.Fatalf("still narrowed to %q after the jump", s.outline.filter.Value)
		}
	}
	// Escape gives the whole outline back, then the editor its keyboard;
	// Enter with no match does nothing.
	s.focus.Select(int(PaneOutline))
	typeText(d, "zzz")
	d.Send(key(flatte.KeyEnter))
	if s.focused() != PaneOutline || s.outline.filter.Value != "zzz" {
		t.Fatalf("Enter without a match: focus %v, filter %q", s.focused(), s.outline.filter.Value)
	}
	d.Send(key(flatte.KeyEscape))
	if s.focused() != PaneOutline || len(s.outlineRows()) != 7 {
		t.Fatalf("Escape: focus %v, rows %q", s.focused(), outlineNames(s.outlineRows()))
	}
	d.Send(key(flatte.KeyEscape))
	if s.focused() != PaneEditor {
		t.Fatalf("Escape again: focus %v", s.focused())
	}
}
