package vcs

import (
	"context"
	"os"
	"path/filepath"
	"sync"
)

// FileState is how a file in the working tree differs from HEAD. A larger
// state is the stronger: a folder shows the strongest inside it.
type FileState uint8

const (
	FileClean FileState = iota
	FileUntracked
	FileAdded
	FileDeleted
	FileModified
	FileConflicted
)

// Statuses is the state of each changed file of the working tree that
// holds dir, by absolute path, untracked files included and ignored ones
// left out; top is the tree's top directory.
func Statuses(ctx context.Context, dir string) (top string, files map[string]FileState, err error) {
	if top, err = workTop(ctx, dir); err != nil {
		return "", nil, ErrNoRepo
	}
	out, err := gitRaw(ctx, top, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return "", nil, err
	}
	files = map[string]FileState{}
	for _, rec := range fields(out) {
		if len(rec) < 4 {
			continue
		}
		files[filepath.Join(top, filepath.FromSlash(rec[3:]))] = stateOf(rec[0], rec[1])
	}
	return top, files, nil
}

// workTops are the working trees git found folders in, by folder: Statuses is
// asked every few seconds, and a git process to be told the same is half its.
var workTops sync.Map

type workTree struct {
	real, top string      // the folder and the tree's top, symlinks resolved
	git       os.FileInfo // the top's .git
}

// workTop is the top of the working tree that holds dir, asked of git when
// what is on the way up from dir is not as it was.
func workTop(ctx context.Context, dir string) (string, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if known, ok := workTops.Load(dir); ok {
		if w := known.(workTree); w.real == real {
			if at, info := gitAbove(real); at == w.top && os.SameFile(info, w.git) {
				return w.top, nil
			}
		}
	}
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		workTops.Delete(dir)
		return "", err
	}
	if at, info := gitAbove(real); info != nil && at == top { // else the repository keeps its files elsewhere
		workTops.Store(dir, workTree{real: real, top: top, git: info})
	}
	return top, nil
}

// gitAbove is the nearest folder from dir up with a .git, and that .git.
func gitAbove(dir string) (string, os.FileInfo) {
	for {
		if info, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir, info
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", nil
		}
		dir = up
	}
}

// stateOf reads a porcelain status's index and work tree letters.
func stateOf(x, y byte) FileState {
	switch {
	case x == 'U' || y == 'U' || x == 'A' && y == 'A' || x == 'D' && y == 'D':
		return FileConflicted
	case x == '?':
		return FileUntracked
	case x == 'D' || y == 'D':
		return FileDeleted
	case x == 'A':
		return FileAdded
	}
	return FileModified
}
