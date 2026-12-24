package restore

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lunguini/penne/internal/agent"
)

// Checkpoint tracks what this running instance last saw or saved. An idle
// instance can quit without restoring its older copy over a newer session.
type Checkpoint struct {
	mu      sync.Mutex
	base    snapshot
	written written // what the user wrote in reviews (written.go)
}

// Saw records w, root's state as the app holds it once it applied what
// Load read, as what this instance last saw: what the app cannot hold
// as saved (a pane it has no room for, say) is not this instance's change.
// What the user wrote it holds as it is: what is not in the file yet is new.
func (c *Checkpoint) Saw(root string, w Workspace) {
	c.mu.Lock()
	defer c.mu.Unlock()
	takeWritten(&w)
	c.base = snapshotOf(root, w)
}

// SessionFile is the session file in dir, from before the workspaces
// file: read to migrate, never written.
func SessionFile(dir string) string { return filepath.Join(dir, "session.json") }

// Compare JSON values so omitted empty slices and maps survive a round trip.
func sameState[T any](a, b T) bool {
	x, xerr := json.Marshal(a)
	y, yerr := json.Marshal(b)
	return xerr == nil && yerr == nil && bytes.Equal(x, y)
}

// mergeValue keeps what another window wrote unless this one changed the
// value since it last read or wrote it; then this window's wins: the tabs
// and projects are the last window's to change them.
func mergeValue[T any](base, stored, next T) T {
	if sameState(base, next) {
		return stored
	}
	return next
}

// mergeSnapshot merges this window's state (next) into the stored one:
// sections it did not change keep the stored value, and drafts merge file
// by file. A draft another window changed too is an error, so neither
// window's unsaved text is lost.
func mergeSnapshot(base, stored, next snapshot) (snapshot, error) {
	baseWorkspace, storedWorkspace, nextWorkspace := base.workspace, stored.workspace, next.workspace
	baseWorkspace.Bookmarks, storedWorkspace.Bookmarks, nextWorkspace.Bookmarks = nil, nil, nil
	merged := snapshot{
		editor:    mergeValue(base.editor, stored.editor, next.editor),
		projects:  mergeValue(base.projects, stored.projects, next.projects),
		workspace: mergeValue(baseWorkspace, storedWorkspace, nextWorkspace),
	}
	merged.workspace.Bookmarks = mergeBookmarks(base.workspace.Bookmarks, stored.workspace.Bookmarks, next.workspace.Bookmarks)
	merged.workspace.keepRounds(storedWorkspace)
	merged.drafts = maps.Clone(stored.drafts)
	paths := maps.Clone(base.drafts)
	if paths == nil {
		paths = make(map[string]draft)
	}
	maps.Copy(paths, next.drafts)
	for path := range paths {
		before, hadBefore := base.drafts[path]
		after, hasAfter := next.drafts[path]
		if before == after && hadBefore == hasAfter {
			continue
		}
		disk, hasDisk := stored.drafts[path]
		if (disk != before || hasDisk != hadBefore) && (disk != after || hasDisk != hasAfter) {
			return merged, fmt.Errorf("another Penne window changed the draft for %s; save your file before closing", path)
		}
		if hasAfter {
			if merged.drafts == nil {
				merged.drafts = make(map[string]draft)
			}
			merged.drafts[path] = after
		} else {
			delete(merged.drafts, path)
		}
	}
	return merged, nil
}

// keepRounds takes the rounds that began later in stored, each with what was
// seen when it did: a window that did not see one begin has older marks.
func (w *Workspace) keepRounds(stored Workspace) {
	for id, r := range stored.Rounds {
		if ours, ok := w.Rounds[id]; ok && !r.At.After(ours.At) {
			continue
		}
		if !slices.ContainsFunc(w.Sessions, func(s agent.Session) bool { return s.ID == id }) {
			continue // forgotten here
		}
		rounds, looked := maps.Clone(w.Rounds), maps.Clone(w.Looked)
		if rounds == nil {
			rounds = map[string]Round{}
		}
		if looked == nil {
			looked = map[string]string{}
		}
		rounds[id] = r
		its := func(key, _ string) bool { return strings.HasPrefix(key, id+"\x00") }
		maps.DeleteFunc(looked, its)
		for key, seen := range stored.Looked {
			if its(key, seen) {
				looked[key] = seen
			}
		}
		w.Rounds, w.Looked = rounds, looked
	}
}

