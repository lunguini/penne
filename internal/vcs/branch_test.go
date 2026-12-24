package vcs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func branchRepo(t *testing.T) (string, func(...string)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = testGitEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "user.name", "Penne Test")
	run("config", "user.email", "penne@example.test")
	branchWrite(t, dir, "a.txt", "base\n")
	run("add", "a.txt")
	run("commit", "-q", "-m", "base")
	return dir, run
}

func testGitEnv() []string {
	var env []string
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "GIT_CONFIG_GLOBAL=") && !strings.HasPrefix(item, "GIT_CONFIG_SYSTEM=") &&
			!strings.HasPrefix(item, "GIT_AUTHOR_NAME=") && !strings.HasPrefix(item, "GIT_AUTHOR_EMAIL=") &&
			!strings.HasPrefix(item, "GIT_COMMITTER_NAME=") && !strings.HasPrefix(item, "GIT_COMMITTER_EMAIL=") {
			env = append(env, item)
		}
	}
	return append(env,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=Penne Test", "GIT_AUTHOR_EMAIL=penne@example.test",
		"GIT_COMMITTER_NAME=Penne Test", "GIT_COMMITTER_EMAIL=penne@example.test")
}

func branchWrite(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func branchRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = testGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestListBranchesShowsTrackingAndOmitsTrackedRemote(t *testing.T) {
	dir, run := branchRepo(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	cmd := exec.Command("git", "init", "--bare", "-q", remote)
	cmd.Env = testGitEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v %s", err, out)
	}
	run("remote", "add", "origin", remote)
	run("push", "-u", "origin", "main")
	run("switch", "-q", "-c", "feature")
	branchWrite(t, dir, "b.txt", "feature\n")
	run("add", "b.txt")
	run("commit", "-q", "-m", "feature")
	run("push", "-u", "origin", "feature")

	got, err := ListBranches(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Top != realPath(t, dir) || got.Branch != "feature" || got.Detached {
		t.Fatalf("state = %+v", got)
	}
	if len(got.Local) != 2 || got.Local[0].Name != "feature" || !got.Local[0].Current {
		t.Fatalf("local branches = %+v", got.Local)
	}
	if got.Local[0].Upstream != "origin/feature" {
		t.Fatalf("feature upstream = %q", got.Local[0].Upstream)
	}
	if len(got.Remote) != 0 {
		t.Fatalf("tracked remote branches still listed: %+v", got.Remote)
	}
}

func TestListBranchesOmitsRemoteSymbolicRefs(t *testing.T) {
	dir, run := branchRepo(t)
	run("branch", "topic")
	clone := filepath.Join(t.TempDir(), "clone")
	branchRun(t, dir, "clone", "--local", dir, clone)
	got, err := ListBranches(context.Background(), clone)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Remote) != 1 || got.Remote[0].Name != "origin/topic" {
		t.Fatalf("remote branches = %+v", got.Remote)
	}
}

func TestBranchNamesAreUnambiguousWhenTagsMatch(t *testing.T) {
	dir, run := branchRepo(t)
	run("branch", "topic")
	run("tag", "main")
	run("tag", "topic")
	run("remote", "add", "origin", ".")
	run("update-ref", "refs/remotes/origin/main", "HEAD")
	run("tag", "origin/main")
	run("branch", "--set-upstream-to=refs/remotes/origin/main", "main")
	ctx := context.Background()
	got, err := ListBranches(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Local) != 2 || got.Local[0].Name != "main" || !got.Local[0].Current || got.Local[0].Upstream != "origin/main" || len(got.Remote) != 0 {
		t.Fatalf("local branches = %+v, remote branches = %+v", got.Local, got.Remote)
	}
	if remote, target, set, err := PushTarget(ctx, dir, "main"); err != nil || remote != "origin" || target != "main" || set {
		t.Fatalf("push target = %q, %q, %v, %v", remote, target, set, err)
	}
	if err := Checkout(ctx, dir, got.Local[1].Name); err != nil {
		t.Fatal(err)
	}
	if _, branch, err := Place(ctx, dir); err != nil || branch != "topic" {
		t.Fatalf("checked out branch = %q, %v", branch, err)
	}
	if changes, err := Changes(ctx, dir); err != nil || changes.Branch != "topic" {
		t.Fatalf("changes branch = %q, %v", changes.Branch, err)
	}
}

func TestCheckoutRemoteCreatesTrackingBranchAndRejectsDirtyBuffersViaStatus(t *testing.T) {
	dir, run := branchRepo(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	cmd := exec.Command("git", "init", "--bare", "-q", remote)
	cmd.Env = testGitEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v %s", err, out)
	}
	run("remote", "add", "origin", remote)
	run("push", "-u", "origin", "main")
	run("remote", "set-branches", "origin", "main", "new-feature")
	branchWrite(t, dir, "b.txt", "new\n")
	run("switch", "-q", "-c", "new-feature")
	run("add", "b.txt")
	run("commit", "-q", "-m", "new")
	run("push", "-u", "origin", "new-feature")
	run("switch", "-q", "main")
	run("branch", "-D", "new-feature")
	run("fetch", "origin")
	branches, err := ListBranches(context.Background(), dir)
	if err != nil || len(branches.Remote) != 1 || branches.Remote[0].Name != "origin/new-feature" {
		t.Fatalf("untracked remote branch = %+v, %v", branches.Remote, err)
	}

	if err := CheckoutRemote(context.Background(), dir, "origin/new-feature"); err != nil {
		t.Fatal(err)
	}
	if got := branchRun(t, dir, "symbolic-ref", "--short", "HEAD"); got != "new-feature" {
		t.Fatalf("current branch = %q", got)
	}
	if got := branchRun(t, dir, "rev-parse", "--abbrev-ref", "@{upstream}"); got != "origin/new-feature" {
		t.Fatalf("upstream = %q", got)
	}

	branchWrite(t, dir, "a.txt", "dirty\n")
	if dirty, err := WorkingTreeDirty(context.Background(), dir); err != nil || !dirty {
		t.Fatalf("dirty status = %v, %v", dirty, err)
	}
	if err := Checkout(context.Background(), dir, "main"); err != nil {
		t.Fatalf("git checkout may carry disk edits: %v", err)
	}
}

func TestBranchWritesValidateNamesAndProtectCurrentBranch(t *testing.T) {
	dir, _ := branchRepo(t)
	if err := CreateBranch(context.Background(), dir, "bad name", "HEAD"); err == nil || err.Error() != strings.TrimSpace(err.Error()) || !strings.Contains(err.Error(), "not a valid branch name") {
		t.Fatalf("CreateBranch invalid-name error = %v", err)
	}
	if err := DeleteBranch(context.Background(), dir, "main", false); err == nil {
		t.Fatal("DeleteBranch deleted the current branch")
	}
	if err := CreateBranch(context.Background(), t.TempDir(), "valid", "HEAD"); !errors.Is(err, ErrNoRepo) {
		t.Fatalf("CreateBranch outside a repo = %v", err)
	}
	if err := CreateBranch(context.Background(), dir, "branch/-dash", "HEAD"); err != nil {
		t.Fatalf("CreateBranch with a dash path segment: %v", err)
	}
	if err := RenameBranch(context.Background(), dir, "branch/-dash", "renamed"); err != nil {
		t.Fatal(err)
	}
	if got := branchRun(t, dir, "show-ref", "--verify", "--quiet", "refs/heads/renamed"); got != "" {
		t.Fatalf("renamed branch: %q", got)
	}
}

func TestBranchNamesBeginningWithDashAreSafe(t *testing.T) {
	dir, _ := branchRepo(t)
	if err := CreateBranch(context.Background(), dir, "-feature", "HEAD"); err == nil || !strings.Contains(strings.TrimSpace(err.Error()), "not a valid branch name") {
		t.Fatalf("CreateBranch accepted a leading dash or returned the wrong error: %v", err)
	}
}

func TestDeleteBranchRequiresForceWhenUnmerged(t *testing.T) {
	dir, run := branchRepo(t)
	run("switch", "-q", "-c", "topic")
	branchWrite(t, dir, "topic.txt", "topic\n")
	run("add", "topic.txt")
	run("commit", "-q", "-m", "topic")
	run("switch", "-q", "main")
	err := DeleteBranch(context.Background(), dir, "topic", false)
	var notMerged *NotMergedError
	if !errors.As(err, &notMerged) || !strings.Contains(strings.ToLower(err.Error()), "not fully merged") {
		t.Fatalf("DeleteBranch error = %v, want an unmerged confirmation error", err)
	}
	if !strings.Contains(branchRun(t, dir, "branch", "--list"), "topic") {
		t.Fatal("refused branch was deleted")
	}
	if err := DeleteBranch(context.Background(), dir, "topic", true); err != nil {
		t.Fatal(err)
	}
}

func TestBranchListOrdersTheLastCheckedOutBranchAndReportsDetachedHead(t *testing.T) {
	dir, run := branchRepo(t)
	run("switch", "-q", "-c", "feature")
	run("switch", "-q", "main")
	state, err := ListBranches(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Local) < 2 || state.Local[0].Name != "main" || !state.Local[0].Current || state.Local[1].Name != "feature" || state.Local[1].Recent == 0 {
		t.Fatalf("branch order = %+v", state.Local)
	}
	run("checkout", "-q", "--detach", "HEAD")
	state, err = Head(context.Background(), dir)
	if err != nil || !state.Detached || state.Branch != "detached "+state.Head {
		t.Fatalf("detached state = %+v, %v", state, err)
	}
}

func TestBranchListFindsRepositoryFromLinkedWorktree(t *testing.T) {
	_, run := branchRepo(t)
	worktree := filepath.Join(t.TempDir(), "session")
	run("worktree", "add", "-q", "-b", "session", worktree, "HEAD")
	if data, err := os.ReadFile(filepath.Join(worktree, ".git")); err != nil || !strings.HasPrefix(string(data), "gitdir:") {
		t.Fatalf("linked worktree .git file = %q, %v", data, err)
	}
	state, err := ListBranches(context.Background(), worktree)
	if err != nil || state.Top != realPath(t, worktree) || state.Branch != "session" {
		t.Fatalf("worktree branch state = %+v, %v", state, err)
	}
}

func TestMergeAndRebaseConflictCanBeAborted(t *testing.T) {
	dir, run := branchRepo(t)
	run("switch", "-q", "-c", "other")
	branchWrite(t, dir, "a.txt", "other\n")
	run("commit", "-qam", "other change")
	run("switch", "-q", "main")
	branchWrite(t, dir, "a.txt", "main\n")
	run("commit", "-qam", "main change")
	var conflict *ConflictError
	if err := Merge(context.Background(), dir, "other"); !errors.As(err, &conflict) || conflict.Count != 1 {
		t.Fatalf("Merge error = %T %#v conflict=%+v, want one conflict and git details", err, err, conflict)
	}
	state, err := Head(context.Background(), dir)
	if err != nil || state.Operation != "merging" {
		t.Fatalf("merge state = %+v, %v", state, err)
	}
	if err := Abort(context.Background(), dir, "merging"); err != nil {
		t.Fatal(err)
	}

	run("switch", "-q", "other")
	branchWrite(t, dir, "a.txt", "other again\n")
	run("commit", "-qam", "other again")
	run("switch", "-q", "main")
	if err := Rebase(context.Background(), dir, "other"); !errors.As(err, &conflict) || conflict.Count != 1 {
		t.Fatalf("Rebase error = %v, want one conflict and git details", err)
	}
	state, err = Head(context.Background(), dir)
	if err != nil || state.Operation != "rebasing" {
		t.Fatalf("rebase state = %+v, %v", state, err)
	}
	if err := Abort(context.Background(), dir, "rebasing"); err != nil {
		t.Fatal(err)
	}
}

func TestPullFastForwardAndPushTarget(t *testing.T) {
	dir, run := branchRepo(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	cmd := exec.Command("git", "init", "--bare", "-q", remote)
	cmd.Env = testGitEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v %s", err, out)
	}
	run("remote", "add", "origin", remote)
	run("push", "-u", "origin", "main")
	clone := filepath.Join(t.TempDir(), "clone")
	cmd = exec.Command("git", "clone", "-q", "-b", "main", remote, clone)
	cmd.Env = testGitEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v %s", err, out)
	}
	runExternal := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", clone}, args...)...)
		cmd.Env = testGitEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git clone %v: %v %s", args, err, out)
		}
	}
	runExternal("config", "user.name", "Penne Test")
	runExternal("config", "user.email", "penne@example.test")
	branchWrite(t, clone, "a.txt", "remote\n")
	runExternal("commit", "-qam", "remote change")
	runExternal("push", "origin", "main")
	if err := Fetch(context.Background(), dir); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if err := Pull(context.Background(), dir); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if got := strings.TrimSpace(readBranchFile(t, filepath.Join(dir, "a.txt"))); got != "remote" {
		t.Fatalf("pulled file = %q", got)
	}
	r, b, set, err := PushTarget(context.Background(), dir, "main")
	if err != nil || r != "origin" || b != "main" || set {
		t.Fatalf("PushTarget = %q %q %v, %v", r, b, set, err)
	}
	branchWrite(t, dir, "a.txt", "local\n")
	branchRun(t, dir, "commit", "-qam", "local change")
	branchWrite(t, clone, "a.txt", "remote again\n")
	runExternal("commit", "-qam", "remote change again")
	runExternal("push", "origin", "main")
	run("config", "pull.ff", "only") // the repository's own rule is followed
	if err := Pull(context.Background(), dir); err == nil || !strings.Contains(strings.ToLower(err.Error()), "fast-forward") {
		t.Fatalf("divergent Pull error = %v, want fast-forward refusal", err)
	}
	state, err := ListBranches(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if main := branchNamed(t, state.Local, "main"); main.Counted {
		t.Fatalf("diverged main read as counted: %+v", main)
	}
	if counted, err := TrackBranches(context.Background(), dir, []string{"main"}); err != nil || len(counted) != 1 || counted[0].Ahead != 1 || counted[0].Behind != 1 {
		t.Fatalf("diverged main counts = %+v, %v", counted, err)
	}
	branchRun(t, dir, "switch", "-q", "-c", "untracked")
	branchWrite(t, dir, "new.txt", "local\n")
	branchRun(t, dir, "add", "new.txt")
	branchRun(t, dir, "commit", "-q", "-m", "untracked")
	r, b, set, err = PushTarget(context.Background(), dir, "untracked")
	if err != nil || r != "origin" || b != "untracked" || !set {
		t.Fatalf("untracked PushTarget = %q %q %v, %v", r, b, set, err)
	}
	if err := Push(context.Background(), dir, r, "untracked", b, set); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if got := branchRun(t, remote, "rev-parse", "refs/heads/untracked"); got != branchRun(t, dir, "rev-parse", "HEAD") {
		t.Fatalf("pushed HEAD %s, remote has %s", branchRun(t, dir, "rev-parse", "HEAD"), got)
	}
	if got := branchRun(t, dir, "rev-parse", "--abbrev-ref", "@{upstream}"); got != "origin/untracked" {
		t.Fatalf("new upstream = %q", got)
	}
}

