package vcs

import (
	"context"
	"path/filepath"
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
	top, err = git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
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
