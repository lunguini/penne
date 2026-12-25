package vcs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Reads give up after readTimeout and network commands after
// networkTimeout. Local writes are never cut short: a checkout stopped
// halfway leaves half of two branches.
const (
	readTimeout    = 20 * time.Second
	networkTimeout = 5 * time.Minute
)

// Branch is a local or remote branch reference.
type Branch struct {
	Name     string
	Upstream string
	Ahead    int
	Behind   int
	When     time.Time
	Recent   int // checkout recency from HEAD's reflog; lower is newer
	Current  bool
	Commit   string // the commit it points at
	// Tracked is the commit Upstream points at. Ahead and Behind are known
	// once Counted (TrackBranches); Gone, there is nothing to count: the
	// upstream it is set to no longer exists.
	Tracked       string
	Counted, Gone bool
	// Unpushed is a local branch no remote has had: it has no upstream and
	// no remote a branch of its name. Counted, Ahead is how many of its
	// commits are on no remote at all.
	Unpushed bool
	// Worktree is the other working tree that has it checked out ("" none).
	Worktree string
}

// BranchState is the branch list and the inexpensive state shown in the title.
type BranchState struct {
	Top       string
	GitDir    string
	Branch    string
	Head      string // a detached HEAD's short commit
	Commit    string // the commit checked out ("" before the first)
	Operation string
	Detached  bool
	Local     []Branch
	Remote    []Branch // the ones no local branch tracks
	Followed  []Branch // the remote branches a local one tracks
	Tags      []Tag    // newest first
	Remotes   []string
	// Rebasing is the branch a rebase under way will move ("" none, or not
	// known): HEAD is detached meanwhile.
	Rebasing string
	// Worktrees are the repository's other working trees.
	Worktrees []Worktree
	// Trunk is the repository's main branch: its local ref when there is
	// one, then its remote's (empty: not known). See trunkRefs.
	Trunk []string
	// Stamp changes when a ref, the branches' configuration or another
	// working tree's HEAD does.
	Stamp   string
	headLog string // a mark of HEAD's reflog: the order branches were checked out in
}

// ConflictError reports a merge or rebase that stopped with conflicts.
type ConflictError struct {
	Operation string
	Count     int
	Err       error
}

func (e *ConflictError) Error() string {
	name := strings.ToUpper(e.Operation[:1]) + e.Operation[1:]
	if e.Count == 1 {
		return name + " stopped: 1 conflict"
	}
	return fmt.Sprintf("%s stopped: %d conflicts", name, e.Count)
}

func (e *ConflictError) Unwrap() error { return e.Err }

// NotMergedError reports a branch deletion refused by git because it is not merged.
type NotMergedError struct{ Err error }

func (e *NotMergedError) Error() string { return e.Err.Error() }
func (e *NotMergedError) Unwrap() error { return e.Err }

// ListBranches lists the branches, tags and other working trees of dir's
// repository. How far each branch is ahead of and behind its upstream takes
// a walk of the history for each: TrackBranches counts those apart.
func ListBranches(ctx context.Context, dir string) (BranchState, error) {
	state, err := Head(ctx, dir)
	if err != nil {
		return BranchState{}, err
	}
	top := state.Top
	if state.Worktrees, err = worktrees(ctx, top, state.GitDir); err != nil {
		return BranchState{}, err
	}
	var first string // the branch git starts repositories with
	if state.Remotes, first, err = remotesAndFirst(ctx, top); err != nil {
		return BranchState{}, err
	}
	out, err := branchGit(ctx, top, "for-each-ref", "--format="+refFormat, "refs/heads", "refs/remotes", "refs/tags")
	if err != nil {
		return BranchState{}, err
	}
	readRefs(&state, string(out), branchCheckoutOrder(ctx, top, state.GitDir))
	state.Trunk = trunkRefs(state, first, string(out))
	sortBranches(state.Local)
	sortBranches(state.Remote)
	sortBranches(state.Followed)
	return state, nil
}

