// Package workspace reads the project on disk: the file tree and file
// contents. It owns no UI state; the app stores results in its own State.
package workspace

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

// DefaultMaxEntries bounds a scan so a huge directory cannot stall the
// first frame or exhaust memory. A truncated scan is reported, never silent.
const DefaultMaxEntries = 50_000

// skipDirs are never listed. They are VCS metadata, not project content.
var skipDirs = map[string]bool{".git": true, ".hg": true, ".svn": true}

// Entry is one file or directory in the scanned tree. Path is relative to
// the scan root, slash-separated, and unique; the root itself has Path "".
//
// Ignored marks an entry gitignore rules exclude; it is listed so the app
// can show it, dimmed. An ignored directory is Pending: its children are
// not read until ScanDir asks for them, so a large ignored tree (build
// output, dependencies) costs nothing until someone opens it.
type Entry struct {
	Name     string
	Path     string
	Dir      bool
	Ignored  bool
	Pending  bool
	Repo     bool // the top of a git working tree (.git is in it)
	Children []Entry
}

// Tree is the result of a scan.
type Tree struct {
	Root      Entry
	Count     int  // entries listed below the root, ignored ones included
	Truncated bool // the scan stopped at the entry limit
	Ignored   int  // listed entries that gitignore rules exclude
}

// Scan walks root and returns its tree with directories first, then files,
// each group sorted case-insensitively. Ignored entries are listed and
// marked; ignored directories are not descended into (see Entry). It stops
// after maxEntries entries (DefaultMaxEntries when maxEntries <= 0) and
// marks the result truncated. Unreadable subdirectories are kept as empty
// directories rather than failing the whole scan; an unreadable root is an
// error.
func Scan(root string, maxEntries int) (Tree, error) {
	return ScanContext(context.Background(), root, maxEntries)
}

// ScanContext walks root like Scan and stops when ctx is cancelled.
func ScanContext(ctx context.Context, root string, maxEntries int) (Tree, error) {
	if err := ctx.Err(); err != nil {
		return Tree{}, err
	}
	if err := checkDir(root); err != nil {
		return Tree{}, err
	}
	s := scanner{ctx: ctx, repos: map[string]bool{}, root: root, max: limit(maxEntries)}
	t := Tree{Root: Entry{Name: filepath.Base(filepath.Clean(root)), Dir: true}}
	patterns, err := readPatternsContext(ctx, filepath.Join(root, ".git", "info", "exclude"), nil)
	if err != nil {
		return Tree{}, err
	}
	t.Root.Children = s.dir("", patterns, false)
	t.Root.Repo = s.repos[""]
	if s.err != nil {
		return Tree{}, s.err
	}
	t.Count, t.Truncated, t.Ignored = s.count, s.truncated, s.ignored
	return t, nil
}

// ScanDir lists the children of rel, an ignored directory a Scan left
// Pending: one level, every entry Ignored (git does not re-include inside
// an ignored directory), subdirectories Pending in turn.
func ScanDir(root, rel string, maxEntries int) (children []Entry, truncated bool, err error) {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return nil, false, errors.New("scan " + rel + ": path escapes workspace")
	}
	if err := checkDir(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
		return nil, false, err
	}
	s := scanner{ctx: context.Background(), repos: map[string]bool{}, root: root, max: limit(maxEntries)}
	return s.dir(rel, nil, true), s.truncated, nil
}

func limit(n int) int {
	if n <= 0 {
		return DefaultMaxEntries
	}
	return n
}

func checkDir(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return &fs.PathError{Op: "scan", Path: path, Err: errors.New("not a directory")}
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.ReadDir(1)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

type scanner struct {
	ctx       context.Context
	root      string
	max       int
	count     int
	truncated bool
	ignored   int
	repos     map[string]bool // folders with a .git
	err       error
}

// dir lists rel. Under an ignored parent everything is ignored and
// subdirectories stay Pending; otherwise rel's own .gitignore joins the
// inherited patterns and non-ignored subdirectories are walked.
func (s *scanner) dir(rel string, inherited []gitignore.Pattern, parentIgnored bool) []Entry {
	if err := s.ctx.Err(); err != nil {
		s.err = err
		return nil
	}
	des, err := readDirContext(s.ctx, filepath.Join(s.root, filepath.FromSlash(rel)))
	if err != nil {
		if s.ctx.Err() != nil {
			s.err = s.ctx.Err()
		}
		return nil
	}
	for _, de := range des {
		if de.Name() == ".git" {
			s.repos[rel] = true
		}
	}
	var ignore gitignore.Matcher
	var patterns []gitignore.Pattern
	if !parentIgnored {
		more, err := readPatternsContext(s.ctx, filepath.Join(s.root, filepath.FromSlash(rel), ".gitignore"), splitPath(rel))
		if err != nil {
			s.err = err
			return nil
		}
		patterns = append(slices.Clip(inherited), more...)
		ignore = gitignore.NewMatcher(patterns)
	}
	sort.SliceStable(des, func(i, j int) bool {
		di, dj := isDir(des[i]), isDir(des[j])
		if di != dj {
			return di
		}
		li, lj := strings.ToLower(des[i].Name()), strings.ToLower(des[j].Name())
		if li != lj {
			return li < lj
		}
		return des[i].Name() < des[j].Name()
	})
	var out []Entry
	for _, de := range des {
		if err := s.ctx.Err(); err != nil {
			s.err = err
			return out
		}
		if s.count >= s.max {
			s.truncated = true
			return out
		}
		dir := isDir(de)
		if dir && skipDirs[de.Name()] {
			continue
		}
		e := Entry{Name: de.Name(), Path: join(rel, de.Name()), Dir: dir}
		e.Ignored = parentIgnored || ignore.Match(splitPath(e.Path), dir)
		s.count++
		if e.Ignored {
			s.ignored++
		}
		switch {
		case dir && e.Ignored:
			e.Pending = true
		case dir:
			e.Children = s.dir(e.Path, patterns, false)
			e.Repo = s.repos[e.Path]
		}
		out = append(out, e)
	}
	return out
}

func readDirContext(ctx context.Context, path string) ([]fs.DirEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var entries []fs.DirEntry
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := f.ReadDir(256)
		entries = append(entries, batch...)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
	}
	return entries, nil
}

// isDir reports real directories only; symlinks are listed as files and
// never followed, so a link cycle cannot loop the scan.
func isDir(de fs.DirEntry) bool { return de.Type()&fs.ModeSymlink == 0 && de.IsDir() }

func join(rel, name string) string {
	if rel == "" {
		return name
	}
	return rel + "/" + name
}
