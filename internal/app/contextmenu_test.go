package app

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// choose right-clicks line, column col of the pane's code at body, and
// picks the item.
func choose(t *testing.T, d *flatest.Driver[State], target string, x, y int, id string) {
	t.Helper()
	n := -1
	k := 0
	for _, it := range ContextMenu(d.State(), target) {
		if it.Separator || it.Disabled {
			continue
		}
		if it.ID == id {
			n = k
		}
		k++
	}
	if n < 0 {
		t.Fatalf("no %s for %q", id, target)
	}
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseRight, Action: flatte.MousePress})
	for range n {
		d.Send(key(flatte.KeyDown))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
}

func TestEditorContextMenu(t *testing.T) {
	withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "one two\nthree\nfour\n", "b.txt": "bee\n"})
	d := launch(t, root)
	d.Resize(140, 40)
	openAll(t, d, "a.txt")
	s := d.State()
	if got := ContextMenu(s, idGoToFile); got != nil {
		t.Errorf("a menu off the editor: %+v", got)
	}
	g := gutterWidth(s.file.doc.Lines())
	b := s.editorBody

	// Away from any selection, the caret goes where the menu was opened.
	choose(t, d, idEditorBody, b.X+g+2, b.Y+1, mCut)
	if s.file.doc.Line(1) != "four" || s.file.doc.Line(0) != "one two" {
		t.Fatalf("cut where clicked: %q %q", s.file.doc.Line(0), s.file.doc.Line(1))
	}
	// Inside a selection, the selection stays.
	s.file.doc.SetSels([]editor.Sel{{Anchor: buffer.Pos{}, Cursor: buffer.Pos{Col: 4}}}, 0)
	choose(t, d, idEditorBody, b.X+g+1, b.Y, mCut)
	if s.file.doc.Line(0) != "two" {
		t.Fatalf("cut the selection: %q", s.file.doc.Line(0))
	}
	// Select All does not move the place first; Escape leaves all as it is.
	choose(t, d, idEditorBody, b.X+g, b.Y, mSelectAll)
	if got := s.file.doc.SelectedText(); got != "two\nfour" && got != "two\nfour\n" {
		t.Fatalf("select all: %q", got)
	}
	s.file.doc.SetCursor(buffer.Pos{}, false)
	d.Send(flatte.MouseEvent{X: b.X + g, Y: b.Y + 1, Button: flatte.MouseRight, Action: flatte.MousePress})
	d.Send(key(flatte.KeyEscape))
	if s.file.doc.Cursor() != (buffer.Pos{}) {
		t.Errorf("a dismissed menu moved the caret to %v", s.file.doc.Cursor())
	}

	// On an inactive pane it acts in that pane.
	d.Send(cmdChord('\\'))
	d.Settle()
	openAll(t, d, "b.txt")
	if s.pane != 1 {
		t.Fatalf("pane %d", s.pane)
	}
	b0 := s.paneBodies[0]
	choose(t, d, paneID(0)+idEditorBody, b0.X+g, b0.Y+1, mSplitDown)
	if s.file.path != "a.txt" || len(s.panes) != 3 {
		t.Fatalf("split down in the clicked pane: %q, %d panes", s.file.path, len(s.panes))
	}

	// The find bar does not take what was chosen on the code.
	s.activatePane(1)
	d.Settle()
	d.Send(cmdChord('f'))
	d.Settle()
	b = s.editorBody
	choose(t, d, idEditorBody, b.X+g+1, b.Y, mSelectAll)
	if s.file.doc.SelectedText() != "bee" && s.file.doc.SelectedText() != "bee\n" {
		t.Fatalf("select all with the find bar open: %q", s.file.doc.SelectedText())
	}
}

func TestEditorContextMenuOnADiff(t *testing.T) {
	d := openWorkspace(t, gitWorkspace(t, map[string]string{"a.txt": "a\n"}, map[string]string{"a.txt": "b\n"}), 140)
	openForDiff(t, d, "a.txt")
	s := d.State()
	ids := map[string]bool{}
	for _, it := range ContextMenu(s, idEditorBody) {
		ids[it.ID] = true
	}
	if !ids[mNextChange] || !ids[mPrevChange] || !ids[mShowChanges] || ids[mCut] || ids[mPaste] {
		t.Fatalf("diff menu: %v", ids)
	}
}

