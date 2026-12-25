package vcs

import (
	"bytes"
	"cmp"
	"context"
	"errors"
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
	Renamed  Status = 'R' // or moved: Change.From is the file it was
)

// Change is one changed file.
type Change struct {
	Path           string // slash-separated, relative to the repository's top
	Status         Status
	Added, Deleted int    // lines; -1 for a binary file
	Mode           bool   // its permissions changed, or what it is (a link now)
	From           string // Renamed: its path before ("": it had this one)
	Same           bool   // Renamed, with nothing else changed in it
}

// ChangeSet is what changed in a working tree since its base.
type ChangeSet struct {
	Top    string // the working tree's top directory
	Base   string // the revision compared against: "HEAD", or a commit
	Branch string // the checked-out branch ("" detached)
	Linked bool   // a linked worktree (an agent session's), not the main one
	Files  []Change
	// Unpaired: there were too many files to look for every rename among
	// them, so some may be listed as one file gone and one new.
	Unpaired bool
}

// emptyTree is git's empty tree: the base of a repository with no commits.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// Changes lists the files changed in the working tree that holds dir:
// committed or not, untracked included. A linked worktree (an agent
// session's) compares against where its branch left the main working
// tree's, so its own commits count; the main working tree compares
// against HEAD.
func Changes(ctx context.Context, dir string) (ChangeSet, error) {
	top, err := Top(ctx, dir)
	if err != nil {
		return ChangeSet{}, ErrNoRepo
	}
	cs := ChangeSet{Top: top, Base: "HEAD"}
	cs.Branch, _ = currentBranch(ctx, top)
	head, err := headCommit(ctx, top)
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
	top, err := Top(ctx, dir)
	if err != nil {
		return ChangeSet{}, ErrNoRepo
	}
	known := func() error {
		if _, err := git(ctx, top, "rev-parse", "--verify", "--quiet", "--end-of-options", base+"^{tree}"); err != nil {
			return fmt.Errorf("vcs: no revision %q", base)
		}
		return nil
	}
	if !fullHash(base) { // a hash can be nothing else: the listing fails without it
		if err := known(); err != nil {
			return ChangeSet{}, err
		}
	}
	cs := ChangeSet{Top: top, Base: base}
	cs.Branch, _ = currentBranch(ctx, top)
	listed, err := listChanges(ctx, top, cs, paths...)
	if err != nil && ctx.Err() == nil {
		if unknown := known(); unknown != nil {
			err = unknown
		}
	}
	return listed, err
}

// MergeBase is the commit rev and the others (of the repository holding
// dir) come from: with several others, the latest rev shares with any.
func MergeBase(ctx context.Context, dir, rev string, others ...string) (string, error) {
	return git(ctx, dir, append([]string{"merge-base", rev}, others...)...)
}

// DifferBetween are the files, of paths (from the top; none: any), that
// differ between two revisions.
func DifferBetween(ctx context.Context, dir, from, to string, paths ...string) (map[string]bool, error) {
	top, err := Top(ctx, dir)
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
	top, err := Top(ctx, dir)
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
	var err error
	if cs.Files, cs.Unpaired, err = diffPaths(ctx, top, nil, paths, cs.Base); err != nil {
		return ChangeSet{}, err
	}
	out, err := gitRaw(ctx, top, slices.Concat([]string{"--literal-pathspecs", "ls-files", "--others", "--exclude-standard", "-z", "--"}, paths)...)
	if err != nil {
		return ChangeSet{}, err
	}
	others := fields(out)
	moved, unpaired := movedUntracked(ctx, top, cs, others)
	cs.Unpaired = cs.Unpaired || unpaired
	from := map[string]bool{}
	for _, c := range moved {
		from[c.From] = true
	}
	cs.Files = slices.DeleteFunc(cs.Files, func(c Change) bool { return c.Status == Deleted && from[c.Path] })
	for _, p := range others {
		if c, ok := moved[p]; ok {
			cs.Files = append(cs.Files, c)
			continue
		}
		c := Change{Path: p, Status: Added, Added: lineCount(filepath.Join(top, filepath.FromSlash(p)))}
		if c.Added < 0 {
			c.Deleted = -1
		}
		cs.Files = append(cs.Files, c)
	}
	sortChanges(cs.Files)
	return cs, ctx.Err()
}

