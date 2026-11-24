package app

import (
	"path/filepath"

	"github.com/lunguini/flatte"
)

const mCopyPath = "edit.copyPath"

// ContextMenu is the menu for a right-click: the editor's, over any pane's
// code or diff. What an item does is the menu bar's (menu), after
// contextChoice has gone to where the click was.
func ContextMenu(s *State, target string) []flatte.MenuItem {
	i, base, other := paneOf(target)
	if base != idEditorBody || s.quick.open {
		return nil
	}
	if other {
		if i < 0 || i >= len(s.panes) || i == s.pane {
			return nil
		}
		s = s.viewState(i, s.panes[i])
	}
	item := func(id, label string, key flatte.KeyEvent) flatte.MenuItem {
		return flatte.MenuItem{ID: id, Label: label, Keys: []flatte.KeyEvent{key}}
	}
	sep := flatte.MenuItem{Separator: true}
	changes := item(mShowChanges, "Show Changes", cmdChord('d', flatte.ModShift))
	copyPath := flatte.MenuItem{ID: mCopyPath, Label: "Copy Path"}
	if _, ok := diffOf(s.file.path); ok {
		changes.Label = "Show File"
		return []flatte.MenuItem{
			item(mNextChange, "Next Change", cmdChord(']', flatte.ModAlt)),
			item(mPrevChange, "Previous Change", cmdChord('[', flatte.ModAlt)),
			sep, changes, copyPath,
		}
	}
	if !s.file.ready() || isPage(s.file.path) {
		return nil
	}
	right := item(mSplit, "Split Editor Right", cmdChord('\\'))
	down := item(mSplitDown, "Split Editor Down", cmdChord('\\', flatte.ModShift))
	right.Disabled = len(s.panes) >= maxPanes
	down.Disabled = right.Disabled
	return []flatte.MenuItem{
		item(mCut, "Cut", cmdChord('x')),
		item(mCopy, "Copy", cmdChord('c')),
		item(mPaste, "Paste", cmdChord('v')),
		item(mSelectAll, "Select All", cmdChord('a')),
		sep,
		item(mFind, "Find…", cmdChord('f')),
		item(mReplace, "Replace…", cmdChord('f', flatte.ModAlt)),
		item(mNextMatch, "Add Next Occurrence", cmdChord('d')),
		sep, changes, copyPath,
		sep, right, down,
	}
}

// contextChoice makes the place a context menu was opened on the one its
// choice acts on: the pane active, the code focused, and, for a choice
// about the text there, the caret under the pointer unless that is within
// a selection.
func (s *State) contextChoice(e flatte.MenuEvent) {
	i, base, other := paneOf(e.Target)
	if base != idEditorBody {
		return
	}
	if other {
		s.activatePane(i)
	}
	s.focus.Select(int(PaneEditor))
	s.find.focused = false
	switch e.ID {
	case mCut, mCopy, mPaste, mNextMatch:
	default:
		return
	}
	if !s.file.ready() {
		return
	}
	_, py := e.Press.Point()
	p := s.posAt(e.Press.X-e.Press.TargetRect.X, s.codeY(py-float64(e.Press.TargetRect.Y)))
	sels, _ := s.file.doc.Sels()
	for _, sel := range sels {
		from, to := sel.Range()
		if !sel.Empty() && !p.Less(from) && !to.Less(p) {
			return
		}
	}
	s.file.doc.SetCursor(p, false)
}

// copyPath is the full path of what tab path shows: a file, or a diff's.
func (s *State) copyPath(path string) string {
	if key, ok := diffOf(path); ok {
		path, _ = splitDiffKey(key)
	}
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(s.rootAbs(), filepath.FromSlash(path))
}
