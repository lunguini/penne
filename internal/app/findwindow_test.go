package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"

	"github.com/lunguini/penne/internal/search"
)

// nameList is Find Files' matches, as Files names them.
func nameList(s *State) []string {
	var out []string
	for _, f := range s.findWin.names {
		out = append(out, treePath(f))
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
	if pv := s.findWin.preview; pv.first != 0 || pv.hit != 2 || pv.lines[pv.hit] != "func handler() {}" || !strings.Contains(frameText(d.Frame()), "1  package main") {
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
	if pv := s.findWin.preview; pv.note != "No preview" || len(pv.lines) != 0 {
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
	fw := &s.findWin
	for i := range 3 * findWinRows {
		fw.names = append(fw.names, search.File{Rel: fmt.Sprintf("file%02d.go", i)})
	}
	wheelOver(t, d, idFindWinNames+"0", flatte.MouseWheelDown)
	if fw.top != wheelLines || fw.cursor != 0 {
		t.Fatalf("after the wheel: top %d, pick %d", fw.top, fw.cursor)
	}
	for range 3 * findWinRows {
		wheelOver(t, d, idFindWinNames+strconv.Itoa(fw.top), flatte.MouseWheelDown)
	}
	if fw.top != 2*findWinRows {
		t.Fatalf("top %d past the last page", fw.top)
	}
	d.Send(key(flatte.KeyDown))
	if fw.cursor != 1 || fw.top != 1 {
		t.Fatalf("after ↓: pick %d, top %d", fw.cursor, fw.top)
	}
}
