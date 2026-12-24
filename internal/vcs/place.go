package vcs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// Place is the working tree that holds dir (or its nearest folder that
// still exists) and the branch checked out there: a short commit when
// detached. ErrNoRepo outside a repository.
func Place(ctx context.Context, dir string) (top, branch string, err error) {
	for {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			break
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", "", ErrNoRepo
		}
		dir = up
	}
	top, err = git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return "", "", ErrNoRepo
	}
	if branch, err = currentBranch(ctx, dir); err != nil {
		branch, err = git(ctx, dir, "rev-parse", "--short", "HEAD")
	}
	return top, branch, err
}

// LinkedRepo is, for the top of a linked worktree, its repository's git
// folder, symlinks resolved ("" for any other folder). It reads two files.
func LinkedRepo(top string) string {
	b, err := os.ReadFile(filepath.Join(top, ".git")) // a folder in a main working tree
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if err != nil || !ok {
		return ""
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(top, gitDir)
	}
	common := commonDir(gitDir)
	if common == gitDir { // a submodule's
		return ""
	}
	return resolved(common)
}

// SharesRepo reports that gitDir, a repository's or a working tree's, is of
// the repository whose git folder LinkedRepo gave.
func SharesRepo(gitDir, repo string) bool {
	return gitDir != "" && repo != "" && resolved(commonDir(gitDir)) == repo
}

func resolved(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return filepath.Clean(dir)
}
