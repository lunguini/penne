package app

import (
	"context"
	"path/filepath"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/workspace"
)

// Language servers hear of files that change on disk without being open: an
// agent's edits, a checkout. The tree watch looks at the files each server
// asked for (lsp.Watches) in the same pass, off the loop, that stats the
// indexed source files, and hands a service all it found at once.

// watchedFiles are the files of the tree a server asked for, as they were
// at the last look.
type watchedFiles struct {
	watches *lsp.Watches
	trees   []workspace.Entry // what files lists
	files   map[string]string // by path, as WatchFiles takes them
	stamps  map[string]workspace.FileStamp
	folders map[string]bool // the tree's folders: listed, or not read yet
}

// serverLook is one server's part of a look, and what it found.
type serverLook struct {
	svc     *languageService
	first   bool // it asked for these files since the last look
	files   watchedFiles
	changes []lsp.FileChange
}

// serverLooks is what a look does for each service of this window whose
// server asked for files.
func (s *State) serverLooks() []serverLook {
	var out []serverLook
	for key, svc := range s.servers.services {
		w := svc.service.Watches()
		if w == nil || !s.wantsService(key) {
			continue
		}
		l := serverLook{svc: svc, files: s.treeWatch.servers[svc]}
		if l.files.watches != w {
			l.first, l.files = true, watchedFiles{watches: w}
		}
		out = append(out, l)
	}
	return out
}

// statOnce is look, once for each path.
func statOnce(look func(string) workspace.FileStamp) func(path string) workspace.FileStamp {
	known := map[string]workspace.FileStamp{}
	return func(path string) workspace.FileStamp {
		stamp, ok := known[path]
		if !ok {
			stamp = look(path)
			known[path] = stamp
		}
		return stamp
	}
}

// listedTree is a folder and what the tree lists in it.
type listedTree struct {
	root    string
	entries workspace.Entry
}

// trees are the folders looked at that were read, as they are now.
func (b *treeWatchBatch) trees() []listedTree {
	var out []listedTree
	for _, r := range b.results {
		switch {
		case r.refresh && r.err == nil && !r.missing:
			out = append(out, listedTree{r.target.root, r.tree.Root})
		case r.target.ready:
			out = append(out, listedTree{r.target.root, r.target.entries})
		}
	}
	return out
}

// lookForServers fills in what changed for each of looks.
func lookForServers(ctx context.Context, stat func(string) workspace.FileStamp, rest func(string) bool, trees []listedTree, looks []serverLook) error {
	for i := range looks {
		if err := looks[i].look(ctx, stat, rest, trees); err != nil {
			return err
		}
	}
	return nil
}

func (l *serverLook) look(ctx context.Context, stat func(string) workspace.FileStamp, rest func(string) bool, trees []listedTree) error {
	was, now := l.files, l.files
	if !sameTrees(was.trees, trees) {
		now.trees, now.files, now.folders = nil, map[string]string{}, map[string]bool{}
		for _, t := range trees {
			now.trees = append(now.trees, t.entries)
			now.folders[t.root] = true
			now.list(t.root, t.entries.Children)
		}
	}
	changed, stamps, err := workspace.WatchFilesBy(ctx, stat, rest, now.files, was.stamps)
	if err != nil {
		return err
	}
	now.stamps = stamps
	for _, path := range changed {
		before, stamp := was.stamps[path], stat(path)
		_, listed := now.files[path]
		var kind lsp.FileChangeKind
		switch {
		case before.File() && !stamp.Exists && stamp.Err == "":
			kind = lsp.FileDeleted
		case !stamp.File() || !listed: // or it is there, in a folder no longer listed
			continue
		case before.File():
			kind = lsp.FileChanged
		case !l.first && was.lacked(path) || stamp.ModTime >= now.watches.Since.UnixNano():
			kind = lsp.FileCreated // or changed, before the first look, since the server may have read it
		default:
			continue
		}
		l.changes = append(l.changes, lsp.FileChange{Path: path, Kind: kind})
	}
	l.files = now
	return nil
}

// list adds the files entries, under root, lists that the server asked for.
func (w *watchedFiles) list(root string, entries []workspace.Entry) {
	for _, e := range entries {
		path := onDisk(root, e.Path)
		switch {
		case e.Dir:
			w.folders[path] = !e.Pending
			w.list(root, e.Children)
		case len(w.files) < maxProjectSymbolCandidates && w.watches.Match(path):
			w.files[path] = path
		}
	}
}

// lacked reports that path was not there at the look w is of: the nearest
// folder known then was listed without it. One not read yet says nothing.
func (w *watchedFiles) lacked(path string) bool {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if listed, known := w.folders[dir]; known {
			return listed
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}

// sameTrees reports a the entries of b, not ones alike.
func sameTrees(a []workspace.Entry, b []listedTree) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i].Children, b[i].entries.Children
		if len(x) != len(y) || len(x) > 0 && &x[0] != &y[0] {
			return false
		}
	}
	return true
}

// tellServers takes a look's stamps and hands each service what changed.
func (s *State) tellServers(looks []serverLook) {
	s.treeWatch.servers = make(map[*languageService]watchedFiles, len(looks))
	for _, l := range looks {
		if s.servers.services[l.svc.key] == l.svc {
			s.treeWatch.servers[l.svc] = l.files
			l.svc.service.FilesChanged(l.changes)
		}
	}
}
