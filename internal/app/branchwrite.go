package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/vcs"
)

// gitBusy reports a git write under way, from the Commit pane or the
// branches: git takes one at a time, so neither starts another.
func (s *State) gitBusy() bool {
	return s.commit.busy != "" || s.branchWriteActive
}

func (s *State) branchAvailable() bool {
	b := &s.branches
	return !s.gitBusy() && b.busy == nil && b.confirming == nil && !b.saving && b.info.Top != ""
}

func (s *State) startBranchBusy(label string) *string {
	s.branches.busy, s.branches.err = &label, ""
	return &label
}

func (s *State) finishBranchBusy(label *string, dir string) bool {
	if s.branches.busy != label {
		return false
	}
	s.branches.busy = nil
	return s.branches.info.Top == dir
}

func (s *State) branchConfirm(fx flatte.Effects[State], name string, dialog flatte.AlertDialog, confirm func(*State)) {
	s.branchChoose(fx, name, dialog, confirm)
}

// branchChoose asks dialog and runs the action of the button chosen (by
// its place; a button with no action, or past them, does nothing).
func (s *State) branchChoose(fx flatte.Effects[State], name string, dialog flatte.AlertDialog, actions ...func(*State)) {
	dir := s.branches.info.Top
	s.branches.confirming = &dialog
	s.alert(fx, name, dialog, func(s *State, button int, err error) {
		if s.branches.confirming != &dialog {
			return
		}
		s.branches.confirming = nil
		if s.branches.info.Top != dir {
			return
		}
		if err != nil {
			s.branches.err = err.Error()
		} else if button >= 0 && button < len(actions) && actions[button] != nil {
			actions[button](s)
		}
	})
}

func (s *State) requestBranchCheckout(a branchAction, fx flatte.Effects[State]) {
	if !s.branchAvailable() {
		return
	}
	if a.kind == actBranchCheckout && !a.remote && a.name == s.branches.info.Branch {
		return
	}
	if a.kind == actBranchCheckout && !a.remote && s.elsewhere(a.name, fx) {
		return
	}
	if len(s.branchDirtyBuffers()) > 0 {
		s.askSaveAndSwitch(a, fx)
		return
	}
	s.branchWriteAction(a, fx)
}

// askSaveAndSwitch asks to save the open files before the checkout, and in
// the same dialog to stash what would then be in its way.
func (s *State) askSaveAndSwitch(a branchAction, fx flatte.Effects[State]) {
	dir := s.branches.info.Top
	var edited []string
	for _, f := range s.branchDirtyBuffers() {
		if rel, ok := within(realPath(dir), realPath(onDisk(s.root, f.path))); ok {
			edited = append(edited, filepath.ToSlash(rel))
		}
	}
	busy := s.startBranchBusy("Checking out…")
	flatte.Go(fx, "branches.checkout-check",
		func(ctx context.Context) ([]string, error) { return vcs.InTheWay(ctx, dir, a.target(), edited) },
		func(s *State, files []string, err error) {
			if !s.finishBranchBusy(busy, dir) {
				return
			}
			// Without a forecast git still says so when it is tried.
			dialog := flatte.AlertDialog{Title: "Save changes before switching?", Buttons: []string{"Save All and Switch", "Cancel"}}
			if a.stash = err == nil && len(files) > 0; a.stash {
				dialog = stashDialog(files, "Switch")
				dialog.Message += " Unsaved files are saved first."
			}
			s.branchConfirm(fx, "branches.save", dialog, func(s *State) {
				a.top = s.branches.info.Top
				s.branches.saving, s.branches.pending = true, &a
				for _, f := range s.branchDirtyBuffers() {
					s.saveFile(f, fx)
				}
				s.continueBranchAfterSave(fx)
			})
		})
}

// target is what a checkout goes to, as git is given it.
func (a branchAction) target() string {
	switch {
	case a.kind == actLogCheckout:
		return a.start
	case a.kind == actBranchNew && a.start == "":
		return "HEAD"
	case a.kind == actBranchNew:
		return a.start
	case a.remote:
		return refsRemote + a.name
	}
	return refsLocal + a.name
}