func sortChanges(files []Change) {
	slices.SortFunc(files, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
}

// diffPaths are the files that differ between revs (one: it and the
// working tree; two: the first and the second), of paths alone (none: every
// file), with their line counts; git runs in env (nil: this process's). It is
// the one place that says which file is another renamed: git's -M, of files
// tracked on both sides (untracked ones: movedUntracked). unpaired is
// ChangeSet.Unpaired.
func diffPaths(ctx context.Context, top string, env, paths []string, revs ...string) (files []Change, unpaired bool, err error) {
	if env == nil {
		env = os.Environ()
	}
	out, said, err := gitSaid(ctx, top, append(slices.Clip(env), "LC_ALL=C"), "",
		slices.Concat([]string{"--literal-pathspecs", "diff", "--no-ext-diff", "--no-textconv", "--raw", "--numstat", "-z", "-M"}, revs, []string{"--"}, paths)...)
	if err != nil {
		return nil, false, err
	}
	about := map[string]Change{}
	for f := fields(out); len(f) > 0; {
		// ":oldmode newmode oldhash newhash status", path; a renamed file's
		// old path before its new one.
		if raw, ok := strings.CutPrefix(f[0], ":"); ok {
			is := strings.Fields(raw)
			if len(is) != 5 || len(f) < 2 {
				return nil, false, errors.New("git diff: an answer that cannot be read")
			}
			c := Change{Path: f[1], Status: Status(is[4][0])}
			if f = f[2:]; c.Status == Renamed && len(f) > 0 {
				c.From, c.Path, c.Same, f = c.Path, f[0], is[4] == "R100", f[1:]
			}
			c.Mode = c.Status != Added && c.Status != Deleted && is[0] != is[1]
			about[c.Path] = c
			continue
		}
		// "added\tdeleted\tpath", "-\t-\tpath" for binary; a renamed
		// file's paths follow, the old one first.
		parts := strings.SplitN(f[0], "\t", 3)
		if len(parts) != 3 {
			break
		}
		path := parts[2]
		if f = f[1:]; path == "" && len(f) >= 2 {
			path, f = f[1], f[2:]
		}
		c, ok := about[path]
		if !ok {
			c = Change{Path: path, Status: Modified}
		}
		if c.Added, c.Deleted = count(parts[0]), count(parts[1]); c.Same {
			c.Added, c.Deleted = 0, 0 // a binary file's too
		}
		files = append(files, c)
	}
	sortChanges(files)
	return files, strings.Contains(said, "rename detection was skipped"), nil
}

// maxUntracked is the most untracked files looked through for a deleted
// one's new place.
const maxUntracked = 2000

// movedUntracked are those of others, untracked files, that a file cs lists
// as deleted was renamed to, by their paths: git pairs only files it knows
// of, so it is told of them in a copy of the index, thrown away after.
func movedUntracked(ctx context.Context, top string, cs ChangeSet, others []string) (moved map[string]Change, unpaired bool) {
	var names []string
	for _, c := range cs.Files {
		if c.Status == Deleted {
			names = append(names, c.Path)
		}
	}
	fresh := slices.DeleteFunc(slices.Clone(others), func(p string) bool { return strings.HasSuffix(p, "/") }) // a repository in this one
	if len(names) == 0 || len(fresh) == 0 {
		return nil, false
	}
	if len(fresh) > maxUntracked {
		return nil, true
	}
	w, err := workTreeOf(ctx, top)
	if err != nil {
		return nil, true
	}
	index := cmp.Or(os.Getenv("GIT_INDEX_FILE"), filepath.Join(w.gitDir, "index"))
	scratch, err := os.MkdirTemp("", "penne-index-")
	if err != nil {
		return nil, true
	}
	defer os.RemoveAll(scratch)
	copied := filepath.Join(scratch, "index")
	if err := copyIndex(index, copied); err != nil {
		return nil, true
	}
	env := append(os.Environ(), "GIT_INDEX_FILE="+copied)
	if _, _, err := gitSaid(ctx, top, env, strings.Join(fresh, "\x00"), "-c", "core.hooksPath="+os.DevNull, "-c", "core.splitIndex=false",
		"--literal-pathspecs", "add", "--intent-to-add", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
		return nil, true
	}
	if names = append(names, fresh...); len(names) > maxPathspecs {
		names = nil
	}
	files, unpaired, err := diffPaths(ctx, top, env, names, cs.Base)
	if err != nil {
		return nil, true
	}
	untracked := make(map[string]bool, len(fresh))
	for _, p := range fresh {
		untracked[p] = true
	}
	moved = map[string]Change{}
	for _, c := range files {
		if c.From != "" && untracked[c.Path] {
			moved[c.Path] = c
		}
	}
	return moved, unpaired
}

// maxPathspecs is the most files git is given by name.
const maxPathspecs = 500

// copyIndex copies an index with its time, by which git tells the files
// written since it was.
func copyIndex(from, to string) error {
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.WriteFile(to, data, 0o600); err != nil {
		return err
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}

// RenamedSince are the files of the working tree that holds dir that were
// renamed since base, among all its files.
func RenamedSince(ctx context.Context, dir, base string) ([]Change, error) {
	gone, err := gitRaw(ctx, dir, "diff", "--no-ext-diff", "--no-renames", "--diff-filter=D", "--name-only", "-z", base, "--")
	if err != nil || len(gone) == 0 { // most often: the rest reads every changed file
		return nil, err
	}
	cs, err := ChangesAgainst(ctx, dir, base)
	return slices.DeleteFunc(cs.Files, func(c Change) bool { return c.From == "" }), err
}

// Unpair lists as one file gone and one new the renamed files that apart
// reports.
func (cs *ChangeSet) Unpair(ctx context.Context, apart func(Change) bool) {
	var out []Change
	for _, c := range cs.Files {
		if c.From == "" || !apart(c) {
			out = append(out, c)
			continue
		}
		was, now := Change{Path: c.From, Status: Deleted, Added: -1, Deleted: -1}, Change{Path: c.Path, Status: Added}
		if base, err := ShowAt(ctx, cs.Top, c.From, cs.Base); err == nil {
			was.Added, was.Deleted = 0, len(base.Lines)
		}
		if now.Added = lineCount(filepath.Join(cs.Top, filepath.FromSlash(c.Path))); now.Added < 0 {
			now.Deleted = -1
		}
		out = append(out, was, now)
	}
	sortChanges(out)
	cs.Files = out
}

// mainHead is the commit the main working tree (the first `git worktree
// list` names) has checked out, unless top is that tree.
func mainHead(ctx context.Context, top string) (string, bool) {
	if info, err := os.Lstat(filepath.Join(top, ".git")); err == nil && info.IsDir() {
		return "", false // it is the main one
	}
	out, err := git(ctx, top, "worktree", "list", "--porcelain")
	if err != nil {
		return "", false
	}
	trees := parseWorktrees(out)
	if len(trees) == 0 || trees[0].Commit == "" || sameDir(trees[0].Top, top) {
		return "", false
	}
	return trees[0].Commit, true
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
