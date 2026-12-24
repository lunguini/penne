package vcs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/workspace"
)

func gitRepo(t *testing.T) (string, func(args ...string)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	return repo, run
}

func write(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestShowReadsTheCommittedVersion(t *testing.T) {
	repo, run := gitRepo(t)
	ctx := context.Background()
	file := filepath.Join(repo, "sub dir", "a.go")
	write(t, file, "one\r\ntwo\r\n")

	// No commits yet: the file is new.
	if b, err := Show(ctx, file, "HEAD"); err != nil || !b.New || len(b.Lines) != 0 {
		t.Fatalf("before any commit: %+v %v", b, err)
	}

	run("add", ".")
	run("commit", "-q", "-m", "init")
	write(t, file, "one\nTWO\nthree\n")
	b, err := Show(ctx, file, "HEAD")
	if err != nil || b.New || !slices.Equal(b.Lines, []string{"one", "two"}) || b.Rev != "HEAD" {
		t.Fatalf("Show = %+v %v, want the committed lines", b, err)
	}

	// A file the commit lacks.
	other := filepath.Join(repo, "new.txt")
	write(t, other, "x")
	if b, err := Show(ctx, other, "HEAD"); err != nil || !b.New {
		t.Fatalf("untracked file: %+v %v", b, err)
	}
}

func TestShowRejectsBinaryAndOutsideRepos(t *testing.T) {
	repo, run := gitRepo(t)
	ctx := context.Background()
	bin := filepath.Join(repo, "b.bin")
	write(t, bin, "a\x00b")
	run("add", ".")
	run("commit", "-q", "-m", "bin")
	if _, err := Show(ctx, bin, "HEAD"); !errors.Is(err, workspace.ErrBinary) {
		t.Fatalf("binary: %v, want ErrBinary", err)
	}
	outside := filepath.Join(t.TempDir(), "x.txt")
	write(t, outside, "x")
	if _, err := Show(ctx, outside, "HEAD"); !errors.Is(err, ErrNoRepo) {
		t.Fatalf("outside: %v, want ErrNoRepo", err)
	}
}

func TestChangesListsEverythingSinceTheBranchStart(t *testing.T) {
	repo, run := gitRepo(t)
	ctx := context.Background()
	write(t, filepath.Join(repo, "keep.txt"), "a\nb\nc\n")
	write(t, filepath.Join(repo, "gone.txt"), "x\ny\n")
	write(t, filepath.Join(repo, "dir", "edit.go"), "package p\n")
	run("add", ".")
	run("commit", "-q", "-m", "init")

	// The workspace itself compares against HEAD.
	write(t, filepath.Join(repo, "keep.txt"), "a\nB\nc\nd\n")
	cs, err := Changes(ctx, filepath.Join(repo, "dir"))
	if err != nil || cs.Base != "HEAD" || cs.Top != realPath(t, repo) || cs.Linked {
		t.Fatalf("workspace changes: %+v %v", cs, err)
	}
	if want := []Change{{Path: "keep.txt", Status: Modified, Added: 2, Deleted: 1}}; !slices.Equal(cs.Files, want) {
		t.Fatalf("workspace files = %+v, want %+v", cs.Files, want)
	}

	// An agent's worktree: what it committed and what it has not.
	wt := filepath.Join(t.TempDir(), "session-1")
	run("worktree", "add", "-q", "-b", "penne/session-1", wt, "HEAD")
	wrun := func(args ...string) {
		t.Helper()
		run(append([]string{"-C", wt}, args...)...)
	}
	write(t, filepath.Join(wt, "dir", "edit.go"), "package p\n\nfunc F() {}\n")
	os.Remove(filepath.Join(wt, "gone.txt"))
	wrun("commit", "-q", "-am", "agent work")
	write(t, filepath.Join(wt, "new.txt"), "1\n2\n3\n")
	write(t, filepath.Join(wt, "bin.dat"), "a\x00b")
	// The main branch moves on; the session still compares to where it began.
	write(t, filepath.Join(repo, "later.txt"), "z\n")
	run("add", "later.txt")
	run("commit", "-q", "-m", "later")

	cs, err = Changes(ctx, wt)
	if err != nil {
		t.Fatal(err)
	}
	start := strings.TrimSpace(gitOut(t, repo, "rev-parse", "HEAD~1"))
	if cs.Base != start || cs.Top != realPath(t, wt) || cs.Branch != "penne/session-1" || !cs.Linked {
		t.Fatalf("session base = %q top %q branch %q, want %q %q", cs.Base, cs.Top, cs.Branch, start, wt)
	}
	want := []Change{
		{Path: "bin.dat", Status: Added, Added: -1, Deleted: -1},
		{Path: "dir/edit.go", Status: Modified, Added: 2},
		{Path: "gone.txt", Status: Deleted, Deleted: 2},
		{Path: "new.txt", Status: Added, Added: 3},
	}
	if !slices.Equal(cs.Files, want) {
		t.Fatalf("session files = %+v\nwant %+v", cs.Files, want)
	}
	// Each file's base reads at that revision.
	if b, err := Show(ctx, filepath.Join(wt, "gone.txt"), cs.Base); err != nil || !slices.Equal(b.Lines, []string{"x", "y"}) {
		t.Fatalf("Show at base: %+v %v", b, err)
	}
}

func TestChangesWithoutCommitsOrRepo(t *testing.T) {
	repo, _ := gitRepo(t)
	write(t, filepath.Join(repo, "a.txt"), "1\n")
	cs, err := Changes(context.Background(), repo)
	if err != nil || len(cs.Files) != 1 || cs.Files[0] != (Change{Path: "a.txt", Status: Added, Added: 1}) {
		t.Fatalf("no commits: %+v %v", cs, err)
	}
	if b, err := Show(context.Background(), filepath.Join(repo, "a.txt"), cs.Base); err != nil || !b.New {
		t.Fatalf("Show before any commit: %+v %v", b, err)
	}
	if _, err := Changes(context.Background(), t.TempDir()); !errors.Is(err, ErrNoRepo) {
		t.Fatalf("outside: %v", err)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// real resolves symlinks (macOS's /var is /private/var), as git reports
// paths.
func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A file deleted together with its folder is still in the commit: Show
// reads it from the nearest folder that exists.
func TestShowReadsADeletedFileWhoseFolderIsGone(t *testing.T) {
	repo, run := gitRepo(t)
	run("config", "core.autocrlf", "false") // the commit keeps the file's line endings
	write(t, filepath.Join(repo, "pkg", "old", "util.go"), "package old\n\nfunc Gone() {}\n")
	write(t, filepath.Join(repo, "pkg", "old", "deeper", "x.txt"), "x\r\n")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	os.RemoveAll(filepath.Join(repo, "pkg"))
	ctx := context.Background()
	b, err := Show(ctx, filepath.Join(repo, "pkg", "old", "util.go"), "HEAD")
	if err != nil || b.New || !slices.Equal(b.Lines, []string{"package old", "", "func Gone() {}"}) {
		t.Fatalf("deleted with its folder: %+v %v", b, err)
	}
	if b, err := Show(ctx, filepath.Join(repo, "pkg", "old", "deeper", "x.txt"), "HEAD"); err != nil || b.New || len(b.Lines) != 1 || !b.CRLF || !b.FinalNewline {
		t.Fatalf("deleted two folders deep: %+v %v", b, err)
	}
	// A file beside it that still exists reads as before.
	write(t, filepath.Join(repo, "keep.txt"), "k\n")
	if b, err := Show(ctx, filepath.Join(repo, "keep.txt"), "HEAD"); err != nil || !b.New {
		t.Fatalf("untracked beside the gone folder: %+v %v", b, err)
	}
}

// Base keeps how the committed lines end, which the diff compares.
func TestShowKeepsLineEndings(t *testing.T) {
	repo, run := gitRepo(t)
	run("config", "core.autocrlf", "false") // the commit keeps the file's line endings
	write(t, filepath.Join(repo, "a.txt"), "one\r\ntwo")
	write(t, filepath.Join(repo, "b.txt"), "one\ntwo\r\nthree\n")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	ctx := context.Background()
	a, err := Show(ctx, filepath.Join(repo, "a.txt"), "HEAD")
	if err != nil || !a.CRLF || a.FinalNewline || len(a.AlternateEndings) != 0 {
		t.Fatalf("a.txt endings: %+v %v", a.Endings, err)
	}
	b, err := Show(ctx, filepath.Join(repo, "b.txt"), "HEAD")
	if err != nil || b.CRLF || !b.FinalNewline || !slices.Equal(b.AlternateEndings, []bool{false, true, false}) {
		t.Fatalf("b.txt endings: %+v %v", b.Endings, err)
	}
}

// ChangesAgainst lists the working tree against another revision (a
// branch to compare with): what differs from its tip, committed or not;
// a revision that does not exist is an error.
func TestChangesAgainstABranch(t *testing.T) {
	repo, run := gitRepo(t)
	ctx := context.Background()
	write(t, filepath.Join(repo, "a.txt"), "a\n")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	run("branch", "other")
	write(t, filepath.Join(repo, "b.txt"), "b\n")
	run("add", ".")
	run("commit", "-q", "-m", "b")
	write(t, filepath.Join(repo, "a.txt"), "a\nmore\n")
	cs, err := ChangesAgainst(ctx, repo, "other")
	if err != nil || cs.Base != "other" || cs.Branch != "main" {
		t.Fatalf("against other: %+v %v", cs, err)
	}
	want := []Change{{Path: "a.txt", Status: Modified, Added: 1}, {Path: "b.txt", Status: Added, Added: 1}}
	if !slices.Equal(cs.Files, want) {
		t.Fatalf("files = %+v, want %+v", cs.Files, want)
	}
	if cs, err = ChangesAgainst(ctx, repo, "other", "b.txt", "*.txt"); err != nil || !slices.Equal(cs.Files, want[1:]) {
		t.Fatalf("of b.txt alone (paths are no patterns): %+v %v", cs.Files, err)
	}
	if got, err := DifferBetween(ctx, repo, "other", "HEAD"); err != nil || len(got) != 1 || !got["b.txt"] {
		t.Fatalf("between the two: %v %v", got, err)
	}
	write(t, filepath.Join(repo, "new.txt"), "new\n")
	if got, err := FilesFrom(ctx, repo, "other"); err != nil || !slices.Equal(got, []string{"a.txt", "b.txt", "new.txt"}) {
		t.Fatalf("names: %v %v", got, err)
	}
	if _, err := ChangesAgainst(ctx, repo, "no-such-branch"); err == nil {
		t.Fatal("a missing revision listed changes")
	}
}

// A revision is told from one its repository never had or has dropped,
// also for a file whose folder is gone.
func TestHasRevision(t *testing.T) {
	repo, run := gitRepo(t)
	ctx := context.Background()
	file := filepath.Join(repo, "gone", "a.go")
	write(t, filepath.Join(repo, "b.go"), "b\n")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	for rev, want := range map[string]bool{"HEAD": true, "main": true, emptyTree: true, "HEAD^": false, "nope": false, strings.Repeat("ab", 20): false} {
		if got := HasRevision(ctx, file, rev); got != want {
			t.Errorf("HasRevision(%s) = %v, want %v", rev, got, want)
		}
	}
	if HasRevision(ctx, filepath.Join(t.TempDir(), "a.go"), "HEAD") {
		t.Error("a folder in no repository has HEAD")
	}
}