func TestPushUsesTheConfiguredUpstreamBranch(t *testing.T) {
	dir, run := branchRepo(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	cmd := exec.Command("git", "init", "--bare", "-q", remote)
	cmd.Env = testGitEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v %s", err, out)
	}
	run("remote", "add", "origin", remote)
	run("push", "-u", "origin", "main")
	run("switch", "-q", "-c", "feature")
	branchWrite(t, dir, "feature.txt", "feature\n")
	run("add", "feature.txt")
	run("commit", "-q", "-m", "feature")
	run("config", "branch.feature.remote", "origin")
	run("config", "branch.feature.merge", "refs/heads/main")
	r, target, set, err := PushTarget(context.Background(), dir, "feature")
	if err != nil || r != "origin" || target != "main" || set {
		t.Fatalf("PushTarget = %q %q %v, %v", r, target, set, err)
	}
	if err := Push(context.Background(), dir, r, "feature", target, set); err != nil {
		t.Fatal(err)
	}
	if got := branchRun(t, remote, "rev-parse", "refs/heads/main"); got != branchRun(t, dir, "rev-parse", "HEAD") {
		t.Fatalf("remote main %s, local feature %s", got, branchRun(t, dir, "rev-parse", "HEAD"))
	}
}

func TestPushTargetChoosesOriginWhenThereAreMultipleRemotes(t *testing.T) {
	dir, run := branchRepo(t)
	for _, name := range []string{"origin", "backup"} {
		remote := filepath.Join(t.TempDir(), name+".git")
		cmd := exec.Command("git", "init", "--bare", "-q", remote)
		cmd.Env = testGitEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git init --bare: %v %s", err, out)
		}
		run("remote", "add", name, remote)
	}
	remote, target, set, err := PushTarget(context.Background(), dir, "main")
	if err != nil || remote != "origin" || target != "main" || !set {
		t.Fatalf("PushTarget with multiple remotes = %q %q %v, %v", remote, target, set, err)
	}
}

