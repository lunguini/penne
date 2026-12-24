package restore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/workspace"
)

// storeVersion is the workspaces file's format.
const storeVersion = 1

// StoreFile is the workspaces file in dir: every workspace's state, by
// its ID. It replaces the session file, which is read once to migrate
// and never written again (an older Penne keeps using it).
func StoreFile(dir string) string { return filepath.Join(dir, "workspaces.json") }

// store is the whole workspaces file. Last is the ID of the workspace
// saved most recently (a launch from the app opens it); Recent the IDs
// saved, most recent first.
type store struct {
	Version    int               `json:"version"`
	Workspaces map[string]stored `json:"workspaces"`
	Last       string            `json:"last,omitempty"`
	Recent     []string          `json:"recent,omitempty"`
	// Open are the workspaces open in windows when Penne last quit, in
	// window order: a launch from the app reopens them all.
	Open []string `json:"open,omitempty"`
	// Windows is how those shared windows. When each was a tab of the
	// system's Penne wrote Open alone: OpenWindows then has them in one.
	Windows []Window `json:"windows,omitempty"`
}

// Window is one window's workspaces, by ID, in the order of its tabs, and
// the one it showed.
type Window struct {
	Open  []string `json:"open"`
	Shown string   `json:"shown,omitempty"`
}

// stored is one workspace in the file: its editor (absolute paths),
// unsaved drafts, added folders, and the rest of its state (State, paths
// relative to State.Root).
type stored struct {
	Editor   editorState      `json:"editor"`
	Drafts   map[string]draft `json:"drafts,omitempty"`
	Projects projectsState    `json:"projects"`
	State    Workspace        `json:"state"`
}

func (e stored) snapshot() snapshot {
	return snapshot{e.Editor, e.Drafts, e.Projects, e.State}
}

func storedOf(p snapshot) stored {
	return stored{Editor: p.editor, Drafts: p.drafts, Projects: p.projects, State: p.workspace}
}

// Info is what a list of workspaces shows of one.
type Info struct {
	ID      string
	Name    string // "" for a folder's own workspace, called by its folder
	Root    string
	Folders []string // the folders added to it, absolute
	File    string   // the workspace file it was saved as ("" none)
}

// Title is how the workspace is called: its name, else its folder's.
func (i Info) Title() string {
	if i.Name != "" {
		return i.Name
	}
	return filepath.Base(i.Root)
}

func (e stored) info(id string) Info {
	return Info{ID: id, Name: e.State.Name, Root: e.State.Root, Folders: slices.Clone(e.Projects.Folders), File: e.State.File}
}

// NewID is a fresh ID for a workspace that is not a folder's own.
func NewID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "ws-" + hex.EncodeToString(b[:])
}

// FolderID is the ID of root's own workspace, the one opening the folder
// opens.
func FolderID(root string) string {
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return filepath.Clean(root)
}

// Load reads the workspace id (root is its folder) and remembers it as
// what this instance last saw. ok is false when there is none yet; what the
// user wrote in its reviews comes even then.
func (c *Checkpoint) Load(dir, id, root string) (Workspace, bool, error) {
	st, err := readStore(dir)
	if err != nil {
		return Workspace{}, false, err
	}
	ws, err := readWritten(dir)
	if err != nil {
		return Workspace{}, false, err
	}
	if moveWritten(&st, ws) {
		_ = moveOver(dir) // it is all here; else the first save does it
	}
	part, ok := st.in(id, root)
	mine := ws.Workspaces[id]
	if c != nil {
		c.mu.Lock()
		c.base, c.written = part, mine
		c.mu.Unlock()
	}
	w := part.joined(root)
	putWritten(&w, mine)
	return w, ok, nil
}

// in is workspace id's snapshot, an empty one at root when there is none.
func (st store) in(id, root string) (snapshot, bool) {
	e, ok := st.Workspaces[id]
	if !ok {
		return snapshot{workspace: localWorkspace(Workspace{}, root)}, false
	}
	p := e.snapshot()
	p.workspace = localWorkspace(p.workspace, root)
	return p, true
}

// Save writes w, workspace id's state at root, under the lock. Parts of it this instance
// did not change since it last read or wrote them keep what another
// instance wrote meanwhile (see mergeSnapshot).
func (c *Checkpoint) Save(dir, id, root string, w Workspace) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return withLock(dir, func() error {
		if c != nil {
			c.mu.Lock()
			defer c.mu.Unlock()
		}
		st, err := readStore(dir)
		if err != nil {
			return err
		}
		// First, and whatever becomes of the rest.
		mine := takeWritten(&w)
		werr := c.saveWritten(dir, id, &st, mine)
		if werr != nil { // what it moved out of st is written nowhere
			if st, err = readStore(dir); err != nil {
				return errors.Join(err, werr)
			}
		}
		next := snapshotOf(root, w)
		toWrite := next
		if c != nil {
			had, _ := st.in(id, root)
			toWrite, err = mergeSnapshot(c.base, had, next)
			if err != nil {
				return errors.Join(err, werr)
			}
		}
		toWrite.workspace.Comments = st.Workspaces[id].State.Comments // none, once they are moved
		st.Workspaces[id] = storedOf(toWrite)
		st.Last = id
		st.Recent = touched(st.Recent, id)
		if err := writeJSON(StoreFile(dir), st); err != nil {
			return errors.Join(err, werr)
		}
		if c != nil {
			c.base = next
		}
		return werr
	})
}