// stashDialog asks to stash the changes git will not do verb over, and to
// bring them back after it.
func stashDialog(files []string, verb string) flatte.AlertDialog {
	const shown = 3
	list := strings.Join(files[:min(len(files), shown)], "\n")
	if more := len(files) - shown; more > 0 {
		list += "\nand " + strconv.Itoa(more) + " more"
	}
	return flatte.AlertDialog{
		Title:   strconv.Itoa(len(files)) + " changed " + pluralWord(len(files), "file is", "files are") + " in the way",
		Message: list + "\n\nYour changes are stashed, then brought back.",
		Buttons: []string{"Stash and " + verb, "Cancel"},
	}
}

// writeVerbs are the git writes that uncommitted changes can be in the way
// of, by what branchWrite says while they run, as a button names them.
var writeVerbs = map[string]string{
	"Checking out…":   "Switch",
	"Pulling…":        "Pull",
	"Merging…":        "Merge",
	"Rebasing…":       "Rebase",
	"Cherry-picking…": "Cherry-Pick",
	"Reverting…":      "Revert",
}

// elsewhere reports a branch another working tree has checked out, which
// git refuses to check out here too: it offers to open that one instead.
func (s *State) elsewhere(name string, fx flatte.Effects[State]) bool {
	i := slices.IndexFunc(s.branches.info.Worktrees, func(w vcs.Worktree) bool { return w.Branch == name })
	if i < 0 {
		return false
	}
	w := s.branches.info.Worktrees[i]
	if w.Gone {
		s.branches.err = name + " is still checked out in " + s.tildePath(w.Top) + ", which no longer exists: run git worktree prune, then check it out"
		return true
	}
	s.branchConfirm(fx, "branches.worktree", flatte.AlertDialog{
		Title: name + " is checked out in another worktree", Message: s.tildePath(w.Top), Buttons: []string{"Open Worktree", "Cancel"},
	}, func(s *State) {
		s.closeBranches()
		s.requestSwitch(w.Top, nil, fx)
	})
	return true
}

func (s *State) branchDirtyBuffers() []*openFile {
	top := s.branches.info.Top
	if top == "" {
		return nil
	}
	var out []*openFile
	for _, f := range s.dirtyFiles() {
		path := onDisk(s.root, f.path)
		if inTree(path, top) {
			out = append(out, f)
		}
	}
	return out
}

func (s *State) continueBranchAfterSave(fx flatte.Effects[State]) {
	if !s.branches.saving || s.branches.pending == nil {
		return
	}
	if s.branches.pending.top != s.branches.info.Top {
		s.branches.saving, s.branches.pending = false, nil
		return
	}
	dirty := s.branchDirtyBuffers()
	for _, f := range dirty {
		if f.saveErr != nil {
			s.branches.saving, s.branches.pending = false, nil
			s.branches.err = "Could not save " + baseName(f.path) + ": " + f.saveErr.Error()
			return
		}
	}
	for _, f := range dirty {
		if f.saveOut() {
			return
		}
		if f.doc.Dirty() {
			s.saveFile(f, fx)
			return
		}
	}
	a := *s.branches.pending
	s.branches.saving, s.branches.pending = false, nil
	s.branchWriteAction(a, fx)
}

func (s *State) branchWriteAction(a branchAction, fx flatte.Effects[State]) {
	s.branchWriteOver(a.stash, "Checking out…", func(ctx context.Context, dir string) error {
		if a.kind == actLogCheckout { // a commit, from the log
			return vcs.CheckoutRevision(ctx, dir, a.start)
		}
		if a.kind == actBranchNew {
			return vcs.CreateBranch(ctx, dir, a.name, a.start)
		}
		if a.remote {
			return vcs.CheckoutRemote(ctx, dir, a.name)
		}
		return vcs.Checkout(ctx, dir, a.name)
	}, func(err error, _ flatte.Effects[State]) {
		if err == nil { // the branch is chosen: the popover has done its work
			s.closeBranches()
		}
	}, true, fx)
}

