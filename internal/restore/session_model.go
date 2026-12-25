package restore

import (
	"maps"
	"path/filepath"
	"slices"

	"github.com/lunguini/penne/internal/workspace"
)

// sessionVersion is the session file's format. Version 1 was written only
// by a build that never shipped, older than the per-root files beside it:
// it is read as no session, so those files are migrated instead.
const sessionVersion = 2

// session is the whole session file: what every launch shares (the
// editor, unsaved drafts, the added projects) and, by root, what belongs
// to one workspace (its terminals and where they sit, sizes, history).
// Last is the root of the workspace saved most recently, which a launch
// from the app (with no folder to open) opens; Recent the roots saved, most
// recent first (RecentRoots).
type session struct {
	Version    int                  `json:"version"`
	Editor     editorState          `json:"editor"`
	Drafts     map[string]draft     `json:"drafts,omitempty"`
	Projects   projectsState        `json:"projects"`
	Workspaces map[string]Workspace `json:"workspaces,omitempty"`
	Last       string               `json:"last,omitempty"`
	Recent     []string             `json:"recent,omitempty"`
}

// recentKept is how many roots a session's Recent keeps.
const recentKept = 10

// touched is roots with root moved to the front, at most recentKept.
func touched(roots []string, root string) []string {
	out := append([]string{root}, slices.DeleteFunc(slices.Clone(roots), func(r string) bool { return r == root })...)
	return out[:min(len(out), recentKept)]
}

// editorState is the editor panes with their file tabs only. Paths are
// absolute on disk; a workspace's tab paths are derived from them when it
// opens. Layout is the tree over these panes (nil: one pane).
type editorState struct {
	Panes  []Pane          `json:"panes,omitempty"`
	Pane   int             `json:"pane,omitempty"`
	Layout *Split          `json:"layout,omitempty"`
	Path   string          `json:"path,omitempty"`
	Views  map[string]View `json:"views,omitempty"`
}

type draft struct {
	Text string `json:"text"`
	Base string `json:"base,omitempty"`
}

type projectsState struct {
	Folders   []string `json:"folders,omitempty"`
	Collapsed []string `json:"collapsed,omitempty"`
}

// snapshot is a workspace's view of the session: the shared parts and its
// own.
type snapshot struct {
	editor    editorState
	drafts    map[string]draft
	projects  projectsState
	workspace Workspace
}

func localWorkspace(w Workspace, root string) Workspace {
	w.Version, w.Root = version, root
	return w
}

func (s session) in(root string) snapshot {
	return snapshot{s.Editor, s.Drafts, s.Projects, localWorkspace(s.Workspaces[root], root)}
}

// snapshotOf splits a workspace's state into the shared parts and its own.
// The workspace keeps its whole pane list (terminal tabs and their places
// included), so it can come back exactly while the shared editor is the
// one it saved.
func snapshotOf(root string, w Workspace) snapshot {
	absolute, _ := pathConversions(root)
	w.Bookmarks = bookmarkPaths(w.Bookmarks, absolute)
	w.Closed = closedPaths(w.Closed, absolute)
	editor := editorOf(w).withPaths(absolute)
	drafts := make(map[string]draft, len(w.Unsaved))
	for _, path := range slices.Sorted(maps.Keys(w.Unsaved)) {
		if name := absolute(path); name != "" {
			drafts[name] = draft{w.Unsaved[path], w.Bases[path]}
		}
	}
	if len(drafts) == 0 {
		drafts = nil
	}
	var projects projectsState
	for _, path := range w.Folders {
		name := absolute(path)
		if name != "" && !slices.Contains(projects.Folders, name) {
			projects.Folders = append(projects.Folders, name)
		}
	}
	primary := absolute(root)
	var localCollapsed []string
	for _, id := range w.CollapsedProjects {
		if id == "." && !slices.Contains(projects.Folders, primary) {
			localCollapsed = []string{"."}
			continue
		}
		if name := absolute(id); slices.Contains(projects.Folders, name) {
			projects.Collapsed = append(projects.Collapsed, name)
		}
	}
	slices.Sort(projects.Collapsed)
	projects.Collapsed = slices.Compact(projects.Collapsed)

	w.Tabs, w.Path, w.Views, w.Unsaved, w.Bases = nil, "", nil, nil, nil
	w.Folders, w.CollapsedProjects = nil, localCollapsed
	return snapshot{editor, drafts, projects, localWorkspace(w, root)}
}

