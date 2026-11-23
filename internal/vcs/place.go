package vcs

import (
	"context"
	"os"
	"path/filepath"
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
	if branch, err = git(ctx, dir, "symbolic-ref", "--short", "-q", "HEAD"); err != nil {
		branch, err = git(ctx, dir, "rev-parse", "--short", "HEAD")
	}
	return top, branch, err
}
