// Package workspace reads the project on disk: the file tree and file
// contents. It owns no UI state; the app stores results in its own State.
package workspace

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

// DefaultBudget is how many entries a scan lists before it stops reading
// folders: the folders it has not reached are left Pending, to be read
// when someone opens them. A project smaller than this is read whole, so
// every folder opens at once; a larger one costs no more than this to
// show. Nothing is ever left out of a folder that is read.
const DefaultBudget = 50_000

// skipDirs are never listed. They are VCS metadata, not project content.
var skipDirs = map[string]bool{".git": true, ".hg": true, ".svn": true}

// Entry is one file or directory in the scanned tree. Path is relative to
// the scan root, slash-separated, and unique; the root itself has Path "".
//
// Ignored marks an entry gitignore rules exclude; it is listed so the app
// can show it, dimmed. A Pending directory's children are not read yet:
// ScanDir reads them when someone opens it. Ignored directories are always
// left Pending, so a large ignored tree (build output, dependencies) costs
// nothing until someone opens it; others are when the scan's budget is
// spent.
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
	Root    Entry
	Count   int // entries listed below the root, ignored ones included
	Ignored int // listed entries that gitignore rules exclude
}

// Scan reads root's tree with directories first, then files, each group
// sorted case-insensitively. It reads folders breadth first until it has
// listed budget entries (DefaultBudget when budget <= 0) and leaves the
// folders it did not reach Pending; ignored folders are always Pending
// (see Entry). A folder it reads is listed whole. Unreadable
// subdirectories are kept as empty directories rather than failing the
// whole scan; an unreadable root is an error.
func Scan(root string, budget int) (Tree, error) {
	return ScanContext(context.Background(), root, budget)
}

// ScanContext reads root like Scan and stops when ctx is cancelled.
func ScanContext(ctx context.Context, root string, budget int) (Tree, error) {
	return ScanLoaded(ctx, root, budget, nil)
}

// ScanLoaded reads root like ScanContext and also reads every folder in
// loaded (slash-separated paths relative to root) whatever the budget, so
// a rescan keeps the folders a reader opened.
func ScanLoaded(ctx context.Context, root string, budget int, loaded map[string]bool) (Tree, error) {
	if err := ctx.Err(); err != nil {
		return Tree{}, err
	}
	if err := checkDir(root); err != nil {
		return Tree{}, err
	}
	s := scanner{ctx: ctx, repos: map[string]bool{}, root: root, budget: limit(budget), loaded: loaded}
	t := Tree{Root: Entry{Name: filepath.Base(filepath.Clean(root)), Dir: true}}
	patterns, err := readPatternsContext(ctx, filepath.Join(root, ".git", "info", "exclude"), nil)
	if err != nil {
		return Tree{}, err
	}
	s.read(&t.Root, patterns)
	if s.err != nil {
		return Tree{}, s.err
	}
	t.Count, t.Ignored = s.count, s.ignored
	return t, nil
}

// ScanDir reads rel, a directory a scan left Pending, as Scan reads a root:
// its own entries, then its subfolders breadth first within budget. Its
// ignore rules are the ones it lies under (an ignored directory's entries
// are all Ignored: git does not re-include inside one). The result is rel's
// entry, its Children read.
func ScanDir(root, rel string, budget int) (Entry, error) {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return Entry{}, errors.New("scan " + rel + ": path escapes workspace")
	}
	if err := checkDir(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
		return Entry{}, err
	}
	ctx := context.Background()
	patterns, ignored, err := patternsAt(ctx, root, rel)
	if err != nil {
		return Entry{}, err
	}
	s := scanner{ctx: ctx, repos: map[string]bool{}, root: root, budget: limit(budget)}
	e := Entry{Name: path.Base(rel), Path: rel, Dir: true, Ignored: ignored}
	s.read(&e, patterns)
	return e, s.err
}

