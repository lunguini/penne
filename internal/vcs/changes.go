package vcs

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Status is how a file changed.
type Status byte

const (
	Modified Status = 'M'
	Added    Status = 'A'
	Deleted  Status = 'D'
)

// Change is one changed file.
type Change struct {
	Path           string // slash-separated, relative to the repository's top
	Status         Status
	Added, Deleted int  // lines; -1 for a binary file
	Mode           bool // its permissions changed, or what it is (a link now)
}

// ChangeSet is what changed in a working tree since its base.
type ChangeSet struct {
	Top    string // the working tree's top directory
	Base   string // the revision compared against: "HEAD", or a commit
	Branch string // the checked-out branch ("" detached)
	Linked bool   // a linked worktree (an agent session's), not the main one
	Files  []Change
}

// emptyTree is git's empty tree: the base of a repository with no commits.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// Changes lists the files changed in the working tree that holds dir:
// committed or not, untracked included. A linked worktree (an agent
// session's) compares against where its branch left the main working
// tree's, so its own commits count; the main working tree compares
// against HEAD.
func Changes(ctx context.Context, dir string) (ChangeSet, error) {
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ChangeSet{}, ErrNoRepo
	}
	cs := ChangeSet{Top: top, Base: "HEAD"}
	cs.Branch, _ = currentBranch(ctx, top)
	head, err := git(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD")
	switch {
	case err != nil:
		cs.Base = emptyTree // no commits yet
	default:
		main, linked := mainHead(ctx, top)
		cs.Linked = linked
		if linked && main != head {
			if fork, err := git(ctx, top, "merge-base", head, main); err == nil {
				cs.Base = fork
			}
		}
	}

	return listChanges(ctx, top, cs)
}

// ChangesAgainst lists the files of the working tree that holds dir that
// differ from base (a branch to compare with): committed or not,
// untracked included, as Changes lists them against HEAD. With paths (from
// the top) it looks at those files alone.
func ChangesAgainst(ctx context.Context, dir, base string, paths ...string) (ChangeSet, error) {
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ChangeSet{}, ErrNoRepo
	}
	if _, err := git(ctx, top, "rev-parse", "--verify", "--quiet", "--end-of-options", base+"^{tree}"); err != nil {
		return ChangeSet{}, fmt.Errorf("vcs: no revision %q", base)
	}
	cs := ChangeSet{Top: top, Base: base}
	cs.Branch, _ = currentBranch(ctx, top)
	return listChanges(ctx, top, cs, paths...)
}

// MergeBase is the commit rev and the others (of the repository holding
// dir) come from: with several others, the latest rev shares with any.
func MergeBase(ctx context.Context, dir, rev string, others ...string) (string, error) {
	return git(ctx, dir, append([]string{"merge-base", rev}, others...)...)
}

// DifferBetween are the files, of paths (from the top; none: any), that
// differ between two revisions.
func DifferBetween(ctx context.Context, dir, from, to string, paths ...string) (map[string]bool, error) {
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, ErrNoRepo
	}
	out, err := gitRaw(ctx, top, slices.Concat([]string{"--literal-pathspecs", "diff", "--no-ext-diff", "--name-only", "-z", "--no-renames", from, to, "--"}, paths)...)
	if err != nil {
		return nil, err
	}
	files := map[string]bool{}
	for _, p := range fields(out) {
		files[p] = true
	}
	return files, nil
}

// FilesFrom names, in order, the files of the working tree that holds dir
// that differ from base, untracked ones too, for much less than their
// counts cost (ChangesAgainst). A repository nested in it, not a submodule,
// is not the tree's, and a submodule counts by the commit it is on.
func FilesFrom(ctx context.Context, dir, base string) ([]string, error) {
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, ErrNoRepo
	}
	tracked, err := gitRaw(ctx, top, "diff", "--no-ext-diff", "--ignore-submodules=dirty", "--name-only", "-z", "--no-renames", base, "--")
	if err != nil {
		return nil, err
	}
	others, err := gitRaw(ctx, top, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	files := slices.DeleteFunc(append(fields(tracked), fields(others)...), func(p string) bool { return strings.HasSuffix(p, "/") })
	slices.Sort(files)
	return slices.Compact(files), nil
}