func TestPullWithoutUpstreamReturnsTrimmedGitError(t *testing.T) {
	dir, _ := branchRepo(t)
	err := Pull(context.Background(), dir)
	if err == nil || err.Error() != strings.TrimSpace(err.Error()) || !strings.Contains(strings.ToLower(err.Error()), "tracking information") {
		t.Fatalf("Pull without upstream error = %v", err)
	}
}

func readBranchFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// PollHead tells a commit on the checked-out branch apart, loose or packed,
// and from a linked worktree, without running git.
func TestPollHeadSeesANewCommit(t *testing.T) {
	repo, run := gitRepo(t)
	ctx := context.Background()
	state, err := Head(ctx, repo)
	if err != nil || state.Commit != "" {
		t.Fatalf("unborn branch: %+v %v", state, err)
	}
	write(t, filepath.Join(repo, "a.txt"), "a\n")
	run("add", ".")
	run("commit", "-q", "-m", "one")
	poll := func(top, gitDir string) string {
		t.Helper()
		s, err := PollHead(ctx, top, gitDir)
		if err != nil {
			t.Fatal(err)
		}
		return s.Commit
	}
	first := poll(state.Top, state.GitDir)
	if len(first) != 40 {
		t.Fatalf("after a commit: %q", first)
	}
	run("commit", "-q", "--allow-empty", "-m", "two")
	second := poll(state.Top, state.GitDir)
	if second == first || len(second) != 40 {
		t.Fatalf("a second commit: %q, was %q", second, first)
	}
	run("pack-refs", "--all")
	if got := poll(state.Top, state.GitDir); got != second {
		t.Fatalf("packed refs: %q, want %q", got, second)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	run("worktree", "add", "-q", "-b", "side", wt)
	linked, err := Head(ctx, wt)
	if err != nil || linked.Commit != second {
		t.Fatalf("linked worktree: %+v %v", linked, err)
	}
	run("checkout", "-q", "--detach")
	if got := poll(state.Top, state.GitDir); got != second {
		t.Fatalf("detached: %q, want %q", got, second)
	}
}
