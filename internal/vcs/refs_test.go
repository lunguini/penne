package vcs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// originOf gives dir a bare remote origin holding what it has pushed.
func originOf(t *testing.T, dir string) string {
	t.Helper()
	remote := filepath.Join(t.TempDir(), "origin.git")
	cmd := exec.Command("git", "init", "--bare", "-q", remote)
	cmd.Env = testGitEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v %s", err, out)
	}
	branchRun(t, dir, "remote", "add", "origin", remote)
	return remote
}

func listed(t *testing.T, dir string) BranchState {
	t.Helper()
	state, err := ListBranches(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func branchNamed(t *testing.T, branches []Branch, name string) Branch {
	t.Helper()
	i := slices.IndexFunc(branches, func(b Branch) bool { return b.Name == name })
	if i < 0 {
		t.Fatalf("no %q in %+v", name, branches)
	}
	return branches[i]
}

// The listing says which branches need counting; TrackBranches counts
// them, and an upstream that is gone is said to be, not counted as level.
func TestTrackBranchesCountsAheadAndBehind(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	originOf(t, dir)
	run("push", "-q", "-u", "origin", "main")
	run("switch", "-q", "-c", "work/ünïcode")
	run("commit", "-q", "--allow-empty", "-m", "one")
	run("push", "-q", "-u", "origin", "work/ünïcode")
	run("reset", "-q", "--hard", "HEAD~1")
	run("commit", "-q", "--allow-empty", "-m", "two")
	run("commit", "-q", "--allow-empty", "-m", "three")
	run("branch", "lost")
	run("push", "-q", "-u", "origin", "lost")
	run("update-ref", "-d", "refs/remotes/origin/lost")
	run("branch", "alone")

	state := listed(t, dir)
	if b := branchNamed(t, state.Local, "main"); !b.Counted || b.Gone {
		t.Errorf("main, level with its upstream: %+v", b)
	}
	if b := branchNamed(t, state.Local, "work/ünïcode"); b.Counted || b.Gone || b.Tracked == "" || !b.Current {
		t.Errorf("work, not counted yet: %+v", b)
	}
	if b := branchNamed(t, state.Local, "lost"); !b.Gone || b.Counted {
		t.Errorf("lost: %+v", b)
	}
	if b := branchNamed(t, state.Local, "alone"); b.Gone || b.Upstream != "" {
		t.Errorf("alone: %+v", b)
	}
	if len(state.Followed) != 2 || len(state.Remote) != 0 {
		t.Errorf("followed %+v, others %+v", state.Followed, state.Remote)
	}
	counted, err := TrackBranches(context.Background(), dir, []string{"work/ünïcode", "lost", "alone"})
	if err != nil || len(counted) != 1 || counted[0].Ahead != 2 || counted[0].Behind != 1 || !counted[0].Counted {
		t.Fatalf("counted %+v %v", counted, err)
	}
}

func TestTrunkIsTheRemotesHeadElseAUsualName(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	run("branch", "-m", "main", "trunk")
	run("branch", "develop")
	if got := listed(t, dir).Trunk; !slices.Equal(got, []string{"refs/heads/trunk"}) {
		t.Errorf("no remote: %v", got)
	}
	run("config", "init.defaultBranch", "develop")
	if got := listed(t, dir).Trunk; !slices.Equal(got, []string{"refs/heads/develop"}) {
		t.Errorf("configured: %v", got)
	}
	originOf(t, dir)
	run("push", "-q", "origin", "trunk", "develop")
	run("branch", "main")
	run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	if got := listed(t, dir).Trunk; !slices.Equal(got, []string{"refs/heads/trunk", "refs/remotes/origin/trunk"}) {
		t.Errorf("the remote's HEAD: %v", got)
	}
	run("switch", "-q", "main")
	run("branch", "-D", "trunk")
	if got := listed(t, dir).Trunk; !slices.Equal(got, []string{"refs/remotes/origin/trunk"}) {
		t.Errorf("only on the remote: %v", got)
	}
	run("branch", "-m", "develop", "a")
	run("branch", "-m", "main", "b")
	run("symbolic-ref", "-d", "refs/remotes/origin/HEAD")
	run("update-ref", "-d", "refs/remotes/origin/trunk")
	run("update-ref", "-d", "refs/remotes/origin/develop")
	if got := listed(t, dir).Trunk; got != nil {
		t.Errorf("not known: %v", got)
	}
}

func TestListBranchesShowsWorktreesTagsAndRebase(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	base := filepath.Dir(dir)
	run("tag", "-a", "v1", "-m", "one")
	run("worktree", "add", "-q", "-b", "penne/session-1", filepath.Join(base, "s1"))
	run("worktree", "add", "-q", "--detach", filepath.Join(base, "s2"))
	run("worktree", "add", "-q", "-b", "lost", filepath.Join(base, "s3"))
	if err := os.RemoveAll(filepath.Join(base, "s3")); err != nil {
		t.Fatal(err)
	}
	state := listed(t, dir)
	head := branchRun(t, dir, "rev-parse", "HEAD")
	if len(state.Tags) != 1 || state.Tags[0].Name != "v1" || state.Tags[0].Commit != head {
		t.Errorf("an annotated tag names its commit: %+v", state.Tags)
	}
	if len(state.Worktrees) != 3 {
		t.Fatalf("worktrees %+v", state.Worktrees)
	}
	s1 := realPath(t, filepath.Join(base, "s1"))
	if b := branchNamed(t, state.Local, "penne/session-1"); b.Worktree != s1 {
		t.Errorf("session-1 in %q, want %q", b.Worktree, s1)
	}
	if b := branchNamed(t, state.Local, "main"); b.Worktree != "" || !b.Current {
		t.Errorf("main %+v", b)
	}
	for _, w := range state.Worktrees {
		if w.Gone != (w.Branch == "lost") || w.Commit != head {
			t.Errorf("worktree %+v", w)
		}
	}
	// Seen from a linked worktree, the main one is another.
	other := listed(t, s1)
	if b := branchNamed(t, other.Local, "main"); b.Worktree != realPath(t, dir) || b.Current {
		t.Errorf("main from session-1: %+v", b)
	}

	// A rebase stopped halfway names the branch it moves.
	run("switch", "-q", "-c", "topic")
	branchWrite(t, dir, "a.txt", "topic\n")
	run("commit", "-qam", "topic")
	run("switch", "-q", "main")
	branchWrite(t, dir, "a.txt", "main\n")
	run("commit", "-qam", "main")
	run("switch", "-q", "topic")
	if err := Rebase(context.Background(), dir, "main"); err == nil {
		t.Fatal("no conflict")
	}
	if state := listed(t, dir); !state.Detached || state.Rebasing != "topic" || state.Operation != "rebasing" {
		t.Errorf("rebasing: %+v", state)
	}
}

// The stamp a poll reads moves with every way a ref can change, and only
// then.
func TestRefsStampFollowsRefs(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	gitDir := filepath.Join(dir, ".git")
	stamp := func() string {
		state, err := PollHead(context.Background(), dir, gitDir)
		if err != nil {
			t.Fatal(err)
		}
		return state.Stamp
	}
	was := stamp()
	if stamp() != was {
		t.Fatal("the stamp moves by itself")
	}
	wt := filepath.Join(filepath.Dir(dir), "wt")
	for _, args := range [][]string{
		{"branch", "agents/one"}, {"worktree", "add", "-q", wt, "agents/one"}, {"tag", "v1"}, {"pack-refs", "--all"},
		{"-C", wt, "commit", "-q", "--allow-empty", "-m", "elsewhere"}, {"-C", wt, "switch", "-q", "--detach"},
		{"branch", "-D", "agents/one"}, {"config", "branch.main.remote", "."},
	} {
		run(args...)
		now := stamp()
		if now == was {
			t.Errorf("git %v went unseen", args)
		}
		was = now
	}
}

func TestLogOfSeveralRefsAndWithoutTheTrunk(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	for _, name := range []string{"agents/one", "agents/two", "other/HEAD"} {
		run("switch", "-q", "-c", name, "main")
		run("commit", "-q", "--allow-empty", "-m", "on "+name)
	}
	run("update-ref", "refs/remotes/origin/feature/HEAD", "HEAD")
	log := func(refs, without []string) string {
		got, _ := readLog(t, dir, LogFilter{Refs: refs, Without: without}, 100)
		names := strings.Split(subjects(got), ",")
		slices.Sort(names)
		return strings.Join(names, ",")
	}
	trunk := []string{"refs/heads/main"}
	for _, c := range []struct{ got, want string }{
		{log([]string{"refs/heads/agents/one", "refs/heads/agents/two"}, nil), "base,on agents/one,on agents/two"},
		{log([]string{"refs/heads/agents/"}, trunk), "on agents/one,on agents/two"},
		{log([]string{"HEAD"}, trunk), "on other/HEAD"},
		{log([]string{"refs/heads/main"}, trunk), ""},
		{log([]string{"refs/heads/gone"}, nil), ""},
		{log([]string{"refs/heads/gone", "refs/heads/agents/one"}, []string{"refs/heads/main", "refs/heads/lost"}), "on agents/one"},
	} {
		if c.got != c.want {
			t.Errorf("listed %q, want %q", c.got, c.want)
		}
	}
	got, _ := readLog(t, dir, LogFilter{Refs: []string{"HEAD"}, Max: 1}, 10)
	if len(got) != 1 || len(got[0].Refs) != 2 || got[0].Refs[1].Name != "origin/feature/HEAD" {
		t.Errorf("a remote branch called HEAD: %+v", got)
	}
	for _, bad := range []string{"-x", "^main", "", "refs/heads/*"} {
		var last LogBatch
		Log(context.Background(), dir, LogFilter{Refs: []string{bad}}, 10, func(b LogBatch) { last = b })
		if last.Err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	// A branch with no commit yet, beside ones that have some.
	run("switch", "-q", "--orphan", "new")
	if got := log(nil, nil); got != "base,on agents/one,on agents/two,on other/HEAD" {
		t.Errorf("an unborn branch: all %q", got)
	}
	if got := log([]string{"HEAD"}, nil); got != "" {
		t.Errorf("an unborn branch: its own %q", got)
	}
}