// patternsAt is the ignore rules that apply inside rel (those of the
// folders above it, not rel's own .gitignore), and whether rel is itself
// ignored.
func patternsAt(ctx context.Context, root, rel string) ([]gitignore.Pattern, bool, error) {
	patterns, err := readPatternsContext(ctx, filepath.Join(root, ".git", "info", "exclude"), nil)
	if err != nil {
		return nil, false, err
	}
	parts := splitPath(rel)
	for i := range parts {
		more, err := readPatternsContext(ctx, filepath.Join(root, filepath.FromSlash(path.Join(parts[:i]...)), ".gitignore"), parts[:i])
		if err != nil {
			return nil, false, err
		}
		patterns = append(patterns, more...)
		if gitignore.NewMatcher(patterns).Match(parts[:i+1], true) {
			return nil, true, nil
		}
	}
	return patterns, false, nil
}

// WalkFiles lists root's files that gitignore rules do not exclude, in tree
// order, to emit in batches (each its own slice) as it goes: up to limit
// of them, capped reports there were more. It reads every folder, without
// keeping the tree, and stops when ctx is cancelled.
func WalkFiles(ctx context.Context, root string, limit int, emit func([]string)) (capped bool, err error) {
	if err := checkDir(root); err != nil {
		return false, err
	}
	patterns, err := readPatternsContext(ctx, filepath.Join(root, ".git", "info", "exclude"), nil)
	if err != nil {
		return false, err
	}
	s := scanner{ctx: ctx, repos: map[string]bool{}, root: root}
	var batch []string
	n := 0
	var walk func(rel string, patterns []gitignore.Pattern) bool
	walk = func(rel string, patterns []gitignore.Pattern) bool {
		kids, more := s.list(rel, patterns, false)
		if s.err != nil {
			return false
		}
		for _, k := range kids {
			switch {
			case k.Ignored:
			case k.Dir:
				if !walk(k.Path, more) {
					return false
				}
			case n >= limit:
				capped = true
				return false
			default:
				batch = append(batch, k.Path)
				n++
				if len(batch) == walkBatch {
					emit(batch)
					batch = nil
				}
			}
		}
		return true
	}
	walk("", patterns)
	if len(batch) > 0 {
		emit(batch)
	}
	return capped, s.err
}

// walkBatch is how many files WalkFiles emits at a time.
const walkBatch = 4096

func limit(n int) int {
	if n <= 0 {
		return DefaultBudget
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
	ctx     context.Context
	root    string
	budget  int
	loaded  map[string]bool // folders read whatever the budget
	count   int
	ignored int
	repos   map[string]bool // folders with a .git
	err     error
}

// read lists top and then its subfolders breadth first: a folder is read
// while fewer than the budget's entries are listed (or it is in loaded),
// else left Pending; an ignored one is left Pending unless loaded.
func (s *scanner) read(top *Entry, patterns []gitignore.Pattern) {
	type unread struct {
		e        *Entry
		patterns []gitignore.Pattern
	}
	queue := []unread{{top, patterns}}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if d.e != top && !s.loaded[d.e.Path] && (d.e.Ignored || s.count >= s.budget) {
			d.e.Pending = true
			continue
		}
		kids, more := s.list(d.e.Path, d.patterns, d.e.Ignored)
		if s.err != nil {
			return
		}
		d.e.Pending, d.e.Children, d.e.Repo = false, kids, s.repos[d.e.Path]
		for i := range kids {
			if kids[i].Dir {
				queue = append(queue, unread{&kids[i], more})
			}
		}
	}
}

// list reads rel's entries, sorted, and the ignore rules for inside its
// subfolders. Under an ignored parent everything is ignored; otherwise
// rel's own .gitignore joins the inherited patterns.
func (s *scanner) list(rel string, inherited []gitignore.Pattern, parentIgnored bool) ([]Entry, []gitignore.Pattern) {
	if err := s.ctx.Err(); err != nil {
		s.err = err
		return nil, nil
	}
	des, err := readDirContext(s.ctx, filepath.Join(s.root, filepath.FromSlash(rel)))
	if err != nil {
		if s.ctx.Err() != nil {
			s.err = s.ctx.Err()
		}
		return nil, nil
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
			return nil, nil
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
	out := make([]Entry, 0, len(des))
	for _, de := range des {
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
		out = append(out, e)
	}
	if len(out) == 0 {
		return nil, patterns
	}
	return out, patterns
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
