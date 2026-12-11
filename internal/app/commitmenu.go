package app

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/vcs"
)

// areaEditMenu runs an Edit menu command on the text area that has the
// keyboard.
func (s *State) areaEditMenu(a *flatui.Textarea, id string, fx flatte.Effects[State]) {
	switch id {
	case mCut, mCopy:
		areaClipboard(a, id == mCut, fx)
	case mPaste:
		s.requestPaste(fx)
	case mSelectAll:
		a.SelectAll()
	}
}

// Context menu actions on a Commit pane row; the argument is the row's
// group (its number) and path, so it names the file however the list
// moves while the menu is open.
const (
	actCommitToggle  = "commit.toggle"
	actCommitDiff    = "commit.diff"
	actCommitOpen    = "commit.open"
	actCommitDiscard = "commit.discard"
	actCommitPop     = "commit.pop"
	actCommitApply   = "commit.apply"
	actCommitDrop    = "commit.drop"
)

// commitRowMenu is a file row's menu (by its row number as text).
func (s *State) commitRowMenu(n string) []flatte.MenuItem {
	i, err := strconv.Atoi(n)
	c := &s.commit
	if err != nil || i < 0 || i >= len(c.rows) || c.rows[i].header {
		return nil
	}
	r := c.rows[i]
	arg := strconv.Itoa(int(r.area)) + ":" + r.entry.Path
	if r.area == areaStash {
		return []flatte.MenuItem{action(actCommitPop, arg, "Pop"), action(actCommitApply, arg, "Apply"), menuSep, action(actCommitDrop, arg, "Drop…")}
	}
	toggle := "Stage"
	switch r.area {
	case vcs.Staged:
		toggle = "Unstage"
	case vcs.Conflicted:
		toggle = "Mark Resolved"
	}
	items := []flatte.MenuItem{action(actCommitToggle, arg, toggle), menuSep}
	if r.area != vcs.Conflicted {
		items = append(items, action(actCommitDiff, arg, "Show Diff"))
	}
	if r.entry.Status != vcs.Deleted {
		items = append(items, action(actCommitOpen, arg, "Open File"))
	}
	switch r.area {
	case vcs.Unstaged:
		items = append(items, menuSep, action(actCommitDiscard, arg, "Discard Changes…"))
	case vcs.Untracked:
		items = append(items, menuSep, action(actCommitDiscard, arg, "Delete File…"))
	}
	return items
}

// commitAction runs a row menu's item on the file it names, if still
// listed there.
func (s *State) commitAction(act, arg string, fx flatte.Effects[State]) {
	a, path, _ := strings.Cut(arg, ":")
	n, err := strconv.Atoi(a)
	if err != nil {
		return
	}
	area := vcs.Area(n)
	i := slices.IndexFunc(s.commit.rows, func(r commitRow) bool { return !r.header && r.area == area && r.entry.Path == path })
	if i < 0 {
		return
	}
	s.commit.sel = i
	switch act {
	case actCommitToggle:
		s.toggleStage(i, fx)
	case actCommitDiff:
		s.openCommitRow(i, fx)
	case actCommitOpen:
		s.openTab(s.commitPath(path), true, fx)
	case actCommitDiscard:
		s.confirmDiscard(area, path, fx)
	case actCommitPop, actCommitApply:
		s.unstash(path, act == actCommitPop, fx)
	case actCommitDrop:
		s.confirmDropStash(s.commit.rows[i].stash, fx)
	}
}

// confirmDiscard asks before throwing away a file's unstaged changes, or
// deleting an untracked file.
func (s *State) confirmDiscard(area vcs.Area, path string, fx flatte.Effects[State]) {
	untracked := area == vcs.Untracked
	dialog := flatte.AlertDialog{
		Title:   "Discard the changes to " + baseName(path) + "?",
		Message: "Its unstaged changes are lost; what is staged stays.",
		Buttons: []string{"Discard", "Cancel"},
	}
	if untracked {
		dialog.Title, dialog.Message, dialog.Buttons = "Delete "+baseName(path)+"?", "Git does not track it, so it cannot be brought back.", []string{"Delete", "Cancel"}
	}
	flatte.Alert(fx, "commit.discard", dialog, func(s *State, button int, err error) {
		if err != nil || button != 0 {
			return
		}
		s.commitRun("Discarding…", func(ctx context.Context, top string) error { return vcs.Discard(ctx, top, untracked, path) },
			func(s *State, fx flatte.Effects[State]) {
				if f := s.files[s.commitPath(path)]; f != nil {
					s.checkDisk([]*openFile{f}, fx) // a clean tab takes the file back now
				}
			}, fx)
	})
}