// change rewrites the store under the lock with edit, which reports
// whether it changed anything.
func change(dir string, edit func(*store) (bool, error)) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return withLock(dir, func() error {
		st, err := readStore(dir)
		if err != nil {
			return err
		}
		changed, err := edit(&st)
		if err != nil || !changed {
			return err
		}
		return writeJSON(StoreFile(dir), st)
	})
}

// Create keeps w as the new workspace id at root, without making it the
// last one opened: that waits until it opens (Touch), so a launch never
// reopens a workspace the user had not reached yet.
func Create(dir, id, root string, w Workspace) error {
	return change(dir, func(st *store) (bool, error) {
		st.Workspaces[id] = storedOf(snapshotOf(root, w))
		return true, nil
	})
}

// Touch makes workspace id the last one opened and the first of the
// recent ones. It keeps no state for it: one not kept yet is kept by its
// first save, and Last finds it by its ID meanwhile.
func Touch(dir, id string) error {
	return change(dir, func(st *store) (bool, error) {
		if st.Last == id && len(st.Recent) > 0 && st.Recent[0] == id {
			return false, nil
		}
		st.Last, st.Recent = id, touched(st.Recent, id)
		return true, nil
	})
}

// ErrNoWorkspace is an ID the store does not have.
var ErrNoWorkspace = errors.New("no such workspace")

// Rename names workspace id ("" gives a folder's workspace its folder's
// name back).
func Rename(dir, id, name string) error {
	return change(dir, func(st *store) (bool, error) {
		e, ok := st.Workspaces[id]
		if !ok {
			return false, ErrNoWorkspace
		}
		e.State.Name = strings.TrimSpace(name)
		st.Workspaces[id] = e
		return true, nil
	})
}

// Remove forgets workspace id: its tabs, drafts and terminals' places. A
// workspace file it was saved as stays, and so do the comments of one that
// can be opened again (Unsent).
func Remove(dir, id string) error {
	return change(dir, func(st *store) (bool, error) {
		if _, ok := st.Workspaces[id]; !ok {
			return false, nil
		}
		if !reopens(id) {
			if err := changeWritten(dir, func(all map[string]written) bool {
				had := !all[id].empty()
				delete(all, id)
				return had
			}); err != nil {
				return false, err
			}
		}
		delete(st.Workspaces, id)
		st.Recent = slices.DeleteFunc(st.Recent, func(r string) bool { return r == id })
		if st.Last == id {
			st.Last = ""
			if len(st.Recent) > 0 {
				st.Last = st.Recent[0]
			}
		}
		return true, nil
	})
}

// Move gives workspace from the ID to (Save Workspace As: a workspace
// file's path), replacing what to had but its comments.
func Move(dir, from, to string) error {
	return change(dir, func(st *store) (bool, error) {
		e, ok := st.Workspaces[from]
		if !ok || from == to {
			return false, nil
		}
		if err := changeWritten(dir, func(all map[string]written) bool {
			mine := all[from]
			delete(all, from)
			all[to] = written{}.merge(all[to], mine)
			return !mine.empty()
		}); err != nil {
			return false, err
		}
		delete(st.Workspaces, from)
		st.Workspaces[to] = e
		for i, r := range st.Recent {
			if r == from {
				st.Recent[i] = to
			}
		}
		st.Recent = slices.Compact(st.Recent)
		if st.Last == from {
			st.Last = to
		}
		return true, nil
	})
}