// joined is the workspace state root opens with. Its own panes come back
// as saved while the shared editor still has their shape (the same files
// in the same panes and layout); otherwise the shared editor's panes come
// back and the workspace's terminals go below them, in the format the
// legacy terminal panel used.
func (s snapshot) joined(root string) Workspace {
	absolute, relative := pathConversions(root)
	e := s.editor.withPaths(relative)
	w := s.workspace
	w.Bookmarks = bookmarkPaths(w.Bookmarks, relative)
	w.Closed = closedPaths(w.Closed, relative)
	// The caller prunes stale language overrides after loading.
	w.Languages, w.Indents = maps.Clone(w.Languages), maps.Clone(w.Indents)
	w.Panes = slices.Clone(w.Panes)
	own, panes := editorPanes(w)
	if s.editor.sameShape(own.withPaths(absolute)) {
		// The tab shown and the views (cursors, scroll) are the shared
		// editor's.
		for j, i := range panes {
			p := &w.Panes[i]
			p.Tabs = slices.Clone(p.Tabs)
			p.View = e.Panes[j].View
			if p.Shown < 0 || p.Shown >= len(p.Tabs) || p.Tabs[p.Shown].Terminal == 0 {
				p.Shown = fileTabIndex(p.Tabs, e.Panes[j].Shown)
			}
		}
		if (w.Pane < 0 || w.Pane >= len(w.Panes) || slices.Contains(panes, w.Pane)) && e.Pane < len(panes) {
			w.Pane = panes[e.Pane]
		}
	} else {
		w.Panes, w.Pane = e.Panes, e.Pane
		w.Layout, w.Splits = nil, e.Layout
		w.TermSplits, w.TermShown = nil, nil
		w.Terms = slices.Clone(w.Terms)
		for i := range w.Terms {
			w.Terms[i].Pane = 0
		}
	}
	w.Tabs, w.Path, w.Views = nil, e.Path, e.Views
	for name, draft := range s.drafts {
		path := relative(name)
		if path == "" {
			continue
		}
		if w.Unsaved == nil {
			w.Unsaved = make(map[string]string, len(s.drafts))
		}
		w.Unsaved[path] = draft.Text
		if draft.Base != "" {
			if w.Bases == nil {
				w.Bases = make(map[string]string)
			}
			w.Bases[path] = draft.Base
		}
	}
	w.Folders = slices.Clone(s.projects.Folders)
	w.CollapsedProjects = slices.Clone(w.CollapsedProjects)
	primary := absolute(root)
	if slices.Contains(w.Folders, primary) {
		w.CollapsedProjects = nil
	}
	for _, name := range s.projects.Collapsed {
		if name == primary {
			name = "."
		}
		w.CollapsedProjects = append(w.CollapsedProjects, name)
	}
	return w
}

func bookmarkPaths(bookmarks []Bookmark, path func(string) string) []Bookmark {
	if len(bookmarks) == 0 {
		return nil
	}
	out := make([]Bookmark, 0, len(bookmarks))
	for _, bookmark := range bookmarks {
		bookmark.Path = path(bookmark.Path)
		if bookmark.Path != "" && bookmark.Line >= 0 {
			out = append(out, bookmark)
		}
	}
	return out
}

func closedPaths(tabs []ClosedTab, path func(string) string) []ClosedTab {
	var out []ClosedTab
	for _, t := range tabs {
		if t.Path = path(t.Path); t.Path != "" {
			out = append(out, t)
		}
	}
	return out
}

// editorOf is w's editor: its panes that are not terminal-only, with
// their file tabs, and the layout over them.
func editorOf(w Workspace) editorState {
	e, _ := editorPanes(w)
	return e
}

