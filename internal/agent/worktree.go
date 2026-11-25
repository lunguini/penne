package agent

import (
	"context"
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
	for n := 1; n < 10_000; n++ {
		name := fmt.Sprintf("session-%d", n)
		path, branch = filepath.Join(base, name), "penne/"+name
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if _, err := git(ctx, top, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
			continue // the branch is left from an earlier session
		}
		if _, err := git(ctx, top, "worktree", "add", "-b", branch, path, "HEAD"); err != nil {
			return "", "", err
		}
		return path, branch, nil
	}
	return "", "", fmt.Errorf("no free session name in %s", base)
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
