package vcs

import (
	"bufio"
	"bytes"
	"container/heap"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// RefKind is what a ref a log shows on a commit is.
type RefKind uint8

const (
	RefHead   RefKind = iota // HEAD, detached
	RefBranch                // a local branch (Current: checked out)
	RefRemote                // a remote-tracking branch
	RefTag
)

// Ref is a name on a commit: a branch, a tag, a detached HEAD.
type Ref struct {
	Name    string // short: main, origin/main, v1.0
	Kind    RefKind
	Current bool // the branch checked out
}

// LogCommit is a commit as the log lists it.
type LogCommit struct {
	CommitInfo
	Parents []string
	Refs    []Ref
}

// LogFilter is what a log lists. Refs are where its commits are reached
// from, together: none is every branch, remote and tag (and HEAD); "HEAD"
// the current branch; a ref ending in "/" every ref under it
// ("refs/heads/agents/"); otherwise a ref or a commit. Without leaves out
// what those refs reach (a feature branch without the main one: its own
// commits). One that no longer exists counts for nothing.
// Author and Text match without case, as fixed strings: Text a message,
// or a commit whose hash starts with it. Path limits it to the commits
// that changed a file or folder (slash-separated, from the repository's
// top). A zero Since or Until is no bound. Max, when above zero, lists
// only that many commits, the first in git's order.
type LogFilter struct {
	Refs         []string
	Without      []string
	Author       string
	Text         string
	Path         string
	Since, Until time.Time
	Max          int
}

// All reports a filter that lists every commit.
func (f LogFilter) All() bool {
	return len(f.Refs) == 0 && len(f.Without) == 0 && f.Author == "" && f.Text == "" && f.Path == "" && f.Since.IsZero() && f.Until.IsZero()
}

// Lines reports a filter whose commits keep their lines to their
// parents: git rewrites a commit's parents to the nearest one listed
// for a branch and a path, but not for an author, a text or dates.
func (f LogFilter) Lines() bool {
	return f.Author == "" && f.Text == "" && f.Since.IsZero() && f.Until.IsZero()
}

// LogBatch is some of a log's commits, in order; the last one is Done
// (with Err when the log could not be read whole).
type LogBatch struct {
	Commits []LogCommit
	Done    bool
	Err     error
}

// logFormat is a commit's record: hash, parents, author, email, time,
// refs and subject, a unit separator between them.
const logFormat = "%H%x1f%P%x1f%an%x1f%ae%x1f%at%x1f%D%x1f%s"

// Log lists the commits of dir's repository that f asks for in git's
// own order, newest first as it walks (so the first come at once, however
// long the history; a commit dated before its parent can come after it:
// TopoOrder puts such a list right), giving them to emit
// batch commits at a time as git writes them, until the context is
// cancelled. The last batch is Done.
func Log(ctx context.Context, dir string, f LogFilter, batch int, emit func(LogBatch)) {
	err := streamLog(ctx, dir, f, max(batch, 1), emit)
	emit(LogBatch{Done: true, Err: err})
}

func streamLog(ctx context.Context, dir string, f LogFilter, batch int, emit func(LogBatch)) error {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	_, err = branchGit(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD")
	args, err := logArgs(ctx, top, f, err == nil)
	if err != nil || args == nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "git", slices.Concat(Quiet, []string{"--no-optional-locks", "-C", top}, args)...)
	cmd.Env = branchEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 64*1024), 16*1024*1024)
	scan.Split(splitNUL)
	var commits []LogCommit
	for ctx.Err() == nil && scan.Scan() {
		if c, ok := parseLogRecord(scan.Text()); ok {
			commits = append(commits, c)
		}
		if len(commits) >= batch {
			emit(LogBatch{Commits: commits})
			commits = nil
		}
	}
	if len(commits) > 0 && ctx.Err() == nil {
		emit(LogBatch{Commits: commits})
	}
	_, _ = bufio.NewReader(out).WriteTo(discard{}) // let git finish after a bad record
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return errors.New(msg)
		}
		return fmt.Errorf("git log: %w", err)
	}
	return scan.Err()
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// logArgs is the git log command f asks for; nil with no error when it
// can list nothing. A HEAD with no commit yet (head false) is left out.
func logArgs(ctx context.Context, top string, f LogFilter, head bool) ([]string, error) {
	args := []string{"log", "-z", "--ignore-missing", "--parents", "--decorate=full", "--format=" + logFormat}
	if f.Author != "" {
		args = append(args, "--author="+f.Author)
	}
	if !f.Since.IsZero() {
		args = append(args, fmt.Sprintf("--since=@%d", f.Since.Unix()))
	}
	if !f.Until.IsZero() {
		args = append(args, fmt.Sprintf("--until=@%d", f.Until.Unix()))
	}
	if f.Author != "" || f.Text != "" {
		args = append(args, "--regexp-ignore-case", "--fixed-strings")
	}
	if f.Max > 0 {
		args = append(args, "--max-count="+strconv.Itoa(f.Max))
	}
	revs, err := logRevs(f, head)
	if err != nil || len(revs) == 0 {
		return nil, err
	}
	if f.Text != "" {
		if hash, ok := commitNamed(ctx, top, f.Text); ok {
			revs = []string{"--no-walk", hash} // a hash: that commit, if the other filters keep it
		} else {
			args = append(args, "--grep="+f.Text)
		}
	}
	args = append(args, revs...)
	args = append(args, "--")
	if f.Path != "" {
		args = append(args, f.Path)
	}
	return args, nil
}

