package vcs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// NewWorktree makes a git worktree for a new agent session of the repo
// that holds dir: a new branch penne/session-N from HEAD, checked out in
// <repo>-agents/session-N beside the repo (outside it, so the workspace
// tree and the repo's status never see it). It returns the worktree's
// directory and branch.
func NewWorktree(ctx context.Context, dir string) (path, branch string, err error) {
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", fmt.Errorf("not in a git repository: %w", err)
	}
	base := filepath.Join(filepath.Dir(top), filepath.Base(top)+"-agents")
	taken := func(path, branch string) bool {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		_, err := git(ctx, top, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
		return err == nil // the branch is left from an earlier session
	}
	lost := 0 // names another session took between the look and the add
	for n := 1; n < 10_000; n++ {
		name := fmt.Sprintf("session-%d", n)
		path, branch = filepath.Join(base, name), sessionBranch+name
		if taken(path, branch) {
			continue
		}
		if _, err := git(ctx, top, "worktree", "add", "-b", branch, path, "HEAD"); err != nil {
			if lost++; lost <= maxLostNames && taken(path, branch) {
				continue
			}
			return "", "", err
		}
		return path, branch, nil
	}
	return "", "", fmt.Errorf("no free session name in %s", base)
}

// sessionBranch starts the name of a branch NewWorktree makes.
const sessionBranch = "penne/"

// SessionBranch reports branch as one NewWorktree made, by its name.
func SessionBranch(branch string) bool { return strings.HasPrefix(branch, sessionBranch+"session-") }

// maxLostNames is how many session names NewWorktree lets other sessions
// starting at the same time take before it gives up.
const maxLostNames = 16

// ErrUncommitted is a worktree holding changes no commit has (untracked
// files too): removing it would lose them.
var ErrUncommitted = errors.New("it has uncommitted changes")

// Losses are what removing a clean worktree deletes for good: git's own
// check passes over both.
type Losses struct {
	Ignored []string // files git ignores (.env), a folder of them as one ("node_modules/"), relative to the top
	Commits []string // commits no branch or tag has (a detached HEAD's), newest first: short hash and subject
}

// Within reports nothing in l that known does not name.
func (l Losses) Within(known Losses) bool {
	missing := func(have []string) func(string) bool {
		return func(x string) bool { return !slices.Contains(have, x) }
	}
	return !slices.ContainsFunc(l.Ignored, missing(known.Ignored)) && !slices.ContainsFunc(l.Commits, missing(known.Commits))
}

// ErrLosses is a worktree whose removal would lose something the caller
// did not name.
var ErrLosses = errors.New("it has ignored files or commits that would be lost")

// WorktreeLosses is what RemoveWorktree would lose in the linked worktree
// that holds dir. It refuses what RemoveWorktree refuses.
func WorktreeLosses(ctx context.Context, dir string) (Losses, error) {
	top, _, err := removable(ctx, dir)
	if err != nil {
		return Losses{}, err
	}
	return worktreeLosses(ctx, top)
}

func worktreeLosses(ctx context.Context, top string) (Losses, error) {
	ignored, err := gitRaw(ctx, top, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return Losses{}, err
	}
	l := Losses{Ignored: fields(ignored)}
	// Not --all: it counts HEAD itself.
	commits, err := git(ctx, top, "log", "--format=%h %s", "HEAD", "--not", "--branches", "--tags", "--remotes")
	if err != nil {
		return Losses{}, err
	}
	if commits != "" {
		l.Commits = strings.Split(commits, "\n")
	}
	return l, nil
}

// removable is the top of the linked worktree that holds dir and its
// repository's git folder. It refuses the main working tree, and a
// worktree with uncommitted changes (ErrUncommitted).
func removable(ctx context.Context, dir string) (top, common string, err error) {
	top, err = git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", fmt.Errorf("not in a git repository: %w", err)
	}
	own, err := git(ctx, top, "rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil {
		return "", "", err
	}
	common, err = git(ctx, top, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", "", err
	}
	if filepath.Clean(own) == filepath.Clean(common) {
		return "", "", errors.New("it is the repository's main working tree, not an agent's worktree")
	}
	dirty, err := git(ctx, top, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "", "", err
	}
	if dirty != "" {
		return "", "", ErrUncommitted
	}
	return top, common, nil
}

// RemoveWorktree removes the linked worktree that holds dir: its folder
// goes, its branch and commits stay. It refuses the main working tree,
// a worktree with uncommitted changes (ErrUncommitted; git's own remove,
// without --force, refuses those again), and one that would lose more than
// known names (ErrLosses).
func RemoveWorktree(ctx context.Context, dir string, known Losses) error {
	top, common, err := removable(ctx, dir)
	if err != nil {
		return err
	}
	losses, err := worktreeLosses(ctx, top)
	if err != nil {
		return err
	}
	if !losses.Within(known) {
		return ErrLosses
	}
	_, err = git(ctx, filepath.Dir(common), "worktree", "remove", top)
	return err
}
