package app

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/localhist"
)

// Why a version was kept.
const (
	keptOpened  = "Opened"
	keptSaved   = "Saved"
	keptOutside = "Changed outside Penne"
	keptRevert  = "Before Revert"
	keptDelete  = "Before Delete"
	keptRestore = "Restored"
	keptDiscard = "Before Discard"
	keptReject  = "Before Reject"
)

// localStore is the workspace's history store, opened for it at first use
// (nothing is read on the loop).
func (s *State) localStore() *localhist.Store {
	if s.noFolder {
		return nil
	}
	if s.lochist.store == nil || s.lochist.root != s.root {
		dir, err := s.deps.stateDir()
		if err != nil || dir == "" { // no state kept
			return nil
		}
		s.lochist = localHistory{root: s.root, store: s.shared().historyStore(localhist.Dir(dir, s.rootAbs()))}
	}
	return s.lochist.store
}

// pruneLocalStores removes, off the loop, the local history stores no
// project has written to for their age (a deleted project's), keeping
// this workspace's.
func (s *State) pruneLocalStores(fx flatte.Effects[State]) {
	dir, err := s.deps.stateDir()
	if err != nil || dir == "" {
		return
	}
	keep := ""
	if !s.noFolder {
		keep = localhist.Dir(dir, s.rootAbs())
	}
	now := s.deps.now()
	flatte.Go(fx, "localhist.pruneStores",
		func(context.Context) (struct{}, error) {
			return struct{}{}, localhist.PruneStores(dir, localhist.DefaultLimits, now, keep)
		},
		func(*State, struct{}, error) {}) // best effort: the next launch tries again
}

// fileContent is text as a save writes it.
func fileContent(text buffer.Text, newFinal bool) string {
	content := text.FileString()
	if newFinal {
		content += "\n"
	}
	return content
}

// keepText keeps text as path's version, off the loop.
func (s *State) keepText(path string, text buffer.Text, newFinal bool, label string, fx flatte.Effects[State]) {
	s.keepTextFor(path, text, newFinal, func() string { return label }, fx)
}

// keepTextFor is keepText with a label asked for off the loop.
func (s *State) keepTextFor(path string, text buffer.Text, newFinal bool, label func() string, fx flatte.Effects[State]) {
	store := s.localStore()
	if store == nil || isPage(path) {
		return
	}
	flatte.Go(fx, "localhist.keep",
		func(context.Context) (bool, error) {
			return keep(store, path, []byte(fileContent(text, newFinal)), label())
		},
		func(*State, bool, error) {})
}

// keepDisk keeps the file at path as it is on disk now, off the loop, where
// label is asked for too.
func (s *State) keepDisk(path string, label func() string, fx flatte.Effects[State]) {
	store, disk := s.localStore(), onDisk(s.root, path)
	if store == nil {
		return
	}
	flatte.Go(fx, "localhist.keep",
		func(context.Context) (bool, error) {
			data, err := readKept(disk)
			if err != nil {
				return false, err
			}
			return keep(store, path, data, label())
		},
		func(*State, bool, error) {})
}

// keep keeps data as path's version: a "Before …" one even when the
// newest version has the same text (the edit is worth seeing), any other
// only when it differs.
func keep(store *localhist.Store, path string, data []byte, label string) (bool, error) {
	if strings.HasPrefix(label, "Before ") {
		return true, store.Mark(path, data, label)
	}
	return store.Record(path, data, label)
}

// readKept reads a file the history would keep (a larger one is not read).
func readKept(disk string) ([]byte, error) {
	fi, err := os.Stat(disk)
	switch {
	case err != nil:
		return nil, err
	case !fi.Mode().IsRegular() || fi.Size() > localhist.DefaultLimits.MaxFile:
		return nil, localhist.ErrSkipped
	}
	return os.ReadFile(disk)
}

// moveKept has the kept versions of a file, or a folder's, go with a rename,
// in each window's store. It is made on the loop and runs off it.
func (s *State) moveKept() func(from, to string) {
	type kept struct {
		store *localhist.Store
		root  string
	}
	var in []kept
	for _, w := range s.windowsNow() {
		if store := w.s.localStore(); store != nil && !slices.ContainsFunc(in, func(k kept) bool { return k.store == store }) {
			in = append(in, kept{store, w.s.root})
		}
	}
	return func(from, to string) {
		for _, k := range in {
			_ = k.store.Moved(nameIn(k.root, from), nameIn(k.root, to)) // best effort: they stay under the old name
		}
	}
}

// keepTrashed keeps the files at disk (a file, or a folder's) before they
// go to the Trash. It runs off the loop.
func keepTrashed(store *localhist.Store, root, disk string) {
	if store == nil {
		return
	}
	const most = 2000 // a large folder keeps its first files only
	n := 0
	_ = filepath.WalkDir(disk, func(path string, d fs.DirEntry, err error) error {
		if err != nil || n >= most {
			return filepath.SkipAll
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if data, err := readKept(path); err == nil {
			n++
			_, _ = keep(store, nameIn(root, path), data, keptDelete)
		}
		return nil
	})
}

// trashKept removes the file at disk as Files' Move to Trash does: kept in
// the local history, then moved to the Trash. A folder is refused (what
// removes a file names one). It runs off the loop, under the file system
// lock.
func trashKept(store *localhist.Store, root, disk string, moveToTrash func(string, string) error) error {
	fi, err := os.Lstat(disk)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return errors.New(filepath.Base(disk) + " is a folder")
	}
	if fi.Mode().IsRegular() { // not what a link leads to
		keepTrashed(store, root, disk)
	}
	return moveToTrash(filepath.Dir(disk), filepath.Base(disk))
}

