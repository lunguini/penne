package vcs

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Tag is a tag and the commit it names.
type Tag struct {
	Name   string
	Commit string
	When   time.Time
}

// Worktree is another working tree of a repository: its top, and the
// branch checked out there ("" when detached at Commit). Gone, its folder
// no longer exists though git still counts its branch as checked out.
type Worktree struct {
	Top    string
	Branch string
	Commit string
	Gone   bool
}

// refFormat is a ref's record: its name, its commit (a tag's own object,
// then what it names), what a symbolic one points at, its upstream and its
// date.
const refFormat = "%(refname)%00%(objectname)%00%(*objectname)%00%(symref)%00%(upstream)%00%(creatordate:unix)"

// refRecord is one refFormat line.
type refRecord struct {
	name, commit, symref, upstream string
	when                           time.Time
}

func refRecords(out string) func(yield func(refRecord) bool) {
	return func(yield func(refRecord) bool) {
		for line := range strings.Lines(out) {
			parts := strings.Split(strings.TrimSuffix(line, "\n"), "\x00")
			if len(parts) != 6 {
				continue
			}
			r := refRecord{name: parts[0], commit: parts[1], symref: parts[3], upstream: parts[4]}
			if parts[2] != "" {
				r.commit = parts[2]
			}
			if n, err := strconv.ParseInt(parts[5], 10, 64); err == nil {
				r.when = time.Unix(n, 0)
			}
			if !yield(r) {
				return
			}
		}
	}
}

// readRefs fills state's branches and tags from for-each-ref's refFormat
// lines; recent is the branches' checkout order.
func readRefs(state *BranchState, out string, recent map[string]int) {
	at := map[string]string{} // the refs' commits
	for r := range refRecords(out) {
		at[r.name] = r.commit
	}
	checkedOut := map[string]string{}
	for _, w := range state.Worktrees {
		if w.Branch != "" {
			checkedOut[w.Branch] = w.Top
		}
	}
	followed := map[string]bool{}
	var remotes []Branch
	for r := range refRecords(out) {
		if name, ok := strings.CutPrefix(r.name, "refs/heads/"); ok {
			b := Branch{Name: name, Commit: r.commit, When: r.when, Recent: recent[name], Worktree: checkedOut[name],
				Current: !state.Detached && name == state.Branch}
			if r.upstream != "" {
				b.Upstream = strings.TrimPrefix(strings.TrimPrefix(r.upstream, "refs/remotes/"), "refs/heads/")
				followed[r.upstream] = true
				b.Tracked = at[r.upstream]
				b.Gone = b.Tracked == ""
				b.Counted = b.Tracked == b.Commit // nothing to walk
			}
			b.Unpushed = r.upstream == "" && len(state.Remotes) > 0 && !slices.ContainsFunc(state.Remotes, func(remote string) bool {
				_, has := at["refs/remotes/"+remote+"/"+name]
				return has
			})
			state.Local = append(state.Local, b)
		} else if name, ok := strings.CutPrefix(r.name, "refs/remotes/"); ok && r.symref == "" {
			remotes = append(remotes, Branch{Name: name, Commit: r.commit, When: r.when})
		} else if name, ok := strings.CutPrefix(r.name, "refs/tags/"); ok {
			state.Tags = append(state.Tags, Tag{Name: name, Commit: r.commit, When: r.when})
		}
	}
	for _, b := range remotes {
		if followed["refs/remotes/"+b.Name] {
			state.Followed = append(state.Followed, b)
		} else {
			state.Remote = append(state.Remote, b)
		}
	}
	slices.SortStableFunc(state.Tags, func(a, b Tag) int { return b.When.Compare(a.When) })
}