// trackCounts reads git's "ahead 1, behind 2".
func trackCounts(track string) (ahead, behind int) {
	for _, part := range strings.Split(track, ", ") {
		if n, ok := strings.CutPrefix(part, "ahead "); ok {
			ahead, _ = strconv.Atoi(n)
		}
		if n, ok := strings.CutPrefix(part, "behind "); ok {
			behind, _ = strconv.Atoi(n)
		}
	}
	return ahead, behind
}

// Head reads the checked-out branch and in-progress merge/rebase markers.
func Head(ctx context.Context, dir string) (BranchState, error) {
	w, err := workTreeOf(ctx, dir)
	if err != nil {
		return BranchState{}, err
	}
	return pollBranchHead(ctx, w.top, w.gitDir)
}

// PollHead is Head from a known Git directory's files alone, cheap enough to
// repeat (git is run only for a repository that keeps its refs otherwise).
func PollHead(ctx context.Context, top, gitDir string) (BranchState, error) {
	return pollBranchHead(ctx, top, gitDir)
}

func pollBranchHead(ctx context.Context, top, gitDir string) (BranchState, error) {
	if err := ctx.Err(); err != nil {
		return BranchState{}, err
	}
	headFile, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return BranchState{}, err
	}
	ref := strings.TrimSpace(string(headFile))
	state := BranchState{Top: top, GitDir: gitDir}
	if strings.HasPrefix(ref, "ref: refs/heads/") {
		state.Branch = strings.TrimPrefix(ref, "ref: refs/heads/")
	} else {
		state.Detached = true
	}
	switch {
	case state.Branch == ".invalid": // reftable: HEAD is not in the file
		state.Branch = ""
		if out, err := branchGit(ctx, top, "symbolic-ref", "--quiet", "HEAD"); err == nil {
			state.Branch = strings.TrimPrefix(strings.TrimSpace(string(out)), "refs/heads/")
		} else if out, err := branchGit(ctx, top, "rev-parse", "HEAD"); err == nil {
			state.Detached, ref = true, strings.TrimSpace(string(out))
		} else {
			return BranchState{}, err
		}
		if out, err := branchGit(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
			state.Commit = strings.TrimSpace(string(out))
		}
	case state.Detached && len(ref) < 7:
		return BranchState{}, errors.New("unreadable HEAD")
	}
	switch {
	case state.Detached:
		state.Head, state.Commit = ref[:7], ref
		state.Branch = "detached " + state.Head
	case state.Commit == "":
		state.Commit = refCommit(gitDir, "refs/heads/"+state.Branch)
	}
	state.Operation = branchOperationAt(gitDir)
	if state.Detached && state.Operation == "rebasing" {
		state.Rebasing = rebasedBranch(gitDir)
	}
	state.Stamp = refsStamp(commonDir(gitDir))
	if fi, err := os.Stat(filepath.Join(gitDir, "logs", "HEAD")); err == nil {
		state.headLog = fmt.Sprint(fi.ModTime().UnixNano(), fi.Size())
	}
	return state, nil
}

// refCommit is the commit ref names, read from the repository's files (""
// when it is not there): its loose ref, else packed-refs. A linked
// worktree's refs are in the common Git directory.
func refCommit(gitDir, ref string) string {
	common := commonDir(gitDir)
	if b, err := os.ReadFile(filepath.Join(common, filepath.FromSlash(ref))); err == nil {
		return strings.TrimSpace(string(b))
	}
	packed, err := os.ReadFile(filepath.Join(common, "packed-refs"))
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(packed)) {
		if sum, name, ok := strings.Cut(strings.TrimSpace(line), " "); ok && name == ref {
			return sum
		}
	}
	return ""
}

