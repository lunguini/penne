package app

import (
	"context"
	"iter"
	"slices"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/workspace"
)

// maxIndexedFiles bounds the file index (deps.indexLimit): past it Go to
// File and Find in Files miss files, and the title bar says so.
const maxIndexedFiles = 1_000_000

// indexStale is how old a finished index is when the window coming to the
// front lists the files again: the watch sees only folders the tree read.
const indexStale = time.Minute

// fileIndex lists the files of a tree the scan did not read whole (see
// lazytree.go), for what searches every file: Go to File, Find in Files
// and the project's symbols. It is one walk off the loop over the trees
// that have unread folders, its files arriving in batches; a tree read
// whole needs none. Where the tree has read a folder, the tree's entries
// are the truth (indexedFiles leaves the index's out).
type fileIndex struct {
	scope   *flatte.Scope
	roots   []string            // the trees indexed (rootID, or an added folder's path)
	files   map[string][]string // each root's files, as tree paths; whole once ready
	next    map[string][]string // a walk's files while it lists a ready index again
	running bool
	ready   bool // a walk has finished
	count   int  // files the walk out (or the last) listed
	capped  bool // the last walk stopped at deps.indexLimit
	shown   int  // count when the launcher was last refreshed
	at      time.Time
}

// indexBatch is a batch of a root's files, or the walk's end.
type indexBatch struct {
	root   string
	files  []string
	done   bool
	capped bool
	err    error
}

// indexRoots are the trees with folders not read yet.
func (s *State) indexRoots() []string {
	var roots []string
	if !s.noFolder && !s.scanning && s.scanErr == nil && hasUnread(s.entries) {
		roots = append(roots, rootID)
	}
	for _, f := range s.folders {
		if f.scanned && f.err == nil && hasUnread(f.entries) {
			roots = append(roots, f.path)
		}
	}
	return roots
}

// syncFileIndex starts the walk when the trees that need one changed, and
// drops the index when none does.
func (s *State) syncFileIndex(fx flatte.Effects[State]) {
	roots := s.indexRoots()
	if len(roots) == 0 {
		s.cancelFileIndex()
		return
	}
	if slices.Equal(roots, s.index.roots) && (s.index.running || s.index.ready) {
		return
	}
	s.startFileIndex(roots, fx)
}

// refreshFileIndex lists the files again when the index is older than
// indexStale and none is running.
func (s *State) refreshFileIndex(fx flatte.Effects[State]) {
	if s.index.ready && !s.index.running && s.deps.now().Sub(s.index.at) >= indexStale {
		s.startFileIndex(s.indexRoots(), fx)
	}
}

func (s *State) cancelFileIndex() {
	if s.index.scope != nil {
		s.index.scope.Cancel()
	}
	s.index, s.fileList = fileIndex{}, nil
}

// startFileIndex walks roots off the loop. A ready index of the same roots
// stays in use until the new walk ends.
func (s *State) startFileIndex(roots []string, fx flatte.Effects[State]) {
	if len(roots) == 0 {
		s.cancelFileIndex()
		return
	}
	keep := s.index.ready && slices.Equal(roots, s.index.roots)
	if s.index.scope != nil {
		s.index.scope.Cancel()
	}
	ix := &s.index
	if !keep {
		*ix, s.fileList = fileIndex{files: map[string][]string{}}, nil
	}
	ix.roots, ix.running, ix.count, ix.shown, ix.next, ix.at = roots, true, 0, 0, map[string][]string{}, s.deps.now()
	type walk struct{ id, disk string }
	walks := make([]walk, 0, len(roots))
	for _, id := range roots {
		disk := id
		if id == rootID {
			disk = s.rootAbs()
		}
		walks = append(walks, walk{id, disk})
	}
	limit := s.deps.indexLimit
	scope := flatte.NewScope(fx, "files.index")
	ix.scope = scope
	flatte.ScopeStream(scope, fx,
		func(ctx context.Context, emit func(indexBatch)) {
			left := limit
			for _, w := range walks {
				capped, err := workspace.WalkFiles(ctx, w.disk, left, func(files []string) {
					if w.id != rootID {
						for i, f := range files {
							files[i] = w.id + "/" + f
						}
					}
					left -= len(files)
					emit(indexBatch{root: w.id, files: files})
				})
				if err != nil || capped {
					emit(indexBatch{done: true, capped: capped, err: err})
					return
				}
			}
			emit(indexBatch{done: true})
		},
		func(s *State, b indexBatch) {
			if s.index.scope == scope {
				s.indexArrived(b, fx)
			}
		})
}

// indexArrived takes a batch: the launcher shows the files as they come
// (refreshed as their number doubles), and everything that lists files
// takes the whole index when it ends.
func (s *State) indexArrived(b indexBatch, fx flatte.Effects[State]) {
	s.fileList = nil
	ix := &s.index
	if len(b.files) > 0 {
		into := ix.files
		if ix.ready {
			into = ix.next
		}
		into[b.root] = append(into[b.root], b.files...)
		ix.count += len(b.files)
		if !ix.ready && s.quick.open && ix.count >= 2*ix.shown {
			ix.shown = ix.count
			s.refreshQuickTree(fx)
		}
	}
	if !b.done {
		return
	}
	if ix.ready && b.err == nil {
		ix.files = ix.next
	}
	ix.next, ix.scope, ix.running, ix.ready = nil, nil, false, true
	ix.capped = b.capped
	ix.shown = ix.count
	s.refreshQuickTree(fx)
	s.syncProjectSymbolIndex(nil, fx)
}

// status is the title bar's word on the index: its progress the first
// time it lists the files, and what it leaves out when it stopped at its
// limit.
func (ix *fileIndex) status() string {
	switch {
	case ix.running && !ix.ready:
		return "Indexing… " + groupDigits(ix.count) + " files"
	case ix.capped:
		return "Go to File and Find in Files list the first " + groupDigits(ix.count) + " files"
	}
	return ""
}

// indexedFiles are root's indexed files the tree does not list (their
// folder is not read in it), less those Files ▸ Hide leaves out.
func (s *State) indexedFiles(root string) iter.Seq[string] {
	return unlistedFiles(root, s.index.files[root], s.settings.cfg.Files.Hide, s.dirs, s.pending)
}

// unlistedFiles is indexedFiles over what it reads: root's indexed files,
// the patterns that hide, and the tree's folders, those not read pending.
func unlistedFiles(root string, files, hide []string, dirs, unread map[string]bool) iter.Seq[string] {
	return func(yield func(string) bool) {
		top := ""
		if root != rootID {
			top = root
		}
		lastDir, skip := "", true
		for i, p := range files {
			if dir := parentPath(p); i == 0 || dir != lastDir {
				lastDir = dir
				skip = dir == top || dirs[dir] && !unread[dir] || hiddenAbove(hide, top, dir)
			}
			if skip || hiddenBy(hide, p) {
				continue
			}
			if !yield(p) {
				return
			}
		}
	}
}

// hiddenAbove reports a Hide pattern hiding dir or a folder above it, up
// to top.
func hiddenAbove(patterns []string, top, dir string) bool {
	if len(patterns) == 0 {
		return false
	}
	for d := dir; d != top && d != ""; d = parentPath(d) {
		if hiddenBy(patterns, d) {
			return true
		}
	}
	return false
}