// TrackBranches counts how far each of the local branches names is ahead
// of and behind its upstream, in one git command. A branch with no
// upstream to count against is left out. The commits it counted are in the
// Branch, for a caller whose branches may have moved since.
func TrackBranches(ctx context.Context, dir string, names []string) ([]Branch, error) {
	if len(names) == 0 {
		return nil, nil
	}
	args := []string{"for-each-ref", "--format=%(refname)%00%(objectname)%00%(upstream)%00%(upstream:track,nobracket)"}
	for _, name := range names {
		args = append(args, "refs/heads/"+name)
	}
	out, err := branchGit(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	var counted []Branch
	for line := range strings.Lines(string(out)) {
		parts := strings.Split(strings.TrimSuffix(line, "\n"), "\x00")
		if len(parts) != 4 || parts[2] == "" || parts[3] == "gone" {
			continue
		}
		b := Branch{Name: strings.TrimPrefix(parts[0], "refs/heads/"), Commit: parts[1], Counted: true}
		b.Ahead, b.Behind = trackCounts(parts[3])
		counted = append(counted, b)
	}
	return counted, nil
}

// CountUnpushed counts, for each of branches never pushed, its commits that
// are on no remote, as Ahead, in one git command: it lists those commits
// with their parents, and each branch's are the ones its tip leads to.
func CountUnpushed(ctx context.Context, dir string, branches []Branch) []Branch {
	if len(branches) == 0 {
		return nil
	}
	var tips strings.Builder
	counts := map[string]int{} // by tip: branches made and not worked on share one
	for _, b := range branches {
		if _, listed := counts[b.Commit]; !listed {
			counts[b.Commit] = 0
			tips.WriteString(b.Commit + "\n")
		}
	}
	out, err := runBranchGitIn(ctx, readTimeout, dir, []byte(tips.String()), "rev-list", "--parents", "--stdin", "--not", "--remotes")
	if err != nil {
		return nil // not known
	}
	at := map[string]int{} // the commits listed
	var parents [][]string
	for line := range strings.Lines(string(out)) {
		if hashes := strings.Fields(line); len(hashes) > 0 {
			at[hashes[0]] = len(parents)
			parents = append(parents, hashes[1:])
		}
	}
	seen := make([]int, len(parents)) // the last walk that met each
	walk := 0
	for tip := range counts {
		walk++
		for next := []string{tip}; len(next) > 0; {
			i, listed := at[next[len(next)-1]]
			next = next[:len(next)-1]
			if listed && seen[i] != walk {
				seen[i] = walk
				counts[tip]++
				next = append(next, parents[i]...)
			}
		}
	}
	counted := make([]Branch, 0, len(branches))
	for _, b := range branches {
		counted = append(counted, Branch{Name: b.Name, Commit: b.Commit, Ahead: counts[b.Commit], Counted: true})
	}
	return counted
}

// remotesAndFirst are the names of the remotes of the repository at top, in
// order, and the branch git is configured to start repositories with (""
// not said).
func remotesAndFirst(ctx context.Context, top string) (remotes []string, first string, err error) {
	out, err := branchGit(ctx, top, "config", "-z", "--get-regexp", `^(remote\..*\.[^.]*|init\.defaultbranch)$`)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 { // neither is there
		return nil, "", nil
	} else if err != nil {
		return nil, "", err
	}
	for _, rec := range fields(out) {
		key, value, _ := strings.Cut(rec, "\n")
		if name, ok := strings.CutPrefix(key, "remote."); ok {
			remotes = append(remotes, name[:strings.LastIndexByte(name, '.')])
		} else {
			first = value // the last one said counts
		}
	}
	slices.Sort(remotes)
	return slices.Compact(remotes), first, nil
}

// trunkRefs is the repository's main branch, from the refs listed: the
// branch its remote's HEAD names (origin's, else another remote's), else
// first, which git is configured to start repositories with, else the first of
// the usual names there is. Its local ref comes first, then its remote one.
func trunkRefs(state BranchState, first, out string) []string {
	has, heads := map[string]bool{}, map[string]string{}
	for r := range refRecords(out) {
		if remote, ok := strings.CutSuffix(strings.TrimPrefix(r.name, "refs/remotes/"), "/HEAD"); ok && r.symref != "" {
			heads[remote] = r.symref
			continue
		}
		has[r.name] = true
	}
	remotes := slices.Clone(state.Remotes)
	if i := slices.Index(remotes, "origin"); i > 0 {
		remotes = slices.Insert(slices.Delete(remotes, i, i+1), 0, "origin")
	}
	for _, remote := range remotes {
		name, ok := strings.CutPrefix(heads[remote], "refs/remotes/"+remote+"/")
		if !ok || !has[heads[remote]] {
			continue
		}
		if has["refs/heads/"+name] {
			return []string{"refs/heads/" + name, heads[remote]}
		}
		return []string{heads[remote]}
	}
	var names []string
	if first != "" {
		names = append(names, first)
	}
	names = append(names, "main", "master", "trunk", "develop", "default")
	for _, name := range names {
		var refs []string
		if has["refs/heads/"+name] {
			refs = append(refs, "refs/heads/"+name)
		}
		for _, remote := range remotes {
			if ref := "refs/remotes/" + remote + "/" + name; has[ref] {
				refs = append(refs, ref)
				break
			}
		}
		if len(refs) > 0 {
			return refs
		}
	}
	return nil
}

// worktrees are the working trees of the repository at top, but for top's
// own (gitDir is its Git directory).
func worktrees(ctx context.Context, top, gitDir string) ([]Worktree, error) {
	if linked, _ := os.ReadDir(filepath.Join(commonDir(gitDir), "worktrees")); len(linked) == 0 {
		return nil, nil // as in most repositories
	}
	out, err := branchGit(ctx, top, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var trees []Worktree
	for _, w := range parseWorktrees(string(out)) {
		if w.Commit == "" { // a bare repository: no tree
			continue
		}
		if real, err := filepath.EvalSymlinks(w.Top); err == nil {
			w.Top = real
		} else {
			w.Gone = true
		}
		if w.Top != top {
			trees = append(trees, w)
		}
	}
	return trees, nil
}

// parseWorktrees reads git worktree list --porcelain: the main working tree
// (or the bare repository, which has no Commit) first.
func parseWorktrees(out string) []Worktree {
	var trees []Worktree
	for block := range strings.SplitSeq(out, "\n\n") {
		var w Worktree
		for line := range strings.SplitSeq(block, "\n") {
			switch key, value, _ := strings.Cut(line, " "); key {
			case "worktree":
				w.Top = value
			case "HEAD":
				w.Commit = value
			case "branch":
				w.Branch = strings.TrimPrefix(value, "refs/heads/")
			}
		}
		if w.Top != "" {
			trees = append(trees, w)
		}
	}
	return trees
}

// commonDir is the Git directory a linked worktree's gitDir shares with
// its repository: gitDir itself in the main one.
func commonDir(gitDir string) string {
	b, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return gitDir
	}
	common := strings.TrimSpace(string(b))
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitDir, common)
	}
	return common
}