// keepDiscarded keeps the file at disk before its changes are thrown away:
// in the local history, or, when that does not take it (binary, large, no
// history kept), in the Trash (moveToTrash; nil: there is none, and it
// fails). A file already gone needs no copy. It runs off the loop, under
// the file system lock.
func keepDiscarded(store *localhist.Store, root, disk string, moveToTrash func(string, string) error) error {
	fi, err := os.Lstat(disk)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if store != nil && fi.Mode().IsRegular() {
		if data, err := readKept(disk); err == nil {
			if _, err := keep(store, nameIn(root, disk), data, keptDiscard); err == nil {
				return nil
			}
		}
	}
	if moveToTrash == nil {
		return errors.New(filepath.Base(disk) + " is not text the local history keeps")
	}
	return trashKept(nil, root, disk, moveToTrash)
}

// keepAgentFiles keeps the files an agent's tool call changes: before
// it (PreToolUse: the receiver read them before answering the hook, as
// "Before Agent: <title>") and after (PostToolUse: read now, as
// "Agent: <title>"), each at the report's time, and both as the session's
// (baseline.go). Off the loop.
func (s *State) keepAgentFiles(e agent.Event, sess *agent.Session, fx flatte.Effects[State]) {
	store := s.localStore()
	var after []string
	switch {
	case store == nil:
		return
	case e.Name == "PostToolUse":
		after = e.Files()
	case e.Name != "PreToolUse" || len(e.Prior)+len(e.Absent) == 0:
		return
	}
	root, title, prior, at := s.root, sess.Title(), e.Prior, e.At
	id, changed := sess.ID, slices.Clone(sess.Files)
	flatte.Go(fx, "localhist.agent",
		func(context.Context) (map[string]bool, error) {
			if e.Name == "PreToolUse" {
				keepFirst(store, root, id, e, changed)
			}
			for path, data := range prior {
				_ = store.MarkAt(at, nameIn(root, path), data, "Before Agent: "+title)
				keepEdit(store, at, id, nameIn(root, path), false, data, false)
			}
			for _, path := range e.Absent {
				keepEdit(store, at, id, nameIn(root, path), false, nil, true)
			}
			names := map[string]bool{} // the files' names here, however the agent reached them
			for _, path := range after {
				if !filepath.IsAbs(path) {
					continue
				}
				names[nameIn(root, path)] = true
				switch data, err := readKept(path); {
				case err == nil:
					_, _ = store.RecordAt(at, nameIn(root, path), data, "Agent: "+title)
					keepEdit(store, at, id, nameIn(root, path), true, data, false)
				case errors.Is(err, fs.ErrNotExist):
					keepEdit(store, at, id, nameIn(root, path), true, nil, true)
				}
			}
			return names, nil
		},
		func(s *State, names map[string]bool, _ error) {
			if len(names) == 0 || s.root != root {
				return
			}
			s.reloadBases(func(dv *diffView) bool { // what is known of its text now
				of, _, ok := sessionOf(dv.rev)
				return ok && of == id && names[dv.path]
			}, fx)
		})
}

// maxKeptChanges is the most changed files one look of the tree watch
// keeps (a checkout changing many: the first ones).
const maxKeptChanges = 50

// keepChangedFiles keeps the new text of files the tree watch saw change
// (the indexed source files it stats) that no tab has: an open one is
// the disk check's. Off the loop.
func (s *State) keepChangedFiles(paths []string, fx flatte.Effects[State]) {
	store := s.localStore()
	if store == nil || len(paths) == 0 {
		return
	}
	type change struct {
		path, disk string
		label      func() string
	}
	var changes []change
	for _, p := range paths {
		if _, open := s.files[p]; !open && len(changes) < maxKeptChanges {
			changes = append(changes, change{p, onDisk(s.root, p), s.outsideLabel(p)})
		}
	}
	if len(changes) == 0 {
		return
	}
	flatte.Go(fx, "localhist.changed",
		func(context.Context) (struct{}, error) {
			for _, c := range changes {
				if data, err := readKept(c.disk); err == nil {
					_, _ = keep(store, c.path, data, c.label())
				}
			}
			return struct{}{}, nil
		},
		func(*State, struct{}, error) {})
}

// outsideLabel is what says, off the loop, why a change on disk to path is
// kept: the agent session whose tools last changed it, when one did.
func (s *State) outsideLabel(path string) func() string {
	type by struct {
		title string
		files []string
	}
	var sessions []by // the latest to report first
	for _, sess := range slices.SortedFunc(maps.Values(s.agents.sessions), func(a, b *agent.Session) int { return b.Last.Compare(a.Last) }) {
		if len(sess.Files) > 0 {
			sessions = append(sessions, by{sess.Title(), sess.Files}) // it only grows: what is there stays
		}
	}
	root := s.root
	return func() string {
		for _, sess := range sessions {
			if toolChanged(root, path, sess.files) {
				return "Agent: " + sess.title
			}
		}
		return keptOutside
	}
}
