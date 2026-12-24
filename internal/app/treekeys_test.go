package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
)

// The Files commands' keys follow the keymap: with the tree focused they
// act on its row (New File ⌘N, Rename F2, Move to Trash ⌘⌫ asking as the
// menu does), in the IntelliJ preset Rename is ⇧F6, and with the editor
// focused they are the editor's keys or nothing.
func TestTreeKeysFollowTheKeymap(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	trash := func(d *deps) { // the Trash is a folder of the test's own
		d.moveToTrash = func(r, p string) error { return os.Remove(filepath.Join(r, filepath.FromSlash(p))) }
	}
	d := launch(t, root, trash)
	s := d.State()
	selectPath(t, d, "a.txt")
	d.Send(cmdKey('n'))
	if s.treeEdit == nil || s.treeEdit.kind != treeCreateFile {
		t.Fatalf("⌘N in the tree: %+v", s.treeEdit)
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.KeyEvent{Key: flatte.KeyF2})
	if s.treeEdit == nil || s.treeEdit.kind != treeRename {
		t.Fatalf("F2 in the tree: %+v", s.treeEdit)
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.KeyEvent{Key: flatte.KeyBackspace, Mod: flatte.ModSuper})
	dlg, ok := d.Dialog()
	if trash := trashLabel(); !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Title, "a.txt") || dlg.Alert.Buttons[0] != trash {
		t.Fatalf("⌘⌫ in the tree: %+v (open %v)", dlg.Alert, ok)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	d.Settle()
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal("Cancel trashed a.txt")
	}
	if s.treeEdit != nil || s.focused() != PaneTree {
		t.Fatalf("after ⌘⌫: edit %+v focus %v", s.treeEdit, s.focused())
	}

	// The editor focused: the tree's keys are not the tree's (⌃N is the
	// terminal's ⌘N; F2 renames a symbol only with a language server).
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'n', Mod: flatte.ModCtrl})
	d.Send(flatte.KeyEvent{Key: flatte.KeyF2})
	d.Send(flatte.KeyEvent{Key: flatte.KeyBackspace, Mod: flatte.ModSuper})
	if s.treeEdit != nil || s.focused() != PaneEditor {
		t.Fatalf("the editor's keys reached the tree: %+v", s.treeEdit)
	}
	if _, ok := d.Dialog(); ok {
		t.Fatal("⌘⌫ in the editor asked to trash")
	}

	// IntelliJ: ⇧F6 renames the tree's row too, F2 is Next Problem there.
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	d.Send(key(flatte.KeyEscape)) // the editor gives the focus back to the files
	if s.focused() != PaneTree {
		t.Fatalf("focus %v", s.focused())
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyF6, Mod: flatte.ModShift})
	if s.treeEdit == nil || s.treeEdit.kind != treeRename {
		t.Fatalf("⇧F6 in the tree (IntelliJ): %+v", s.treeEdit)
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.KeyEvent{Key: flatte.KeyF2})
	if s.treeEdit != nil {
		t.Fatalf("F2 renamed in the tree (IntelliJ): %+v", s.treeEdit)
	}

	// The File menu and the launcher run the same commands.
	d.Send(flatte.MenuEvent{ID: mNewFile})
	if s.treeEdit == nil || s.treeEdit.kind != treeCreateFile {
		t.Fatalf("File ▸ New File…: %+v", s.treeEdit)
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.MenuEvent{ID: mGoToFile})
	typeText(d, "new fil")
	if text := frameText(d.Frame()); !strings.Contains(text, "New File") {
		t.Fatalf("the launcher lacks New File…:\n%s", text)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.treeEdit == nil || s.treeEdit.kind != treeCreateFile {
		t.Fatalf("the launcher's New File…: %+v", s.treeEdit)
	}
}

// New File… from the menu bar shows the tree its name is typed in.
func TestNewFileShowsTheTree(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	if s.toolsOn[toolFiles] {
		s.flipTool(toolFiles)
	}
	d.Send(flatte.MenuEvent{ID: mNewFile})
	if !s.toolsOn[toolFiles] || s.treeEdit == nil || s.focused() != PaneTree {
		t.Fatalf("Files %v, edit %v, focus %d", s.toolsOn[toolFiles], s.treeEdit, s.focused())
	}
}
