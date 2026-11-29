package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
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
	for _, want := range []string{"Δ func change", "modified", "+ func fresh", "added", "− func legacy", "deleted", "1 added · 1 modified · 1 deleted in 1 file"} {
		if !strings.Contains(text, want) {
			t.Fatalf("frame lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "func keep") {
		t.Fatalf("an unchanged declaration is listed:\n%s", text)
	}
	// Keys still move file by file, past the declarations.
	d.Send(key(flatte.KeyDown))
	if cl.sel != 1 || cl.lineOf(1) != 1+len(cl.symbols["a.go"]) {
		t.Fatalf("sel = %d, line of notes.txt = %d", cl.sel, cl.lineOf(1))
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
