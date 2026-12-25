package vcs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
	if top, err = Top(ctx, dir); err != nil {
		return "", nil, err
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

// workTree is what git says of where a folder is.
type workTree struct {
	top    string      // the working tree's top
	prefix string      // the folder from there, slash-separated ("" at the top)
	gitDir string      // the tree's own Git directory
	git    os.FileInfo // the top's .git
}

// workTrees are the folders git was asked about, symlinks resolved: it is asked again only when
// what is on the way up from one is not as it was. Everything read of a
// repository begins with this question, and a process to be told the same
// would often be half of what it costs.
var workTrees sync.Map

// workTreeOf is the working tree that holds dir. ErrNoRepo outside one.
func workTreeOf(ctx context.Context, dir string) (workTree, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return workTree{}, ErrNoRepo
	}
	at, info := gitAbove(real)
	if info == nil && os.Getenv("GIT_DIR") == "" {
		return workTree{}, ErrNoRepo // git would find none either
	}
	if known, ok := workTrees.Load(real); ok {
		if w := known.(workTree); at == w.top && w.current(info) {
			return w, nil
		}
	}
	out, err := gitRaw(ctx, dir, "rev-parse", "--show-toplevel", "--absolute-git-dir", "--show-prefix")
	lines := strings.Split(string(out), "\n")
	if err != nil || len(lines) < 3 {
		workTrees.Delete(real)
		if ctx.Err() != nil {
			return workTree{}, ctx.Err()
		}
		return workTree{}, ErrNoRepo
	}
	w := workTree{top: lines[0], gitDir: lines[1], prefix: strings.TrimSuffix(lines[2], "/"), git: info}
	if info != nil && at == w.top { // else the repository keeps its files elsewhere
		workTrees.Store(real, w)
		above := w
		above.prefix = ""
		workTrees.Store(w.top, above)
	}
	return w, nil
}

// current reports that info, the top's .git as it is now, is the one git
// was asked about: a folder with a HEAD, or a linked tree's file as it was.
func (w workTree) current(info os.FileInfo) bool {
	if !os.SameFile(info, w.git) || !info.IsDir() && (info.Size() != w.git.Size() || !info.ModTime().Equal(w.git.ModTime())) {
		return false
	}
	_, err := os.Lstat(filepath.Join(w.gitDir, "HEAD"))
	return err == nil
}

// Top is the top of the working tree that holds dir. ErrNoRepo outside one.
func Top(ctx context.Context, dir string) (string, error) {
	w, err := workTreeOf(ctx, dir)
	return w.top, err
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