func TestContextMenuRespectsDiffSymbolPicker(t *testing.T) {
	s := New(t.TempDir())
	result := semanticFixture()
	dv := &diffView{semantic: &result}
	k := diffKey("a.go", "HEAD")
	s.diffs[k] = dv
	s.file = paneFile(diffTab(k))
	s.openDiffSymbols(dv)
	if items := ContextMenu(s, idEditorBody); len(items) != 0 {
		t.Errorf("context menu behind the symbol picker: %+v", items)
	}
	if items := ContextMenu(s, s.id(idDiffSymbolsQuery)); len(items) == 0 {
		t.Error("no context menu on the symbol field")
	}
}

func TestContextPath(t *testing.T) {
	s := New(t.TempDir())
	for in, want := range map[string]string{"a/b.go": filepath.Join(s.rootAbs(), "a/b.go"), "/x/y": "/x/y", diffTab(diffKey("a/b.go", "HEAD")): filepath.Join(s.rootAbs(), "a/b.go")} {
		if got := s.copyPath(in); got != want {
			t.Errorf("copyPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func pick(t *testing.T, d *flatest.Driver[State], target, label string) {
	t.Helper()
	for _, it := range ContextMenu(d.State(), target) {
		if it.Label == label {
			if it.Disabled {
				t.Fatalf("%q on %q is disabled", label, target)
			}
			d.Send(flatte.MenuEvent{ID: it.ID, Target: target})
			if len(d.State().terms.list) == 0 { // a live shell never settles
				d.Settle()
			}
			return
		}
	}
	t.Fatalf("no %q on %q: %+v", label, target, ContextMenu(d.State(), target))
}

func labels(s *State, target string) (out []string) {
	for _, it := range ContextMenu(s, target) {
		if !it.Separator && !it.Disabled {
			out = append(out, it.Label)
		}
	}
	return out
}

func TestTabContextMenu(t *testing.T) {
	withState(t)
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n", "d.txt": "d\n"}))
	d.Resize(160, 40)
	openAll(t, d, "a.txt", "b.txt", "c.txt", "d.txt")
	s := d.State()
	paths := func() (out []string) {
		for _, x := range s.tabs {
			out = append(out, x.path)
		}
		return out
	}
	s.files["d.txt"].doc.Insert("x")
	pick(t, d, tabPrefix+"1", "Close to the Right") // d is unsaved: it stays
	if !slices.Equal(paths(), []string{"a.txt", "b.txt", "d.txt"}) || s.notice == "" || s.file.path != "b.txt" {
		t.Fatalf("close right: %v, notice %q, shows %q", paths(), s.notice, s.file.path)
	}
	// An item acts on the tab it was opened on, though that has moved.
	items := ContextMenu(s, tabPrefix+"1")
	s.closeTab("a.txt", flatte.Effects[State]{})
	d.Send(flatte.MenuEvent{ID: items[0].ID, Target: tabPrefix + "1"})
	d.Settle()
	if !slices.Equal(paths(), []string{"d.txt"}) {
		t.Fatalf("closed the wrong tab: %v", paths())
	}
	if slices.Contains(labels(s, tabPrefix+"0"), "Close Others") {
		t.Error("Close Others with one tab")
	}
	pick(t, d, tabPrefix+"0", "Open to the Side")
	if len(s.panes) != 2 || s.file.path != "d.txt" {
		t.Fatalf("to the side: %d panes, %q", len(s.panes), s.file.path)
	}
	// An inactive pane's tab.
	pick(t, d, paneID(0)+tabPrefix+"0", "Close")
	if ContextMenu(s, tabPrefix+"9") != nil || ContextMenu(s, "pane9:"+tabPrefix+"0") != nil {
		t.Error("a menu for no tab")
	}
}

func TestTreeContextMenu(t *testing.T) {
	withState(t)
	var shown string
	old := revealer
	revealer = func(_ context.Context, p string) error { shown = p; return nil }
	t.Cleanup(func() { revealer = old })
	d := launch(t, gitWorkspace(t, map[string]string{"a.txt": "a\n", "sub/b.txt": "b\n"}, nil))
	d.Resize(160, 40)
	s := d.State()
	pick(t, d, treeRowPrefix+"sub", "Expand")
	if !slices.Contains(labels(s, treeRowPrefix+"sub"), "Collapse") {
		t.Fatalf("expanded: %v", labels(s, treeRowPrefix+"sub"))
	}
	pick(t, d, treeRowPrefix+"sub/b.txt", "Open")
	pick(t, d, treeRowPrefix+"a.txt", "Open to the Side")
	if len(s.panes) != 2 || s.file.path != "a.txt" || !s.file.ready() {
		t.Fatalf("%d panes, %q", len(s.panes), s.file.path)
	}
	pick(t, d, treeRowPrefix+"sub/b.txt", "Reveal in Finder")
	if shown != filepath.Join(s.rootAbs(), "sub/b.txt") {
		t.Errorf("revealed %q", shown)
	}
	if !slices.Contains(labels(s, idTreeBody), "Open Terminal Here") {
		t.Errorf("the empty tree: %v", labels(s, idTreeBody))
	}
	if slices.Contains(labels(s, idTreeBody), "Copy Relative Path") {
		t.Error("the workspace has a relative path")
	}
	s.terminalHere(filepath.Join(s.rootAbs(), "gone"), flatte.Effects[State]{})
	if len(s.terms.list) != 0 || s.notice == "" {
		t.Error("a terminal in a folder that is gone")
	}
}

func TestChangesContextMenu(t *testing.T) {
	d := openWorkspace(t, gitWorkspace(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}, map[string]string{"a.txt": "x\n", "b.txt": "y\n"}), 140)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mChangedFiles})
	d.Settle()
	pick(t, d, changeRowPrefix+"1", "Review Changes")
	if key, ok := diffOf(s.file.path); !ok {
		t.Fatalf("shows %q", s.file.path)
	} else if p, _ := splitDiffKey(key); p != "b.txt" {
		t.Fatalf("reviews %q", p)
	}
}

