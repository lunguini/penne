package vcs

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParsePull(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]PullRef{
		"123":  {Number: 123},
		"#7 ":  {Number: 7},
		"0":    {},
		"+1":   {},
		"-1":   {},
		"v1":   {},
		"12.0": {},
		"https://github.com/Lunguini/Penne/pull/12":                       {Number: 12, Repo: "github.com/lunguini/penne", URL: "https://github.com/Lunguini/Penne/pull/12"},
		"https://ghe.example.com/o/r.x/pull/9/files?w=1#diff-1":           {Number: 9, Repo: "ghe.example.com/o/r.x", URL: "https://ghe.example.com/o/r.x/pull/9"},
		"https://github.com/o/r/issues/12":                                {},
		"https://github.com/o/r/pull/new":                                 {},
		"git@github.com:o/r/pull/3":                                       {},
		"https://user:pass@github.com/o/r/pull/3":                         {Number: 3, Repo: "github.com/o/r", URL: "https://github.com/o/r/pull/3"},
		"https://github.com/o/r/pull/99999999999999999999999999999999999": {},
	} {
		got, ok := ParsePull(text)
		if got != want || ok != (want.Number > 0) {
			t.Errorf("%q: %+v %v", text, got, ok)
		}
	}
	for address, want := range map[string]string{
		"https://github.com/O/r.git": "github.com/o/r", "git@github.com:o/r.git": "github.com/o/r", "ssh://git@ssh.github.com:443/o/r": "github.com/o/r",
		"/tmp/x": "", "../r": "", "https://x:y@github.com/o/r/": "github.com/o/r", "work:o/r": "work/o/r",
	} {
		if got := repoOf(address); got != want {
			t.Errorf("%q: %q", address, got)
		}
	}
}