// logRevs is where f's log starts and stops, as git log's arguments; none
// when it starts nowhere.
func logRevs(f LogFilter, head bool) ([]string, error) {
	var revs []string
	if len(f.Refs) == 0 {
		revs = []string{"--branches", "--remotes", "--tags"}
		if head {
			revs = append(revs, "HEAD")
		}
	}
	for _, ref := range slices.Concat(f.Refs, f.Without) {
		if ref == "" || strings.HasPrefix(ref, "-") || strings.HasPrefix(ref, "^") || strings.ContainsAny(ref, "\x00\n\r*?[") {
			return nil, errors.New("invalid branch")
		}
	}
	for _, ref := range f.Refs {
		switch {
		case ref == "HEAD" && !head:
		case strings.HasSuffix(ref, "/"):
			revs = append(revs, "--glob="+ref+"*")
		default:
			revs = append(revs, ref)
		}
	}
	if len(revs) == 0 {
		return nil, nil
	}
	for _, ref := range f.Without {
		revs = append(revs, "^"+ref)
	}
	return revs, nil
}

// commitNamed is the commit whose hash starts with text (at least four
// hex digits), if one does.
func commitNamed(ctx context.Context, top, text string) (string, bool) {
	text = strings.ToLower(strings.TrimSpace(text))
	if len(text) < 4 || len(text) > 40 || !isHex(text) {
		return "", false
	}
	out, err := branchGit(ctx, top, "rev-parse", "--verify", "--quiet", "--end-of-options", text+"^{commit}")
	hash := strings.TrimSpace(string(out))
	return hash, err == nil && strings.HasPrefix(hash, text)
}

func splitNUL(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, 0); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// parseLogRecord reads one logFormat record. With --parents git puts
// the parents after the hash too; the format's own field is read.
func parseLogRecord(rec string) (LogCommit, bool) {
	parts := strings.Split(strings.TrimLeft(rec, "\n"), "\x1f")
	if len(parts) != 7 {
		return LogCommit{}, false
	}
	hash, _, _ := strings.Cut(parts[0], " ")
	if !isHex(hash) || hash == "" {
		return LogCommit{}, false
	}
	c := LogCommit{CommitInfo: CommitInfo{Hash: hash, Author: parts[2], Email: parts[3], Summary: parts[6]}}
	c.Parents = strings.Fields(parts[1])
	if n, err := strconv.ParseInt(parts[4], 10, 64); err == nil {
		c.When = time.Unix(n, 0)
	}
	c.Refs = parseRefs(parts[5])
	return c, true
}

