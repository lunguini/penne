package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"

	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/search"
)

// nameList is Find Files' matches, as Files names them.
func nameList(s *State) []string {
	var out []string
	for _, f := range s.findWin.names {
		out = append(out, treePath(f.File))
	}
	return out
}

// ⇧⌘F opens the Find window: typing searches, the picked hit shows with
// the lines around it under the results, arrows move the pick and the
// preview with it, and Enter opens the hit and closes the window. ⌘↩
// moves the results into the Find in Files pane, which keeps them.
func TestFindWindowSearchesPreviewsAndOpens(t *testing.T) {
	t.Parallel()
	d, _, _ := searchWorkspace(t)
	s := d.State()
	d.Send(cmdKey('f', flatte.ModShift))
	if s.activeOverlay() != overlayFindWin || s.findWin.files || s.toolOn(toolSearch) {
		t.Fatalf("overlay %v, files %v, pane hidden %v", s.activeOverlay(), s.findWin.files, !s.toolOn(toolSearch))
	}
	typeText(d, "handler")
	d.Settle()
	if got := hitTexts(&State{search: s.findWin.search}); len(got) != 5 {
		t.Fatalf("hits %v", got)
	}
	text := frameText(d.Frame())
	for _, want := range []string{"Open in Pane", "5 results in 3 files", "routes.go", "1  package api", "4  var Handler = 1"} {
		if !strings.Contains(text, want) {
			t.Fatalf("lacks %q:\n%s", want, text)
		}
	}
	for range 3 { // routes.go's two, then main.go's file row: its hit
		d.Send(key(flatte.KeyDown))
	}
	if pv := &s.findWin.preview; pv.hit.line != 2 || pv.hit.text != "func handler() {}" || !strings.Contains(frameText(d.Frame()), "1  package main") {
		t.Fatalf("preview %+v", pv)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.findWin.open || s.currentFile().path != "main.go" || s.currentFile().doc.SelectedText() != "handler" || s.focused() != PaneEditor {
		t.Fatalf("open %v, shown %q, selected %q", s.findWin.open, s.currentFile().path, s.currentFile().doc.SelectedText())
	}
	// Again, its query seeded from the selection; ⌘↩ keeps the results.
	d.Send(cmdKey('f', flatte.ModShift))
	d.Settle()
	if s.findWin.search.query.Value != "handler" || len(s.findWin.search.rows) == 0 {
		t.Fatalf("reopened with %q, %d rows", s.findWin.search.query.Value, len(s.findWin.search.rows))
	}
	d.Send(cmdEnter)
	d.Settle()
	if s.findWin.open || !s.toolOn(toolSearch) || s.focused() != PaneSearch || len(hitTexts(s)) != 5 || s.search.query.Value != "handler" {
		t.Fatalf("not kept: open %v, pane hidden %v, focus %v, hits %v", s.findWin.open, !s.toolOn(toolSearch), s.focused(), hitTexts(s))
	}
	if !strings.Contains(frameText(d.Frame()), "FIND IN FILES") {
		t.Fatal("the pane does not show")
	}
	// The window starts afresh, its query kept; Escape closes it.
	d.Send(cmdKey('f', flatte.ModShift))
	d.Settle()
	if s.findWin.search.query.Value != "handler" || len(hitTexts(&State{search: s.findWin.search})) != 5 {
		t.Fatalf("after keeping: %q, %d rows", s.findWin.search.query.Value, len(s.findWin.search.rows))
	}
	d.Send(key(flatte.KeyEscape))
	if s.findWin.open || len(hitTexts(s)) != 5 {
		t.Fatal("Escape did not close the window, or it touched the pane")
	}
}

// The window's replace field previews and replaces as the pane's does.
func TestFindWindowReplaces(t *testing.T) {
	t.Parallel()
	d, root, _ := searchWorkspace(t)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mReplaceInFiles})
	sr := &s.findWin.search
	if !s.findWin.open || sr.field != idSearchReplace || !sr.replacing {
		t.Fatalf("Replace in Files: open %v, field %q", s.findWin.open, sr.field)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift}) // back to the query
	typeText(d, "Handler")
	d.Send(key(flatte.KeyTab))
	typeText(d, "Route")
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "// HandlerRoute routes.") {
		t.Fatalf("no preview:\n%s", frameText(d.Frame()))
	}
	clickTarget(t, d, s.sid(sr, idSearchReplaceAll))
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || dlg.Alert.Title != "Replace 5 matches in 3 files?" {
		t.Fatalf("no confirmation: %+v", dlg.Alert)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	if got := readFile(t, root, "api/routes.go"); got != "package api\n\n// Route routes.\nvar Route = 1\n" {
		t.Fatalf("routes.go %q", got)
	}
	if !strings.HasPrefix(s.notice, "Replaced 5 matches in 3 files") || len(sr.rows) != 0 {
		t.Fatalf("notice %q, rows %d", s.notice, len(sr.rows))
	}
}

