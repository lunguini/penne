package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui"
)

func menuLabels(items []flatte.MenuItem) string {
	labels := menuActionLabels(items)
	if len(labels) == 0 {
		return ""
	}
	return strings.Join(labels, ",") + ","
}

// checkInput runs the basic operations in the focused field id, which holds
// the text "name".
func checkInput(t *testing.T, d *flatest.Driver[State], id string) {
	t.Helper()
	s := d.State()
	at, f := s.textInput()
	if f == nil || at != id {
		t.Fatalf("%s: the field %q has the keyboard", id, at)
	}
	f.SelectAll()
	f.InsertText("")
	f.Value = ""
	f.SetCursor(0)
	typeText(d, "name")
	if f.Value != "name" {
		t.Fatalf("%s: typed %q", id, f.Value)
	}
	if got := menuLabels(ContextMenu(s, id)); got != "Undo,Paste,Select All," {
		t.Fatalf("%s: its menu is %q", id, got)
	}
	d.Send(flatte.MenuEvent{ID: flatui.EditSelectAll, Target: id})
	if f.SelectedText() != "name" {
		t.Fatalf("%s: Select All selected %q", id, f.SelectedText())
	}
	d.Send(cmdChord('x'))
	if f.Value != "" {
		t.Fatalf("%s: cut left %q", id, f.Value)
	}
	d.Send(flatte.MenuEvent{ID: flatui.EditPaste, Target: id})
	d.Send(flatte.ClipboardEvent{Text: "other"})
	d.Send(flatte.MenuEvent{ID: mUndo})
	if f.Value != "" {
		t.Fatalf("%s: undo of a paste left %q", id, f.Value)
	}
	d.Send(cmdChord('z'))
	if f.Value != "name" {
		t.Fatalf("%s: undo left %q", id, f.Value)
	}
	if _, now := s.textInput(); now != f {
		t.Fatalf("%s: the field lost the keyboard", id)
	}
}

func TestEveryTextInputEditsAlike(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "one\n", "b.txt": "b\n"})
	d := launch(t, root)
	s := d.State()
	selectPath(t, d, "a.txt")
	s.beginTreeRename("a.txt")
	checkInput(t, d, idTreeEditName)
	d.Send(key(flatte.KeyEscape))

	openAll(t, d, "a.txt")
	d.Send(cmdChord('f', flatte.ModAlt))
	d.Settle()
	checkInput(t, d, idFindQuery)
	s.find.at = idFindReplace
	checkInput(t, d, idFindReplace)
	if got := s.currentFile().doc.Line(0); got != "one" {
		t.Fatalf("the code behind the bar is %q", got)
	}
	// Its menu gives a field the keyboard.
	d.Send(flatte.MenuEvent{ID: flatui.EditSelectAll, Target: idFindQuery})
	if at, _ := s.textInput(); at != idFindQuery {
		t.Fatalf("%q has the keyboard", at)
	}
	d.Send(key(flatte.KeyEscape))

	d.Send(cmdChord('p'))
	d.Settle()
	checkInput(t, d, idQuickOpenQuery)
	if len(ContextMenu(s, idFindQuery)) != 0 {
		t.Fatal("a menu for a field behind Go to File")
	}
	d.Send(key(flatte.KeyEscape))

	d.Send(cmdChord('l', flatte.ModShift))
	d.Settle()
	checkInput(t, d, idLanguageQuery)
	d.Send(key(flatte.KeyEscape))

	s.branches.open = true
	checkInput(t, d, idBranchQuery)
	s.branches.mode = "new"
	checkInput(t, d, idBranchInput)
	s.startBranchBusy("Fetching…")
	if len(ContextMenu(s, idBranchInput)) != 0 {
		t.Fatal("a menu for a name being used")
	}
	s.branches.busy, s.branches.mode, s.branches.open = nil, "", false

	s.setTool(toolAgents, true)
	s.agents.renaming = "x"
	s.focus.Select(int(PaneSessions))
	checkInput(t, d, idAgentName)
	s.agents.renaming = ""

	d.Send(cmdChord(','))
	d.Settle()
	d.Send(flatte.MenuEvent{ID: flatui.EditSelectAll, Target: setPrefix + keyFont})
	checkInput(t, d, setPrefix+keyFont)
	d.Send(key(flatte.KeyEscape))
}

// ⌘C in a name being edited copies it, not the code or the tree's path.
func TestRenamingCopiesTheName(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "one\n"}))
	s := d.State()
	selectPath(t, d, "a.txt")
	s.beginTreeRename("a.txt")
	if got := menuLabels(ContextMenu(s, idTreeEditName)); got != "Cut,Copy,Paste,Delete,Select All," {
		t.Fatalf("menu: %q", got)
	}
	d.Send(cmdChord('a'))
	d.Send(cmdChord('c'))
	if s.treeEdit == nil || s.treeEdit.name.SelectedText() != "a.txt" {
		t.Fatal("copying left the field")
	}
	if menus := Menus(s); !itemDisabled(menus, mUndo) {
		t.Error("Undo with nothing to undo")
	}
	typeText(d, "b")
	if menus := Menus(s); itemDisabled(menus, mUndo) {
		t.Error("typing in a name cannot be undone")
	}
}

