package app

import (
	"context"
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/vcs"
)

// stashTitle is a stash's message without git's "On branch:" or "WIP on
// branch:" start.
func stashTitle(st vcs.Stash) string {
	msg := st.Message
	for _, lead := range []string{"WIP on ", "On "} {
		if rest, ok := strings.CutPrefix(msg, lead); ok {
			if _, after, ok := strings.Cut(rest, ": "); ok {
				return after
			}
		}
	}
	return msg
}

// commitTop is the repository the Commit pane works in: its listing's, or
// the branch popover's before the pane has read one.
func (s *State) commitTop() string {
	if s.commit.work.Top != "" {
		return s.commit.work.Top
	}
	return s.branches.info.Top
}

// stashChanges stashes every change, untracked files too, named by the
// message when one is typed. A clean tree has nothing to stash, and says
// so.
func (s *State) stashChanges(fx flatte.Effects[State]) {
	msg, stashed := s.commit.commitMessage(), false
	s.commitRunAt(s.commitTop(), "Stashing…", func(ctx context.Context, top string) error {
		var err error
		stashed, err = vcs.StashSave(ctx, top, msg, true)
		return err
	},
		func(s *State, fx flatte.Effects[State]) {
			if !stashed {
				s.notice = "Nothing to stash"
				return
			}
			s.commit.msg.SetValue("")
			s.notice = "Stashed the changes"
			s.refreshAfterStash(fx)
		}, fx)
}

// unstash brings a stash's changes back (and drops it with pop).
func (s *State) unstash(ref string, pop bool, fx flatte.Effects[State]) {
	label := "Applying " + ref + "…"
	if pop {
		label = "Popping " + ref + "…"
	}
	s.commitRunAt(s.commitTop(), label, func(ctx context.Context, top string) error { return vcs.StashApply(ctx, top, ref, pop) },
		func(s *State, fx flatte.Effects[State]) { s.refreshAfterStash(fx) }, fx)
}

// confirmDropStash asks before deleting a stash.
func (s *State) confirmDropStash(st vcs.Stash, fx flatte.Effects[State]) {
	flatte.Alert(fx, "commit.dropStash", flatte.AlertDialog{
		Title: "Drop " + st.Ref + "?", Message: stashTitle(st) + "\n\nIts changes are lost.", Buttons: []string{"Drop", "Cancel"},
	}, func(s *State, button int, err error) {
		if err == nil && button == 0 {
			s.commitRunAt(s.commitTop(), "Dropping "+st.Ref+"…", func(ctx context.Context, top string) error { return vcs.StashDrop(ctx, top, st.Ref) }, nil, fx)
		}
	})
}

// refreshAfterStash reads the files a stash changed: the tree, clean
// tabs, diffs.
func (s *State) refreshAfterStash(fx flatte.Effects[State]) {
	var files []*openFile
	for _, f := range s.files {
		files = append(files, f)
	}
	s.checkDiskAfterBranch(files, fx)
	s.refreshChanges(s.commitTop(), fx)
}

// continueRebase goes on with a rebase whose conflicts are resolved.
func (s *State) continueRebase(fx flatte.Effects[State]) {
	if slices.ContainsFunc(s.commit.work.Entries, func(e vcs.Entry) bool { return e.Area == vcs.Conflicted }) {
		s.commit.err = "Resolve and stage every conflict first."
		return
	}
	s.commitRunAt(s.commitTop(), "Continuing the rebase…", vcs.ContinueRebase, func(s *State, fx flatte.Effects[State]) {
		s.notice = "Rebased"
		s.refreshAfterBranchChange(fx)
	}, fx)
}

// operationBanner says a merge or rebase is under way and what is left
// to do, with Continue (a rebase) and Abort; nil when none is.
func (s *State) operationBanner(g bool, compactAt ...bool) layout.Node {
	compact := len(compactAt) > 0 && compactAt[0]
	op := s.branches.info.Operation
	if op == "" {
		return nil
	}
	conflicts := slices.ContainsFunc(s.commit.work.Entries, func(e vcs.Entry) bool { return e.Area == vcs.Conflicted })
	doing := strings.ToUpper(op[:1]) + op[1:]
	text, abort := doing+": resolve the conflicts, then commit.", "Abort "+operationName(op)
	switch {
	case op == "rebasing" && conflicts:
		text = "Rebasing: resolve and stage the conflicts, then continue."
	case op == "rebasing":
		text = "Rebasing: every conflict is resolved; continue."
	case op == "merging" && conflicts:
		text = "Merging: resolve the conflicts, then commit the merge."
	case !conflicts:
		text = doing + ": every conflict is resolved; commit to finish."
	}
	if compact && op == "merging" {
		if conflicts {
			text = "Resolve conflicts."
		} else {
			text = "Merge ready."
		}
		h := layout.Fixed(1)
		if g {
			h = layout.ControlSize()
		}
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: h, Gap: 1, Box: layout.Box{Fill: layout.FillChrome, Round: true}}, Children: []layout.Node{
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: text, Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorWarning}, Truncate: true},
			layout.Button{NodeBase: layout.NodeBase{ID: idCommitAbort, PadLeft: 1, PadRight: 1, Tooltip: abortWarning}, Label: abort},
		}}
	}
	if compact {
		switch {
		case op == "rebasing" && conflicts:
			text = "Resolve to continue."
		case op == "rebasing":
			text = "Rebase ready."
		}
	}
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	buttons := []layout.Node{&layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}}}
	if op == "rebasing" {
		buttons = append(buttons, layout.Button{NodeBase: layout.NodeBase{ID: idCommitContinue, PadLeft: 1, PadRight: 1}, Label: "Continue", Default: !conflicts, Disabled: conflicts || s.commit.busy != ""})
	}
	buttons = append(buttons, layout.Button{NodeBase: layout.NodeBase{ID: idCommitAbort, PadLeft: 1, PadRight: 1, Tooltip: abortWarning}, Label: abort})
	base := layout.NodeBase{W: layout.Grow(1), PanePadding: true, Gap: 1, PadBottom: 1, Box: layout.Box{Fill: layout.FillChrome, Round: true}}
	labelBase := layout.NodeBase{PadTop: 1}
	if compact {
		base.PanePadding, base.Gap, base.PadBottom = false, 0, 0
		labelBase.PadTop = 0
	}
	return layout.Col{NodeBase: base, Children: []layout.Node{
		layout.Label{NodeBase: labelBase, Text: text, Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorWarning}, Wrap: true},
		layout.Row{NodeBase: layout.NodeBase{H: h, Gap: 1}, Align: layout.AlignCenter, Children: buttons},
	}}
}
