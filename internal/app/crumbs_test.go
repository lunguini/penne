package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/symbols"
)

// crumbSource: a type with two methods declared apart, and main.
// Lines (0-based): Store 2-4, Get 6-8, Set 10-12, main 14-16.
const crumbSource = `package demo

type Store struct {
	Value int
}

func (s *Store) Get() int {
	return s.Value
}

func (s *Store) Set(v int) {
	s.Value = v
}

func main() {
	println("x")
}
`

// crumbApp opens open in a workspace of files with its structure parsed.
func crumbApp(t *testing.T, files map[string]string, open string, width int) *flatest.Driver[State] {
	t.Helper()
	root := restoreRoot(t, files)
	s := testScannedState(t, root, open)
	d := flatest.Start(App(s), width)
	t.Cleanup(d.Close)
	d.Settle()
	d.Advance(structureDelay) // typing has paused: the parse starts
	waitFor(t, d, "the file's structure", func(s *State) bool { return s.currentFile().structure.loaded && s.currentFile().structure.ready })
	if s.focused() != PaneEditor {
		s.focus.Select(int(PaneEditor))
	}
	return d
}

// crumbLabels are the bar's segments of the active pane.
func crumbLabels(s *State) []string {
	var out []string
	for _, c := range s.paneView(s.pane).crumbs() {
		out = append(out, c.label)
	}
	return out
}

// goToLine puts the caret at the start of line (0-based) with the keys.
func goToLine(d *flatest.Driver[State], line int) {
	at := d.State().currentFile().doc.Cursor().Line
	for ; at < line; at++ {
		d.Send(key(flatte.KeyDown))
	}
	for ; at > line; at-- {
		d.Send(key(flatte.KeyUp))
	}
	d.Settle()
}

func TestScopesNestAndFindSiblings(t *testing.T) {
	t.Parallel()
	syms := symbols.Extract("go", crumbSource)
	x := buildScopes(syms)
	name := func(idx []int) (out []string) {
		for _, i := range idx {
			out = append(out, syms[i].Name)
		}
		return out
	}
	if got, want := name(x.at(3, false)), []string{"Store", "Value"}; !slices.Equal(got, want) {
		t.Errorf("around the field: %q, want %q", got, want)
	}
	if got, want := name(x.at(7, false)), []string{"Get"}; !slices.Equal(got, want) {
		t.Errorf("in Get: %q, want %q", got, want)
	}
	if got := name(x.at(5, false)); len(got) != 0 {
		t.Errorf("between definitions: %q", got)
	}
	// With before, only what began above the line: Get's own header line is not above itself.
	if got := name(x.at(6, true)); len(got) != 0 {
		t.Errorf("on Get's header, before: %q", got)
	}
	if got, want := name(x.at(7, true)), []string{"Get"}; !slices.Equal(got, want) {
		t.Errorf("below Get's header, before: %q, want %q", got, want)
	}
	get := slices.IndexFunc(syms, func(s symbols.Symbol) bool { return s.Name == "Get" })
	if got, want := name(x.siblings(get)), []string{"Get", "Set"}; !slices.Equal(got, want) {
		t.Errorf("Get's siblings: %q, want its receiver's methods %q", got, want)
	}
	top := slices.IndexFunc(syms, func(s symbols.Symbol) bool { return s.Name == "main" })
	if got, want := name(x.siblings(top)), []string{"Store", "main"}; !slices.Equal(got, want) {
		t.Errorf("main's siblings: %q, want %q", got, want)
	}
	// One-line definitions hold nothing: a one-line type's neighbour is not its child.
	one := symbols.Extract("go", "package p\n\ntype A int\n\ntype B int\n")
	for i, p := range buildScopes(one).parent {
		if p != -1 {
			t.Errorf("%s has parent %d", one[i].Name, p)
		}
	}
}

