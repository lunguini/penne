package vcs

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

// Stash is a stashed set of changes.
type Stash struct {
	Ref     string // stash@{n}
	Message string
	When    time.Time
}

// StashSave stashes the working tree's changes, staged and not, and
// untracked files with untracked; message names it ("" git's own). It
// reports false when there was nothing to stash: git makes no stash on a
// clean tree, and says so only without -q.
func StashSave(ctx context.Context, dir, message string, untracked bool) (bool, error) {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return false, err
	}
	before, _ := stashRef(ctx, top)
	args := []string{"stash", "push", "-q"}
	if untracked {
		args = append(args, "--include-untracked")
	}
	if message = strings.TrimSpace(strings.ReplaceAll(message, "\n", " ")); message != "" {
		args = append(args, "-m", message)
	}
	if _, err = branchGitWrite(ctx, top, args...); err != nil {
		return false, err
	}
	after, _ := stashRef(ctx, top)
	return after != "" && after != before, nil
}

// stashRef is the stash's latest commit ("" none).
func stashRef(ctx context.Context, top string) (string, error) {
	out, err := branchGit(ctx, top, "rev-parse", "-q", "--verify", "refs/stash")
	return strings.TrimSpace(string(out)), err
}

// Stashes lists the stashes, newest first.
func Stashes(ctx context.Context, dir string) ([]Stash, error) {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return nil, err
	}
	out, err := branchGit(ctx, top, "stash", "list", "-z", "--format=%gd%x1f%gs%x1f%ct")
	if err != nil {
		return nil, err
	}
	var list []Stash
	for _, rec := range fields(out) {
		parts := strings.Split(strings.TrimSpace(rec), "\x1f")
		if len(parts) != 3 {
			continue
		}
		s := Stash{Ref: parts[0], Message: parts[1]}
		if n, err := strconv.ParseInt(parts[2], 10, 64); err == nil {
			s.When = time.Unix(n, 0)
		}
		list = append(list, s)
	}
	return list, nil
}

// StashApply brings a stash's changes back into the working tree (and
// drops it with pop). A conflict stops it as a ConflictError.
func StashApply(ctx context.Context, dir, ref string, pop bool) error {
	if err := validStash(ref); err != nil {
		return err
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	verb := "apply"
	if pop {
		verb = "pop"
	}
	_, err = branchGitWrite(ctx, top, "stash", verb, "-q", "--index", ref)
	if err != nil && strings.Contains(err.Error(), "--index") { // the index could not be restored as it was: the changes alone
		_, err = branchGitWrite(ctx, top, "stash", verb, "-q", ref)
	}
	if err != nil && conflictCount(ctx, top) > 0 {
		return &ConflictError{Operation: "stash " + verb, Count: conflictCount(ctx, top), Err: err}
	}
	return err
}

// StashDrop deletes a stash.
func StashDrop(ctx context.Context, dir, ref string) error {
	if err := validStash(ref); err != nil {
		return err
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	_, err = branchGitWrite(ctx, top, "stash", "drop", "-q", ref)
	return err
}

func validStash(ref string) error {
	n, ok := strings.CutPrefix(ref, "stash@{")
	n, ok2 := strings.CutSuffix(n, "}")
	if _, err := strconv.Atoi(n); !ok || !ok2 || err != nil {
		return errors.New("invalid stash")
	}
	return nil
}

// MergeMessage is the message git prepared for the merge under way ("":
// none).
func MergeMessage(ctx context.Context, dir string) string {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return ""
	}
	path, err := branchGit(ctx, top, "rev-parse", "--git-path", "MERGE_MSG")
	if err != nil {
		return ""
	}
	p := strings.TrimSpace(string(path))
	if !strings.HasPrefix(p, "/") {
		p = top + "/" + p
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var kept []string
	for _, l := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(l, "#") {
			kept = append(kept, l)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// ContinueRebase goes on with a rebase stopped for conflicts, once they
// are resolved and staged.
func ContinueRebase(ctx context.Context, dir string) error {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	_, err = branchGitWrite(ctx, top, "rebase", "--continue")
	return operationError(ctx, top, "rebase", err)
}
