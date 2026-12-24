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

// statusBranch is the status bar's branch, with how far it is ahead of
// and behind its upstream; a press opens the branches. nil outside a
// repository.
func (s *State) statusBranch() layout.Node {
	info := s.branches.info
	if info.Top == "" {
		return nil
	}
	counts := aheadBehind(info)
	label := info.Branch + counts
	kids := []layout.Node{
		layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(14)}, Name: layout.IconBranch, Text: "⎇", Style: subtle},
		layout.Label{Text: label, Style: subtle, Truncate: true, KeepEnd: len(counts)},
	}
	if s.branches.err != "" && !s.branches.open && s.branches.busy == nil {
		kids = append(kids, kit.Action{ID: idStatusGitClose, Icon: layout.IconClose, Glyph: "×", Tooltip: "Dismiss: " + s.branches.err}.Layout())
	}
	return layout.Row{
		NodeBase: layout.NodeBase{ID: idStatusBranch, H: layout.ControlSize(), PadLeft: 1, PadRight: 1, Gap: 1, Tooltip: s.tip("Branches: switch, merge, pull, push", mBranches),
			Box: layout.Box{Round: true, Interactive: true}},
		Align: layout.AlignCenter, Children: kids,
	}
}

// statusGitClick handles a press on the status bar's branch.
func (s *State) statusGitClick(target string, fx flatte.Effects[State]) bool {
	switch target {
	case idStatusGitClose:
		s.branches.err = ""
	case idStatusBranch:
		s.openBranches(fx)
	default:
		return false
	}
	return true
}