// The bar names the file's folders, its name, then the definitions around
// the caret, and follows the caret as it moves.
func TestBreadcrumbsFollowTheCaret(t *testing.T) {
	t.Parallel()
	d := crumbApp(t, map[string]string{"pkg/demo.go": crumbSource, "README.md": "x\n"}, "pkg/demo.go", 120)
	s := d.State()
	if got, want := crumbLabels(s), []string{"pkg", "demo.go"}; !slices.Equal(got, want) {
		t.Fatalf("at the top: %q, want %q", got, want)
	}
	goToLine(d, 7) // in Get
	if got, want := crumbLabels(s), []string{"pkg", "demo.go", "Store", "Get"}; !slices.Equal(got, want) {
		t.Fatalf("in Get: %q, want %q (the method's receiver, then it)", got, want)
	}
	// What is on screen is the bar's segments in order, on one line.
	var bar string
	for _, l := range strings.Split(frameText(d.Frame()), "\n") {
		if strings.Contains(l, "pkg") && strings.Contains(l, "Get") {
			bar = l
		}
	}
	if bar == "" {
		t.Fatalf("no bar with the path and Get:\n%s", frameText(d.Frame()))
	}
	for _, part := range []string{"pkg", "demo.go", "Store", "Get"} {
		if !strings.Contains(bar, part) {
			t.Errorf("bar %q lacks %q", bar, part)
		}
	}
	goToLine(d, 15) // in main
	if got, want := crumbLabels(s), []string{"pkg", "demo.go", "main"}; !slices.Equal(got, want) {
		t.Fatalf("in main: %q, want %q", got, want)
	}
	goToLine(d, 3) // the struct's field
	if got, want := crumbLabels(s), []string{"pkg", "demo.go", "Store", "Value"}; !slices.Equal(got, want) {
		t.Fatalf("on the field: %q, want %q", got, want)
	}
}

// A definition's segment lists the definitions at its level; choosing one
// goes to it.
func TestBreadcrumbSymbolMenuJumps(t *testing.T) {
	t.Parallel()
	d := crumbApp(t, map[string]string{"pkg/demo.go": crumbSource}, "pkg/demo.go", 120)
	s := d.State()
	goToLine(d, 7)
	clickTarget(t, d, crumbPrefix+"3") // Get
	if !s.crumbs.open {
		t.Fatalf("clicking Get's segment opened nothing:\n%s", frameText(d.Frame()))
	}
	if got := frameText(d.Frame()); !strings.Contains(got, "Set") {
		t.Fatalf("the list lacks Set, Get's sibling:\n%s", got)
	}
	if s.crumbs.rows[s.crumbs.list.Cursor()].label != "Get" {
		t.Errorf("the list starts on %q, want the segment's own row", s.crumbs.rows[s.crumbs.list.Cursor()].label)
	}
	clickTarget(t, d, crumbRowPrefix+"1") // Set
	if s.crumbs.open {
		t.Fatal("the list stayed open after a choice")
	}
	if line := s.currentFile().doc.Cursor().Line; line != 10 {
		t.Fatalf("caret on line %d, want Set's (10)", line)
	}
	if got, want := crumbLabels(s), []string{"pkg", "demo.go", "Store", "Set"}; !slices.Equal(got, want) {
		t.Errorf("after the jump: %q, want %q", got, want)
	}
	// The receiver's own segment lists the top level's definitions.
	clickTarget(t, d, crumbPrefix+"2") // Store
	if got := rowLabels(s); !slices.Equal(got, []string{"Store", "main"}) {
		t.Errorf("Store's siblings: %q", got)
	}
	// Keys: down, then Enter; Escape closes.
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if line := s.currentFile().doc.Cursor().Line; line != 14 {
		t.Fatalf("Enter on main went to line %d, want 14", line)
	}
	clickTarget(t, d, crumbPrefix+"2")
	d.Send(key(flatte.KeyEscape))
	if s.crumbs.open {
		t.Fatal("Escape left the list open")
	}
	clickTarget(t, d, crumbPrefix+"2")
	clickXY(d, s.frameW-3, s.editorBody.Y+s.editorBody.H-2) // a press elsewhere closes it
	if s.crumbs.open {
		t.Fatal("a press outside left the list open")
	}
}

