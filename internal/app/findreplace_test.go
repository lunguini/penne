package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/workspace"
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
// leaves out excluded hits, writes the files (an open one with no unsaved
// edits too), leaves a file that changed on disk since the search alone,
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
		if got := kept(t, s, p); len(got) < 2 || got[0] != "Replace “hand(ler)” with “H$1”" || got[1] != "Before "+got[0] || strings.Contains(versionText(t, s, p, 1), "Hler") {
			t.Fatalf("%s's local history: %v", p, got)
		}
	}
	if got := readFile(t, root, "main.go"); got != "package main\n\nfunc Hler() {}\n" || s.files["main.go"].doc.Dirty() || s.files["main.go"].doc.Text().String() != "package main\n\nfunc Hler() {}" {
		t.Fatalf("main.go %q, dirty %v", got, s.files["main.go"].doc.Dirty())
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

	// One Undo, in any of the files, takes it back in all of them.
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.MenuEvent{ID: mUndo})
	if q := answerUndo(t, d, 0); q.Title != "Undo Replace “hand(ler)” with “H$1” in 2 files?" {
		t.Fatalf("asked %+v", q)
	}
	for _, p := range []string{"api/routes.go", "main.go"} {
		if got := readFile(t, root, p); strings.Contains(got, "Hler") {
			t.Fatalf("%s after Undo: %q", p, got)
		}
	}
	if s.files["main.go"].doc.Dirty() {
		t.Fatal("main.go is unsaved after Undo")
	}
}

