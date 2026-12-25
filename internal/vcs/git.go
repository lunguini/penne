// Package vcs reads what review compares against from git: a file as it
// is in a commit. It runs the git command line, so it sees exactly what
// the user's git sees (config, worktrees, filters).
package vcs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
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
	workspace.Endings
}

// Show reads file (an absolute path) as it is at rev in the repository
// that holds it. A file the revision lacks — new, or in a repository
// with no commits yet — is New with no lines. The file and its folder
// may be gone from the working tree (a deletion is a change to review).
func Show(ctx context.Context, file, rev string) (Base, error) {
	out, ok, err := Blob(ctx, file, rev)
	return asBase(filepath.Base(file), rev, out, ok, err)
}

// ShowAt is Show of the file git calls name (slash-separated, from the
// repository's top), whatever the working tree at top has there: for a
// branch that is not checked out.
func ShowAt(ctx context.Context, top, name, rev string) (Base, error) {
	w, err := workTreeOf(ctx, top)
	if err != nil {
		return Base{}, err
	}
	out, ok, err := keptBlob(ctx, w, name, rev, func(rev string) ([]byte, bool, error) {
		if b, batched := ctx.Value(batchKey{}).(*blobReader); batched {
			if data, ok, answered := b.blobAt(top, name, rev); answered {
				return data, ok, nil
			}
		}
		return blobOf(ctx, top, filepath.Join(top, filepath.FromSlash(name)), name, rev)
	})
	return asBase(path.Base(name), rev, out, ok, err)
}

func asBase(name, rev string, out []byte, ok bool, err error) (Base, error) {
	if err != nil {
		return Base{}, err
	}
	if !ok {
		return Base{New: true, Rev: rev}, nil
	}
	f, err := workspace.Parse(name, out)
	if err != nil {
		return Base{}, err
	}
	return Base{Lines: f.Lines, Rev: rev, Endings: f.Endings}, nil
}

// Blob is file's (an absolute path's) content at rev as git keeps it; ok
// is false when rev has no such file.
func Blob(ctx context.Context, file, rev string) (data []byte, ok bool, err error) {
	dir, name := filepath.Split(file)
	w, dir, prefix, err := folderOf(ctx, dir)
	if err != nil {
		return nil, false, err
	}
	return keptBlob(ctx, w, path.Join(prefix, name), rev, func(rev string) ([]byte, bool, error) {
		if b, batched := ctx.Value(batchKey{}).(*blobReader); batched {
			if data, ok, answered := b.blob(file, rev); answered {
				return data, ok, nil
			}
		}
		return blobOf(ctx, dir, file, path.Join(prefix, name), rev)
	})
}

// blobOf asks git, in dir, for the file it calls name at rev; file is where
// that is on disk.
func blobOf(ctx context.Context, dir, file, name, rev string) (data []byte, ok bool, err error) {
	spec := rev + ":" + name
	if data, err = gitRaw(ctx, dir, "cat-file", "blob", spec); err == nil {
		return data, true, nil
	}
	if _, missing := git(ctx, dir, "rev-parse", "--verify", "--quiet", spec); missing != nil {
		return nil, false, ctx.Err() // not at rev
	}
	if _, notFile := ModeAt(ctx, file, rev); notFile != nil {
		err = notFile // a submodule
	}
	return nil, false, err
}

// HasRevision reports whether the repository that holds file (an absolute
// path, perhaps gone) has rev: a commit or a tree.
func HasRevision(ctx context.Context, file, rev string) bool {
	dir, _, err := showPrefix(ctx, filepath.Dir(file))
	if err != nil {
		return false
	}
	_, err = git(ctx, dir, "cat-file", "-e", rev)
	return err == nil
}

// ModeAt is the permissions file (an absolute path) has at rev: a file
// the revision lacks gets a new file's. One that is no regular file there
// (a link, a submodule) is an error.
func ModeAt(ctx context.Context, file, rev string) (fs.FileMode, error) {
	dir, name := filepath.Split(file)
	dir, prefix, err := showPrefix(ctx, dir)
	if err != nil {
		return 0, ErrNoRepo
	}
	out, err := git(ctx, dir, "--literal-pathspecs", "ls-tree", "--full-tree", rev, "--", path.Join(prefix, name))
	if err != nil {
		return 0, err
	}
	switch mode, _, _ := strings.Cut(out, " "); mode {
	case "", "100644":
		return 0o644, nil
	case "100755":
		return 0o755, nil
	default:
		return 0, fmt.Errorf("%s is not a regular file in %s", name, rev)
	}
}

