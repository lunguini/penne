// Package vcs reads what review compares against from git: a file as it
// is in a commit. It runs the git command line, so it sees exactly what
// the user's git sees (config, worktrees, filters).
package vcs

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/workspace"
)

// ErrNoRepo is returned for a file outside any git repository.
var ErrNoRepo = errors.New("not in a git repository")

// Base is a file's committed version.
type Base struct {
	Lines []string
	New   bool   // the commit has no such file (Lines is empty)
	Rev   string // the revision read, as given
}

// Show reads file (an absolute path) as it is at rev in the repository
// that holds it. A file the revision lacks — new, or in a repository
// with no commits yet — is New with no lines.
func Show(ctx context.Context, file, rev string) (Base, error) {
	dir, name := filepath.Split(file)
	prefix, err := git(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return Base{}, ErrNoRepo
	}
	spec := rev + ":" + prefix + name
	if _, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", spec); err != nil {
		return Base{New: true, Rev: rev}, nil //nolint:nilerr // not at rev: the file is new there
	}
	out, err := gitRaw(ctx, dir, "cat-file", "blob", spec)
	if err != nil {
		return Base{}, err
	}
	f, err := workspace.Parse(name, out)
	if err != nil {
		return Base{}, err
	}
	return Base{Lines: f.Lines, Rev: rev}, nil
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := gitRaw(ctx, dir, args...)
	return strings.TrimSpace(string(out)), err
}

func currentBranch(ctx context.Context, dir string) (string, error) {
	ref, err := git(ctx, dir, "symbolic-ref", "--quiet", "HEAD")
	return strings.TrimPrefix(ref, "refs/heads/"), err
}

// Quiet are the options every git command runs with: no program the
// repository names watches its files (nothing was asked for yet), and a
// directory made to look like a bare repository is not one.
var Quiet = []string{"-c", "core.fsmonitor=false", "-c", "safe.bareRepository=explicit"}

// gitRaw runs git in dir; a failure carries git's own message.
func gitRaw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", slices.Concat(Quiet, args)...)
	cmd.Dir = dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("git %s: %s", args[0], msg)
		}
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}