func mergeBookmarks(base, stored, next []Bookmark) []Bookmark {
	all := slices.Concat(base, stored, next)
	merged := make([]Bookmark, 0, len(all))
	for _, bookmark := range all {
		if slices.Contains(merged, bookmark) {
			continue
		}
		inBase := slices.Contains(base, bookmark)
		inStored := slices.Contains(stored, bookmark)
		inNext := slices.Contains(next, bookmark)
		switch {
		case inStored == inBase && inNext == inBase:
			if inBase {
				merged = append(merged, bookmark)
			}
		case inNext == inBase:
			if inStored {
				merged = append(merged, bookmark)
			}
		case inStored == inBase:
			if inNext {
				merged = append(merged, bookmark)
			}
		case inStored == inNext && inStored:
			merged = append(merged, bookmark)
		case inNext:
			merged = append(merged, bookmark)
		}
	}
	// A mnemonic can name only one line. Concurrent moves resolve to this
	// window's choice while independent anonymous bookmarks are kept.
	keyed := map[string]Bookmark{}
	var out []Bookmark
	for _, bookmark := range merged {
		if bookmark.Key == "" {
			out = append(out, bookmark)
			continue
		}
		old, ok := keyed[bookmark.Key]
		if !ok || slices.Contains(next, bookmark) && !slices.Contains(next, old) {
			keyed[bookmark.Key] = bookmark
		}
	}
	for _, bookmark := range keyed {
		out = append(out, bookmark)
	}
	slices.SortFunc(out, func(a, b Bookmark) int {
		switch {
		case a.Path < b.Path:
			return -1
		case a.Path > b.Path:
			return 1
		case a.Line < b.Line:
			return -1
		case a.Line > b.Line:
			return 1
		case a.Key < b.Key:
			return -1
		case a.Key > b.Key:
			return 1
		}
		return 0
	})
	return out
}

func writeSession(dir string, s session) error {
	return writeJSON(SessionFile(dir), s)
}

type damagedFile struct {
	path string
	err  error
}

func (d *damagedFile) Error() string { return d.path + ": " + d.err.Error() }
func (d *damagedFile) Unwrap() error { return ErrDamaged }

func readSession(dir, root string) (session, bool, error) {
	s := session{Version: sessionVersion, Workspaces: make(map[string]Workspace)}
	path := SessionFile(dir)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return migrate(dir, root, s)
	}
	if err != nil {
		return s, false, err
	}
	var saved session
	if err := json.Unmarshal(data, &saved); err != nil {
		return s, false, &damagedFile{path, err}
	}
	if saved.Version >= 1 && saved.Version < sessionVersion {
		return migrate(dir, root, s) // an older format: start again from the per-root files
	}
	if saved.Version != sessionVersion || saved.Workspaces == nil {
		return s, false, &damagedFile{path, errors.New("invalid session format")}
	}
	if _, ok := saved.Workspaces[root]; !ok {
		// A workspace last opened before the session file (by an older
		// Penne, say) keeps its own state; its drafts join the session's.
		w, ok, err := readLegacy(dir, root)
		if err != nil {
			return s, false, err
		}
		if ok {
			part := snapshotOf(root, w)
			saved.Workspaces[root] = part.workspace
			for name, d := range part.drafts {
				if _, ok := saved.Drafts[name]; !ok {
					if saved.Drafts == nil {
						saved.Drafts = make(map[string]draft)
					}
					saved.Drafts[name] = d
				}
			}
		}
	}
	return saved, true, nil
}

