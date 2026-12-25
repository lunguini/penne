package app

import (
	"context"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/semdiff"
)

const (
	goBefore = "package a\n\nfunc keep() int {\n\treturn 1\n}\n\nfunc change() int {\n\treturn 2\n}\n\nfunc legacy() int {\n\treturn 3\n}\n"
	goAfter  = "package a\n\nfunc keep() int {\n\treturn 1\n}\n\nfunc change() int {\n\treturn 20\n}\n\nfunc fresh() int {\n\treturn 4\n}\n"
)

func TestChangedFilesListDeclarationsAndASummary(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"a.go": goBefore, "notes.txt": "x\n"},
		map[string]string{"a.go": goAfter, "notes.txt": "y\n"})
	d := openWorkspace(t, root, 160)
	d.Send(changedFilesKey)
	d.Settle()
	cl := d.State().shownChanges()
	if cl == nil || len(cl.symbols["a.go"]) == 0 {
		t.Fatalf("no declarations read: %+v", cl)
	}
	if len(cl.symbols["notes.txt"]) != 0 {
		t.Fatal("a text file got declarations")
	}
	text := frameText(d.Frame())
	for _, want := range []string{"Δ func change", "modified", "+ func fresh", "added", "− func legacy", "deleted", "3 symbols: 1 added · 1 modified · 1 deleted in 1 file"} {
		if !strings.Contains(text, want) {
			t.Fatalf("frame lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "func keep") {
		t.Fatalf("an unchanged declaration is listed:\n%s", text)
	}
	// Keys still move file by file, past the declarations.
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyHome))
	d.Send(char('n')) // type-to-select notes.txt
	if cl.list.Cursor() != 1 || cl.lineOf(1) != 1+len(cl.symbols["a.go"]) {
		t.Fatalf("sel = %d, line of notes.txt = %d", cl.list.Cursor(), cl.lineOf(1))
	}
	// A declaration opens its file's diff where it changed.
	clickText(t, d, "func legacy", 20, 160, flatte.MouseLeft, 1)
	d.Settle()
	s := d.State()
	dv := s.shownDiff()
	if dv == nil || dv.path != "a.go" || dv.jump != nil {
		t.Fatalf("clicking a declaration showed %q (jump left: %v)", s.currentFile().path, dv != nil && dv.jump != nil)
	}
	if !strings.Contains(frameText(d.Frame()), "− func legacy") {
		t.Fatalf("the diff has no overview:\n%s", frameText(d.Frame()))
	}
}

func TestChangeSymbolClickIgnoresStaleTargets(t *testing.T) {
	t.Parallel()
	cl := &changeList{rows: []changeRow{{path: "a.go"}}}
	s := &State{}
	for _, target := range []string{"changes.symbol:x", "changes.symbol:3:0", "changes.symbol:0:5", "changes.symbol:0"} {
		if !s.changeSymbolClick(cl, target, flatte.Effects[State]{}) {
			t.Fatalf("%q not handled", target)
		}
	}
	if s.changeSymbolClick(cl, "changes.row:0", flatte.Effects[State]{}) {
		t.Fatal("a file row was taken for a declaration")
	}
}

func TestDiffOverviewWithRealGo(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.go": goBefore}, map[string]string{"a.go": goAfter})
	d := openWorkspace(t, root, 200)
	openForDiff(t, d, "a.go")
	d.Settle()
	text := frameText(d.Frame())
	for _, want := range []string{"Δ func change", "+ func fresh", "− func legacy"} {
		if !strings.Contains(text, want) {
			t.Fatalf("frame lacks %q:\n%s", want, text)
		}
	}
}

// A changes list's symbols are read once per listing, and listings start
// with every agent tool use: a read that is out finishes (a slow one
// would be cancelled forever), and one that lands after the list changed
// gives way to a new one.
func TestChangeSymbolsReadFinishesBeforeAnotherStarts(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.go": goBefore}, map[string]string{"a.go": goAfter})
	var fx flatte.Effects[State]
	var s *State
	var cl *changeList
	compares := 0
	counting := func(d *deps) {
		d.semCompare = func(ctx context.Context, lang string, a, b []string, ops []diff.Op) semdiff.Result {
			compares++
			if compares == 2 { // a listing lands while this read is out
				s.loadChangeSymbols(cl, fx)
			}
			return semdiff.Compare(ctx, lang, a, b, ops)
		}
	}
	app := App(testState(t, root, counting))
	s = app.State
	capturesFx(&app, &fx)
	d := flatest.Start(app, 160)
	t.Cleanup(d.Close)
	d.Settle()
	d.Send(changedFilesKey)
	d.Settle()
	cl = s.shownChanges()
	if compares != 1 || len(cl.symbols["a.go"]) != 3 {
		t.Fatalf("first read: compares %d symbols %v", compares, cl.symbols)
	}
	s.loadChangeSymbols(cl, fx)
	d.Settle()
	if compares != 2 || len(cl.symbols["a.go"]) != 3 {
		t.Fatalf("after a listing during a read: compares %d symbols %v", compares, cl.symbols)
	}
	// The list changed while it read: that read is dropped and a new one starts.
	s.loadChangeSymbols(cl, fx)
	cl.rows = append([]changeRow(nil), cl.rows...) // a new listing, with the file's line count changed
	cl.rows[0].Added++
	s.loadChangeSymbols(cl, fx)
	d.Settle()
	if compares != 4 || len(cl.symbols["a.go"]) != 3 {
		t.Fatalf("after the list changed: compares %d symbols %v, want the stale read dropped and a new one", compares, cl.symbols)
	}
}