// Find Files lists the files whose name holds the query anywhere, any
// case, those starting with it first, with the picked one's start as the
// preview; Enter opens it. The mode switches by its command or a click.
func TestFindWindowFindsFiles(t *testing.T) {
	t.Parallel()
	d, _, lib := searchWorkspace(t)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mFindFiles})
	if !s.findWin.open || !s.findWin.files {
		t.Fatal("Find Files did not open the window in Files mode")
	}
	typeText(d, "N")
	d.Settle()
	// notes.md starts with it; build/ is gitignored, routes.go has no n.
	if got := nameList(s); len(got) == 0 || got[0] != "notes.md" || !slices.Contains(got, "main.go") || !slices.Contains(got, lib+"/blob.bin") ||
		slices.Contains(got, "api/routes.go") || slices.Contains(got, "build/out.go") {
		t.Fatalf("names %v", got)
	}
	if text := frameText(d.Frame()); !strings.Contains(text, "1  nothing") || !strings.Contains(text, "notes.md") {
		t.Fatalf("no preview of notes.md:\n%s", text)
	}
	d.Send(key(flatte.KeyBackspace))
	typeText(d, "blob") // a binary file has no preview
	d.Settle()
	if pv := &s.findWin.preview; pv.note != "No preview" || pv.lines() != 0 {
		t.Fatalf("binary preview %+v", pv)
	}
	for range 4 {
		d.Send(key(flatte.KeyBackspace))
	}
	typeText(d, "routes")
	d.Settle()
	if got := nameList(s); !slices.Equal(got, []string{"api/routes.go"}) || !strings.Contains(frameText(d.Frame()), "1  package api") {
		t.Fatalf("names %v:\n%s", got, frameText(d.Frame()))
	}
	// Text mode by a click on its option searches the same query.
	clickTarget(t, d, kit.OptionID(idFindWinMode, 0))
	d.Settle()
	if s.findWin.files || s.findWin.search.status() != "1 result in 1 file" { // "// Handler routes."
		t.Fatalf("text mode: files %v, status %q", s.findWin.files, s.findWin.search.status())
	}
	d.Send(flatte.MenuEvent{ID: mFindFiles}) // back, its command switching it
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.findWin.open || s.currentFile().path != "api/routes.go" {
		t.Fatalf("open %v, shown %q", s.findWin.open, s.currentFile().path)
	}
}

// The wheel over the Find window's list scrolls it (the pick stays, and
// moving it brings it back into view); it stops at the last page.
func TestFindWindowWheelScrollsItsList(t *testing.T) {
	t.Parallel()
	d, _, _ := searchWorkspace(t)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mFindFiles})
	d.Settle()
	fw := &s.findWin
	shown := s.findWinRows()
	for i := range 3 * shown {
		fw.names = append(fw.names, foundName{File: search.File{Rel: fmt.Sprintf("file%02d.go", i)}})
	}
	wheelOver(t, d, idFindWinNames+"0", flatte.MouseWheelDown)
	if fw.top != wheelLines || fw.cursor != 0 {
		t.Fatalf("after the wheel: top %d, pick %d", fw.top, fw.cursor)
	}
	for range 3 * shown {
		wheelOver(t, d, idFindWinNames+strconv.Itoa(fw.top), flatte.MouseWheelDown)
	}
	if fw.top != 2*shown {
		t.Fatalf("top %d past the last page", fw.top)
	}
	d.Send(key(flatte.KeyDown))
	if fw.cursor != 1 || fw.top != 1 {
		t.Fatalf("after ↓: pick %d, top %d", fw.cursor, fw.top)
	}
}

// Find Files marks the letters that match in a name whose lower case has
// other bytes.
func TestFindFilesMarksLettersOfAnyCase(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"İstanbul.md": "x\n", "Ⱥab": "x\n", "ẞee.txt": "x\n"})
	d := launch(t, root)
	s := d.State()
	for query, want := range map[string]string{"stanbul": "İ[stanbul].md", "b": "", "ab": "Ⱥ[ab]", "ⱥa": "[Ⱥa]b", "EE": "ẞ[ee].txt"} {
		d.Send(flatte.MenuEvent{ID: mFindFiles})
		typeText(d, query)
		d.Settle()
		d.Frame() // no panic
		if want == "" {
			d.Send(key(flatte.KeyEscape))
			continue
		}
		got := ""
		if fw := &s.findWin; len(fw.names) == 1 {
			for _, run := range treeFindRuns(baseName(fw.names[0].Rel), fw.names[0].from, fw.names[0].to) {
				if run.Style.Bold {
					run.Text = "[" + run.Text + "]"
				}
				got += run.Text
			}
		}
		if got != want {
			t.Errorf("%q marks %q, want %q", query, got, want)
		}
		d.Send(key(flatte.KeyEscape))
	}
}