// rebasedBranch is the branch the rebase under way in gitDir started from.
func rebasedBranch(gitDir string) string {
	for _, dir := range []string{"rebase-merge", "rebase-apply"} {
		if b, err := os.ReadFile(filepath.Join(gitDir, dir, "head-name")); err == nil {
			if name, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "refs/heads/"); ok {
				return name
			}
		}
	}
	return ""
}

// refsStamp is a mark of the refs in the Git directory common, from the
// times of its files alone: git replaces a ref's file whole, which its
// folder's time shows, so only the folders are looked at.
func refsStamp(common string) string {
	h := fnv.New64a()
	stat := func(path string) {
		if fi, err := os.Stat(path); err == nil {
			_, _ = fmt.Fprintf(h, "%s %d %d\n", path, fi.ModTime().UnixNano(), fi.Size())
		}
	}
	for _, name := range []string{"packed-refs", "config", "reftable/tables.list", "worktrees"} {
		stat(filepath.Join(common, filepath.FromSlash(name)))
	}
	trees, _ := os.ReadDir(filepath.Join(common, "worktrees")) // none: no other working tree
	for _, e := range trees {
		stat(filepath.Join(common, "worktrees", e.Name(), "HEAD"))
	}
	stampFolders(h, filepath.Join(common, "refs"))
	return strconv.FormatUint(h.Sum64(), 36)
}

// stampFolders adds dir's time and those of the folders under it to h.
func stampFolders(h io.Writer, dir string) {
	fi, err := os.Stat(dir)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(h, "%s %d\n", dir, fi.ModTime().UnixNano())
	entries, _ := os.ReadDir(dir) // gone meanwhile: the next look sees it
	for _, e := range entries {
		if e.IsDir() {
			stampFolders(h, filepath.Join(dir, e.Name()))
		}
	}
}

// Unmoved reports that dir's repository is as it was when ListBranches
// answered prior, from its files alone.
func Unmoved(ctx context.Context, dir string, prior BranchState) bool {
	now, err := Head(ctx, dir)
	return err == nil && prior.Stamp != "" && now.Top == prior.Top && now.Stamp == prior.Stamp && now.GitDir == prior.GitDir &&
		now.Branch == prior.Branch && now.Commit == prior.Commit && now.Operation == prior.Operation && now.Rebasing == prior.Rebasing &&
		now.headLog == prior.headLog &&
		!slices.ContainsFunc(prior.Worktrees, func(w Worktree) bool {
			_, err := os.Stat(w.Top)
			return (err != nil) != w.Gone
		})
}
