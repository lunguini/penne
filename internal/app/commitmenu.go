package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/vcs"
)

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
	switch {
	case r.entry.From != "": // git has no one way back for the two names
	case r.area == vcs.Unstaged:
		items = append(items, menuSep, action(actCommitDiscard, arg, "Discard Changes…"))
	case r.area == vcs.Untracked:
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
	s.commit.list.Select(i)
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
// deleting an untracked file; either can be brought back (keepDiscarded,
// trashKept).
func (s *State) confirmDiscard(area vcs.Area, path string, fx flatte.Effects[State]) {
	untracked := area == vcs.Untracked
	dialog := flatte.AlertDialog{
		Title:   "Discard the changes to " + baseName(path) + "?",
		Message: "It goes back to what is staged. Local History keeps a copy (the Trash, if it is not text).",
		Buttons: []string{"Discard", "Cancel"},
	}
	where := "It goes to the Trash."
	store, root, moveToTrash, copyTo := s.localStore(), s.root, s.deps.moveToTrash, s.deps.moveToTrash
	if !s.deps.hasTrash {
		where, copyTo = "Local History keeps a copy if it is text.", nil
		dialog.Message = "It goes back to what is staged. Local History keeps a copy."
	}
	if untracked {
		dialog.Title, dialog.Message, dialog.Buttons = "Delete "+baseName(path)+"?", "Git does not track it. "+where, []string{"Delete", "Cancel"}
	}
	flatte.Alert(fx, "commit.discard", dialog, func(s *State, button int, err error) {
		if err != nil || button != 0 {
			return
		}
		s.commitRun("Discarding…", func(ctx context.Context, top string) error {
			_, err := withFileSystemLock(func() (struct{}, error) {
				disk := filepath.Join(top, filepath.FromSlash(path))
				if untracked {
					return struct{}{}, trashKept(store, root, disk, moveToTrash)
				}
				if err := keepDiscarded(store, root, disk, copyTo); err != nil {
					return struct{}{}, fmt.Errorf("nothing was discarded, as no copy could be kept: %w", err)
				}
				return struct{}{}, vcs.Discard(ctx, top, path)
			})
			return err
		},
			func(s *State, fx flatte.Effects[State]) {
				if f := s.files[s.commitPath(path)]; f != nil {
					s.checkDisk([]*openFile{f}, fx) // a clean tab takes the file back now
				}
			}, fx)
	})
}