// Find Files matches off the loop, over one list of the project's files a
// scan: Enter before the names land opens the first of them, and a new
// scan lists the files again.
func TestFindFilesMatchesOffTheLoop(t *testing.T) {
	t.Parallel()
	d, root, _ := searchWorkspace(t)
	s := d.State()
	d.Advance(treeWatchEvery) // the watch knows the folders
	d.Send(flatte.MenuEvent{ID: mFindFiles})
	typeText(d, "main")
	d.Settle()
	if got := nameList(s); !slices.Equal(got, []string{"main.go"}) {
		t.Fatalf("names %v", got)
	}
	list := s.projectFiles()()
	s.findWin.search.query.SelectAll()
	s.findWin.search.query.InsertText("routes")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.findWin.open || s.currentFile().path != "api/routes.go" {
		t.Fatalf("Enter before the names: open %v, shown %q", s.findWin.open, s.currentFile().path)
	}
	if again := s.projectFiles()(); &again[0] != &list[0] {
		t.Fatal("the files were listed again for a query")
	}
	if err := os.WriteFile(filepath.Join(root, "brandnew.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	d.Send(flatte.MenuEvent{ID: mFindFiles})
	typeText(d, "brandnew")
	d.Settle()
	if got := nameList(s); !slices.Equal(got, []string{"brandnew.go"}) {
		t.Fatalf("after a new scan: %v", got)
	}
}

// The launcher's last row, whatever else it found, looks for the words in
// the files' text: it opens the Find window with them.
func TestLauncherGoesOnToTheFilesText(t *testing.T) {
	t.Parallel()
	d, _, _ := searchWorkspace(t)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "func handler")
	d.Settle()
	if e := s.quick.entries; len(e) != 1 || !strings.Contains(frameText(d.Frame()), "Find “func handler” in Files") {
		t.Fatalf("%d entries:\n%s", len(e), frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if fw := &s.findWin; !fw.open || fw.files || fw.search.query.Value != "func handler" || len(hitTexts(&State{search: fw.search})) != 2 {
		t.Fatalf("open %v, query %q, hits %v", fw.open, fw.search.query.Value, hitTexts(&State{search: fw.search}))
	}
	d.Send(key(flatte.KeyEscape))

	// Under results it stays in view as they scroll; ↓ reaches it last,
	// and a click takes it.
	d.Resize(200, 14)
	d.Send(cmdKey('p'))
	typeText(d, "o")
	d.Settle()
	q := &s.quick
	n := len(q.entries)
	if n <= q.rows()+1 {
		t.Fatalf("%d entries in %d rows: nothing to scroll", n, q.rows())
	}
	for i := range n {
		text := frameText(d.Frame())
		if q.cursor != i || !strings.Contains(text, "Find “o” in Files") {
			t.Fatalf("at %d of %d (step %d):\n%s", q.cursor, n, i, text)
		}
		if _, ok := s.rects[quickRowPrefix+strconv.Itoa(i)]; !ok {
			t.Fatalf("the picked row %d is not drawn:\n%s", i, text)
		}
		d.Send(key(flatte.KeyDown))
	}
	clickTarget(t, d, quickRowPrefix+strconv.Itoa(n-1))
	d.Settle()
	if !s.findWin.open || s.findWin.search.query.Value != "o" {
		t.Fatalf("click: open %v, query %q", s.findWin.open, s.findWin.search.query.Value)
	}
	// Commands and lines are no text to look for.
	for _, query := range []string{">zzz", ":4", ""} {
		if r := rankQuickEntries(nil, q.catalog, query, false); (&quickOpen{entries: r.entries}).findsText() {
			t.Errorf("%q ends in the files' text", query)
		}
	}
}

// Find in Folder…, and ⇧⌘F from a folder in Files, search that folder;
// the next search is everywhere again, unless the user typed the globs.
func TestFindInAFolder(t *testing.T) {
	t.Parallel()
	d, _, lib := searchWorkspace(t)
	s := d.State()
	hits := func() []string { return hitTexts(&State{search: s.findWin.search}) }
	menu := func(id string) {
		t.Helper()
		if !slices.ContainsFunc(ContextMenu(s, treeRowPrefix+id), func(it flatte.MenuItem) bool { return it.Label == "Find in Folder…" }) {
			t.Fatalf("no Find in Folder… for %q", id)
		}
		d.Send(flatte.MenuEvent{ID: action(actFindInFolder, id, "").ID})
		d.Settle()
	}
	menu("api")
	typeText(d, "handler")
	d.Settle()
	if got := hits(); s.findWin.search.include.Value != "./api" || !slices.Equal(got, []string{"api/routes.go:3", "api/routes.go:4"}) {
		t.Fatalf("in api (%q): %v", s.findWin.search.include.Value, got)
	}
	d.Send(key(flatte.KeyEscape))
	menu(filepath.ToSlash(lib))
	if got := hits(); len(got) != 2 || !strings.HasSuffix(got[0], "serve.go:3") {
		t.Fatalf("in lib (%q): %v", s.findWin.search.include.Value, got)
	}
	d.Send(key(flatte.KeyEscape))
	menu(rootID)
	if got := hits(); s.findWin.search.include.Value != "" || len(got) != 5 {
		t.Fatalf("in the project (%q): %v", s.findWin.search.include.Value, got)
	}
	d.Send(key(flatte.KeyEscape))

	// Where the tree's cursor starts is no folder picked.
	s.focus.Select(int(PaneTree))
	s.selectTreeID("api")
	s.treePicked = ""
	d.Send(cmdKey('f', flatte.ModShift))
	if s.findWin.search.include.Value != "" {
		t.Fatalf("⇧⌘F with nothing picked: %q", s.findWin.search.include.Value)
	}
	d.Send(key(flatte.KeyEscape))
	clickTarget(t, d, treeRowPrefix+"api")
	d.Send(cmdKey('f', flatte.ModShift))
	d.Settle()
	if got := hits(); s.findWin.search.include.Value != "./api" || len(got) != 2 {
		t.Fatalf("⇧⌘F on api (%q): %v", s.findWin.search.include.Value, got)
	}
	d.Send(key(flatte.KeyEscape))
	s.focus.Select(int(PaneEditor))
	d.Send(cmdKey('f', flatte.ModShift))
	d.Settle()
	if got := hits(); s.findWin.search.include.Value != "" || len(got) != 5 {
		t.Fatalf("⇧⌘F elsewhere (%q): %v", s.findWin.search.include.Value, got)
	}
	s.findWin.search.include.InsertText("*.md")
	d.Send(key(flatte.KeyEscape))
	d.Send(cmdKey('f', flatte.ModShift))
	if s.findWin.search.include.Value != "*.md" {
		t.Fatalf("the user's own glob: %q", s.findWin.search.include.Value)
	}
}

// The Find window's replace field is folded away until its arrow or ⇧⌘H
// opens it, then stays, in this window's life and the next.
func TestFindWindowFoldsReplaceAway(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	d, _, _ := searchWorkspace(t, stateAt(dir))
	s := d.State()
	s.focus.Select(int(PaneEditor))
	shown := func() bool {
		t.Helper()
		_, ok := s.rects[idFindWin+strings.TrimPrefix(idSearchReplace, idSearchPane)]
		if ok != s.findWin.replace {
			t.Fatalf("the field shows: %v, want %v", ok, s.findWin.replace)
		}
		return ok
	}
	d.Send(cmdKey('f', flatte.ModShift))
	typeText(d, "handler")
	d.Settle()
	rows := s.findWinRows()
	if shown() {
		t.Fatal("Replace shows at first")
	}
	d.Send(key(flatte.KeyTab))
	if s.findWin.search.field != idSearchInclude {
		t.Fatalf("Tab from the query: %s", s.findWin.search.field)
	}
	clickTarget(t, d, idFindWinArrow)
	if !shown() || s.findWin.search.field != idSearchReplace || s.findWinRows() >= rows {
		t.Fatalf("the arrow: shown %v, field %s, %d rows of %d", s.findWin.replace, s.findWin.search.field, s.findWinRows(), rows)
	}
	typeText(d, "serve")
	if text := frameText(d.Frame()); !strings.Contains(text, "handlerserve") {
		t.Fatalf("no preview of the replacement:\n%s", text)
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(cmdKey('f', flatte.ModShift))
	d.Settle()
	if !shown() || s.findWin.search.field != idSearchQuery {
		t.Fatalf("opened again: shown %v, field %s", s.findWin.replace, s.findWin.search.field)
	}
	if !restore.LoadPlace(s.restore.dir, idFindWin).Replace {
		t.Fatal("not kept for the next launch")
	}
	// Folded, nothing previews a replacement and Replace is not in Tab's way.
	clickTarget(t, d, idFindWinArrow)
	if text := frameText(d.Frame()); shown() || strings.Contains(text, "handlerserve") {
		t.Fatalf("folded:\n%s", text)
	}
	d.Send(cmdKey('h', flatte.ModShift))
	if !shown() || s.findWin.search.field != idSearchReplace {
		t.Fatalf("⇧⌘H: shown %v, field %s", s.findWin.replace, s.findWin.search.field)
	}
	d.Send(cmdKey('h', flatte.ModShift))
	if shown() || s.findWin.search.field != idSearchQuery {
		t.Fatalf("⇧⌘H again: shown %v, field %s", s.findWin.replace, s.findWin.search.field)
	}
}
