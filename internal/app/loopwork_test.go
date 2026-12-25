package app

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/workspace"
)

// projectOfSize is a settled window on a project of n Go files with big.go open.
func projectOfSize(t *testing.T, n int) (*State, flatte.Effects[State]) {
	t.Helper()
	root := t.TempDir()
	for i := range n {
		dir := filepath.Join(root, fmt.Sprintf("pkg%02d", i%20))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file%04d.go", i)), []byte(fmt.Sprintf("package a\n\nfunc F%d() {}\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "big.go"), []byte(genLines(2000)), 0o644); err != nil {
		t.Fatal(err)
	}
	var fx flatte.Effects[State]
	a := App(testState(t, root))
	capturesFx(&a, &fx)
	d := flatest.StartWith(a, flatest.Options{Width: 160, Height: 50, Graphical: true})
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	s.openTab("big.go", true, fx)
	d.Settle()
	if !s.projectSymbols.ready || len(s.projectSymbols.files) != n+1 || !s.currentFile().structure.loaded {
		t.Fatalf("not settled: %d files in the index", len(s.projectSymbols.files))
	}
	return s, fx
}

// leastAllocs is what do allocates: the least of a few looks, as whatever
// else the program does meanwhile, a pool filled again after a collection,
// only adds.
func leastAllocs(do func()) float64 {
	least := testing.AllocsPerRun(5, do)
	for range 4 {
		least = min(least, testing.AllocsPerRun(5, do))
	}
	return least
}

// What lists the project's files (the launcher, the symbol index after a
// change to the tree, the words to suggest) leaves the listing to a
// goroutine: on the loop it does the same work in a project of any size.
func TestLoopWorkDoesNotGrowWithTheProject(t *testing.T) {
	small, smallFx := projectOfSize(t, 300)
	large, largeFx := projectOfSize(t, 3000)
	for _, c := range []struct {
		name string
		do   func(*State, flatte.Effects[State])
	}{
		{"opening the launcher", func(s *State, _ flatte.Effects[State]) { s.openQuick() }},
		{"the symbol index after a change", func(s *State, fx flatte.Effects[State]) { s.syncProjectSymbolIndex(nil, fx) }},
		{"the words to suggest", func(s *State, _ flatte.Effects[State]) {
			s.wordsSource(s.currentFile().openFile, s.currentFile().doc.Cursor())
		}},
		{"a question about a script", func(s *State, _ flatte.Effects[State]) { s.symbolFiles() }},
	} {
		few, many := leastAllocs(func() { c.do(small, smallFx) }), leastAllocs(func() { c.do(large, largeFx) })
		if many > few+100 {
			t.Errorf("%s: %v allocations in 300 files, %v in 3000", c.name, few, many)
		}
	}
}

// A hidden Outline's rows, as many as the file has definitions, are not made
// for a layout.
func TestHiddenOutlineMakesNoRows(t *testing.T) {
	s, _ := projectOfSize(t, 1)
	if n := len(s.shownOutlineRows()); n < 200 {
		t.Fatalf("%d rows", n)
	}
	if n := testing.AllocsPerRun(5, func() { s.measureLists(map[string]layout.PointRect{}) }); n > 20 {
		t.Errorf("%v allocations", n)
	}
}

// The launcher opens on the files an empty query ranks first, without
// listing the rest: the same as from all of them.
func TestLauncherOpensOnTheSameFiles(t *testing.T) {
	t.Parallel()
	entries := func(n, ignored int) []workspace.Entry {
		var out []workspace.Entry
		for i := range n {
			out = append(out, workspace.Entry{Name: fmt.Sprintf("f%04d.go", i), Path: fmt.Sprintf("f%04d.go", i), Ignored: i%7 < ignored})
		}
		return out
	}
	for _, c := range [][2]int{{10, 3}, {quickLimit, 0}, {quickLimit + 40, 3}, {quickLimit + 40, 7}, {4 * quickLimit, 3}} {
		s := testState(t, t.TempDir())
		s.applyScan(workspace.Tree{Root: workspace.Entry{Dir: true, Children: entries(c[0], c[1])}}, nil)
		s.recent = []string{"f0003.go", "f0008.go"}
		files := s.quickFiles()
		first, all := rankQuick(files.first(quickLimit), ""), rankQuick(files.all()(), "")
		if !reflect.DeepEqual(first, all) {
			t.Errorf("%d files, %d in 7 ignored: %d first, %d of all", c[0], c[1], len(first), len(all))
		}
	}
}

// A folder's files are put into a copy of the tree's lists: a look at the
// tree off the loop goes on reading the ones there were.
func TestGraftLeavesTheListsReadElsewhere(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.applyScan(workspace.Tree{Root: workspace.Entry{Dir: true, Children: []workspace.Entry{
		{Name: "a", Path: "a", Dir: true, Children: []workspace.Entry{{Name: "b", Path: "a/b", Dir: true, Pending: true}}},
	}}}, nil)
	was := s.entries
	s.graft("a/b", directoryListing{children: []workspace.Entry{{Name: "c.go", Path: "a/b/c.go"}}}, nil)
	if b := was.Children[0].Children[0]; !b.Pending || b.Children != nil {
		t.Errorf("the list read elsewhere changed: %+v", b)
	}
	if findEntry(&s.entries, "a/b/c.go") == nil || !slices.ContainsFunc(s.quickFiles().all()(), func(c quickCandidate) bool { return c.path == "a/b/c.go" }) {
		t.Error("the folder's file is not listed")
	}
}

// Of a project's symbols, only those the launcher shows become its entries.
func TestSymbolEntriesAreMadeForWhatShows(t *testing.T) {
	source := func(n int) []quickSymbolSource {
		out := quickSymbolSource{path: "a.go", openPath: "a.go"}
		for i := range n {
			out.symbols = append(out.symbols, symbols.Symbol{Name: fmt.Sprintf("Handler%d", i), Kind: symbols.KindFunction, Line: i})
		}
		return []quickSymbolSource{out}
	}
	few, many := source(quickLimit), source(40*quickLimit)
	if n := len(rankQuickSymbols(many, "hand", true)); n != quickLimit {
		t.Fatalf("%d entries", n)
	}
	a := testing.AllocsPerRun(3, func() { rankQuickSymbols(few, "hand", true) })
	b := testing.AllocsPerRun(3, func() { rankQuickSymbols(many, "hand", true) })
	if b > 2*a {
		t.Errorf("%v allocations for %d symbols, %v for %d", a, quickLimit, b, 40*quickLimit)
	}
}