func (s *State) branchRename(old, name string, fx flatte.Effects[State]) {
	s.gitLog.renamed = [2]string{old, name} // the log goes on showing it
	s.branchWrite("Renaming…", func(ctx context.Context, dir string) error { return vcs.RenameBranch(ctx, dir, old, name) }, nil, false, fx)
}

func (s *State) branchDelete(name string, force bool, fx flatte.Effects[State]) {
	s.branchWrite("Deleting…", func(ctx context.Context, dir string) error { return vcs.DeleteBranch(ctx, dir, name, force) }, func(err error, fx flatte.Effects[State]) {
		var notMerged *vcs.NotMergedError
		if !force && errors.As(err, &notMerged) {
			s.branchConfirm(fx, "branches.delete", flatte.AlertDialog{Title: "Branch is not merged", Message: notMerged.Error(), Buttons: []string{"Force Delete", "Cancel"}}, func(s *State) {
				s.branchDelete(name, true, fx)
			})
		}
	}, false, fx)
}

// branchPush pushes the current branch.
func (s *State) branchPush(fx flatte.Effects[State]) {
	if !s.branchAvailable() {
		return
	}
	if branch := s.branches.info.Branch; branch != "" && !s.branches.info.Detached {
		s.pushBranch(branch, fx)
		return
	}
	s.branches.err = "Check out a local branch before pushing"
}

// pushBranch pushes a local branch to its upstream, asking first when it
// has none yet.
func (s *State) pushBranch(branch string, fx flatte.Effects[State]) {
	if !s.branchAvailable() {
		return
	}
	dir := s.branches.info.Top
	busy := s.startBranchBusy("Preparing push…")
	flatte.Go(fx, "branches.push-target",
		func(ctx context.Context) (t pushTarget, err error) {
			t.remote, t.branch, t.setUpstream, err = vcs.PushTarget(ctx, dir, branch)
			if err != nil || !t.setUpstream {
				return t, err
			}
			t.out, err = vcs.ToPush(ctx, dir, branch, t.remote, t.branch)
			return t, err
		},
		func(s *State, t pushTarget, err error) {
			if !s.finishBranchBusy(busy, dir) {
				return
			}
			if err != nil {
				s.branches.err = err.Error()
				return
			}
			push := func(s *State) {
				s.gitPush(branch, t.remote, t.branch, t.setUpstream, fx)
			}
			if !t.setUpstream {
				push(s)
				return
			}
			s.branchConfirm(fx, "branches.push-confirm", firstPush(branch, t), push)
		})
}

// pushTarget is where a push goes and, for a branch's first, what goes.
type pushTarget struct {
	remote, branch string
	setUpstream    bool
	out            vcs.Outgoing
}

// firstPush asks before a branch with no upstream is pushed, naming what
// goes out.
func firstPush(branch string, t pushTarget) flatte.AlertDialog {
	what, to := branch, t.remote+"/"+t.branch
	if t.out.Total > 0 {
		what = commitCount(t.out.Total)
	}
	if t.out.New {
		to += " (new)"
	}
	list := strings.Join(t.out.Subjects, "\n")
	if more := t.out.Total - len(t.out.Subjects); more > 0 {
		list += "\n… and " + strconv.Itoa(more) + " more"
	}
	return flatte.AlertDialog{Title: "Push " + what + " to " + to + "?", Message: list, Buttons: []string{"Push", "Cancel"}}
}

