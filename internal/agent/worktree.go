package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/vcs"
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
		path, branch = filepath.Join(base, name), "penne/"+name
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

// maxLostNames is how many session names NewWorktree lets other sessions
// starting at the same time take before it gives up.
const maxLostNames = 16

// ErrUncommitted is a worktree holding changes no commit has (untracked
// files too): removing it would lose them.
var ErrUncommitted = errors.New("it has uncommitted changes")

// RemoveWorktree removes the linked worktree that holds dir: its folder
// goes, its branch and commits stay. It refuses the main working tree,
// and a worktree with uncommitted changes (ErrUncommitted); git's own
// remove, without --force, refuses those again.
func RemoveWorktree(ctx context.Context, dir string) error {
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("not in a git repository: %w", err)
	}
	own, err := git(ctx, top, "rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil {
		return err
	}
	common, err := git(ctx, top, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	if filepath.Clean(own) == filepath.Clean(common) {
		return errors.New("it is the repository's main working tree, not an agent's worktree")
	}
	dirty, err := git(ctx, top, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return err
	}
	if dirty != "" {
		return ErrUncommitted
	}
	_, err = git(ctx, filepath.Dir(common), "worktree", "remove", top)
	return err
}

// git runs git in dir and returns its trimmed output; a failure carries
// git's own message.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", slices.Concat(vcs.Quiet, args)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return "", err
		}
		return "", fmt.Errorf("%s", msg)
	}
	return strings.TrimSpace(string(out)), nil
}