func rowLabels(s *State) (out []string) {
	for _, r := range s.crumbs.rows {
		out = append(out, r.label)
	}
	return out
}

// A folder's or file's segment lists the entries beside it: a file opens, a
// folder is shown in the Files tree.
func TestBreadcrumbPathMenuJumps(t *testing.T) {
	t.Parallel()
	d := crumbApp(t, map[string]string{
		"pkg/demo.go": crumbSource, "pkg/other.go": "package demo\n", "cmd/main.go": "package main\n", "README.md": "x\n",
	}, "pkg/demo.go", 120)
	s := d.State()
	clickTarget(t, d, crumbPrefix+"1") // demo.go
	if got, want := rowLabels(s), []string{"demo.go", "other.go"}; !slices.Equal(got, want) {
		t.Fatalf("beside demo.go: %q, want %q", got, want)
	}
	clickTarget(t, d, crumbRowPrefix+"1")
	if got := s.currentFile().path; got != "pkg/other.go" {
		t.Fatalf("opened %q, want pkg/other.go", got)
	}
	clickTarget(t, d, crumbPrefix+"0") // pkg
	if got, want := rowLabels(s), []string{"cmd", "pkg", "README.md"}; !slices.Equal(got, want) {
		t.Fatalf("beside pkg: %q, want folders then files %q", got, want)
	}
	if !s.crumbs.rows[0].dir || s.crumbs.rows[2].dir {
		t.Errorf("rows: %+v", s.crumbs.rows)
	}
	clickTarget(t, d, crumbRowPrefix+"0") // cmd, a folder
	if got := s.filesTree().CursorID(); got != "cmd" {
		t.Fatalf("the Files tree is on %q, want cmd", got)
	}
	clickTarget(t, d, crumbPrefix+"0")
	clickTarget(t, d, crumbRowPrefix+"2") // README.md
	if got := s.currentFile().path; got != "README.md" {
		t.Fatalf("opened %q, want README.md", got)
	}
	// A file with no folders (and nothing in its definitions) lists its neighbours too.
	if got := crumbLabels(s); !slices.Equal(got, []string{"README.md"}) {
		t.Errorf("README's bar: %q", got)
	}
}

// A long sibling menu uses native row paging, type-to-select and a
// captured scrollbar drag that survives the pointer leaving the bar.
func TestBreadcrumbLongMenu(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	for i := range 3 * crumbMenuRows {
		files[fmt.Sprintf("pkg/file%02d.txt", i)] = "x\n"
	}
	d := crumbApp(t, files, "pkg/file00.txt", 120)
	s := d.State()
	clickTarget(t, d, crumbPrefix+"1")
	d.Send(key(flatte.KeyPageDown))
	if got := s.crumbs.list.Cursor(); got != crumbMenuRows {
		t.Fatalf("page down selected %d", got)
	}
	d.Send(char('f'))
	d.Send(char('i'))
	d.Send(char('l'))
	d.Send(char('e'))
	d.Send(char('2'))
	if got := s.crumbs.list.Cursor(); got != 20 {
		t.Fatalf("type-to-select selected %d", got)
	}
	r := frameLayout(d).Rects[crumbListID+":bar"]
	if r.H <= 0 {
		t.Fatal("scrollbar has no hit region")
	}
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + r.H - 1, Button: flatte.MouseLeft, Action: flatte.MousePress})
	if got := s.crumbs.list.Offset(); got != 2*crumbMenuRows {
		t.Fatalf("bar press: offset %d", got)
	}
	d.Send(flatte.MouseEvent{X: r.X - 30, Y: r.Y - 5, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if got := s.crumbs.list.Offset(); got != 0 {
		t.Fatalf("bar drag: offset %d", got)
	}
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + r.H - 1, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + r.H - 1, Action: flatte.MouseMotion})
	if got := s.crumbs.list.Offset(); got != 0 {
		t.Fatalf("bar still follows pointer after release: %d", got)
	}
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	if got := s.crumbs.list.Offset(); got != wheelLines {
		t.Fatalf("wheel: offset %d, want %d", got, wheelLines)
	}
	if !s.crumbs.open || s.currentFile().path != "pkg/file00.txt" {
		t.Fatal("scrolling activated a sibling")
	}
}