func TestAgentContextMenu(t *testing.T) {
	withState(t)
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	d.Resize(160, 40)
	s := d.State()
	s.agents.sessions = agent.Sessions{
		"live": {ID: "live", Cwd: s.rootAbs(), Root: s.rootAbs(), State: agent.Working, Goal: "Fix it", Terminal: "7"},
		"done": {ID: "done", Cwd: s.rootAbs(), Root: s.rootAbs(), State: agent.Done, Goal: "Old"},
	}
	if got := labels(s, agentPrefix+"live"); !slices.Contains(got, "Go to Terminal") || slices.Contains(got, "Remove from List") || slices.Contains(got, "Resume") {
		t.Errorf("live: %v", got)
	}
	pick(t, d, agentPrefix+"live", "Rename…")
	if s.agents.renaming != "live" {
		t.Errorf("renaming %q", s.agents.renaming)
	}
	d.Send(key(flatte.KeyEscape))
	pick(t, d, agentPrefix+"done", "Remove from List")
	if s.agents.sessions["done"] != nil || ContextMenu(s, agentPrefix+"done") != nil {
		t.Error("not removed")
	}
	if !slices.Contains(labels(s, idAgentsView), "New Agent Session") {
		t.Error("no menu on the pane")
	}
}

func TestEditorContextMenuTogglesSoftWrap(t *testing.T) {
	withState(t)
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "alpha\n"}))
	openAll(t, d, "a.txt")
	s := d.State()
	var wrap flatte.MenuItem
	for _, it := range ContextMenu(s, idEditorBody) {
		if it.ID == mSoftWrap {
			wrap = it
		}
	}
	if wrap.Label != "Soft Wrap" || wrap.Checked {
		t.Fatalf("soft wrap item = %+v", wrap)
	}
	b := s.editorBody
	choose(t, d, idEditorBody, b.X+8, b.Y, mSoftWrap)
	if !s.settings.cfg.Editor.SoftWrap {
		t.Fatal("the context menu did not turn soft wrap on")
	}
	for _, it := range ContextMenu(s, idEditorBody) {
		if it.ID == mSoftWrap && !it.Checked {
			t.Fatal("the item is not ticked while soft wrap is on")
		}
	}
	choose(t, d, idEditorBody, b.X+8, b.Y, mSoftWrap)
	if s.settings.cfg.Editor.SoftWrap {
		t.Fatal("the context menu did not turn soft wrap off")
	}
}