// gitPush pushes branch and says what went; one refused for what the remote
// has offers to bring that in.
func (s *State) gitPush(branch, remote, target string, setUpstream bool, fx flatte.Effects[State]) {
	var sent vcs.Pushed
	upstream := remote + "/" + target
	s.branchWrite("Pushing…", func(ctx context.Context, dir string) (err error) {
		sent, err = vcs.Push(ctx, dir, remote, branch, target, setUpstream)
		return err
	}, func(err error, fx flatte.Effects[State]) {
		var rejected *vcs.RejectedError
		switch {
		case errors.As(err, &rejected):
			s.pushRejected(branch, rejected, fx)
		case err != nil:
		case sent.Commits > 0:
			s.notice = "Pushed " + commitCount(sent.Commits) + " to " + upstream
		case sent.New:
			s.notice = "Pushed " + branch + " to " + upstream
		default:
			s.notice = "Already up to date"
		}
	}, false, fx)
}

// pushRejected asks to bring in what a refused push lacks: by a pull of the
// checked out branch, else by checking branch out first.
func (s *State) pushRejected(branch string, rejected *vcs.RejectedError, fx flatte.Effects[State]) {
	alert := flatte.AlertDialog{
		Title:   vcs.RejectedPrefix,
		Message: rejected.Upstream + " has commits you do not have.",
		Buttons: []string{"Pull", "Cancel"},
	}
	then := func(s *State) { s.gitPull(fx) }
	if branch != s.branches.info.Branch {
		alert.Message += " Check out " + branch + " to pull them."
		alert.Buttons[0] = "Check Out"
		then = func(s *State) { s.requestBranchCheckout(branchAction{kind: actBranchCheckout, name: branch}, fx) }
	}
	s.branchConfirm(fx, "branches.rejected", alert, then)
}

// gitPull pulls the current branch and says what came.
func (s *State) gitPull(fx flatte.Effects[State]) {
	var got vcs.Pulled
	s.branchWrite("Pulling…", func(ctx context.Context, dir string) (err error) {
		got, err = vcs.Pull(ctx, dir)
		return err
	}, func(err error, _ flatte.Effects[State]) {
		switch {
		case err != nil:
		case got.Commits == 0:
			s.notice = "Already up to date"
		default:
			s.notice = "Pulled " + commitCount(got.Commits) + " from " + got.From
		}
	}, true, fx)
}

// gitUpdate moves a branch that is not checked out forward to its upstream.
func (s *State) gitUpdate(branch string, fx flatte.Effects[State]) {
	var brought int
	s.branchWrite("Updating…", func(ctx context.Context, dir string) (err error) {
		brought, err = vcs.Update(ctx, dir, branch)
		return err
	}, func(err error, _ flatte.Effects[State]) {
		switch {
		case err != nil:
		case brought == 0:
			s.notice = branch + " is already up to date"
		default:
			s.notice = "Updated " + branch + ": " + strconv.Itoa(brought) + " new " + pluralWord(brought, "commit", "commits")
		}
	}, false, fx)
}

// gitFetch fetches from the remotes and says what is new.
func (s *State) gitFetch(fx flatte.Effects[State]) {
	var got vcs.Fetched
	s.branchWrite("Fetching…", func(ctx context.Context, dir string) (err error) {
		got, err = vcs.Fetch(ctx, dir)
		return err
	}, func(err error, _ flatte.Effects[State]) {
		if err == nil {
			s.notice = fetchedSays(got)
		}
	}, false, fx)
}

func fetchedSays(got vcs.Fetched) string {
	if got.Branch == "" {
		if got.Others == 0 {
			return "Already up to date"
		}
		return "Fetched: " + strconv.Itoa(got.Others) + " " + pluralWord(got.Others, "branch", "branches") + " changed"
	}
	said := "Fetched: " + got.Branch + " moved" // to no commit it had not: rewound
	switch {
	case got.New:
		said = "Fetched: new branch " + got.Branch
	case got.Commits > 0:
		said = "Fetched: " + strconv.Itoa(got.Commits) + " new " + pluralWord(got.Commits, "commit", "commits") + " on " + got.Branch
	}
	if got.Others > 0 {
		said += ", " + strconv.Itoa(got.Others) + " other " + pluralWord(got.Others, "branch", "branches") + " changed"
	}
	return said
}

