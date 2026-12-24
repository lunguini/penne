//go:build !windows

package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/vcs"
)

func menuItem(t *testing.T, s *State, id string) flatte.MenuItem {
	t.Helper()
	var find func([]flatte.MenuItem) (flatte.MenuItem, bool)
	find = func(items []flatte.MenuItem) (flatte.MenuItem, bool) {
		for _, it := range items {
			if it.ID == id {
				return it, true
			}
			if sub, ok := find(it.Items); ok {
				return sub, true
			}
		}
		return flatte.MenuItem{}, false
	}
	for _, m := range Menus(s) {
		if it, ok := find(m.Items); ok {
			return it
		}
	}
	t.Fatalf("no menu item %q", id)
	return flatte.MenuItem{}
}

func TestMenusListCommandsWithState(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	var titles []string
	for _, m := range Menus(s) {
		titles = append(titles, m.Title)
		for _, it := range m.Items {
			for _, k := range it.Keys {
				if !k.Mod.Contains(flatte.ModSuper) { // a terminal's menus (see TestSoftWrapSetting for a window's)
					t.Errorf("%s has a non-⌘ shortcut %+v: it would be taken from shells and fields", it.ID, k)
				}
			}
		}
	}
	if strings.Join(titles, " ") != "File Edit Navigate Refactor View Review Git Agents Terminal Help" {
		t.Fatalf("menus = %v", titles)
	}
	if it := menuItem(t, s, mReportIssue); it.Label != "Report an Issue…" || it.Role != flatte.MenuRoleNone {
		t.Errorf("Help issue item = %+v", it)
	}
	// Searching many files sits in Edit beside Find and Replace.
	var edit []string
	for _, it := range Menus(s)[1].Items {
		edit = append(edit, it.ID)
	}
	for _, id := range []string{mFindInFiles, mReplaceInFiles, mFindFiles} {
		if !slices.Contains(edit, id) || menuItem(t, s, id).Disabled {
			t.Errorf("%s is not an enabled Edit item: %v", id, edit)
		}
	}
	if !menuItem(t, s, mSave).Disabled || !menuItem(t, s, mUndo).Disabled {
		t.Fatal("Save/Undo enabled on a clean, unedited file")
	}
	typeText(d, "x")
	if menuItem(t, s, mSave).Disabled || menuItem(t, s, mUndo).Disabled || menuItem(t, s, mSaveAll).Disabled {
		t.Fatal("Save/Undo/Save All disabled after an edit")
	}
	if !menuItem(t, s, mToggleFiles).Checked || menuItem(t, s, mToggleTerm).Checked {
		t.Fatal("View checks do not follow the panes")
	}
	// Settings… is the app's settings command (a Mac moves it to the
	// application menu), and the only one.
	if it := menuItem(t, s, mSettings); it.Role != flatte.MenuRoleSettings {
		t.Errorf("Settings… role %v", it.Role)
	}
	roles := 0
	var count func([]flatte.MenuItem)
	count = func(items []flatte.MenuItem) {
		for _, it := range items {
			if it.Role == flatte.MenuRoleSettings || it.ID == mSettings {
				roles++
			}
			count(it.Items)
		}
	}
	for _, m := range Menus(s) {
		count(m.Items)
	}
	if roles != 1 {
		t.Errorf("%d Settings items", roles)
	}
}

func TestLineCommentIsInTheEditMenu(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	it := menuItem(t, d.State(), mLineComment)
	if it.Label != "Toggle Line Comment" || it.Disabled || len(it.Keys) != 1 || !chordEq(it.Keys[0], cmdKey('/')) {
		t.Fatalf("line comment menu item = %+v", it)
	}
}

func TestMenuChoicesActLikeTheirKeys(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mFind})
	if !s.find.open || !s.find.focused {
		t.Fatal("Edit ▸ Find did not open the find bar")
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.MenuEvent{ID: mSelectAll})
	if got := s.currentFile().doc.SelectedText(); !strings.HasPrefix(got, "line 1\nline 2") {
		t.Fatalf("Select All selected %q", got[:min(len(got), 20)])
	}
	d.Send(flatte.MenuEvent{ID: mPaste})
	d.Send(flatte.ClipboardEvent{Text: "pasted"})
	if s.currentFile().doc.Line(0) != "pasted" {
		t.Fatalf("clipboard paste: line 0 = %q", s.currentFile().doc.Line(0))
	}
	// A shortcut on a menu item arrives as the menu choice.
	d.Send(cmdKey('e', flatte.ModShift))
	if s.focused() != PaneTree {
		t.Fatal("⇧⌘E did not go to the files")
	}
	d.Send(cmdKey('e', flatte.ModShift))
	if s.toolOn(toolFiles) || strings.Contains(frameText(d.Frame()), "FILES") {
		t.Fatal("⇧⌘E did not hide the files pane")
	}
	d.Send(flatte.MenuEvent{ID: mToggleFiles})
	if !s.toolOn(toolFiles) {
		t.Fatal("View ▸ Files did not bring the pane back")
	}
}

