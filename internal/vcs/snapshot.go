package vcs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/lunguini/penne/internal/workspace"
)

// Snapshot is how a working tree was at a moment, for the cost of one git
// status: the commit checked out, and the hash of each file that differed
// from it. It holds no content.
type Snapshot struct {
	Top  string    `json:"top"`
	Head string    `json:"head"` // the commit checked out (the empty tree before the first)
	Done time.Time `json:"done"` // when the last file was read
	// Files are the files that differed from Head, untracked ones too, by
	// path from the top: their content's SHA-256 in hex, "" for one that
	// was gone, unread for one it did not read.
	Files map[string]string `json:"files,omitempty"`
}

// unread marks a file a Snapshot lists without its content: no regular
// file, or past what one reads.
const unread = "?"

// What one Snapshot reads at most, so a tree full of new files stays cheap.
const (
	maxSnapshotFiles = 2000
	maxSnapshotBytes = 64 << 20
)

// TakeSnapshot reads the working tree that holds dir.
func TakeSnapshot(ctx context.Context, dir string) (Snapshot, error) {
	head, err := Head(ctx, dir)
	if err != nil {
		return Snapshot{}, err
	}
	work, err := Work(ctx, dir)
	if err != nil {
		return Snapshot{}, err
	}
	sn := Snapshot{Top: work.Top, Head: head.Commit, Files: map[string]string{}}
	if sn.Head == "" {
		sn.Head = emptyTree
	}
	files, budget := 0, int64(maxSnapshotBytes)
	for _, e := range work.Entries {
		if ctx.Err() != nil {
			return Snapshot{}, ctx.Err()
		}
		if _, ok := sn.Files[e.Path]; ok {
			continue // staged, then changed again
		}
		path := filepath.Join(sn.Top, filepath.FromSlash(e.Path))
		sn.Files[e.Path] = unread
		switch fi, err := os.Lstat(path); {
		case errors.Is(err, fs.ErrNotExist):
			sn.Files[e.Path] = ""
		case err != nil || !fi.Mode().IsRegular() || files >= maxSnapshotFiles || fi.Size() > budget:
		default:
			files++
			budget -= fi.Size()
			if sum, err := hashFile(path); err == nil {
				sn.Files[e.Path] = sum
			}
		}
	}
	sn.Done = time.Now()
	return sn, nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Moved reports, of a file that differed from Head when the snapshot was
// taken (path, from the top), whether it is another now. One the snapshot
// did not read is judged by when it was written.
func (sn Snapshot) Moved(path string) bool {
	was, file := sn.Files[path], filepath.Join(sn.Top, filepath.FromSlash(path))
	fi, err := os.Lstat(file)
	switch {
	case err != nil:
		return was != ""
	case was == unread:
		return fi.ModTime().After(sn.Done)
	case was == "" || !fi.Mode().IsRegular():
		return true
	}
	sum, err := hashFile(file)
	return err != nil || sum != was
}

// Had reports file (an absolute path) as content when the snapshot was
// taken, or as missing then (gone). Whatever it cannot tell is an error or
// false.
func (sn Snapshot) Had(ctx context.Context, file string, content []byte, gone bool) (bool, error) {
	rel, ok := sn.Rel(file)
	if !ok {
		return false, nil
	}
	if was, ok := sn.Files[rel]; ok {
		if gone || was == "" || was == unread {
			return gone && was == "", nil
		}
		sum := sha256.Sum256(content)
		return was == hex.EncodeToString(sum[:]), nil
	}
	base, err := Show(ctx, file, sn.Head)
	if err != nil || gone || base.New {
		return err == nil && gone && base.New, err
	}
	// By line: a checkout may write other line endings than git keeps.
	f, err := workspace.Parse(rel, content)
	if err != nil {
		return false, err
	}
	return slices.Equal(f.Lines, base.Lines), nil
}

// Rel is file's (an absolute path's) path from the top, if it is in the
// tree.
func (sn Snapshot) Rel(file string) (string, bool) {
	dir, top := filepath.Dir(file), sn.Top
	for _, p := range []*string{&dir, &top} {
		if real, err := filepath.EvalSymlinks(*p); err == nil {
			*p = real
		}
	}
	rel, ok := workspace.Within(top, filepath.Join(dir, filepath.Base(file)))
	return filepath.ToSlash(rel), ok
}

// Dirty reports a file (path, from the top) that differed from Head.
func (sn Snapshot) Dirty(path string) bool {
	_, ok := sn.Files[path]
	return ok
}