// parseRefs reads a --decorate=full %D: "HEAD -> refs/heads/main,
// tag: refs/tags/v1, refs/remotes/origin/main". The branch checked out
// comes first, then local branches, remotes and tags.
func parseRefs(d string) []Ref {
	var refs []Ref
	for item := range strings.SplitSeq(d, ", ") {
		item = strings.TrimSpace(item)
		switch {
		case item == "":
		case item == "HEAD":
			refs = append(refs, Ref{Name: "HEAD", Kind: RefHead})
		case strings.HasPrefix(item, "HEAD -> "):
			refs = append(refs, Ref{Name: strings.TrimPrefix(strings.TrimPrefix(item, "HEAD -> "), "refs/heads/"), Kind: RefBranch, Current: true})
		case strings.HasPrefix(item, "tag: "):
			refs = append(refs, Ref{Name: strings.TrimPrefix(strings.TrimPrefix(item, "tag: "), "refs/tags/"), Kind: RefTag})
		case strings.HasPrefix(item, "refs/heads/"):
			refs = append(refs, Ref{Name: strings.TrimPrefix(item, "refs/heads/"), Kind: RefBranch})
		case strings.HasPrefix(item, "refs/remotes/"):
			name := strings.TrimPrefix(item, "refs/remotes/")
			if remote, branch, _ := strings.Cut(name, "/"); remote == "" || branch != "HEAD" { // the remote's own HEAD
				refs = append(refs, Ref{Name: name, Kind: RefRemote})
			}
		}
	}
	slices.SortStableFunc(refs, func(a, b Ref) int {
		if a.Current != b.Current {
			if a.Current {
				return -1
			}
			return 1
		}
		return int(a.Kind) - int(b.Kind)
	})
	return refs
}

// CommitChanges is what commit hash changed: its files against its first
// parent (parent; "" for a root commit, against nothing), with their line
// counts. Base is the parent compared against.
func CommitChanges(ctx context.Context, dir, hash, parent string) (ChangeSet, error) {
	if !isHex(hash) || hash == "" || parent != "" && !isHex(parent) {
		return ChangeSet{}, fmt.Errorf("invalid commit %q", hash)
	}
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ChangeSet{}, ErrNoRepo
	}
	base := parent
	if base == "" {
		base = emptyTree
	}
	cs := ChangeSet{Top: top, Base: base}
	cs.Files, cs.Unpaired, err = diffPaths(ctx, top, nil, nil, base, hash)
	return cs, err
}