// List is every workspace kept in dir: the recent ones first, most recent
// first, then the rest by title. None when there is no state (or it
// cannot be read).
func List(dir string) []Info {
	st, err := readStore(dir)
	if err != nil {
		return nil
	}
	var out []Info
	for _, id := range st.Recent {
		if e, ok := st.Workspaces[id]; ok {
			out = append(out, e.info(id))
		}
	}
	var rest []Info
	for id, e := range st.Workspaces {
		if !slices.Contains(st.Recent, id) {
			rest = append(rest, e.info(id))
		}
	}
	slices.SortFunc(rest, func(a, b Info) int {
		if c := strings.Compare(strings.ToLower(a.Title()), strings.ToLower(b.Title())); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return append(out, rest...)
}

// SetOpen records the workspaces open, window by window, as Penne quits.
func SetOpen(dir string, windows []Window) error {
	return change(dir, func(st *store) (bool, error) {
		if sameState(st.Windows, windows) && slices.Equal(st.Open, idsOf(windows)) {
			return false, nil
		}
		st.Open, st.Windows = idsOf(windows), slices.Clone(windows)
		return true, nil
	})
}

func idsOf(windows []Window) []string {
	var ids []string
	for _, w := range windows {
		ids = append(ids, w.Open...)
	}
	return ids
}

// OpenWindows is how the workspaces Opened lists shared windows: all in one
// when the state does not say, or says it of other workspaces.
func OpenWindows(dir string) []Window {
	st, err := readStore(dir)
	if err != nil || len(st.Open) == 0 {
		return nil
	}
	if !slices.Equal(st.Open, idsOf(st.Windows)) {
		return []Window{{Open: st.Open, Shown: st.Last}}
	}
	return st.Windows
}

// Opened are the workspaces SetOpen recorded, kept or not yet kept (a
// folder's own, a workspace file's), in window order; none when there is
// no state.
func Opened(dir string) []Info {
	st, err := readStore(dir)
	if err != nil {
		return nil
	}
	var out []Info
	for _, id := range st.Open {
		if e, ok := st.Workspaces[id]; ok {
			out = append(out, e.info(id))
		} else if info, ok := unkept(id); ok {
			out = append(out, info)
		}
	}
	return out
}

// Last is the workspace saved most recently in dir; ok is false when
// there is none.
func Last(dir string) (Info, bool) {
	st, err := readStore(dir)
	if err != nil || st.Last == "" {
		return Info{}, false
	}
	if e, ok := st.Workspaces[st.Last]; ok {
		return e.info(st.Last), true
	}
	return unkept(st.Last)
}

// unkept is the workspace id names when none is kept under it yet (opened,
// not saved): a folder's own, or a workspace file's.
func unkept(id string) (Info, bool) {
	if IsWorkspaceFile(id) {
		sh, err := ReadShared(id)
		if err != nil {
			return Info{}, false
		}
		return Info{ID: id, Name: sh.Name, Root: sh.Folders[0], Folders: sh.Folders[1:], File: id}, true
	}
	if filepath.IsAbs(id) {
		return Info{ID: id, Root: id}, true
	}
	return Info{}, false
}

// readStore reads the workspaces file, or migrates the session file when
// there is none yet.
func readStore(dir string) (store, error) {
	st := store{Version: storeVersion, Workspaces: map[string]stored{}}
	path := StoreFile(dir)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fromSession(dir, st)
	}
	if err != nil {
		return st, err
	}
	var saved store
	if err := json.Unmarshal(data, &saved); err != nil {
		return st, &damagedFile{path, err}
	}
	if saved.Version != storeVersion || saved.Workspaces == nil {
		return st, &damagedFile{path, errors.New("invalid workspaces format")}
	}
	return saved, nil
}

// fromSession is the session file's state as workspaces: each root it
// kept becomes that folder's own workspace, as it showed when opened (the
// shared editor's tabs and the added folders). Each unsaved draft goes to
// one workspace only, so no text is kept twice: the one whose folder holds
// the file, else the one open last. Roots that only have a file of their
// own from before the session file come too.
func fromSession(dir string, st store) (store, error) {
	s, found, err := readSession(dir, "")
	if err != nil || !found {
		return st, err
	}
	legacy, _, err := migrate(dir, "", session{Version: sessionVersion, Workspaces: map[string]Workspace{}})
	if err != nil {
		return st, err
	}
	for root, w := range legacy.Workspaces {
		if _, ok := s.Workspaces[root]; ok {
			continue
		}
		s.Workspaces[root] = w
		for name, d := range legacy.Drafts {
			if _, ok := s.Drafts[name]; !ok && inside(root, name) {
				if s.Drafts == nil {
					s.Drafts = make(map[string]draft)
				}
				s.Drafts[name] = d
			}
		}
	}
	last := s.Last
	if _, ok := s.Workspaces[last]; !ok {
		last = ""
		for _, root := range s.Recent {
			if _, ok := s.Workspaces[root]; ok {
				last = root
				break
			}
		}
	}
	roots := slices.Sorted(maps.Keys(s.Workspaces))
	if last == "" && len(roots) > 0 {
		last = roots[0]
	}
	drafts := make(map[string]map[string]draft)
	for name, d := range s.Drafts {
		owner := ""
		for _, root := range roots {
			if inside(root, name) && len(root) > len(owner) {
				owner = root
			}
		}
		if owner == "" {
			owner = last
		}
		if drafts[owner] == nil {
			drafts[owner] = make(map[string]draft)
		}
		drafts[owner][name] = d
	}
	for _, root := range roots {
		part := s.in(root)
		part.drafts = drafts[root]
		st.Workspaces[root] = storedOf(part)
	}
	for _, root := range s.Recent {
		if _, ok := st.Workspaces[root]; ok {
			st.Recent = append(st.Recent, root)
		}
	}
	if last != "" && !slices.Contains(st.Recent, last) {
		st.Recent = slices.Insert(st.Recent, 0, last)
	}
	st.Last = last
	return st, nil
}

func inside(root, name string) bool {
	_, ok := workspace.Within(root, name)
	return root != "" && ok
}

// writeJSON writes v to path atomically, through a temporary file beside it.
func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return workspace.WriteAtomic(path, data, 0o600, 0o700)
}
