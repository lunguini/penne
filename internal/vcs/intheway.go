package vcs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// InTheWayError is git refusing to switch, pull, merge or rebase over work
// that is not committed, which it would overwrite.
type InTheWayError struct {
	Files     []string // changed files, then untracked ones
	Untracked bool     // some are untracked: a stash has to take those too
	Err       error    // git's own words
}

func (e *InTheWayError) Error() string { return e.Err.Error() }
func (e *InTheWayError) Unwrap() error { return e.Err }

// inTheWay is err, or an InTheWayError when that is what git said in top.
func inTheWay(ctx context.Context, top string, err error) error {
	const none, changed, untracked = 0, 1, 2
	var found InTheWayError
	listing, all := none, false
	for line := range strings.Lines(err.Error()) {
		line = strings.TrimRight(line, "\r\n")
		file := strings.TrimLeft(line, "\t ")
		switch {
		case strings.HasPrefix(line, "error: Your local changes to the following files would be overwritten"):
			listing = changed
		case strings.HasPrefix(line, "error: The following untracked working tree files would be "),
			strings.HasPrefix(line, "error: Updating the following directories would lose untracked files"):
			listing, found.Untracked = untracked, true
		case strings.HasPrefix(line, "error: cannot rebase: "), strings.HasPrefix(line, "error: cannot pull with rebase: "):
			listing, all = none, true // it names no file: any change is in its way
		case listing != none && file != line:
			found.Files = append(found.Files, file)
		default:
			listing = none
		}
	}
	if all {
		found.Files, _ = TrackedChanges(ctx, top)
	}
	if len(found.Files) == 0 {
		return err
	}
	found.Err = err
	return &found
}

// InTheWay is the files git would not switch to target over: the ones that
// differ there and are changed or untracked here, or are among edited, the
// paths (git's, from the top) about to be written. It is a forecast, for
// asking once before those are saved; git has the last word.
func InTheWay(ctx context.Context, dir, target string, edited []string) ([]string, error) {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return nil, err
	}
	out, err := branchGit(ctx, top, "diff-tree", "-r", "-z", "--name-only", "--no-renames", "HEAD", target, "--")
	if err != nil {
		return nil, err
	}
	differs := map[string]bool{}
	for _, path := range fields(out) {
		differs[path] = true
	}
	if len(differs) == 0 {
		return nil, nil
	}
	out, err = branchGit(ctx, top, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, row := range bytes.Split(out, []byte{0}) {
		if len(row) > 3 && differs[string(row[3:])] {
			paths = append(paths, string(row[3:]))
		}
	}
	for _, path := range edited {
		if differs[path] && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return paths, nil
}

// StashKeptError is a stash OverStash made and could not bring back whole:
// it is still in the list.
type StashKeptError struct {
	Done bool  // the work itself was done
	Err  error // why: the work's own failure, or the stash's
}

func (e *StashKeptError) Unwrap() error { return e.Err }

func (e *StashKeptError) Error() string {
	said := e.Err.Error()
	why := Why(said)
	var there []string // untracked files it did not write over
	for line := range strings.Lines(said) {
		if file, ok := strings.CutSuffix(strings.TrimSpace(line), " already exists, no checkout"); ok {
			there = append(there, file)
		}
	}
	switch len(there) {
	case 0:
	case 1:
		why = there[0] + " is there already"
	default:
		why = fmt.Sprintf("%s and %d more are there already", there[0], len(there)-1)
	}
	return why + "; your changes are in the stash"
}

// OverStash does work, and where git refuses it over uncommitted changes
// (InTheWayError) does it with those out of its way: stashed under message,
// and brought back after it. Work that fails has them brought back as well,
// except where it stopped with conflicts. Changes it cannot bring back stay
// in the stash, which a StashKeptError says.
func OverStash(ctx context.Context, dir, message string, work func(context.Context) error) error {
	err := work(ctx)
	var refused *InTheWayError
	if !errors.As(err, &refused) {
		return err
	}
	untracked := refused.Untracked
	err = overStash(ctx, dir, message, untracked, work)
	// A merge over staged changes names the untracked files only once those
	// are gone.
	if refused = nil; !untracked && errors.As(err, &refused) && refused.Untracked {
		if kept := (*StashKeptError)(nil); !errors.As(err, &kept) {
			return overStash(ctx, dir, message, true, work)
		}
	}
	return err
}

// overStash is OverStash with the stash made at once, of untracked files too
// with untracked.
func overStash(ctx context.Context, dir, message string, untracked bool, work func(context.Context) error) error {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	stash, err := stashPush(ctx, top, message, untracked)
	if err != nil {
		return err
	}
	failed := work(ctx)
	if stash == "" { // nothing was in the way any more
		return failed
	}
	if conflict := (*ConflictError)(nil); errors.As(failed, &conflict) {
		return &StashKeptError{Err: failed}
	}
	// Giving up here would leave them behind.
	back := stashPop(context.WithoutCancel(ctx), top, stash)
	switch {
	case back == nil:
		return failed
	case failed != nil:
		return &StashKeptError{Err: failed}
	}
	return &StashKeptError{Done: true, Err: back}
}

// stashPop brings back the stash whose commit is hash, wherever it is in
// the list by now: working trees of a repository share one.
func stashPop(ctx context.Context, top, hash string) error {
	list, err := stashCommits(ctx, top)
	if err != nil {
		return err
	}
	for _, st := range list {
		if st.hash == hash {
			return StashApply(ctx, top, st.ref, true)
		}
	}
	return errors.New("the stash is gone")
}

type stashCommit struct{ ref, hash, message string }

// stashCommits is the stash list with its commits, newest first.
func stashCommits(ctx context.Context, top string) ([]stashCommit, error) {
	out, err := branchGit(ctx, top, "stash", "list", "-z", "--format=%gd%x1f%H%x1f%gs")
	if err != nil {
		return nil, err
	}
	var list []stashCommit
	for _, rec := range fields(out) {
		if p := strings.SplitN(strings.TrimSpace(rec), "\x1f", 3); len(p) == 3 {
			list = append(list, stashCommit{p[0], p[1], p[2]})
		}
	}
	return list, nil
}

// stashPush stashes the changes in top and is the stash's commit ("" when
// there was nothing to stash).
func stashPush(ctx context.Context, top, message string, untracked bool) (string, error) {
	before, err := stashCommits(ctx, top)
	if err != nil {
		return "", err
	}
	args := []string{"stash", "push", "-q"}
	if untracked {
		args = append(args, "--include-untracked")
	}
	message = strings.TrimSpace(strings.ReplaceAll(message, "\n", " "))
	if message != "" {
		args = append(args, "-m", message)
	}
	if _, err = branchGitWrite(ctx, top, args...); err != nil {
		return "", err
	}
	after, err := stashCommits(ctx, top)
	if err != nil {
		return "", err
	}
	for _, st := range after {
		// Another working tree's may have come meanwhile.
		if strings.HasSuffix(st.message, message) && !slices.ContainsFunc(before, func(b stashCommit) bool { return b.hash == st.hash }) {
			return st.hash, nil
		}
	}
	return "", nil
}
