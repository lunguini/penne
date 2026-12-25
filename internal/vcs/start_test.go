package vcs

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/lunguini/penne/internal/testgit"
	"github.com/lunguini/penne/internal/testwait"
)

// started counts the git processes f starts.
func started(t *testing.T, f func()) (runs []string) {
	t.Helper()
	var mu sync.Mutex
	stop := WatchRuns(func(r Run) func() {
		mu.Lock()
		defer mu.Unlock()
		runs = append(runs, strings.Join(r.Args, " "))
		return func() {}
	})
	defer stop()
	f()
	return runs
}

// startsAtMost runs f and fails when it starts more than n git processes.
func startsAtMost(t *testing.T, what string, n int, f func()) {
	t.Helper()
	if runs := started(t, f); len(runs) > n {
		t.Errorf("%s: %d git processes, want at most %d:\n%s", what, len(runs), n, strings.Join(runs, "\n"))
	}
}

func TestWhatWasAnsweredIsNotAskedAgain(t *testing.T) {
	repo, run := gitRepo(t)
	file := filepath.Join(repo, "dir", "a.txt")
	write(t, file, "one\n")
	run("add", ".")
	run("commit", "-qm", "one")
	run("branch", "topic")
	write(t, filepath.Join(repo, "dir", "new.txt"), "n\n")
	ctx := t.Context()
	text := func(name string) string {
		t.Helper()
		b, err := Show(ctx, filepath.Join(repo, "dir", name), "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(b.New, b.Lines)
	}
	startsAtMost(t, "a file's text at HEAD", 2, func() { text("a.txt") })
	text("new.txt")
	startsAtMost(t, "both again", 0, func() {
		if a, n := text("a.txt"), text("new.txt"); a != "false [one]" || n != "true []" {
			t.Errorf("a.txt %s, new.txt %s", a, n)
		}
	})
	startsAtMost(t, "the head, place and origin", 0, func() {
		if h, err := Head(ctx, repo); err != nil || h.Branch != "main" || h.Commit == "" {
			t.Errorf("%+v, %v", h, err)
		}
		if _, branch, err := Place(ctx, repo); err != nil || branch != "main" {
			t.Errorf("place on %q, %v", branch, err)
		}
		if o, err := OriginOf(ctx, repo); err != nil || o.Linked {
			t.Errorf("%+v, %v", o, err)
		}
	})
	startsAtMost(t, "the branches", 2, func() {
		if b, err := ListBranches(ctx, repo); err != nil || len(b.Local) != 2 {
			t.Errorf("%+v, %v", b, err)
		}
	})
	startsAtMost(t, "the changes", 2, func() {
		if cs, err := Changes(ctx, repo); err != nil || len(cs.Files) != 1 || cs.Branch != "main" {
			t.Errorf("%+v, %v", cs, err)
		}
	})
	startsAtMost(t, "the work tree, with no stash", 1, func() {
		if _, err := Work(ctx, repo); err != nil {
			t.Error(err)
		}
		if st, err := Stashes(ctx, repo); err != nil || len(st) != 0 || MergeMessage(ctx, repo) != "" {
			t.Errorf("%v, %v", st, err)
		}
	})

	// What git did since is seen at once.
	write(t, filepath.Join(repo, "dir", "a.txt"), "two\n")
	run("add", ".")
	run("commit", "-qm", "two")
	if a, n := text("a.txt"), text("new.txt"); a != "false [two]" || n != "false [n]" {
		t.Errorf("after a commit: a.txt %s, new.txt %s", a, n)
	}
	run("pack-refs", "--all")
	if a := text("a.txt"); a != "false [two]" {
		t.Errorf("refs packed: %s", a)
	}
	run("checkout", "-q", "--detach", "HEAD~1")
	if a := text("a.txt"); a != "false [one]" {
		t.Errorf("another commit: %s", a)
	}
	if cs, err := Changes(ctx, repo); err != nil || cs.Branch != "" {
		t.Errorf("detached, on %q, %v", cs.Branch, err)
	}
	write(t, file, "three\n")
	run("stash")
	if st, err := Stashes(ctx, repo); err != nil || len(st) != 1 {
		t.Errorf("stashes %v, %v", st, err)
	}
	run("pack-refs", "--all")
	if st, err := Stashes(ctx, repo); err != nil || len(st) != 1 {
		t.Errorf("stashes, refs packed: %v, %v", st, err)
	}
}

// A commit not there yet (a fetch brings it) has no files; once it is, it
// does.
func TestACommitFetchedLaterHasItsFiles(t *testing.T) {
	repo, run := gitRepo(t)
	write(t, filepath.Join(repo, "a.txt"), "one\n")
	run("add", ".")
	run("commit", "-qm", "one")
	copied := filepath.Join(t.TempDir(), "copy")
	testgit.Run(t, repo, "clone", "-q", repo, copied)
	write(t, filepath.Join(repo, "a.txt"), "two\n")
	run("commit", "-qam", "two")
	tip := testgit.Run(t, repo, "rev-parse", "HEAD")
	file := filepath.Join(copied, "a.txt")
	if b, err := Show(t.Context(), file, tip); err != nil || !b.New {
		t.Fatalf("%+v, %v", b, err)
	}
	testgit.Run(t, copied, "fetch", "-q")
	if b, err := Show(t.Context(), file, tip); err != nil || b.New || b.Lines[0] != "two" {
		t.Fatalf("fetched: %+v, %v", b, err)
	}
}

func TestStatesOfTheWorkTreeAreStatuses(t *testing.T) {
	repo, run := gitRepo(t)
	long := strings.Repeat("a line of it\n", 20)
	for _, f := range []string{"keep", "edit", "gone", "staged", "both", "back", "moved", "moved-edited", "intent"} {
		write(t, filepath.Join(repo, f), f+"\n"+long)
	}
	run("add", ".")
	run("commit", "-qm", "base")
	write(t, filepath.Join(repo, "edit"), "y\n")
	os.Remove(filepath.Join(repo, "gone"))
	for _, f := range []string{"staged", "both", "back"} {
		write(t, filepath.Join(repo, f), "s\n")
	}
	run("add", "staged", "both", "back")
	write(t, filepath.Join(repo, "both"), "t\n")
	write(t, filepath.Join(repo, "back"), "back\n"+long)
	run("mv", "moved", "to")
	write(t, filepath.Join(repo, "moved"), "another\n") // untracked, where one was
	run("mv", "moved-edited", "to-edited")
	write(t, filepath.Join(repo, "to-edited"), "moved-edited\nedited\n"+long)
	os.Rename(filepath.Join(repo, "intent"), filepath.Join(repo, "intended"))
	run("add", "-N", "intended")
	write(t, filepath.Join(repo, "new"), "n\n")
	write(t, filepath.Join(repo, "added"), "n\n")
	run("add", "added")
	os.Remove(filepath.Join(repo, "added"))

	_, want, err := Statuses(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	w, err := Work(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(w.States, want) {
		t.Errorf("the work tree's states\n%v\nstatuses\n%v", w.States, want)
	}
}

func TestCountUnpushedIsWhatGitCounts(t *testing.T) {
	repo, run := gitRepo(t)
	commit := func(name string) {
		write(t, filepath.Join(repo, name), name)
		run("add", ".")
		run("commit", "-qm", name)
	}
	commit("base")
	origin := filepath.Join(t.TempDir(), "o.git")
	testgit.Run(t, repo, "init", "-q", "--bare", origin)
	run("remote", "add", "origin", origin)
	run("push", "-q", "origin", "main")
	run("branch", "same")
	run("switch", "-qc", "one")
	commit("one")
	run("switch", "-qc", "two")
	commit("two")
	run("switch", "-qc", "side", "one")
	commit("side")
	run("merge", "-q", "--no-edit", "two")
	state, err := ListBranches(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	var unpushed []Branch
	for _, b := range state.Local {
		if b.Unpushed {
			unpushed = append(unpushed, b)
		}
	}
	var got []Branch
	startsAtMost(t, "counting", 1, func() { got = CountUnpushed(t.Context(), repo, unpushed) })
	if len(got) != 4 {
		t.Fatalf("counted %+v", got)
	}
	for _, b := range got {
		want, _ := strconv.Atoi(testgit.Run(t, repo, "rev-list", "--count", b.Commit, "--not", "--remotes"))
		if !b.Counted || b.Ahead != want {
			t.Errorf("%s: %d, git says %d", b.Name, b.Ahead, want)
		}
	}
}

func TestListingNamesWhatGitNames(t *testing.T) {
	repo, run := gitRepo(t)
	write(t, filepath.Join(repo, "a"), "a")
	run("add", ".")
	run("commit", "-qm", "a")
	for _, name := range []string{"zeta", "origin", "with.dot", "a/b"} {
		run("remote", "add", name, "https://example.test/"+strings.ReplaceAll(name, "/", "-"))
	}
	run("config", "remote.pushDefault", "origin")
	run("config", "init.defaultBranch", "first")
	for _, b := range []string{"first", "one", "two"} {
		run("branch", b)
	}
	run("switch", "-q", "two")
	run("switch", "-q", "one")
	state, err := ListBranches(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Fields(testgit.Run(t, repo, "remote")); !slices.Equal(state.Remotes, want) {
		t.Errorf("remotes %q, want %q", state.Remotes, want)
	}
	if !slices.Equal(state.Trunk, []string{"refs/heads/first"}) {
		t.Errorf("trunk %q", state.Trunk)
	}
	var names []string
	for _, b := range state.Local {
		names = append(names, b.Name)
	}
	if want := []string{"one", "two", "first", "main"}; !slices.Equal(names, want) {
		t.Errorf("branches %q, want %q (the last checked out first)", names, want)
	}
}

func TestWorkNobodyWaitsForTakesTurns(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no shell")
	}
	repo, _ := gitRepo(t)
	alias := []string{"-c", "alias.wait=!cat >/dev/null", "wait"} // until its input ends
	begun := make(chan struct{}, 9)
	t.Cleanup(WatchRuns(func(r Run) func() {
		if r.Dir == repo {
			begun <- struct{}{}
		}
		return func() {}
	}))
	begin := func(ctx context.Context) (end func(), ended chan error) {
		cmd := gitCommand(ctx, repo, nil, alias...)
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		ended = make(chan error, 1)
		go func() {
			if err := cmd.Start(); err != nil {
				ended <- err
				return
			}
			ended <- cmd.Wait()
		}()
		return func() { in.Close() }, ended
	}
	background := Background(t.Context())
	end1, ended1 := begin(background)
	end2, ended2 := begin(background)
	testwait.Recv(t, begun, "the first")
	testwait.Recv(t, begun, "the second")

	stopped, stop := context.WithCancel(background)
	_, never := begin(stopped)
	stop()
	if err := testwait.Recv(t, never, "one given up"); !errors.Is(err, context.Canceled) {
		t.Errorf("given up while it waited: %v", err)
	}
	end3, ended3 := begin(background)
	end4, ended4 := begin(t.Context()) // asked for: beside them
	testwait.Recv(t, begun, "what the user asked for")
	end4()
	testwait.Recv(t, ended4, "its end")
	select {
	case <-begun:
		t.Error("three at once for work nobody waits for")
	default:
	}
	end1()
	testwait.Recv(t, ended1, "the first's end")
	testwait.Recv(t, begun, "the third's turn")
	end2()
	end3()
	testwait.Recv(t, ended2, "the second's end")
	testwait.Recv(t, ended3, "the third's end")
}
