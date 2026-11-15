// Package workspace reads the project on disk: the file tree and file
// contents. It owns no UI state; the app stores results in its own State.
package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DefaultMaxEntries bounds a scan so a huge directory cannot stall the
// first frame or exhaust memory. A truncated scan is reported, never silent.
const DefaultMaxEntries = 50_000

// skipDirs are never descended into. They are VCS metadata, not project
// content. Gitignore handling is separate (and not yet implemented).
var skipDirs = map[string]bool{".git": true, ".hg": true, ".svn": true}

// Entry is one file or directory in the scanned tree. Path is relative to
// the scan root, slash-separated, and unique; the root itself has Path "".
type Entry struct {
	Name     string
	Path     string
	Dir      bool
	Children []Entry
}

// Tree is the result of a scan.
type Tree struct {
	Root      Entry
	Count     int  // entries below the root
	Truncated bool // the scan stopped at the entry limit
}

// Scan walks root and returns its tree with directories first, then files,
// each group sorted case-insensitively. It stops after maxEntries entries
// (DefaultMaxEntries when maxEntries <= 0) and marks the result truncated.
// Unreadable subdirectories are kept as empty directories rather than
// failing the whole scan; an unreadable root is an error.
func Scan(root string, maxEntries int) (Tree, error) {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	}
	info, err := os.Stat(root)
	if err != nil {
		return Tree{}, err
	}
	if !info.IsDir() {
		return Tree{}, &fs.PathError{Op: "scan", Path: root, Err: errors.New("not a directory")}
	}
	if _, err := os.ReadDir(root); err != nil {
		return Tree{}, err
	}
	s := scanner{root: root, max: maxEntries}
	t := Tree{Root: Entry{Name: filepath.Base(filepath.Clean(root)), Dir: true}}
	t.Root.Children = s.dir("")
	t.Count, t.Truncated = s.count, s.truncated
	return t, nil
}

type scanner struct {
	root      string
	max       int
	count     int
	truncated bool
}

func (s *scanner) dir(rel string) []Entry {
	des, err := os.ReadDir(filepath.Join(s.root, filepath.FromSlash(rel)))
	if err != nil {
		return nil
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
		if s.count >= s.max {
			s.truncated = true
			return out
		}
		dir := isDir(de)
		if dir && skipDirs[de.Name()] {
			continue
		}
		s.count++
		e := Entry{Name: de.Name(), Path: join(rel, de.Name()), Dir: dir}
		if dir {
			e.Children = s.dir(e.Path)
		}
		out = append(out, e)
	}
	return out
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