// editorPanes is editorOf, and which of w's panes each editor pane is.
func editorPanes(w Workspace) (editorState, []int) {
	e := editorState{Path: w.Path, Views: w.Views}
	panes := w.Panes
	if len(panes) == 0 && (len(w.Tabs) > 0 || w.Path != "") {
		panes = []Pane{{Tabs: w.Tabs, Path: w.Path}} // the format before panes
	}
	m := make([]int, len(panes))
	var own []int
	for i, p := range panes {
		m[i] = -1
		var files []Tab
		shown := 0
		for j, t := range p.Tabs {
			if t.Terminal > 0 || t.Path == "" {
				continue
			}
			if j == p.Shown {
				shown = len(files)
			}
			files = append(files, t)
		}
		if len(files) == 0 && p.Path == "" && len(p.Tabs) > 0 {
			continue // a pane of terminals
		}
		m[i] = len(e.Panes)
		own = append(own, i)
		e.Panes = append(e.Panes, Pane{Tabs: files, Shown: shown, Path: p.Path, View: p.View})
	}
	if w.Pane >= 0 && w.Pane < len(m) && m[w.Pane] >= 0 {
		e.Pane = m[w.Pane]
	}
	layout := w.Layout
	if layout == nil {
		layout = w.Splits
	}
	if e.Layout = RemapSplit(layout, m); e.Layout != nil {
		if len(e.Layout.Kids) == 0 {
			e.Layout = nil
		} else {
			e.Layout.Weight = 0 // the root's share is shared with the terminals
		}
	}
	return e, own
}

// fileTabIndex is the index in tabs of the nth file tab (0 when none).
func fileTabIndex(tabs []Tab, n int) int {
	for i, t := range tabs {
		if t.Terminal == 0 {
			if n == 0 {
				return i
			}
			n--
		}
	}
	return 0
}

// sameShape reports whether other has e's panes, with the same tabs, and
// e's layout. Cursors, the tab shown and the active pane can differ.
func (e editorState) sameShape(other editorState) bool {
	strip := func(e editorState) editorState {
		e.Path, e.Views, e.Pane = "", nil, 0
		e.Panes = slices.Clone(e.Panes)
		for i := range e.Panes {
			e.Panes[i].View, e.Panes[i].Shown = View{}, 0
		}
		return e
	}
	return sameState(strip(e), strip(other))
}

func (e editorState) withPaths(path func(string) string) editorState {
	e.Path = path(e.Path)
	e.Panes = slices.Clone(e.Panes)
	for i := range e.Panes {
		p := &e.Panes[i]
		p.Path, p.Tabs = path(p.Path), tabPaths(p.Tabs, path)
	}
	var views map[string]View
	for _, name := range slices.Sorted(maps.Keys(e.Views)) {
		if id := path(name); id != "" {
			if views == nil {
				views = make(map[string]View, len(e.Views))
			}
			views[id] = e.Views[name]
		}
	}
	e.Views = views
	return e
}

func tabPaths(tabs []Tab, path func(string) string) []Tab {
	var out []Tab
	for _, t := range tabs {
		t.Path = path(t.Path)
		if t.Path != "" {
			out = append(out, t)
		}
	}
	return out
}

// pathConversions turns a workspace's paths (relative to root, with slash
// separators, or absolute outside it) into absolute ones and back.
func pathConversions(root string) (absolute, relative func(string) string) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		realRoot = root
	}
	return func(path string) string {
			if path == "" {
				return ""
			}
			path = filepath.FromSlash(path)
			if filepath.IsAbs(path) {
				if rel, ok := workspace.Within(root, path); ok {
					return filepath.Join(realRoot, rel)
				}
				return filepath.Clean(path)
			}
			if filepath.IsLocal(path) {
				return filepath.Join(realRoot, path)
			}
			return ""
		}, func(path string) string {
			if path == "" {
				return ""
			}
			if rel, ok := workspace.Within(realRoot, path); ok && rel != "." {
				return filepath.ToSlash(rel)
			}
			if rel, ok := workspace.Within(root, path); ok && rel != "." {
				return filepath.ToSlash(rel)
			}
			return path
		}
}

// RemapSplit renumbers a saved tree's leaves through m (saved pane ->
// restored pane, -1: not restored), dropping legacy terminal leaves and
// leaves with no pane, and collapsing a box left with one child into it.
func RemapSplit(b *Split, m []int) *Split {
	if b == nil {
		return nil
	}
	if len(b.Kids) == 0 {
		if b.Term || b.Pane < 0 || b.Pane >= len(m) || m[b.Pane] < 0 {
			return nil
		}
		leaf := *b
		leaf.Pane = m[b.Pane]
		return &leaf
	}
	var kids []Split
	for i := range b.Kids {
		if k := RemapSplit(&b.Kids[i], m); k != nil {
			kids = append(kids, *k)
		}
	}
	switch len(kids) {
	case 0:
		return nil
	case 1:
		only := kids[0]
		only.Weight = b.Weight
		return &only
	}
	box := *b
	box.Kids = kids
	return &box
}