// readLegacy reads root's own state file, written before the session file.
func readLegacy(dir, root string) (Workspace, bool, error) {
	path := File(dir, root)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Workspace{}, false, nil
	}
	if err != nil {
		return Workspace{}, false, err
	}
	var w Workspace
	if err := json.Unmarshal(data, &w); err != nil {
		return Workspace{}, false, &damagedFile{path, err}
	}
	if w.Root != root {
		return Workspace{}, false, nil // a hash collision, a copied file
	}
	if w.Version != version {
		return Workspace{}, false, &damagedFile{path, fmt.Errorf("version %d", w.Version)}
	}
	return w, true, nil
}

func migrate(dir, root string, s session) (session, bool, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	type legacy struct {
		part snapshot
		mod  time.Time
	}
	var old []legacy
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".json")
		if len(name) != 16 || entry.Name() != name+".json" || !entry.Type().IsRegular() {
			continue
		}
		if _, err := hex.DecodeString(name); err != nil {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		var w Workspace
		if data, err := os.ReadFile(path); err != nil || json.Unmarshal(data, &w) != nil || path != File(dir, w.Root) {
			if path == File(dir, root) {
				_, _, err := readLegacy(dir, root) // this workspace's own: say what is wrong
				if err != nil {
					return s, false, err
				}
			}
			continue // another workspace's damaged file is left as it is
		}
		if w.Version != version {
			if w.Root == root {
				return s, false, &damagedFile{path, fmt.Errorf("version %d", w.Version)}
			}
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return s, false, err
		}
		part := snapshotOf(w.Root, w)
		s.Workspaces[w.Root] = part.workspace
		old = append(old, legacy{part, info.ModTime()})
	}
	slices.SortStableFunc(old, func(a, b legacy) int { return b.mod.Compare(a.mod) })
	// Take the newest populated editor. Carry over projects and recoverable
	// drafts from older workspaces even when the last launch had no tabs.
	for _, item := range old {
		p := item.part
		if !hasEditor(s.Editor) && hasEditor(p.editor) {
			s.Editor = p.editor
		}
		for _, f := range p.projects.Folders {
			if !slices.Contains(s.Projects.Folders, f) {
				s.Projects.Folders = append(s.Projects.Folders, f)
				if slices.Contains(p.projects.Collapsed, f) {
					s.Projects.Collapsed = append(s.Projects.Collapsed, f)
				}
			}
		}
		for path, d := range p.drafts {
			if s.Drafts == nil {
				s.Drafts = make(map[string]draft)
			}
			if _, ok := s.Drafts[path]; !ok {
				s.Drafts[path] = d
			}
		}
	}
	_, local := s.Workspaces[root]
	return s, local || hasEditor(s.Editor) || len(s.Projects.Folders)+len(s.Drafts) > 0, nil
}

func hasEditor(e editorState) bool {
	if e.Path != "" {
		return true
	}
	for _, p := range e.Panes {
		if len(p.Tabs) > 0 || p.Path != "" {
			return true
		}
	}
	return false
}

// SetAside quarantines the damaged files (the workspaces file, or the
// session file it migrates; the comments file), only those still damaged.
func SetAside(dir string) (string, error) {
	var aside []string
	err := withLock(dir, func() error {
		_, err := readStore(dir)
		_, werr := readWritten(dir)
		for _, err := range []error{err, werr} {
			var damaged *damagedFile
			if !errors.As(err, &damaged) {
				if err != nil {
					return err
				}
				continue
			}
			f, err := os.CreateTemp(dir, filepath.Base(damaged.path)+".damaged-*")
			if err != nil {
				return err
			}
			if err = f.Close(); err == nil {
				err = os.Rename(damaged.path, f.Name())
			}
			if err != nil {
				_ = os.Remove(f.Name())
				return err
			}
			aside = append(aside, f.Name())
		}
		return nil
	})
	return strings.Join(aside, " and "), err
}