// pulled is a clone of a repository "github.com/o/r" with pull request 12,
// made from a fork, on main.
func pulled(t *testing.T) (server, clone string, onServer, here func(...string)) {
	t.Helper()
	server, onServer = branchRepo(t)
	onServer("switch", "-qc", "fork")
	branchWrite(t, server, "b.txt", "theirs\n")
	onServer("add", ".")
	onServer("commit", "-qm", "theirs")
	onServer("update-ref", "refs/pull/12/head", "HEAD")
	onServer("switch", "-q", "main")
	onServer("branch", "-qD", "fork")
	clone = filepath.Join(t.TempDir(), "clone")
	run := func(dir string) func(...string) {
		return func(args ...string) {
			t.Helper()
			cmd := exec.Command("git", args...)
			cmd.Dir, cmd.Env = dir, testGitEnv()
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
	}
	run(server)("clone", "-q", "file://"+server, clone)
	here = run(clone)
	here("config", "remote.origin.url", "https://github.com/O/R.git")
	here("config", "url.file://"+server+".insteadOf", "https://github.com/O/R.git")
	return server, clone, onServer, here
}

func refsOf(t *testing.T, dir string) string {
	t.Helper()
	out, err := git(context.Background(), dir, "for-each-ref", "--format=%(refname) %(objectname)")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A pull request's two sides come into refs of Penne's own, whoever's branch
// it is; nothing else in the repository moves, and nothing is left after.
func TestFetchPull(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	server, clone, onServer, _ := pulled(t)
	before := refsOf(t, clone)
	branchWrite(t, server, "a.txt", "moved on\n")
	onServer("commit", "-qam", "on main")
	tip, err := git(ctx, server, "rev-parse", "main")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := ParsePull("https://github.com/o/r/pull/12")
	got, err := FetchPull(ctx, clone, p, PullInfo{Base: "main"})
	if err != nil || got != (FetchedPull{Remote: "origin", Base: "refs/penne/pull/12/base"}) {
		t.Fatalf("%+v %v", got, err)
	}
	after := refsOf(t, clone)
	rest := slices.DeleteFunc(strings.Split(after, "\n"), func(l string) bool { return strings.HasPrefix(l, "refs/penne/pull/12/") })
	if strings.Join(rest, "\n") != before || !strings.Contains(after, "refs/penne/pull/12/head ") || !strings.Contains(after, "refs/penne/pull/12/base "+tip) {
		t.Fatalf("refs\n%s\nwere\n%s", after, before)
	}
	if fetched, err := git(ctx, clone, "rev-parse", "--git-path", "FETCH_HEAD"); err != nil {
		t.Fatal(err)
	} else if _, err := filepath.EvalSymlinks(filepath.Join(clone, fetched)); err == nil {
		t.Fatal("wrote FETCH_HEAD")
	}
	r, err := CompareBranch(ctx, clone, p.HeadRef(), got.Base, false)
	if err != nil || changedPaths(r.Files) != "A b.txt" || r.Total != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if err := DropPull(ctx, clone, 12); err != nil {
		t.Fatal(err)
	}
	if now := refsOf(t, clone); now != before {
		t.Fatalf("left\n%s", now)
	}

	// Without GitHub's word the base is not known; the head is.
	if got, err = FetchPull(ctx, clone, PullRef{Number: 12}, PullInfo{}); err != nil || got.Base != "" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestFetchPullSaysWhatIsSo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	server, clone, onServer, here := pulled(t)
	was, err := git(ctx, server, "rev-parse", "main")
	if err != nil {
		t.Fatal(err)
	}
	onServer("branch", "release")
	onServer("merge", "-q", "--no-ff", "--no-edit", "refs/pull/12/head")
	merged := PullInfo{Base: "main", BaseTip: was, State: "MERGED"}
	got, err := FetchPull(ctx, clone, PullRef{Number: 12}, merged)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := CompareBranch(ctx, clone, "refs/penne/pull/12/head", got.Base, false); err != nil || changedPaths(r.Files) != "A b.txt" {
		t.Fatalf("merged: %+v %v", r, err)
	}

	onServer("config", "uploadpack.allowAnySHA1InWant", "true")
	if got, err = FetchPull(ctx, clone, PullRef{Number: 12}, PullInfo{Base: "deleted", BaseTip: was, State: "OPEN"}); err != nil || !got.Gone {
		t.Fatalf("its base branch deleted: %+v %v", got, err)
	}
	for _, c := range []struct {
		p    PullRef
		info PullInfo
		want string
	}{
		{PullRef{Number: 13}, PullInfo{Base: "main"}, "origin has no pull request 13"},
		{PullRef{Number: 13}, PullInfo{}, "origin has no pull request 13"},
		{PullRef{Number: 12}, PullInfo{Base: "deleted"}, "the branch it is for, deleted, is not on origin any more"},
		{PullRef{Number: 12, Repo: "github.com/else/where"}, PullInfo{}, "no remote here is else/where: git remote add one first"},
	} {
		if _, err := FetchPull(ctx, clone, c.p, c.info); err == nil || err.Error() != c.want {
			t.Errorf("%+v: %v", c.p, err)
		}
	}
	here("config", "remote.origin.url", "file:///nowhere/at/all")
	if _, err := FetchPull(ctx, clone, PullRef{Number: 12}, PullInfo{}); err == nil || !strings.HasPrefix(err.Error(), "could not fetch from origin: ") {
		t.Errorf("no network: %v", err)
	}
	if err := (PullRef{Number: 1}).fetchError("origin", errors.New("fatal: unable to access 'https://me:token@github.com/o/r/': Could not resolve host: github.com\nmore")); err.Error() != "could not fetch from origin: unable to access 'https://github.com/o/r/': Could not resolve host: github.com" {
		t.Error(err)
	}
	here("remote", "remove", "origin")
	if _, err := FetchPull(ctx, clone, PullRef{Number: 12}, PullInfo{}); !errors.Is(err, ErrNoRemote) {
		t.Error(err)
	}
}

// A shallow clone that lacks where the two meet is said to be one.
func TestComparingInAShallowClone(t *testing.T) {
	t.Parallel()
	server, _, onServer, _ := pulled(t)
	branchWrite(t, server, "a.txt", "moved on\n")
	onServer("commit", "-qam", "on main")
	clone := filepath.Join(t.TempDir(), "shallow")
	onServer("clone", "-q", "--depth", "1", "file://"+server, clone)
	cmd := exec.Command("git", "fetch", "-q", "--depth", "1", "origin", "refs/pull/12/head:refs/penne/pull/12/head")
	cmd.Dir = clone
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := CompareBranch(context.Background(), clone, "refs/penne/pull/12/head", "", false); !errors.Is(err, ErrShallow) {
		t.Fatal(err)
	}
}
