package app

import (
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/vcs"
)

// gitItems are the Git menu's: committing, the remote, branches.
func (s *State) gitItems() []flatte.MenuItem {
	none := s.branches.info.Top == ""
	item := func(id string) flatte.MenuItem {
		it := s.commandItem(id)
		it.Disabled = none
		return it
	}
	commit := item(mCommit)
	commit.Checked = s.toolOn(toolCommit)
	branches := item(mBranches)
	resolve := item(mResolve)
	resolve.Disabled = none || s.branches.info.Operation == "" && !slices.ContainsFunc(s.commit.work.Entries, func(e vcs.Entry) bool { return e.Area == vcs.Conflicted })
	output := item(mCommitOutput)
	output.Disabled = s.commit.failed == nil
	items := []flatte.MenuItem{commit, item(mStash), resolve, output, {Separator: true}, item(mPush), item(mPull), item(mFetch), {Separator: true}}
	items = append(items, s.gitFileItems()...)
	log := item(mGitLog)
	log.Checked = s.gitLog.open
	return append(items, s.localHistoryItems(), flatte.MenuItem{Separator: true}, log, item(mGitOwnCommits), branches)
}

// gitNews is what git is doing for Fetch, Pull and Push in the status bar,
// or what went wrong while the branch popover that also says it is shut.
func (s *State) gitNews() [][]layout.Run {
	b := &s.branches
	switch {
	case b.busy != nil:
		return [][]layout.Run{{{Text: *b.busy, Style: subtle}}}
	case b.err != "" && !b.open:
		said := vcs.Why(b.err)
		if !strings.HasPrefix(said, vcs.RejectedPrefix) {
			said = "Git: " + said
		}
		return [][]layout.Run{{{Text: said, Style: layout.TextStyle{Color: layout.ColorDanger}}}}
	}
	return nil
}

// statusGitDismiss takes Git's failure off the status bar (gitNews); nil
// with none there.
func (s *State) statusGitDismiss() layout.Node {
	if b := &s.branches; b.err == "" || b.open || b.busy != nil {
		return nil
	}
	return kit.Action{ID: idStatusGitClose, Icon: layout.IconClose, Glyph: "×", Tooltip: "Dismiss"}.Layout()
}

// statusGitClick handles a press on it.
func (s *State) statusGitClick(target string) bool {
	if target != idStatusGitClose {
		return false
	}
	s.branches.err = ""
	return true
}