func TestSaveMenuWorksWithBranchesOpen(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "README.md")
	s := d.State()
	path := filepath.Join(root, "README.md")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	typeText(d, "x")
	s.branches.info = vcs.BranchState{Top: root}
	d.Send(flatte.MenuEvent{ID: mBranches})
	if !s.branches.open || menuItem(t, s, mSave).Disabled {
		t.Fatal("Save unavailable with Branches open")
	}
	d.Send(flatte.MenuEvent{ID: mSave})
	d.Settle()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "x"+string(before) || s.currentFile().doc.Dirty() {
		t.Fatalf("file was not saved: %q, %v", got, err)
	}
}

func TestEditMenuFollowsItsTarget(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	typeText(d, "x")
	s.focus.Select(int(PaneTree))
	if !menuItem(t, s, mUndo).Disabled {
		t.Error("Undo enabled with the file tree focused")
	}
	d.Send(flatte.MenuEvent{ID: mUndo})
	if !s.currentFile().doc.Dirty() {
		t.Error("Undo edited the file from the tree")
	}
	d.Send(flatte.MenuEvent{ID: mGoToFile})
	typeText(d, "read")
	if !menuItem(t, s, mFind).Disabled {
		t.Error("Find enabled behind Go to File")
	}
	d.Send(flatte.MenuEvent{ID: mFind})
	if s.find.open {
		t.Error("Find opened behind Go to File")
	}
	if menuItem(t, s, mSelectAll).Disabled {
		t.Fatal("Select All disabled in Go to File")
	}
	d.Send(flatte.MenuEvent{ID: mSelectAll})
	if s.quick.query.SelectedText() != "read" || s.currentFile().doc.SelectedText() != "" {
		t.Fatal("Select All did not act on the picker field")
	}
}

// Kept serial: it uses a real PTY.
func TestToolbarButtonsTogglePanes(t *testing.T) {
	d, _ := editing(t, "README.md", withShell(t, `read x`))
	s := d.State()
	click := func(text string) {
		t.Helper()
		x, y := textAt(t, d, text)
		d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	}
	click("Terminal")
	if !s.terms.open || s.focused() != PaneTerminal {
		t.Fatal("toolbar Terminal did not open the terminal")
	}
	click("Agents")
	if s.toolOn(toolAgents) || strings.Contains(frameText(d.Frame()), "AGENTS") {
		t.Fatal("toolbar Agents did not hide the agents pane")
	}
	click("Search anything")
	if !s.quick.open {
		t.Fatal("the title bar's search did not open the launcher")
	}
	d.Send(key(flatte.KeyEscape))
	click("Files")
	if s.toolOn(toolFiles) {
		t.Fatal("toolbar Files did not hide the files pane")
	}
	// Tab never lands on a hidden pane.
	d.Send(key(flatte.KeyEscape))
	for range 6 {
		d.Send(key(flatte.KeyTab))
		if p := s.focused(); p == PaneTree || p == PaneSessions {
			t.Fatalf("Tab focused hidden pane %v", p)
		}
		if s.focused() == PaneTerminal {
			d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '`', Mod: flatte.ModCtrl})
		}
	}
	s.closeAllTerminals()
}

// Kept serial: it uses a real PTY.
func TestTerminalTabsAreClickable(t *testing.T) {
	d, _ := editing(t, "README.md", stateOff(), withShell(t, `read x`))
	s := d.State()
	d.Send(cmdJ())
	d.Send(cmdKey('t')) // a second terminal (Terminal ▸ New Terminal)
	if len(s.terms.list) != 2 || s.terms.cur != 1 {
		t.Fatalf("terminals=%d cur=%d", len(s.terms.list), s.terms.cur)
	}
	if !strings.Contains(frameText(d.Frame()), "›1") || !strings.Contains(frameText(d.Frame()), "›2") {
		t.Fatalf("tab strip:\n%s", frameText(d.Frame()))
	}
	pressID(t, d, tabPrefix+"0")
	if s.terms.cur != 0 {
		t.Fatalf("clicking tab 0 → cur %d", s.terms.cur)
	}
	// The ✕ of the first tab closes it.
	pressID(t, d, tabClosPrefix+"0")
	if len(s.terms.list) != 1 {
		t.Fatalf("✕ left %d terminals:\n%s", len(s.terms.list), frameText(d.Frame()))
	}
	// + opens another.
	pressID(t, d, idTermNew)
	if len(s.terms.list) != 2 {
		t.Fatalf("+ left %d terminals", len(s.terms.list))
	}
	s.closeAllTerminals()
}
