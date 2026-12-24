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
	"os/exec"
	"path"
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
	if b, batched := ctx.Value(batchKey{}).(*blobReader); batched {
		if data, ok, answered := b.blobAt(top, name, rev); answered {
			return asBase(path.Base(name), rev, data, ok, nil)
		}
	}
	out, ok, err := blobOf(ctx, top, filepath.Join(top, filepath.FromSlash(name)), name, rev)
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
	if b, batched := ctx.Value(batchKey{}).(*blobReader); batched {
		if data, ok, answered := b.blob(file, rev); answered {
			return data, ok, nil
		}
	}
	dir, name := filepath.Split(file)
	dir, prefix, err := showPrefix(ctx, dir)
	if err != nil {
		return nil, false, ErrNoRepo
	}
	return blobOf(ctx, dir, file, path.Join(prefix, name), rev)
}

// blobOf asks git, in dir, for the file it calls name at rev; file is where
// that is on disk.
func blobOf(ctx context.Context, dir, file, name, rev string) (data []byte, ok bool, err error) {
	spec := rev + ":" + name
	if _, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", spec); err != nil {
		return nil, false, ctx.Err() // not at rev
	}
	data, err = gitRaw(ctx, dir, "cat-file", "blob", spec)
	if err != nil {
		if _, notFile := ModeAt(ctx, file, rev); notFile != nil {
			err = notFile // a submodule
		}
	}
	return data, err == nil, err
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
	dir, rest := filepath.Clean(dir), ""
	for {
		prefix, err := git(ctx, dir, "rev-parse", "--show-prefix")
		if err == nil {
			return dir, path.Join(prefix, rest), nil
		}
		if _, statErr := os.Stat(dir); statErr == nil || !errors.Is(statErr, fs.ErrNotExist) || dir == filepath.Dir(dir) {
			return "", "", err
		}
		rest = path.Join(filepath.Base(dir), rest)
		dir = filepath.Dir(dir)
	}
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
	out, _, err := gitSaid(ctx, dir, nil, "", args...)
	return out, err
}

// gitSaid is gitRaw in an environment (nil: this process's), with in on its
// standard input, and what it said besides (its warnings).
func gitSaid(ctx context.Context, dir string, env []string, in string, args ...string) (out []byte, said string, err error) {
	cmd := exec.CommandContext(ctx, "git", slices.Concat(Quiet, args)...)
	cmd.Dir, cmd.Env = dir, env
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