// showPrefix is the nearest folder above dir (file's) that exists, for git
// to run in, and the path from the repository's top to dir: the folder's
// own prefix, plus what lies below it, which may be gone from the working
// tree.
func showPrefix(ctx context.Context, dir string) (string, string, error) {
	_, dir, prefix, err := folderOf(ctx, dir)
	return dir, prefix, err
}

// folderOf is showPrefix, and the working tree the folder is in.
func folderOf(ctx context.Context, dir string) (w workTree, at, prefix string, err error) {
	at, rest := filepath.Clean(dir), ""
	for {
		w, err := workTreeOf(ctx, at)
		if err == nil {
			return w, at, path.Join(w.prefix, rest), nil
		}
		if _, statErr := os.Stat(at); statErr == nil || !errors.Is(statErr, fs.ErrNotExist) || at == filepath.Dir(at) {
			return workTree{}, "", "", err
		}
		rest = path.Join(filepath.Base(at), rest)
		at = filepath.Dir(at)
	}
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := gitRaw(ctx, dir, args...)
	return strings.TrimSpace(string(out)), err
}

// currentBranch is the branch checked out in the tree at dir; an error when
// HEAD is detached.
func currentBranch(ctx context.Context, dir string) (string, error) {
	if w, err := workTreeOf(ctx, dir); err == nil {
		if branch, _, ok := readHead(w.gitDir); ok && branch != "" {
			return branch, nil
		} else if ok {
			return "", errDetached
		}
	}
	ref, err := git(ctx, dir, "symbolic-ref", "--quiet", "HEAD")
	return strings.TrimPrefix(ref, "refs/heads/"), err
}

var (
	errDetached = errors.New("HEAD is detached")
	errNoCommit = errors.New("no commit yet")
)

// headCommit is the commit checked out in the tree at dir; an error before
// the first.
func headCommit(ctx context.Context, dir string) (string, error) {
	if w, err := workTreeOf(ctx, dir); err == nil {
		if _, commit, ok := readHead(w.gitDir); ok && commit != "" {
			return commit, nil
		} else if ok {
			return "", errNoCommit
		}
	}
	return git(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD")
}

// readHead reads what is checked out from the files of gitDir alone: the
// branch ("" detached) and its commit ("" before its first). ok is false
// when they do not say it plainly (refs kept another way, say): git does.
func readHead(gitDir string) (branch, commit string, ok bool) {
	data, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", "", false
	}
	head := strings.TrimSpace(string(data))
	if ref, symbolic := strings.CutPrefix(head, "ref: "); !symbolic {
		return "", head, fullHash(head)
	} else if branch, ok = strings.CutPrefix(ref, "refs/heads/"); !ok || branch == ".invalid" {
		return "", "", false
	}
	commit = refCommit(gitDir, "refs/heads/"+branch)
	return branch, commit, commit == "" || fullHash(commit)
}

// Quiet are the options every git command runs with: no program the
// repository names watches its files (nothing was asked for yet), and a
// directory made to look like a bare repository is not one.
var Quiet = []string{"-c", "core.fsmonitor=false", "-c", "safe.bareRepository=explicit"}

// gitRaw runs git in dir; a failure carries git's own message.
func gitRaw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	out, _, err := gitSaid(ctx, dir, nil, "", args...)
	return out, err
}

// gitSaid is gitRaw in an environment (nil: this process's), with in on its
// standard input, and what it said besides (its warnings).
func gitSaid(ctx context.Context, dir string, env []string, in string, args ...string) (out []byte, said string, err error) {
	cmd := gitCommand(ctx, dir, env, args...)
	if in != "" {
		cmd.Stdin = strings.NewReader(in)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err = cmd.Output()
	said = strings.TrimSpace(stderr.String())
	switch {
	case err == nil:
		return out, said, nil
	case said != "":
		return nil, said, fmt.Errorf("git %s: %s", args[0], said)
	}
	return nil, "", fmt.Errorf("git %s: %w", args[0], err)
}