// Authors are the people who made the commits of dir's repository, each
// once, by how many commits they made.
func Authors(ctx context.Context, dir string) ([]string, error) {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return nil, err
	}
	if _, err := branchGit(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return nil, nil //nolint:nilerr // no commits yet
	}
	out, err := branchGit(ctx, top, "shortlog", "-sn", "--branches", "--remotes", "--tags", "HEAD")
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.SplitSeq(string(out), "\n") {
		if _, name, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// CommitsBetween counts the commits reachable from to but not from
// from: those a branch at to loses when it moves to from.
func CommitsBetween(ctx context.Context, dir, from, to string) (int, error) {
	if !isHex(from) || from == "" || to != "HEAD" && !isHex(to) {
		return 0, fmt.Errorf("invalid commits %q..%q", from, to)
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return 0, err
	}
	out, err := branchGit(ctx, top, "rev-list", "--count", from+".."+to, "--")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// CheckoutRevision checks out commit hash, leaving HEAD detached.
func CheckoutRevision(ctx context.Context, dir, hash string) error {
	if !isHex(hash) || hash == "" {
		return fmt.Errorf("invalid commit %q", hash)
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	_, err = branchGitWrite(ctx, top, "switch", "--detach", "--no-guess", hash)
	return err
}

// CreateTag tags commit hash as name (a lightweight tag).
func CreateTag(ctx context.Context, dir, name, hash string) error {
	if !isHex(hash) || hash == "" {
		return fmt.Errorf("invalid commit %q", hash)
	}
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, "\x00\n\r") {
		return errors.New("invalid tag name")
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	if _, err := branchGit(ctx, top, "check-ref-format", "refs/tags/"+name); err != nil {
		return errors.New("invalid tag name")
	}
	_, err = branchGitWrite(ctx, top, "tag", "--", name, hash)
	return err
}

// CherryPick applies commit hash onto the current branch as a new
// commit; a merge commit is applied as its change from its first parent.
// Conflicts stop it as a ConflictError.
func CherryPick(ctx context.Context, dir, hash string, merge bool) error {
	return applyCommit(ctx, dir, "cherry-pick", hash, merge)
}

// Revert commits the undoing of commit hash on the current branch; a
// merge commit's change from its first parent is undone. Conflicts stop
// it as a ConflictError.
func Revert(ctx context.Context, dir, hash string, merge bool) error {
	return applyCommit(ctx, dir, "revert", hash, merge)
}

func applyCommit(ctx context.Context, dir, verb, hash string, merge bool) error {
	if !isHex(hash) || hash == "" {
		return fmt.Errorf("invalid commit %q", hash)
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	args := []string{verb}
	if verb == "revert" {
		args = append(args, "--no-edit")
	}
	if merge {
		args = append(args, "-m", "1")
	}
	_, err = branchGitWrite(ctx, top, append(args, hash)...)
	return operationError(ctx, top, verb, err)
}

// ResetMode is how Reset moves the current branch.
type ResetMode string

const (
	ResetSoft  ResetMode = "soft"  // the index and files are kept: the changes are staged
	ResetMixed ResetMode = "mixed" // the files are kept, the index reset: the changes are unstaged
	ResetHard  ResetMode = "hard"  // the index and files are reset: every change is lost
	ResetKeep  ResetMode = "keep"  // the files are reset where the commits changed them, refused over local changes there
)

// Reset moves the current branch (or a detached HEAD) to commit hash.
func Reset(ctx context.Context, dir, hash string, mode ResetMode) error {
	if !isHex(hash) || hash == "" {
		return fmt.Errorf("invalid commit %q", hash)
	}
	switch mode {
	case ResetSoft, ResetMixed, ResetHard, ResetKeep:
	default:
		return fmt.Errorf("invalid reset mode %q", mode)
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	_, err = branchGitWrite(ctx, top, "reset", "--"+string(mode), hash, "--")
	return err
}

// TopoOrder is commits with every child before its parents, otherwise in
// the order given: git's own order put right where a commit came before
// one of its children (clocks that disagree). It reports whether it had
// to move any.
func TopoOrder(commits []LogCommit) ([]LogCommit, bool) {
	index := make(map[string]int, len(commits))
	for i, c := range commits {
		index[c.Hash] = i
	}
	children := make([]int, len(commits)) // listed children not yet placed
	moved := false
	for i, c := range commits {
		for _, p := range c.Parents {
			if j, ok := index[p]; ok {
				children[j]++
				moved = moved || j < i
			}
		}
	}
	if !moved {
		return commits, false
	}
	// Kahn's walk, the earliest commit in the given order first.
	ready := &intHeap{}
	for i := range commits {
		if children[i] == 0 {
			heap.Push(ready, i)
		}
	}
	out := make([]LogCommit, 0, len(commits))
	for ready.Len() > 0 {
		i := heap.Pop(ready).(int)
		out = append(out, commits[i])
		for _, p := range commits[i].Parents {
			if j, ok := index[p]; ok {
				if children[j]--; children[j] == 0 {
					heap.Push(ready, j)
				}
			}
		}
	}
	return out, true
}

type intHeap []int

func (h intHeap) Len() int           { return len(h) }
func (h intHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h intHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *intHeap) Push(x any)        { *h = append(*h, x.(int)) }
func (h *intHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}
