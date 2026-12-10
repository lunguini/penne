package app

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

// cmdEnter is ⌘↩.
var cmdEnter = flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper}

// excludedHits is the hits listed as excluded, as hitTexts has them.
func excludedHits(s *State) []string {
	var out []string
	for i, r := range s.search.rows {
		if r.kind == searchHit && r.excluded {
			out = append(out, hitTexts(&State{search: searchState{rows: s.search.rows[i : i+1]}})...)
		}
	}
	return out
}

// startReplace searches for query and moves to the replace field, typing
// repl there.
func startReplace(d *flatest.Driver[State], query, repl string) {
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	typeSearch(d, query)
	d.Send(key(flatte.KeyTab)) // the replace field, under the query
	typeText(d, repl)
	d.Settle()
}

// Typing a replacement previews it in each hit's row; a hit is excluded
// with ⌫ and replaced alone with ⌘↩ in its open editor, as one undo step,
// unsaved; the excluded hit stays listed and the replaced one goes.
func TestReplaceInFilesPreviewsExcludesAndReplacesAHit(t *testing.T) {
	t.Parallel()
	d, root, _ := searchWorkspace(t)
	s := d.State()
	startReplace(d, "handler", "serve")
	if s.search.field != idSearchReplace || !s.search.replacing {
		t.Fatalf("field %q, replacing %v", s.search.field, s.search.replacing)
	}
	if text := frameText(d.Frame()); !strings.Contains(text, "func handlerserve() {}") { // the match struck out, the replacement after it
		t.Fatalf("no preview:\n%s", text)
	}
	d.Send(key(flatte.KeyEnter)) // to the results: api/routes.go
	d.Send(key(flatte.KeyDown))  // its line 3, shown in the editor
	d.Send(key(flatte.KeyBackspace))
	if got := excludedHits(s); !slices.Equal(got, []string{"api/routes.go:3"}) {
		t.Fatalf("excluded %v", got)
	}
	if text := frameText(d.Frame()); strings.Contains(text, "Handlerserve routes.") {
		t.Fatalf("an excluded hit previews:\n%s", text)
	}
	d.Send(key(flatte.KeyDown)) // its line 4
	d.Settle()
	if _, ok := frameLayout(d).Rects[searchRowPrefix+strconv.Itoa(s.search.sel)+rowReplaceSuffix]; !ok {
		t.Fatalf("the picked row offers no Replace:\n%s", frameText(d.Frame()))
	}
	d.Send(cmdEnter)
	d.Settle()
	f := s.files["api/routes.go"]
	if f == nil || f.doc.Text().String() != "package api\n\n// Handler routes.\nvar serve = 1" || !f.doc.Dirty() {
		t.Fatalf("routes.go not replaced in its editor: %v", f)
	}
	if got := readFile(t, root, "api/routes.go"); strings.Contains(got, "serve") {
		t.Fatalf("an open file was saved: %q", got)
	}
	if got := hitTexts(s); slices.Contains(got, "api/routes.go:4") || !slices.Contains(got, "api/routes.go:3") || len(got) != 4 {
		t.Fatalf("hits after replacing %v", got)
	}
	if got := excludedHits(s); !slices.Equal(got, []string{"api/routes.go:3"}) {
		t.Fatalf("excluded after replacing %v", got)
	}
	if s.notice != "Replaced 1 match in 1 file" {
		t.Fatalf("notice %q", s.notice)
	}
	// One undo step in its editor takes it back.
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.MenuEvent{ID: mUndo})
	if got := f.doc.Text().String(); got != "package api\n\n// Handler routes.\nvar Handler = 1" {
		t.Fatalf("after undo %q", got)
	}
}

// Replace All asks first, naming the count; it expands regex groups,
// leaves out excluded hits, changes open files in their editors, writes
// the others, leaves a file that changed on disk since the search alone,
// and says what it did.
func TestReplaceInFilesReplacesAll(t *testing.T) {
	t.Parallel()
	d, root, lib := searchWorkspace(t)
	s := d.State()
	openAll(t, d, "main.go")
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'r', Mod: flatte.ModAlt | flatte.ModSuper})
	typeSearch(d, `hand(ler)`)
	d.Send(key(flatte.KeyTab))
	typeText(d, "H$1")
	d.Settle()
	if text := frameText(d.Frame()); !strings.Contains(text, "func handlerHler() {}") {
		t.Fatalf("no group in the preview:\n%s", text)
	}
	// Exclude routes.go's comment by a click on its row's action.
	s.search.sel = slices.IndexFunc(s.search.rows, func(r searchRow) bool { return r.kind == searchHit && r.path == "api/routes.go" })
	clickTarget(t, d, searchRowPrefix+strconv.Itoa(s.search.sel)+rowExcludeSuffix)
	if got := excludedHits(s); !slices.Equal(got, []string{"api/routes.go:3"}) {
		t.Fatalf("excluded %v", got)
	}
	serve := filepath.Join(lib, "serve.go")
	if err := os.WriteFile(serve, []byte("package lib\n\nfunc handler() {} // handler, edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.search.field = idSearchReplace
	d.Send(cmdEnter)
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || dlg.Alert.Title != "Replace 4 matches in 3 files?" || !strings.Contains(dlg.Alert.Message, "“H$1”") {
		t.Fatalf("no confirmation: %+v", dlg.Alert)
	}
	d.Answer(flatte.DialogResult{Button: 1}) // Cancel
	d.Settle()
	if got := readFile(t, root, "api/routes.go"); strings.Contains(got, "Hler") || s.files["main.go"].doc.Dirty() {
		t.Fatal("Cancel replaced")
	}
	d.Send(cmdEnter)
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	if got := readFile(t, root, "api/routes.go"); got != "package api\n\n// Handler routes.\nvar Hler = 1\n" {
		t.Fatalf("routes.go %q", got)
	}
	// The local history kept both files' text before (on disk, and open).
	for _, p := range []string{"api/routes.go", "main.go"} {
		if got := kept(t, s, p); len(got) == 0 || got[0] != keptReplace || strings.Contains(versionText(t, s, p, 0), "Hler") {
			t.Fatalf("%s's local history: %v", p, got)
		}
	}
	if got := s.files["main.go"].doc.Text().String(); got != "package main\n\nfunc Hler() {}" || !s.files["main.go"].doc.Dirty() {
		t.Fatalf("main.go %q", got)
	}
	if got := readFile(t, root, "main.go"); strings.Contains(got, "Hler") {
		t.Fatalf("an open file was saved: %q", got)
	}
	if got := readFile(t, lib, "serve.go"); got != "package lib\n\nfunc handler() {} // handler, edited\n" {
		t.Fatalf("a file changed since the search was replaced: %q", got)
	}
	if want := "Replaced 2 matches in 2 files; 1 file changed since the search, left alone"; s.notice != want {
		t.Fatalf("notice %q, want %q", s.notice, want)
	}
	if !strings.Contains(frameText(d.Frame()), "Replaced 2 matches") {
		t.Fatal("the summary is not shown")
	}
	if got := hitTexts(s); !slices.Equal(got, []string{"api/routes.go:3", lib + "/serve.go:3", lib + "/serve.go:3"}) {
		t.Fatalf("left %v", got)
	}
}