// Checkout switches to an existing local branch.
func Checkout(ctx context.Context, dir, name string) error {
	if err := validateBranch(ctx, dir, name); err != nil {
		return err
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	_, err = branchGitWrite(ctx, top, "switch", "--no-guess", "--", name)
	return err
}

// CheckoutRemote creates and switches to a local branch tracking remoteName.
func CheckoutRemote(ctx context.Context, dir, remoteName string) error {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	remotes, err := branchGit(ctx, top, "remote")
	if err != nil {
		return err
	}
	var remote, branch string
	for _, name := range strings.Fields(string(remotes)) {
		if strings.HasPrefix(remoteName, name+"/") && len(name) > len(remote) {
			remote, branch = name, strings.TrimPrefix(remoteName, name+"/")
		}
	}
	if remote == "" || branch == "" {
		return errors.New("invalid remote branch")
	}
	if err := validateBranch(ctx, dir, branch); err != nil {
		return err
	}
	_, err = branchGitWrite(ctx, top, "switch", "--track", "--no-guess", "--create="+branch, "refs/remotes/"+remote+"/"+branch)
	return err
}

// CreateBranch creates and checks out name at start. start is HEAD, a
// full ref, a local branch's name or a commit's full hash.
func CreateBranch(ctx context.Context, dir, name, start string) error {
	if err := validateBranch(ctx, dir, name); err != nil {
		return err
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	if start == "" || start == "HEAD" {
		start = "HEAD"
	} else if !strings.HasPrefix(start, "refs/") && !fullHash(start) {
		start = "refs/heads/" + start
	}
	if strings.HasPrefix(start, "refs/heads/") || strings.HasPrefix(start, "refs/remotes/") {
		if _, err := branchGit(ctx, top, "check-ref-format", start); err != nil {
			return errors.New("invalid start branch")
		}
	}
	_, err = branchGitWrite(ctx, top, "switch", "--no-guess", "--create="+name, start)
	return err
}

// fullHash reports a commit's whole hash (SHA-1 or SHA-256).
func fullHash(s string) bool { return (len(s) == 40 || len(s) == 64) && isHex(s) }

// RenameBranch renames a local branch.
func RenameBranch(ctx context.Context, dir, old, name string) error {
	if err := validateBranch(ctx, dir, old); err != nil {
		return err
	}
	if err := validateBranch(ctx, dir, name); err != nil {
		return err
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	_, err = branchGitWrite(ctx, top, "branch", "-m", "--", old, name)
	return err
}

// DeleteBranch deletes a local branch. It never deletes the checked-out branch.
func DeleteBranch(ctx context.Context, dir, name string, force bool) error {
	if err := validateBranch(ctx, dir, name); err != nil {
		return err
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	current, _ := branchGit(ctx, top, "symbolic-ref", "--quiet", "HEAD")
	if strings.TrimSpace(string(current)) == "refs/heads/"+name {
		return errors.New("cannot delete the current branch")
	}
	flag := "-d"
	if force {
		flag = "-D"
	}
	_, err = branchGitWrite(ctx, top, "branch", flag, "--", name)
	if err != nil && !force && strings.Contains(strings.ToLower(err.Error()), "not fully merged") {
		return &NotMergedError{Err: err}
	}
	return err
}

// Merge merges name into the current branch.
func Merge(ctx context.Context, dir, name string) error {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	ref, err := branchInputRef(ctx, top, name)
	if err != nil {
		return err
	}
	args := []string{"merge", "--no-edit"}
	given := plainName(ctx, top, ref)
	if branch, ok := strings.CutPrefix(ref, "refs/heads/"); ok && given == ref {
		args = append(args, "-m", "Merge branch '"+branch+"'")
	}
	_, err = branchGitWrite(ctx, top, append(args, "--", given)...)
	return operationError(ctx, top, "merge", err)
}

// Rebase rebases the current branch onto name.
func Rebase(ctx context.Context, dir, name string) error {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	ref, err := branchInputRef(ctx, top, name)
	if err != nil {
		return err
	}
	_, err = branchGitWrite(ctx, top, "rebase", "--", plainName(ctx, top, ref))
	return operationError(ctx, top, "rebase", err)
}

// plainName is what to call ref when git is given it: its branch's name,
// which git then writes in messages and conflict markers, unless that name
// means something else here (a tag of it), when it is ref.
func plainName(ctx context.Context, top, ref string) string {
	name, ok := strings.CutPrefix(ref, "refs/heads/")
	if !ok {
		name, ok = strings.CutPrefix(ref, "refs/remotes/")
	}
	if !ok || strings.HasPrefix(name, "-") {
		return ref
	}
	full, err := branchGit(ctx, top, "rev-parse", "--symbolic-full-name", name)
	if err != nil || strings.TrimSpace(string(full)) != ref {
		return ref
	}
	return name
}

// Abort stops an operation under way: a merge, rebase, cherry-pick or
// revert (operation as BranchState.Operation names it).
func Abort(ctx context.Context, dir, operation string) error {
	verb := OperationVerb(operation)
	if verb == "" {
		return errors.New("no merge, rebase, cherry-pick or revert to abort")
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	// Git refuses over a file merely rewritten with what is staged, going by
	// its time, unless the index looks again first.
	_, _ = branchGitWrite(ctx, top, "update-index", "-q", "--refresh") // a hint; the abort reports failure
	_, err = branchGitWrite(ctx, top, verb, "--abort")
	return err
}

// Fetched is what a fetch brought to the remotes' branches here.
type Fetched struct {
	// Branch is the one to speak of: the current branch's upstream when it
	// moved, else the only one that did ("": neither).
	Branch  string
	New     bool // it was not here before
	Commits int  // the commits it has that it had not
	Others  int  // the further ones that moved or are new
}

// Fetch fetches all configured remotes without pruning their refs.
func Fetch(ctx context.Context, dir string) (Fetched, error) {
	var got Fetched
	top, err := branchTop(ctx, dir)
	if err != nil {
		return got, err
	}
	before, err := remoteTips(ctx, top)
	if err != nil {
		return got, err
	}
	if _, err = branchGitNetwork(ctx, top, "fetch", "--all"); err != nil {
		return got, err
	}
	after, err := remoteTips(ctx, top)
	if err != nil {
		return got, err
	}
	var moved []string
	for name, tip := range after {
		if before[name] != tip {
			moved = append(moved, name)
		}
	}
	upstream, _ := branchGit(ctx, top, "rev-parse", "--symbolic-full-name", "@{upstream}") // none: no upstream
	name := strings.TrimPrefix(strings.TrimSpace(string(upstream)), "refs/remotes/")
	switch {
	case slices.Contains(moved, name):
		got.Branch = name
	case len(moved) == 1:
		got.Branch = moved[0]
	default:
		got.Others = len(moved)
		return got, nil
	}
	got.Others = len(moved) - 1
	if old := before[got.Branch]; old != "" {
		got.Commits = countCommits(ctx, top, old+".."+after[got.Branch])
	} else {
		got.New = true
	}
	return got, nil
}

// remoteTips are the commits of the remotes' branches here, by short name.
func remoteTips(ctx context.Context, top string) (map[string]string, error) {
	out, err := branchGit(ctx, top, "for-each-ref", "--format=%(refname)%00%(objectname)%00%(symref)", "refs/remotes")
	if err != nil {
		return nil, err
	}
	tips := map[string]string{}
	for line := range strings.Lines(string(out)) {
		parts := strings.Split(strings.TrimSuffix(line, "\n"), "\x00")
		if len(parts) == 3 && parts[2] == "" {
			tips[strings.TrimPrefix(parts[0], "refs/remotes/")] = parts[1]
		}
	}
	return tips, nil
}

// countCommits is how many commits rev-list names with args (0 also when it
// cannot tell: the count only words what was done).
func countCommits(ctx context.Context, top string, args ...string) int {
	out, err := branchGit(ctx, top, append([]string{"rev-list", "--count"}, args...)...)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n
}

// Pulled is what a pull brought to the current branch.
type Pulled struct {
	From    string // its upstream, by short name
	Commits int    // the upstream's commits the branch did not have (0: up to date)
}

// Pull brings the current branch up to its upstream as the repository's
// git config says (pull.rebase, pull.ff, the branch's own rebase); with none
// set it merges, as git did before it asked. Conflicts stop it as a
// ConflictError.
func Pull(ctx context.Context, dir string) (Pulled, error) {
	var got Pulled
	top, err := branchTop(ctx, dir)
	if err != nil {
		return got, err
	}
	args := []string{"pull", "--no-edit"}
	config := func(key string) bool {
		out, _ := branchGit(ctx, top, "config", "--get", key) // unset: it fails
		return len(bytes.TrimSpace(out)) > 0
	}
	branch, _ := currentBranch(ctx, top) // detached: no branch's setting
	if !config("pull.rebase") && !config("pull.ff") && !config("branch."+branch+".rebase") {
		args = append(args, "--no-rebase")
	}
	before, _ := branchGit(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD") // none: no commit yet
	_, err = branchGitNetwork(ctx, top, args...)
	if err == nil {
		from, _ := branchGit(ctx, top, "rev-parse", "--abbrev-ref", "@{upstream}")
		got.From = strings.TrimSpace(string(from))
		if old := strings.TrimSpace(string(before)); old != "" {
			got.Commits = countCommits(ctx, top, old+"..@{upstream}")
		} else {
			got.Commits = countCommits(ctx, top, "HEAD")
		}
		return got, nil
	}
	gitDir, _ := branchGit(ctx, top, "rev-parse", "--absolute-git-dir")
	if branchOperationAt(strings.TrimSpace(string(gitDir))) == "rebasing" {
		return got, operationError(ctx, top, "rebase", err)
	}
	return got, operationError(ctx, top, "merge", err)
}

// ErrNoRemote is a repository with no remote to push to.
var ErrNoRemote = errors.New("This repository has no remote")

// PushTarget returns the remote and branch for a push. setUpstream is true
// when the current local branch has no upstream.
func PushTarget(ctx context.Context, dir, branch string) (remote, target string, setUpstream bool, err error) {
	state, err := ListBranches(ctx, dir)
	if err != nil {
		return "", "", false, err
	}
	var local *Branch
	for i := range state.Local {
		if state.Local[i].Name == branch {
			local = &state.Local[i]
			break
		}
	}
	if local == nil {
		return "", "", false, errors.New("local branch no longer exists")
	}
	if local.Upstream != "" {
		for _, r := range state.Remotes { // a remote's name may have a slash
			if t, ok := strings.CutPrefix(local.Upstream, r+"/"); ok && len(r) > len(remote) {
				remote, target = r, t
			}
		}
		if remote == "" || target == "" {
			return "", "", false, errors.New("invalid branch upstream")
		}
		return remote, target, false, nil
	}
	if len(state.Remotes) == 0 {
		return "", "", false, ErrNoRemote
	}
	remote = "origin"
	if len(state.Remotes) == 1 {
		remote = state.Remotes[0]
	}
	return remote, branch, true, nil
}

// RejectedError is a push refused because the remote's branch has commits
// the one pushed does not.
type RejectedError struct{ Upstream string } // the remote's branch: "origin/main"

// RejectedPrefix starts what a RejectedError says.
const RejectedPrefix = "Push rejected"

func (e *RejectedError) Error() string {
	return RejectedPrefix + ": " + e.Upstream + " has commits you do not have"
}

// Pushed is what a push sent.
type Pushed struct {
	New     bool // the remote had no such branch
	Commits int  // the commits it did not have (0 and not New: up to date)
}

// Outgoing is what pushing branch to remote's target would send.
type Outgoing struct {
	New      bool     // the remote has no such branch
	Total    int      // the commits it does not have
	Subjects []string // the newest of them
}

// outgoingShown is how many commits Outgoing names.
const outgoingShown = 8

// ToPush is what a push of branch to remote's target would send, going by
// what was last fetched.
func ToPush(ctx context.Context, dir, branch, remote, target string) (Outgoing, error) {
	var out Outgoing
	top, err := branchTop(ctx, dir)
	if err != nil {
		return out, err
	}
	ref, there := "refs/heads/"+branch, "refs/remotes/"+remote+"/"+target
	span := []string{there + ".." + ref}
	if _, err := branchGit(ctx, top, "rev-parse", "--verify", "--quiet", there); err != nil {
		out.New, span = true, []string{ref, "--not", "--remotes=" + remote}
	}
	out.Total = countCommits(ctx, top, span...)
	log, err := branchGit(ctx, top, append([]string{"log", "--format=%s", "-n", strconv.Itoa(outgoingShown)}, span...)...)
	if err != nil {
		return out, err
	}
	for line := range strings.Lines(string(log)) {
		out.Subjects = append(out.Subjects, strings.TrimSuffix(line, "\n"))
	}
	return out, nil
}

// Push pushes branch to remote, optionally setting its upstream. It never
// forces one.
func Push(ctx context.Context, dir, remote, branch, target string, setUpstream bool) (Pushed, error) {
	var got Pushed
	if err := validateBranch(ctx, dir, branch); err != nil {
		return got, err
	}
	if err := validateBranch(ctx, dir, target); err != nil {
		return got, err
	}
	if remote == "" || strings.ContainsAny(remote, "\x00\n\r") {
		return got, errors.New("invalid remote")
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return got, err
	}
	args := []string{"push", "--porcelain"}
	if setUpstream {
		args = append(args, "--set-upstream")
	}
	ref, to := "refs/heads/"+branch, "refs/heads/"+target
	args = append(args, "--", remote, ref+":"+to)
	// What a new branch brings is what the remote has on none of its own:
	// asked before the push gives it this one.
	unsent := countCommits(ctx, top, ref, "--not", "--remotes="+remote)
	out, err := branchGitNetwork(ctx, top, args...)
	// --porcelain's line for the ref: flag, from:to, summary.
	for line := range strings.Lines(string(out)) {
		parts := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(parts) != 3 || parts[1] != ref+":"+to {
			continue
		}
		switch flag, summary := parts[0], parts[2]; {
		case flag == "!" && (strings.HasPrefix(summary, "[rejected] (fetch first)") || strings.HasPrefix(summary, "[rejected] (non-fast-forward)")):
			return got, &RejectedError{Upstream: remote + "/" + target}
		case flag == "!":
			return got, errors.New(HideSecrets(strings.TrimSpace(summary)))
		case flag == "*":
			got.New, got.Commits = true, unsent
		case flag == " ":
			span, _, _ := strings.Cut(summary, " ")
			got.Commits = countCommits(ctx, top, span)
		}
	}
	return got, err
}

// DivergedError is a branch that cannot be moved forward to its upstream:
// each has commits the other does not.
type DivergedError struct{ Branch, Upstream string }

func (e *DivergedError) Error() string { return e.Branch + " and " + e.Upstream + " have diverged" }

// Update moves the local branch name, which no working tree has checked
// out, forward to what its upstream is on the remote now, and counts the
// commits that brought. It never moves one back: git fetch refuses that.
func Update(ctx context.Context, dir, name string) (int, error) {
	if err := validateBranch(ctx, dir, name); err != nil {
		return 0, err
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return 0, err
	}
	config := func(key string) string {
		out, _ := branchGit(ctx, top, "config", "--get", "branch."+name+"."+key) // unset: it fails
		return strings.TrimSpace(string(out))
	}
	remote, theirs := config("remote"), config("merge")
	if remote == "" || remote == "." || theirs == "" {
		return 0, errors.New(name + " has no upstream on a remote")
	}
	ref := "refs/heads/" + name
	was, err := branchGit(ctx, top, "rev-parse", "--verify", ref)
	if err != nil {
		return 0, err
	}
	old := strings.TrimSpace(string(was))
	if _, err := branchGitNetwork(ctx, top, "fetch", "--", remote, theirs+":"+ref); err != nil {
		if !strings.Contains(err.Error(), "(non-fast-forward)") {
			return 0, err
		}
		// Refused: the branch has what the remote's lacks. With nothing of
		// the remote's to bring, that is no more than not being pushed.
		if _, behind := branchGit(ctx, top, "merge-base", "--is-ancestor", "FETCH_HEAD", ref); behind == nil {
			return 0, nil
		}
		upstream := remote + "/" + strings.TrimPrefix(theirs, "refs/heads/")
		return 0, &DivergedError{Branch: name, Upstream: upstream}
	}
	return countCommits(ctx, top, old+".."+ref), nil
}

// WorkingTreeDirty reports staged, unstaged, and untracked changes.
func WorkingTreeDirty(ctx context.Context, dir string) (bool, error) {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return false, err
	}
	out, err := branchGit(ctx, top, "status", "--porcelain", "--untracked-files=normal")
	return len(bytes.TrimSpace(out)) > 0, err
}

// TrackedChanges lists paths with staged or unstaged changes.
func TrackedChanges(ctx context.Context, dir string) ([]string, error) {
	out, err := branchGit(ctx, dir, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=no")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, row := range bytes.Split(out, []byte{0}) {
		if len(row) > 3 {
			paths = append(paths, string(row[3:]))
		}
	}
	return paths, nil
}

func operationError(ctx context.Context, top, operation string, err error) error {
	if err == nil {
		return nil
	}
	gitDir, _ := branchGit(ctx, top, "rev-parse", "--absolute-git-dir")
	opNow := branchOperationAt(strings.TrimSpace(string(gitDir)))
	if opNow != "" && OperationVerb(opNow) == operation {
		count := conflictCount(ctx, top)
		if count > 0 {
			return &ConflictError{Operation: operation, Count: count, Err: err}
		}
	}
	return err
}

func conflictCount(ctx context.Context, top string) int {
	out, err := branchGit(ctx, top, "status", "--porcelain", "-z", "--untracked-files=no")
	if err != nil {
		return 0
	}
	count := 0
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) < 2 {
			continue
		}
		if bytes.IndexByte(rec[:2], 'U') >= 0 || bytes.Equal(rec[:2], []byte("AA")) || bytes.Equal(rec[:2], []byte("DD")) {
			count++
		}
	}
	return count
}

func branchOperationAt(gitDir string) string {
	for _, op := range operations {
		for _, name := range op.marks {
			if _, err := os.Stat(filepath.Join(gitDir, name)); err == nil {
				return op.state
			}
		}
	}
	return ""
}

// operations are the operations git can stop in the middle of: the state
// BranchState.Operation names, the git command, and the files in the git
// directory that mark one under way.
var operations = []struct {
	state, verb string
	marks       []string
}{
	{"merging", "merge", []string{"MERGE_HEAD"}},
	{"rebasing", "rebase", []string{"rebase-merge", "rebase-apply"}},
	{"cherry-picking", "cherry-pick", []string{"CHERRY_PICK_HEAD"}},
	{"reverting", "revert", []string{"REVERT_HEAD"}},
}

// OperationState is how BranchState.Operation names an operation under
// way by its git command: "merging" for "merge"; "" for none.
func OperationState(verb string) string {
	for _, op := range operations {
		if op.verb == verb {
			return op.state
		}
	}
	return ""
}

// OperationVerb is the git command of an operation under way (its
// BranchState.Operation): "merge" for "merging"; "" for none.
func OperationVerb(state string) string {
	for _, op := range operations {
		if op.state == state {
			return op.verb
		}
	}
	return ""
}

func branchTop(ctx context.Context, dir string) (string, error) { return Top(ctx, dir) }

func validateBranch(ctx context.Context, dir, name string) error {
	if name == "" || strings.ContainsAny(name, "\x00\n\r") {
		return errors.New("invalid branch name")
	}
	if _, err := branchGit(ctx, dir, "check-ref-format", "--branch", name); err != nil {
		return err
	}
	if _, err := branchGit(ctx, dir, "check-ref-format", "refs/heads/"+name); err != nil {
		return err
	}
	return nil
}

func branchInputRef(ctx context.Context, top, name string) (string, error) {
	if strings.HasPrefix(name, "refs/heads/") || strings.HasPrefix(name, "refs/remotes/") {
		if _, err := branchGit(ctx, top, "check-ref-format", name); err != nil {
			return "", err
		}
		return name, nil
	}
	if err := validateBranch(ctx, top, name); err != nil {
		return "", err
	}
	return "refs/heads/" + name, nil
}

func sortBranches(branches []Branch) {
	sort.SliceStable(branches, func(i, j int) bool {
		if branches[i].Current != branches[j].Current {
			return branches[i].Current
		}
		if branches[i].Recent != branches[j].Recent {
			if branches[i].Recent == 0 {
				return false
			}
			if branches[j].Recent == 0 {
				return true
			}
			return branches[i].Recent < branches[j].Recent
		}
		if !branches[i].When.Equal(branches[j].When) {
			return branches[i].When.After(branches[j].When)
		}
		return branches[i].Name < branches[j].Name
	})
}

// branchCheckoutOrder ranks the branches checked out in the tree at top by
// how lately they were, from HEAD's reflog: 1 the last.
func branchCheckoutOrder(ctx context.Context, top, gitDir string) map[string]int {
	var entries []string // newest first
	if log, err := os.ReadFile(filepath.Join(gitDir, "logs", "HEAD")); err == nil {
		for line := range strings.Lines(string(log)) {
			_, entry, _ := strings.Cut(strings.TrimSpace(line), "\t")
			entries = append(entries, entry)
		}
		slices.Reverse(entries)
	} else if out, err := branchGit(ctx, top, "reflog", "show", "--format=%gs", "HEAD"); err == nil { // kept another way
		entries = strings.Split(strings.TrimSpace(string(out)), "\n")
	}
	ranks := map[string]int{}
	next := 1
	for _, entry := range entries {
		move, ok := strings.CutPrefix(entry, "checkout: moving from ")
		if !ok {
			continue
		}
		_, branch, ok := strings.Cut(move, " to ")
		if !ok || branch == "" || branch == "HEAD" {
			continue
		}
		if _, seen := ranks[branch]; !seen {
			ranks[branch] = next
			next++
		}
	}
	return ranks
}

// branchGit runs a git command that reads.
func branchGit(parent context.Context, dir string, args ...string) ([]byte, error) {
	return runBranchGit(parent, readTimeout, dir, args...)
}

// branchGitWrite runs one that changes the repository, branchGitNetwork one
// that talks to a remote.
func branchGitWrite(parent context.Context, dir string, args ...string) ([]byte, error) {
	return runBranchGit(parent, 0, dir, args...)
}

func branchGitNetwork(parent context.Context, dir string, args ...string) ([]byte, error) {
	return runBranchGit(parent, networkTimeout, dir, args...)
}

func runBranchGit(ctx context.Context, limit time.Duration, dir string, args ...string) ([]byte, error) {
	return runBranchGitIn(ctx, limit, dir, nil, args...)
}

// runBranchGitIn is runBranchGit with in on git's standard input.
func runBranchGitIn(ctx context.Context, limit time.Duration, dir string, in []byte, args ...string) ([]byte, error) {
	turn := ctx // waiting for it is not git taking long
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	cmd := gitCommand(ctx, dir, branchEnv(), append([]string{"--no-optional-locks"}, args...)...)
	cmd.turn = turn
	if in != nil {
		cmd.Stdin = bytes.NewReader(in)
	}
	// Interrupted, git removes its lock files; killed, it cannot.
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = 10 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("git %s took too long and was stopped", args[0])
	}
	// What it printed before it failed comes along (push --porcelain's lines).
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return out, errors.New(HideSecrets(msg))
	}
	return out, fmt.Errorf("git %s: %w", args[0], err)
}

func branchEnv() []string {
	values := make(map[string]string)
	for _, item := range os.Environ() {
		if key, value, ok := strings.Cut(item, "="); ok {
			values[key] = value
		}
	}
	values["GIT_TERMINAL_PROMPT"] = "0"
	values["GIT_PAGER"] = "cat"
	values["PAGER"] = "cat"
	values["GIT_EDITOR"] = "true"
	values["GIT_SEQUENCE_EDITOR"] = "true"
	values["LC_ALL"] = "C"
	values["GIT_OPTIONAL_LOCKS"] = "0"
	env := make([]string, 0, len(values))
	for key, value := range values {
		env = append(env, key+"="+value)
	}
	return env
}