func TestQuickOpenFieldDragEndsOnRelease(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "one\n"}))
	d.Send(cmdChord('p'))
	typeText(d, "abcd")
	s := d.State()
	m := flatte.MouseEvent{Target: idQuickOpenQuery, Button: flatte.MouseLeft, Action: flatte.MousePress, HasCaret: true}
	s.mouse(m, flatte.Effects[State]{})
	m.Action, m.Caret = flatte.MouseMotion, 3
	s.mouse(m, flatte.Effects[State]{})
	if got := s.quick.query.SelectedText(); got != "abc" {
		t.Fatalf("drag selected %q", got)
	}
	m.Action, m.Target, m.HasCaret = flatte.MouseRelease, idEditorBody, false
	s.mouse(m, flatte.Effects[State]{})
	m.Action, m.Target, m.HasCaret, m.Caret = flatte.MouseMotion, idQuickOpenQuery, true, 4
	s.mouse(m, flatte.Effects[State]{})
	if got := s.quick.query.SelectedText(); got != "abc" {
		t.Fatalf("motion after release selected %q", got)
	}
}

func TestClipboardPasteDropsClosedPicker(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "original\n"}))
	openAll(t, d, "a.txt")
	d.Send(cmdChord('p'))
	d.Send(flatte.MenuEvent{ID: flatui.EditPaste, Target: idQuickOpenQuery})
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.ClipboardEvent{Text: "late"})
	if got := d.State().currentFile().doc.Line(0); got != "original" {
		t.Fatalf("closed picker's paste went to the editor: %q", got)
	}

	d.Send(cmdChord('p'))
	d.Send(flatte.MenuEvent{ID: flatui.EditPaste, Target: idQuickOpenQuery})
	d.Send(key(flatte.KeyEscape))
	d.Send(cmdChord('p'))
	d.Send(flatte.ClipboardEvent{Text: "late"})
	if got := d.State().quick.query.Value; got != "" {
		t.Fatalf("closed picker's paste went to a new picker: %q", got)
	}
}

func TestClipboardPasteStaysWithFindField(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "original\n"}))
	openAll(t, d, "a.txt")
	d.Send(cmdChord('f', flatte.ModAlt))
	d.Send(flatte.MenuEvent{ID: flatui.EditPaste, Target: idFindQuery})
	d.Send(flatte.MenuEvent{ID: flatui.EditSelectAll, Target: idFindReplace})
	d.Send(flatte.ClipboardEvent{Text: "query"})
	s := d.State()
	if s.find.query.Value != "query" || s.find.repl.Value != "" || s.find.at != idFindReplace {
		t.Fatalf("paste left query=%q, replace=%q, focus=%q", s.find.query.Value, s.find.repl.Value, s.find.at)
	}
}

func TestClipboardPasteStaysWithEditorTab(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "one\n", "b.txt": "two\n"}))
	openAll(t, d, "b.txt", "a.txt")
	d.Send(flatte.MenuEvent{ID: mPaste})
	d.Send(flatte.MenuEvent{ID: mPrevTab})
	d.Send(flatte.ClipboardEvent{Text: "paste"})
	s := d.State()
	if got := s.files["a.txt"].doc.Line(0); got != "pasteone" {
		t.Errorf("first tab has %q, want %q", got, "pasteone")
	}
	if got := s.currentFile().doc.Line(0); s.currentFile().path != "b.txt" || got != "two" {
		t.Errorf("active tab is %q with text %q", s.currentFile().path, got)
	}
}

func TestClipboardPasteKeepsOriginalPaneSelection(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "one\n", "b.txt": "two\n"}))
	openAll(t, d, "b.txt", "a.txt")
	d.Send(cmdChord('\\'))
	d.Send(cmdChord('1'))
	d.Send(key(flatte.KeyEnd))
	d.Send(flatte.MenuEvent{ID: mPaste})
	d.Send(flatte.MenuEvent{ID: mPrevTab})
	d.Send(cmdChord('2'))
	d.Send(key(flatte.KeyHome))
	d.Send(cmdChord('1'))
	s := d.State()
	if s.currentFile().path != "b.txt" || !s.split() || s.pane != 0 {
		t.Fatalf("expected first pane showing b.txt, got %q in pane %d", s.currentFile().path, s.pane)
	}
	d.Send(flatte.ClipboardEvent{Text: "paste"})
	if got := s.files["a.txt"].doc.Line(0); got != "onepaste" {
		t.Fatalf("paste from the first pane landed at a different cursor: %q", got)
	}
}

func TestEmptyClipboardPastePreservesSelection(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "original\n"}))
	openAll(t, d, "a.txt")
	d.Send(cmdChord('p'))
	typeText(d, "keep")
	d.Send(flatte.MenuEvent{ID: flatui.EditSelectAll, Target: idQuickOpenQuery})
	d.Send(flatte.MenuEvent{ID: flatui.EditPaste, Target: idQuickOpenQuery})
	d.Send(flatte.ClipboardEvent{})
	if got := d.State().quick.query.SelectedText(); got != "keep" {
		t.Fatalf("empty clipboard left selection %q", got)
	}
}

func TestClipboardReplyGoesToTheNewestPasteOnce(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "original\n"}))
	openAll(t, d, "a.txt")
	d.Send(cmdChord('p'))
	d.Send(flatte.MenuEvent{ID: flatui.EditPaste, Target: idQuickOpenQuery}) // never answered
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.MenuEvent{ID: mPaste})
	d.Send(flatte.ClipboardEvent{Text: "now"})
	d.Send(flatte.ClipboardEvent{Text: "again"})
	if got := d.State().currentFile().doc.Line(0); got != "noworiginal" {
		t.Fatalf("pasted %q", got)
	}
}

func itemDisabled(menus []flatte.Menu, id string) bool {
	for _, m := range menus {
		for _, it := range m.Items {
			if it.ID == id {
				return it.Disabled
			}
		}
	}
	return false
}