// commitCount is "1 commit" or "n commits".
func commitCount(n int) string { return strconv.Itoa(n) + " " + pluralWord(n, "commit", "commits") }

// branchWrite runs a git write off the loop, one at a time; done hears how
// it ended (not of a conflict, or of changes in its way, which are asked
// about here).
func (s *State) branchWrite(label string, work func(context.Context, string) error, done func(error, flatte.Effects[State]), refresh bool, fx flatte.Effects[State]) {
	s.branchWriteOver(false, label, work, done, refresh, fx)
}

// branchWriteOver is branchWrite; with stash, changes in its way are stashed
// and brought back without asking again.
func (s *State) branchWriteOver(stash bool, label string, work func(context.Context, string) error, done func(error, flatte.Effects[State]), refresh bool, fx flatte.Effects[State]) {
	if !s.branchAvailable() {
		return
	}
	dir, verb := s.branches.info.Top, writeVerbs[label]
	busy := s.startBranchBusy(label)
	s.branchWriteActive = true
	flatte.Go(fx, "branches.write",
		func(ctx context.Context) (struct{}, error) {
			if stash {
				return struct{}{}, vcs.OverStash(ctx, dir, "Before "+strings.TrimSuffix(strings.ToLower(label), "…"), func(ctx context.Context) error { return work(ctx, dir) })
			}
			return struct{}{}, work(ctx, dir)
		},
		func(s *State, _ struct{}, err error) {
			s.branchWriteActive = false
			defer s.writeEnded(err, fx)
			if !s.finishBranchBusy(busy, dir) {
				return
			}
			var refused *vcs.InTheWayError
			if !stash && verb != "" && errors.As(err, &refused) {
				s.branchConfirm(fx, "branches.stash", stashDialog(refused.Files, verb), func(s *State) {
					s.branchWriteOver(true, label, work, done, refresh, fx)
				})
				return
			}
			s.readOpenGitLog(fx) // its refs and commits may have moved
			var kept *vcs.StashKeptError
			errors.As(err, &kept)
			if err != nil {
				s.branches.err = err.Error()
			}
			if err != nil && (kept == nil || !kept.Done) {
				s.loadBranches(fx)
				var conflict *vcs.ConflictError
				if errors.As(err, &conflict) {
					s.refreshAfterBranchChange(fx)
					s.refreshBranchPlaces(fx)
					s.branchConflict(conflict, kept != nil, fx)
				} else if done != nil {
					done(err, fx)
				}
				return
			}
			if done != nil {
				done(nil, fx)
			}
			if refresh {
				s.refreshAfterBranchChange(fx)
			} else {
				s.loadBranches(fx)
			}
			s.refreshBranchPlaces(fx)
			if conflict := (*vcs.ConflictError)(nil); errors.As(err, &conflict) { // the changes brought back
				s.resolveConflicts(fx)
			}
		})
}

// branchConflict asks what to do about a write that stopped with conflicts;
// stashed says that changes were put out of its way.
func (s *State) branchConflict(conflict *vcs.ConflictError, stashed bool, fx flatte.Effects[State]) {
	message := abortWarning
	if stashed {
		message += "\n\nYour changes are in the stash."
	}
	op := vcs.OperationState(conflict.Operation)
	name := operationName(op)
	s.branchChoose(fx, "branches.conflict", flatte.AlertDialog{
		Title: conflict.Error(), Message: message, Buttons: []string{"Abort " + name, "Resolve Conflicts"},
	}, func(s *State) { s.branchAbort(op, fx) }, func(s *State) { s.resolveConflicts(fx) })
}

const abortWarning = "Aborting discards staged and unstaged conflict resolutions."

