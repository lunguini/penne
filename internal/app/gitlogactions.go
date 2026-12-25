package app

import (
	"context"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/vcs"
)

// What the log's rows offer (their context menu), as IntelliJ's log does.
// Every git write goes through branchWrite, so it waits for another to
// finish (gitBusy), and a conflict opens the branches' conflict dialog
// and the merge view.
const (
	actLogCopy       = "log.copy"
	actLogCheckout   = "log.checkout"
	actLogBranch     = "log.branch"
	actLogTag        = "log.tag"
	actLogCherryPick = "log.cherryPick"
	actLogRevert     = "log.revert"
	actLogReset      = "log.reset" // arg: the mode, ":", the commit
	actLogCompare    = "log.compare"
	actLogFileDiff   = "log.fileDiff"  // arg: the file's row
	actLogFileLocal  = "log.fileLocal" // the file as committed against the disk
	actLogHistory    = "log.history"   // a folder's Show History
)

// logResetModes are Reset Current Branch to Here's ways, as IntelliJ's
// dialog lists them.
var logResetModes = []struct {
	mode  vcs.ResetMode
	label string
}{
	{vcs.ResetSoft, "Soft"},
	{vcs.ResetMixed, "Mixed"},
	{vcs.ResetHard, "Hard"},
	{vcs.ResetKeep, "Keep"},
}

// logRowMenu is a commit's menu.
func (s *State) logRowMenu(i int) []flatte.MenuItem {
	if i < 0 || i >= len(s.gitLog.commits) {
		return nil
	}
	c := s.gitLog.commits[i]
	s.gitLog.list.Select(i) // the row the menu is for, as a right press picks it
	s.gitLog.keep = ""
	h := c.Hash
	var reset []flatte.MenuItem
	for _, m := range logResetModes {
		reset = append(reset, action(actLogReset, string(m.mode)+":"+h, m.label+"…"))
	}
	busy := !s.branchAvailable()
	writes := []flatte.MenuItem{
		action(actLogCheckout, h, "Checkout Revision"),
		action(actLogBranch, h, "New Branch…"),
		action(actLogTag, h, "New Tag…"),
		menuSep,
		action(actLogCherryPick, h, "Cherry-Pick"),
		action(actLogRevert, h, "Revert Commit"),
		{Label: "Reset Current Branch to Here", Items: reset},
	}
	for j := range writes {
		writes[j].Disabled = busy && !writes[j].Separator
	}
	copyHash := action(actLogCopy, h, "Copy Hash")
	copyHash.Keys = []flatte.KeyEvent{copyHashKey}
	items := append([]flatte.MenuItem{copyHash, menuSep}, writes...)
	return append(items, menuSep, action(actLogCompare, h, "Compare with Local"))
}

// logFileMenu is a file of the selected commit's menu.
func (s *State) logFileMenu(i int) []flatte.MenuItem {
	d := &s.gitLog.detail
	if i < 0 || i >= len(d.files) {
		return nil
	}
	n := strconv.Itoa(i)
	return []flatte.MenuItem{action(actLogFileDiff, n, "Show Diff"), action(actLogFileLocal, n, "Compare with Local")}
}

// logAction runs a log menu's item.
func (s *State) logAction(act, arg string, fx flatte.Effects[State]) {
	switch act {
	case actLogCopy:
		fx.SetClipboard(arg)
	case actLogCheckout:
		s.requestBranchCheckout(branchAction{kind: actLogCheckout, start: arg}, fx)
	case actLogBranch, actLogTag:
		s.askName(map[string]promptAsk{actLogBranch: askBranch, actLogTag: askTag}[act], arg)
	case actLogCherryPick:
		if c, ok := s.logCommit(arg); ok {
			s.branchWrite("Cherry-picking…", func(ctx context.Context, dir string) error {
				return vcs.CherryPick(ctx, dir, c.Hash, len(c.Parents) > 1)
			}, nil, true, fx)
		}
	case actLogRevert:
		if c, ok := s.logCommit(arg); ok {
			s.branchWrite("Reverting…", func(ctx context.Context, dir string) error {
				return vcs.Revert(ctx, dir, c.Hash, len(c.Parents) > 1)
			}, nil, true, fx)
		}
	case actLogReset:
		if mode, hash, ok := strings.Cut(arg, ":"); ok {
			s.confirmReset(hash, vcs.ResetMode(mode), fx)
		}
	case actLogCompare:
		s.openCompare(arg, fx)
	case actLogFileDiff, actLogFileLocal:
		d := &s.gitLog.detail
		i, err := strconv.Atoi(arg)
		if err != nil || i < 0 || i >= len(d.files) {
			return
		}
		if act == actLogFileDiff {
			s.openLogFile(i, fx)
			return
		}
		d.sel = i
		s.openDiff(d.files[i].path, d.hash, false, fx)
	case actLogHistory:
		s.showFolderHistory(arg, fx)
	}
}

// copyHashKey copies the hash of the commit selected in a list of them.
var copyHashKey = flatte.KeyEvent{Rune: 'c', Mod: flatte.ModSuper | flatte.ModAlt | flatte.ModShift}

func isCopyHash(k flatte.KeyEvent) bool {
	return primary(k) && k.Mod.Contains(flatte.ModAlt) && k.Mod.Contains(flatte.ModShift) && (k.Rune == 'c' || k.Rune == 'C')
}

