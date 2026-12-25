package vcs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Area is where a change waits to be committed: what the next commit
// takes (the index), what it leaves (the working tree), or files git does
// not track yet; a conflict is neither until it is resolved.
type Area uint8

const (
	Staged Area = iota
	Unstaged
	Untracked
	Conflicted
)

// Entry is one file in one area. A file staged and then changed again is
// in two: Staged and Unstaged.
type Entry struct {
	Path   string // slash-separated, relative to the top
	Area   Area
	Status Status // Modified, Added, Deleted or Renamed
	From   string // Renamed: its path before, which is staged or unstaged with it
}

// Paths are the names git has to be told of to stage or unstage e.
func (e Entry) Paths() []string {
	if e.From == "" {
		return []string{e.Path}
	}
	return []string{e.Path, e.From}
}

// WorkTree is what a commit would take and what it would leave.
type WorkTree struct {
	Top     string
	Entries []Entry
	// States are the changed files as Statuses has them, by absolute path:
	// one git process answers both questions.
	States map[string]FileState
}

// Work reads the working tree that holds dir: each change by the area it
// is in, untracked files included, ignored ones left out.
func Work(ctx context.Context, dir string) (WorkTree, error) {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return WorkTree{}, err
	}
	out, err := branchGit(ctx, top, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--find-renames")
	if err != nil {
		return WorkTree{}, err
	}
	w := WorkTree{Top: top, States: map[string]FileState{}}
	for recs := fields(out); len(recs) > 0; {
		rec := recs[0]
		if recs = recs[1:]; len(rec) < 4 {
			continue
		}
		x, y, path, from := rec[0], rec[1], rec[3:], ""
		if (x == 'R' || y == 'R') && len(recs) > 0 { // the old path is a record of its own
			from, recs = recs[0], recs[1:]
		}
		if from != "" { // to Statuses, one file gone and one new
			w.States[filepath.Join(top, filepath.FromSlash(from))] = FileDeleted
			if x == 'R' {
				x = 'A'
			}
			if y == 'R' {
				y = 'A'
			}
		}
		w.States[filepath.Join(top, filepath.FromSlash(path))] = stateOf(x, y)
		x, y = rec[0], rec[1]
		in := func(area Area, c byte) Entry {
			e := Entry{Path: path, Area: area, Status: statusOf(c)}
			if c == 'R' {
				e.From = from
			}
			return e
		}
		switch {
		case stateOf(x, y) == FileConflicted:
			w.Entries = append(w.Entries, Entry{Path: path, Area: Conflicted, Status: Modified})
		case x == '?':
			w.Entries = append(w.Entries, Entry{Path: path, Area: Untracked, Status: Added})
		default:
			if x != ' ' {
				w.Entries = append(w.Entries, in(Staged, x))
			}
			if y != ' ' {
				w.Entries = append(w.Entries, in(Unstaged, y))
			}
		}
	}
	return w, nil
}

// statusOf reads one porcelain letter: a type change counts as modified.
func statusOf(c byte) Status {
	switch c {
	case 'A':
		return Added
	case 'D':
		return Deleted
	case 'R':
		return Renamed
	}
	return Modified
}

// Stage adds paths (relative to the top) to the index as they are in the
// working tree: changed, new or deleted.
func Stage(ctx context.Context, dir string, paths ...string) error {
	if len(paths) == 0 {
		return nil
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	_, err = branchGitWrite(ctx, top, append([]string{"--literal-pathspecs", "add", "-A", "--"}, paths...)...)
	return err
}

// Unstage takes paths out of the index back to HEAD's (out of it
// altogether before the first commit); the working tree keeps them.
func Unstage(ctx context.Context, dir string, paths ...string) error {
	if len(paths) == 0 {
		return nil
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	if _, err := headCommit(ctx, top); err != nil {
		_, err = branchGitWrite(ctx, top, append([]string{"--literal-pathspecs", "rm", "--cached", "-r", "-q", "--"}, paths...)...)
		return err
	}
	_, err = branchGitWrite(ctx, top, append([]string{"--literal-pathspecs", "reset", "-q", "HEAD", "--"}, paths...)...)
	return err
}

// SetIndex makes path's staged content data, as written (no filters): part
// of a file's changes staged, or unstaged. Its mode stays the index's, or
// is the working file's for a file new to the index.
func SetIndex(ctx context.Context, dir, path string, data []byte) error {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	if path == "" || strings.ContainsAny(path, "\x00\n") {
		return errors.New("invalid path")
	}
	mode := "100644"
	if out, err := branchGit(ctx, top, "--literal-pathspecs", "ls-files", "-s", "-z", "--", path); err == nil && len(out) > 6 {
		mode = string(out[:6])
	} else if info, err := os.Stat(filepath.Join(top, filepath.FromSlash(path))); err == nil && info.Mode()&0o111 != 0 {
		mode = "100755"
	}
	sum, err := runBranchGitIn(ctx, readTimeout, top, data, "hash-object", "-w", "--no-filters", "--stdin")
	if err != nil {
		return err
	}
	_, err = branchGitWrite(ctx, top, "update-index", "--add", "--cacheinfo", mode+","+strings.TrimSpace(string(sum))+","+path)
	return err
}

// Commit commits what is staged with message; amend replaces the last
// commit (its changes with the staged ones, its message with this).
// Hooks run as they do for the user's own commits.
func Commit(ctx context.Context, dir, message string, amend bool) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("write a commit message first")
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	args := []string{"commit", "-q", "--cleanup=strip", "-F", "-"}
	if amend {
		args = append(args, "--amend")
	}
	out, err := runBranchGitIn(ctx, 0, top, []byte(message), args...)
	if err == nil || ctx.Err() != nil {
		return err
	}
	// A hook's output is on git's standard error; what git itself refuses
	// (nothing to commit) it may print on the other.
	said := err.Error()
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(bytes.TrimSpace(out)) > 0 {
		said = HideSecrets(strings.TrimSpace(string(out)))
	}
	return &CommitError{Output: said}
}

// CommitError is a commit git did not make: Output is all it and its hooks
// printed.
type CommitError struct{ Output string }

func (e *CommitError) Error() string { return "Commit failed: " + Why(e.Output) }

// Messages are the last n commit messages on HEAD, newest first (none
// before the first commit).
func Messages(ctx context.Context, dir string, n int) ([]string, error) {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return nil, err
	}
	if _, err := headCommit(ctx, top); err != nil {
		return nil, nil //nolint:nilerr // no commits yet: no messages
	}
	out, err := branchGit(ctx, top, "log", "-z", "--format=%B", fmt.Sprintf("-n%d", n), "HEAD")
	if err != nil {
		return nil, err
	}
	var messages []string
	for _, m := range fields(out) {
		if m = strings.TrimSpace(m); m != "" {
			messages = append(messages, m)
		}
	}
	return messages, nil
}

// JoinLines is lines as a file's bytes: each line ended as crlf says, the
// last one too when final.
func JoinLines(lines []string, crlf, final bool) []byte {
	eol := "\n"
	if crlf {
		eol = "\r\n"
	}
	var b bytes.Buffer
	for i, l := range lines {
		b.WriteString(l)
		if i < len(lines)-1 || final {
			b.WriteString(eol)
		}
	}
	return b.Bytes()
}

// Discard throws away the working tree's unstaged changes to paths: they
// become what is staged. The caller keeps a copy.
func Discard(ctx context.Context, dir string, paths ...string) error {
	if len(paths) == 0 {
		return nil
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	_, err = branchGitWrite(ctx, top, append([]string{"--literal-pathspecs", "checkout", "--"}, paths...)...)
	return err
}