func (s *State) confirmBranchAbort(fx flatte.Effects[State]) {
	dir, op := s.branches.info.Top, s.branches.info.Operation
	if !s.branchAvailable() || op == "" || !s.branchAbortReady() {
		return
	}
	label := "Abort " + operationName(op)
	busy := s.startBranchBusy("Checking changes…")
	flatte.Go(fx, "branches.abort-check",
		func(ctx context.Context) ([]string, error) { return vcs.TrackedChanges(ctx, dir) },
		func(s *State, paths []string, err error) {
			if !s.finishBranchBusy(busy, dir) || s.branches.info.Operation != op {
				return
			}
			if err != nil {
				s.branches.err = err.Error()
				return
			}
			message := abortWarning
			if len(paths) > 0 {
				message += "\n\nTracked files with changes"
				const shown = 8
				for _, path := range paths[:min(len(paths), shown)] {
					message += "\n" + strconv.Quote(path)
				}
				if len(paths) > shown {
					message += fmt.Sprintf("\n… and %d more", len(paths)-shown)
				}
			}
			s.branchConfirm(fx, "branches.abort", flatte.AlertDialog{Title: label + "?", Message: message, Buttons: []string{label, "Cancel"}}, func(s *State) {
				if s.branches.info.Operation == op {
					s.branchAbort(op, fx)
				}
			})
		})
}

func (s *State) branchAbortReady() bool { return s.branchBuffersSaved("aborting") }

// branchBuffersSaved reports no open file in the repository with unsaved
// changes; otherwise it says to save them before doing what it names.
func (s *State) branchBuffersSaved(before string) bool {
	if len(s.branchDirtyBuffers()) > 0 {
		s.branches.err = "Save open changes in this repository before " + before + "."
		return false
	}
	return true
}

// operationName is an operation under way (BranchState.Operation) as a
// button names it: "Merge" for "merging".
func operationName(state string) string {
	verb := vcs.OperationVerb(state)
	if verb == "" {
		return ""
	}
	return strings.ToUpper(verb[:1]) + verb[1:]
}

func (s *State) branchAbort(op string, fx flatte.Effects[State]) {
	if s.branchAbortReady() {
		s.branchWrite("Aborting…", func(ctx context.Context, dir string) error { return vcs.Abort(ctx, dir, op) }, nil, true, fx)
	}
}

func (s *State) confirmBranchRebase(ref string, fx flatte.Effects[State]) {
	if !s.branchAvailable() {
		return
	}
	current := s.branches.info.Branch
	target := shortRef(ref)
	s.branchConfirm(fx, "branches.rebase", flatte.AlertDialog{
		Title:   "Rebase " + current + " onto " + target + "?",
		Message: "Rebasing can rewrite the current branch’s commit history.",
		Buttons: []string{"Rebase", "Cancel"},
	}, func(s *State) {
		if s.branches.info.Branch != current {
			return
		}
		s.branchWrite("Rebasing…", func(ctx context.Context, dir string) error { return vcs.Rebase(ctx, dir, ref) }, nil, true, fx)
	})
}

func (s *State) refreshAfterBranchChange(fx flatte.Effects[State]) {
	s.loadBranches(fx)
	s.scan(fx)
	var files []*openFile
	for _, f := range s.files {
		files = append(files, f)
	}
	s.checkDiskAfterBranch(files, fx)
	s.reblame(s.branches.info.Top, fx)
	for _, dv := range s.diffs {
		if !dv.loading {
			s.loadDiff(dv.path, dv.rev, fx)
		}
	}
	s.refreshDiffs(fx)
	s.refreshChanges(s.branches.info.Top, fx)
	for _, f := range s.folders {
		if inTree(f.path, s.branches.info.Top) || inTree(s.branches.info.Top, f.path) {
			s.scanFolder(f, fx)
		}
	}
}

func (s *State) refreshBranchPlaces(fx flatte.Effects[State]) {
	for _, sess := range s.agents.sessions {
		refresh := inTree(sess.Cwd, s.branches.info.Top)
		if !refresh {
			for _, p := range sess.Places {
				if inTree(p.Top, s.branches.info.Top) {
					refresh = true
					break
				}
			}
		}
		if refresh {
			s.locate(sess, fx)
		}
	}
}