// listChanges fills cs.Files: the working tree's files that differ from
// cs.Base, and the untracked ones; of paths alone, when given.
func listChanges(ctx context.Context, top string, cs ChangeSet, paths ...string) (ChangeSet, error) {
	files, err := diffPaths(ctx, top, paths, cs.Base)
	if err != nil {
		return ChangeSet{}, err
	}
	cs.Files = files
	others, err := gitRaw(ctx, top, slices.Concat([]string{"--literal-pathspecs", "ls-files", "--others", "--exclude-standard", "-z", "--"}, paths)...)
	if err != nil {
		return ChangeSet{}, err
	}
	for _, p := range fields(others) {
		c := Change{Path: p, Status: Added, Added: lineCount(filepath.Join(top, filepath.FromSlash(p)))}
		if c.Added < 0 {
			c.Deleted = -1
		}
		cs.Files = append(cs.Files, c)
	}
	slices.SortFunc(cs.Files, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return cs, nil
}

// diffFiles are the files that differ between revs (one: it and the
// working tree; two: the first and the second), with their line counts.
func diffFiles(ctx context.Context, top string, revs ...string) ([]Change, error) {
	return diffPaths(ctx, top, nil, revs...)
}

// diffPaths is diffFiles of paths alone (none: every file).
func diffPaths(ctx context.Context, top string, paths []string, revs ...string) ([]Change, error) {
	diff := func(what string) ([]byte, error) {
		return gitRaw(ctx, top, slices.Concat([]string{"--literal-pathspecs", "diff", "--no-ext-diff", "--no-textconv", what, "-z", "--no-renames"}, revs, []string{"--"}, paths)...)
	}
	nums, err := diff("--numstat")
	if err != nil {
		return nil, err
	}
	raw, err := diff("--raw")
	if err != nil {
		return nil, err
	}
	status, mode := map[string]Status{}, map[string]bool{}
	for f := fields(raw); len(f) >= 2; f = f[2:] {
		// ":oldmode newmode oldhash newhash status"
		about := strings.Fields(f[0])
		if len(about) != 5 {
			continue
		}
		st := Status(about[4][0])
		status[f[1]], mode[f[1]] = st, st != Added && st != Deleted && about[0] != ":"+about[1]
	}
	var files []Change
	for _, rec := range fields(nums) {
		// "added\tdeleted\tpath", "-\t-\tpath" for binary.
		parts := strings.SplitN(rec, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		st, ok := status[parts[2]]
		if !ok {
			st = Modified
		}
		files = append(files, Change{Path: parts[2], Status: st, Added: count(parts[0]), Deleted: count(parts[1]), Mode: mode[parts[2]]})
	}
	slices.SortFunc(files, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

// mainHead is the commit the main working tree (the first `git worktree
// list` names) has checked out, unless top is that tree.
func mainHead(ctx context.Context, top string) (string, bool) {
	out, err := git(ctx, top, "worktree", "list", "--porcelain")
	if err != nil {
		return "", false
	}
	path, head := "", ""
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			break // the first entry is the main working tree
		}
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			path = p
		} else if h, ok := strings.CutPrefix(line, "HEAD "); ok {
			head = h
		}
	}
	if path == "" || head == "" || sameDir(path, top) {
		return "", false
	}
	return head, true
}

func sameDir(a, b string) bool {
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// fields splits git's NUL-terminated output.
func fields(out []byte) []string {
	out = bytes.TrimSuffix(out, []byte{0})
	if len(out) == 0 {
		return nil
	}
	return strings.Split(string(out), "\x00")
}

func count(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1 // "-": binary
	}
	return n
}

// lineCount is how many lines a new file has; -1 for a binary file or
// one that cannot be read.
func lineCount(path string) int {
	data, err := os.ReadFile(path)
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return -1
	}
	n := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}