// Where the bar sits is a setting: above the code, below it, or off.
func TestBreadcrumbSettingMovesOrHidesTheBar(t *testing.T) {
	t.Parallel()
	d := crumbApp(t, map[string]string{"pkg/demo.go": crumbSource}, "pkg/demo.go", 120)
	s := d.State()
	rect := func() (y int, ok bool) {
		r, ok := frameLayout(d).Rects[idCrumbBar]
		return r.Y, ok && r.W > 0
	}
	top, ok := rect()
	if !ok {
		t.Fatalf("no bar by default:\n%s", frameText(d.Frame()))
	}
	body := s.editorBody.Y
	if top >= body {
		t.Errorf("the bar (row %d) is not above the code (row %d)", top, body)
	}
	s.settings.cfg.Editor.Breadcrumbs = config.BreadcrumbsBottom
	d.Settle()
	if y, ok := rect(); !ok || y <= s.editorBody.Y {
		t.Errorf("bottom: bar at row %d, code from %d (shown %v)", y, s.editorBody.Y, ok)
	}
	s.settings.cfg.Editor.Breadcrumbs = config.BreadcrumbsOff
	d.Settle()
	if _, ok := rect(); ok {
		t.Errorf("the bar shows with breadcrumbs off:\n%s", frameText(d.Frame()))
	}
}

// A path too long for the pane gives up its leading folders for a "…",
// keeping the segments nearest the caret.
func TestBreadcrumbsDropLeadingFoldersWhenNarrow(t *testing.T) {
	t.Parallel()
	path := "alpha/beta/gamma/delta/epsilon/zeta/eta/theta/iota/kappa/lambda/demo.go"
	d := crumbApp(t, map[string]string{path: crumbSource}, path, 70)
	goToLine(d, 7)
	var bar string
	for _, l := range strings.Split(frameText(d.Frame()), "\n") {
		if strings.Contains(l, "›") && strings.Contains(l, "Get") {
			bar = l[strings.Index(l, "│"):] // past the Files tree
		}
	}
	if bar == "" {
		t.Fatalf("the definitions are not shown:\n%s", frameText(d.Frame()))
	}
	if !strings.Contains(bar, "…") || strings.Contains(bar, "alpha") || !strings.Contains(bar, "lambda") {
		t.Errorf("bar %q: want the leading folders folded into …, lambda kept", bar)
	}
	// What is left is still clickable, and its index is the segment's own.
	labels := crumbLabels(d.State())
	clickTarget(t, d, crumbPrefix+fmt.Sprint(len(labels)-1)) // Get
	if !d.State().crumbs.open {
		t.Fatalf("the last segment does not open:\n%s", frameText(d.Frame()))
	}
}

// A file outside the project shows where it is, without lists to open.
func TestBreadcrumbsOfAFileOutsideTheProject(t *testing.T) {
	t.Parallel()
	other := restoreRoot(t, map[string]string{"away/elsewhere.go": crumbSource})
	root := restoreRoot(t, map[string]string{"a.go": "package a\n"})
	s := testScannedState(t, root, "a.go")
	d := flatest.Start(App(s), 120)
	t.Cleanup(d.Close)
	d.Settle()
	openVia(t, d, false, other+"/away/elsewhere.go")
	d.Advance(structureDelay)
	waitFor(t, d, "the file's structure", func(s *State) bool { return s.currentFile().structure.loaded })
	cs := s.paneView(s.pane).crumbs()
	if len(cs) < 2 || cs[len(cs)-1].label != "elsewhere.go" || cs[len(cs)-2].label != "away" {
		t.Fatalf("segments %+v", cs)
	}
	for _, c := range cs {
		if c.kind != crumbSymbol && c.listed {
			t.Errorf("%q lists siblings of a folder the scan never read", c.label)
		}
	}
}
