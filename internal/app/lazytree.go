package app

import (
	"path/filepath"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/workspace"
)

// A large tree is read lazily: a scan reads folders until its budget
// (deps.scanBudget) is spent and leaves the rest Pending. A Pending folder
// is read when it is expanded (toggle), when a path inside it is revealed
// or shown (loadWanted), and kept read by rescans (loadedDirs). The files
// of the folders not read yet are listed by the file index (fileindex.go).

// unreadAbove is the outermost folder above path the tree has not read,
// or "".
func (s *State) unreadAbove(path string) string {
	var ancestors []string
	for p := parentPath(path); p != ""; p = parentPath(p) {
		ancestors = append(ancestors, p)
	}
	for i := len(ancestors) - 1; i >= 0; i-- {
		if s.pending[ancestors[i]] {
			return ancestors[i]
		}
	}
	return ""
}

// loadWanted reads the unread folders above the path reveal is waiting on
// and above the shown file (its breadcrumbs list its folder), one level at
// a time: each graft asks again.
func (s *State) loadWanted(fx flatte.Effects[State]) {
	if want := s.revealWant; want != "" {
		if id := s.unreadAbove(want); id != "" {
			s.loadDir(id, fx)
		} else if len(s.loading) == 0 {
			s.revealWant = ""
		}
	}
	if f := s.currentFile(); f.path != "" {
		if id := s.unreadAbove(f.path); id != "" {
			s.loadDir(id, fx)
		}
	}
}

// loadedUnder is the folders read in the tree at root (the workspace's or
// an added folder's), relative to it, for a rescan to keep.
func (s *State) loadedUnder(root string) map[string]bool {
	if sameTreeRoot(root, s.rootAbs()) {
		return loadedDirs(s.entries, "")
	}
	for _, f := range s.folders {
		if filepath.Clean(f.path) == filepath.Clean(root) {
			return loadedDirs(f.entries, f.path)
		}
	}
	return nil
}

// loadedDirs is e's folders that were read, by their paths relative to top
// (the tree's root path: "" for the workspace's, an added folder's own).
func loadedDirs(e workspace.Entry, top string) map[string]bool {
	out := map[string]bool{}
	var walk func(es []workspace.Entry)
	walk = func(es []workspace.Entry) {
		for _, k := range es {
			if !k.Dir || k.Pending {
				continue
			}
			rel := k.Path
			if top != "" {
				rel = strings.TrimPrefix(rel, top+"/")
			}
			out[rel] = true
			walk(k.Children)
		}
	}
	walk(e.Children)
	return out
}

// movedFolder adds to loaded the paths a rename of from to to gives the
// folders read inside from.
func movedFolder(loaded map[string]bool, from, to string) {
	for p := range loaded {
		if p == from {
			loaded[to] = true
		} else if rest, ok := strings.CutPrefix(p, from+"/"); ok {
			loaded[to+"/"+rest] = true
		}
	}
}

// hasUnread reports a folder below e, not ignored, that is not read yet:
// the tree does not list all of e's files.
func hasUnread(e workspace.Entry) bool {
	for _, k := range e.Children {
		if k.Dir && !k.Ignored && (k.Pending || hasUnread(k)) {
			return true
		}
	}
	return false
}