// askName asks for a branch's or tag's name at hash, a commit or a full
// ref (askBranchRename: the branch to rename).
func (s *State) askName(ask promptAsk, hash string) {
	if !s.branchAvailable() {
		return
	}
	s.closeOverlay()
	s.prompt = prompt{open: true, ask: ask, commit: hash}
}

// commitPromptHint says where the branch or tag the prompt names goes.
func (s *State) commitPromptHint() string {
	what := "Creates and checks out a branch at "
	if s.prompt.ask == askTag {
		what = "Tags "
	}
	if name := shortRef(s.prompt.commit); name != s.prompt.commit {
		return what + name
	}
	c, ok := s.logCommit(s.prompt.commit)
	if !ok {
		return what + (vcs.CommitInfo{Hash: s.prompt.commit}).Short()
	}
	return what + c.Short() + " " + c.Summary
}

// nameAtCommit creates the branch (checking it out, as New Branch does
// in the branches) or the tag the prompt named.
func (s *State) nameAtCommit(ask promptAsk, hash, name string, fx flatte.Effects[State]) {
	if name == "" {
		s.notice = "Enter a name"
		return
	}
	if ask == askBranch {
		s.requestBranchCheckout(branchAction{kind: actBranchNew, name: name, start: hash}, fx)
		return
	}
	s.branchWrite("Tagging…", func(ctx context.Context, dir string) error { return vcs.CreateTag(ctx, dir, name, hash) }, nil, false, fx)
}

// confirmReset asks before moving the current branch to hash, saying
// what the mode keeps and what it loses: the commits the branch leaves
// behind, and for Hard the uncommitted changes to tracked files.
func (s *State) confirmReset(hash string, mode vcs.ResetMode, fx flatte.Effects[State]) {
	if !s.branchAvailable() {
		return
	}
	if (mode == vcs.ResetHard || mode == vcs.ResetKeep) && !s.branchBuffersSaved("resetting") {
		return
	}
	dir, branch := s.branches.info.Top, s.branches.info.Branch
	type lost struct {
		commits int
		changed []string
	}
	busy := s.startBranchBusy("Checking changes…")
	flatte.Go(fx, "log.reset-check",
		func(ctx context.Context) (lost, error) {
			n, err := vcs.CommitsBetween(ctx, dir, hash, "HEAD")
			if err != nil {
				return lost{}, err
			}
			var changed []string
			if mode == vcs.ResetHard {
				changed, err = vcs.TrackedChanges(ctx, dir)
			}
			return lost{n, changed}, err
		},
		func(s *State, l lost, err error) {
			if !s.finishBranchBusy(busy, dir) || s.branches.info.Branch != branch {
				return
			}
			if err != nil {
				s.branches.err = err.Error()
				return
			}
			title, message := resetWording(branch, s.commitLabel(hash), mode, l.commits, l.changed)
			s.branchConfirm(fx, "log.reset", flatte.AlertDialog{Title: title, Message: message, Buttons: []string{"Reset", "Cancel"}}, func(s *State) {
				if s.branches.info.Branch != branch {
					return
				}
				s.branchWrite("Resetting…", func(ctx context.Context, dir string) error { return vcs.Reset(ctx, dir, hash, mode) }, nil, true, fx)
			})
		})
}

// commitLabel is a commit as a dialog names it: its short hash and
// subject.
func (s *State) commitLabel(hash string) string {
	if c, ok := s.logCommit(hash); ok {
		return c.Short() + " “" + c.Summary + "”"
	}
	return (vcs.CommitInfo{Hash: hash}).Short()
}

// resetWording is Reset's confirmation: where the branch goes, and what
// the mode does with the commits it leaves (n) and the changes not yet
// committed (changed: the tracked files Hard loses).
func resetWording(branch, target string, mode vcs.ResetMode, n int, changed []string) (title, message string) {
	if branch == "" || strings.HasPrefix(branch, "detached") {
		branch = "HEAD"
	}
	title = "Reset " + branch + " to " + target + "?"
	commits := strconv.Itoa(n) + " " + pluralWord(n, "commit", "commits")
	leaves := branch + " leaves " + commits + " behind."
	if n == 0 {
		leaves = branch + " leaves no commit behind."
	}
	switch mode {
	case vcs.ResetSoft:
		message = "Soft: " + leaves + " Their changes stay in your files and are staged. Nothing is lost."
	case vcs.ResetMixed:
		message = "Mixed: " + leaves + " Their changes stay in your files, unstaged. Nothing is lost."
	case vcs.ResetHard:
		message = "Hard: " + leaves + " Their changes are lost, and so is every uncommitted change to tracked files."
		if len(changed) > 0 {
			message += "\n\nUncommitted changes that are lost"
			const shown = 8
			for _, p := range changed[:min(len(changed), shown)] {
				message += "\n" + strconv.Quote(p)
			}
			if len(changed) > shown {
				message += "\n… and " + strconv.Itoa(len(changed)-shown) + " more"
			}
		}
	case vcs.ResetKeep:
		message = "Keep: " + leaves + " Their changes are lost; your uncommitted changes are kept. Git refuses if a file has both."
	}
	if n > 0 && (mode == vcs.ResetHard || mode == vcs.ResetKeep) {
		message += "\n\nThe commits themselves stay in the reflog for a while."
	}
	return title, message
}