// replaceAll replaces query with repl in every file.
func replaceAll(t *testing.T, d *flatest.Driver[State], query, repl string) *flatte.AlertDialog {
	t.Helper()
	startReplace(d, query, repl)
	d.Send(cmdEnter)
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil {
		t.Fatal("no confirmation")
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	return dlg.Alert
}

// A file with unsaved edits changes in its editor alone, which is said
// before and after; Undo from a file opened since takes back all.
func TestReplaceInFilesNamesUnsavedFiles(t *testing.T) {
	t.Parallel()
	d, root, lib := searchWorkspace(t)
	s := d.State()
	openAll(t, d, "main.go")
	typeText(d, "// mine")
	d.Send(key(flatte.KeyEnter))
	q := replaceAll(t, d, "handler", "serve")
	if !strings.Contains(q.Message, "main.go has unsaved edits and will not be saved.") {
		t.Fatalf("asked %+v", q)
	}
	if want := "; main.go has unsaved edits and was not saved"; !strings.HasSuffix(s.notice, want) {
		t.Fatalf("notice %q", s.notice)
	}
	f := s.files["main.go"]
	if !f.doc.Dirty() || !strings.Contains(f.doc.Text().String(), "serve") || strings.Contains(readFile(t, root, "main.go"), "serve") {
		t.Fatalf("main.go: dirty %v, %q", f.doc.Dirty(), f.doc.Text().String())
	}
	openAll(t, d, "api/routes.go")
	d.Send(flatte.MenuEvent{ID: mUndo})
	answerUndo(t, d, 0)
	if text := f.doc.Text().String(); strings.Contains(text, "serve") || !strings.Contains(text, "// mine") ||
		strings.Contains(readFile(t, lib, "serve.go"), "serve(") || strings.Contains(readFile(t, root, "api/routes.go"), "serve") {
		t.Fatalf("after Undo: main.go %q", text)
	}
}

// One file that cannot be written stops all of it.
func TestReplaceInFilesIsAllOrNothing(t *testing.T) {
	t.Parallel()
	d, root, lib := searchWorkspace(t, func(d *deps) {
		n := 0
		d.placePrepared = func(p *workspace.Pending) (workspace.Saved, error) {
			if n++; n == 3 {
				return workspace.Saved{}, errors.New("disk full")
			}
			return p.Place()
		}
	})
	s := d.State()
	replaceAll(t, d, "handler", "serve")
	if !strings.HasPrefix(s.notice, "Nothing was replaced: ") || !strings.HasSuffix(s.notice, "disk full") || s.search.job != nil {
		t.Fatalf("notice %q, job %v", s.notice, s.search.job)
	}
	for _, text := range []string{readFile(t, root, "main.go"), readFile(t, root, "api/routes.go"), readFile(t, lib, "serve.go")} {
		if !strings.Contains(strings.ToLower(text), "handler") {
			t.Errorf("replaced: %q", text)
		}
	}
	if n := len(hitTexts(s)); n != 5 {
		t.Errorf("%d hits listed", n)
	}
}

// More text than Undo keeps is asked about before anything is written.
func TestReplaceInFilesTooLargeToUndo(t *testing.T) {
	t.Parallel()
	d, root, _ := searchWorkspace(t, func(d *deps) { d.undoLimit = 60 })
	s := d.State()
	replaceAll(t, d, "handler", "serve")
	for _, button := range []int{1, 0} {
		if button == 0 { // again
			d.Send(cmdEnter)
			d.Answer(flatte.DialogResult{Button: 0})
			d.Settle()
		}
		dlg, ok := d.Dialog()
		if !ok || dlg.Alert == nil || dlg.Alert.Title != "Go on without Undo?" || strings.Contains(readFile(t, root, "main.go"), "serve") {
			t.Fatalf("not asked first: %+v; main.go %q", dlg, readFile(t, root, "main.go"))
		}
		d.Answer(flatte.DialogResult{Button: button})
		d.Settle()
		if done := strings.Contains(readFile(t, root, "main.go"), "serve"); done != (button == 0) || s.search.job != nil {
			t.Fatalf("button %d: replaced %v, notice %q", button, done, s.notice)
		}
	}
	if n := len(s.shared().changes); n != 0 {
		t.Fatalf("%d changes kept", n)
	}
}

// A replacement in 2,000 files lands whole and comes back in one Undo.
func TestReplaceInManyFiles(t *testing.T) {
	t.Parallel()
	const n = 2000
	files := map[string]string{}
	filler := strings.Repeat("// a line like any other in the file\n", 100)
	for i := range n {
		files[fmt.Sprintf("p%02d/f%04d.go", i%40, i)] = "package p\n\nvar needle = 1\n" + filler
	}
	root := restoreRoot(t, files)
	d := launch(t, root, stateAt(withState(t)))
	s := d.State()
	q := replaceAll(t, d, "needle", "thread")
	if q.Title != "Replace 2000 matches in 2000 files?" || s.notice != "Replaced 2000 matches in 2000 files" || len(s.search.rows) != 0 {
		t.Fatalf("asked %q, notice %q, %d rows left", q.Title, s.notice, len(s.search.rows))
	}
	d.Send(key(flatte.KeyEscape))
	openAll(t, d, "p07/f0007.go")
	d.Send(flatte.MenuEvent{ID: mUndo})
	answerUndo(t, d, 0)
	for name, text := range files {
		if got := readFile(t, root, name); got != text {
			t.Fatalf("%s after Undo: %.60q", name, got)
		}
	}
}

// Replace All names a read-only file before it writes any.
func TestReplaceInFilesAsksAboutReadOnlyFiles(t *testing.T) {
	t.Parallel()
	d, root, _ := searchWorkspace(t)
	readOnlyShop(t, root, "main.go")
	replaceAll(t, d, "handler", "serve")
	if got := readFile(t, root, "api/routes.go"); strings.Contains(got, "serve") {
		t.Fatalf("written before the question: %q", got)
	}
	if q := answerUndo(t, d, 0); q.Title != "main.go is read-only. Change it anyway?" || q.Message != "Replace “handler” with “serve” changes it." {
		t.Fatalf("asked %+v", q)
	}
	if got := readFile(t, root, "main.go"); !strings.Contains(got, "serve") || d.State().search.job != nil {
		t.Fatalf("main.go %q, notice %q", got, d.State().notice)
	}
}
