package app

import (
	"bytes"
	"context"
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
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/workspace"
)

// autosaveEvery is how often changed state is written, so a crash loses
// little.
const autosaveEvery = 5 * time.Second

// restoring is the state restore: where it is kept, what was last written,
// and the views of restored files still to load.
type restoring struct {
	started    bool
	dir        string // "" when off
	checkpoint *restore.Checkpoint
	pending    bool   // the session is being read
	loaded     bool   // the session was read, so writing replaces nothing unread
	last       []byte // the state as last written (unchanged state is not rewritten)
	drafts     drafts // and its unsaved buffers
	views      map[string]restore.View
	unsaved    map[string]keptText // edits kept for files still to load
	languages  map[string]string
	// hidden are added projects the workspace's folder holds or is in,
	// kept in their place in the session's list.
	hidden        []hiddenProject
	rootCollapsed bool    // the workspace folder's section collapsed, while it has none
	fit           fitting // restored split shares still to fit to the frame
}

// hiddenProject is an added project left out of the tree while the
// workspace's folder covers it, kept at its index in the saved list.
type hiddenProject struct {
	path      string
	index     int
	collapsed bool
}

// keptText is a file's unsaved text, and the SHA-256 of the version it edits.
type keptText struct{ text, base string }

// startRestore reads the session (the workspace's terminals too, at
// launch), applies it, and keeps writing it as it changes.
func (s *State) startRestore(terms bool, fx flatte.Effects[State]) {
	dir, err := s.deps.stateDir()
	if err != nil || dir == "" {
		s.openScanned(fx)
		return
	}
	s.restore.dir = dir
	if !s.noFolder { // nothing to read or keep until a folder opens (switchTo)
		s.loadState(terms, fx)
	}
	_ = flatte.Every(fx, "state.autosave", autosaveEvery, func(s *State, _ time.Time) { s.writeState(fx) })
}

// loadState reads the session joined with the current workspace's state
// off the loop and applies it.
func (s *State) loadState(terms bool, fx flatte.Effects[State]) {
	dir, root, id, file := s.restore.dir, s.rootAbs(), s.workspaceID(), s.space.file
	checkpoint := new(restore.Checkpoint)
	s.restore.checkpoint, s.restore.pending = checkpoint, true
	type result struct {
		workspace restore.Workspace
		found     bool
		project   json.RawMessage // the root's own settings layer
		shared    []byte          // the workspace file as read
		kept      []restore.Info  // the workspaces kept, for the switcher and the launcher
		warning   error           // a damaged file set aside, a project settings file not read
	}
	flatte.Latest(fx, "state.load",
		func(context.Context) (result, error) {
			w, ok, err := checkpoint.Load(dir, id, root)
			var warning error
			if errors.Is(err, restore.ErrDamaged) {
				aside, aerr := restore.SetAside(dir)
				if aerr != nil {
					return result{}, errors.Join(err, aerr)
				}
				warning = setAsideError{aside, err}
				w, ok, err = checkpoint.Load(dir, id, root)
			}
			if err != nil {
				return result{}, errors.Join(warning, err)
			}
			if err := restore.Touch(dir, id); err != nil { // it opened: a launch from the app reopens it
				warning = errors.Join(warning, err)
			}
			var shared []byte
			if file != "" { // the file's name, folders and settings win over the copy kept
				sh, err := restore.ReadShared(file)
				if err != nil {
					warning = errors.Join(warning, err)
				} else {
					w.Name, w.Settings, w.Folders = sh.Name, sh.Settings, sh.Folders[1:]
					shared, _ = restore.MarshalShared(file, sh)
				}
			}
			project, perr := readProjectLayer(root)
			if perr != nil {
				warning = errors.Join(warning, errors.New(projectSettingsFile(root)+": "+perr.Error()))
			}
			for path := range w.Languages {
				if !restoreLanguagePathExists(root, path) {
					delete(w.Languages, path)
				}
			}
			return result{workspace: w, found: ok, project: project, shared: shared, kept: keptWorkspaces(dir), warning: warning}, nil
		},
		func(s *State, r result, err error) {
			if s.restore.checkpoint != checkpoint {
				return // another folder opened meanwhile
			}
			s.restore.pending = false
			defer s.openScanned(fx)
			if err != nil {
				// Not read and still there: nothing is written over it.
				s.notice = "Could not restore the workspace: " + err.Error()
				return
			}
			s.restore.loaded = true
			s.space.shared, s.switcher.list = r.shared, r.kept
			if r.found || file != "" {
				s.applyState(r.workspace, terms, fx)
			}
			s.adoptLayers(r.project, r.workspace.Settings, fx)
			checkpoint.Saw(root, s.snapshot()) // as this window holds it
			if r.warning != nil {
				s.notice = "Could not restore the workspace: " + r.warning.Error()
			}
		})
}

// setAsideError is a damaged state file, moved to path.
type setAsideError struct {
	path string
	err  error
}

func (e setAsideError) Error() string { return e.err.Error() + " (kept as " + e.path + ")" }

func restoreLanguagePathExists(root, path string) bool {
	if !filepath.IsAbs(path) && !filepath.IsLocal(filepath.FromSlash(path)) {
		return false
	}
	_, err := os.Stat(onDisk(root, path))
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}

// snapshot is the workspace's state now, the shared session's included.
func (s *State) snapshot() restore.Workspace {
	w, d := s.snapshotDrafts()
	d.fill(&w)
	return w
}

// draft is an unsaved buffer's text as of a snapshot: a buffer.Text does
// not change, so joining it into Unsaved can wait and leave the loop.
type draft struct {
	text buffer.Text
	doc  editor.Doc
	ver  uint64
}

// drafts are the unsaved buffers a snapshot leaves out of Unsaved, by path.
type drafts map[string]draft

// fill puts the drafts' texts in w's Unsaved.
func (d drafts) fill(w *restore.Workspace) {
	for path, dr := range d {
		w.Unsaved[path] = strings.Join(dr.text.LinesRange(nil, 0, dr.text.Lines()), "\n")
	}
}

// same reports drafts of the same texts: the same buffers, at the same
// versions.
func (d drafts) same(o drafts) bool {
	return maps.EqualFunc(d, o, func(a, b draft) bool { return a.doc == b.doc && a.ver == b.ver })
}

// snapshotDrafts is snapshot with the unsaved buffers' texts left to fill.
func (s *State) snapshotDrafts() (restore.Workspace, drafts) {
	d := drafts{}
	w := restore.Workspace{
		Views: map[string]restore.View{}, Unsaved: map[string]string{}, Bases: map[string]string{},
		Sizes: sizesOut(s.sizes.terminal()), Window: new(sizesOut(s.sizes.windowed())),
		HideTree: !s.toolOn(toolFiles), HideSessions: !s.toolOn(toolAgents), OutlineOpen: s.toolOn(toolOutline), ProblemsOpen: s.toolOn(toolProblems), TermOpen: s.terms.open, Term: s.terms.cur,
		Recent: append([]string(nil), s.recent...), Launched: slices.Clone(s.launched), Sessions: s.agents.sessions.Keep(s.rootAbs()),
		Bookmarks: slices.Clone(s.bookmarks),
		Languages: cloneStringMap(s.restore.languages), Accepted: cloneHistory(s.accepted),
		Name: s.space.name, File: s.space.file, Settings: s.space.settings,
	}
	s.snapshotProjects(&w)
	w.Rails = s.railsOut()
	if s.currentFile().path != "" && !isPage(s.currentFile().path) {
		w.Path = s.currentFile().path
	}
	w.Pane = s.pane
	for _, v := range s.panes {
		var sels []editor.Sel
		primary := 0
		path := v.shownPath()
		if v.terminal() != nil {
			for _, tab := range v.tabs {
				if tab.terminal == nil && tab.path != "" {
					path = tab.path
					break
				}
			}
		}
		if f := s.files[path]; f != nil && f.ready() {
			sels, primary = f.doc.SelsForView(v.viewID)
		} else if v.restored != nil {
			sels = selsOf(*v.restored)
		}
		p := restore.Pane{Tabs: tabsOut(s, v.tabs), Shown: shownTabOut(v.tabs, v.shown), View: viewOut(sels, primary, v.scroll)}
		if i := slices.Index(s.terms.list, v.hidden); v.hidden != nil && i >= 0 {
			p.Hidden = i + 1
		}
		w.Panes = append(w.Panes, p)
	}
	for path, f := range s.files {
		if !f.ready() {
			continue
		}
		sels, primary := f.doc.SelsForView(editor.UnshownView)
		scroll := 0
		for _, pane := range s.panes {
			if slices.ContainsFunc(pane.tabs, func(tab paneTab) bool { return tab.terminal == nil && tab.path == path }) {
				sels, primary = f.doc.SelsForView(pane.viewID)
				if pane.shownPath() == path {
					scroll = pane.scroll
				}
				break
			}
		}
		w.Views[path] = viewOut(sels, primary, scroll)
		if f.doc.Dirty() {
			t := f.doc.Text()
			if f.ver.Known() && !f.ver.Gone {
				w.Bases[path] = hex.EncodeToString(f.ver.Sum[:])
			}
			d[path] = draft{text: t, doc: f.doc, ver: f.doc.Version()}
		}
	}
	for path, v := range s.restore.views { // restored files not loaded yet
		if _, ok := w.Views[path]; !ok {
			w.Views[path] = v
		}
	}
	for path, k := range s.restore.unsaved { // nor their edits
		if _, ok := d[path]; ok {
			continue
		}
		w.Unsaved[path] = k.text
		delete(w.Bases, path)
		if k.base != "" {
			w.Bases[path] = k.base
		}
	}
	for _, tm := range s.terms.list { // ended shells too: they come back fresh, history kept
		w.Terms = append(w.Terms, restore.Term{Dir: tm.restoreDir(), Label: tm.label, History: tm.histName, Session: tm.session, Hidden: s.terminalHidden(tm)})
	}
	if len(s.splits.refs()) > 1 {
		sp := splitOut(s.splits)
		w.Layout = &sp
	}
	return w, d
}

// snapshotProjects puts the added projects, and which are collapsed, in w,
// the ones the workspace's folder hides included.
func (s *State) snapshotProjects(w *restore.Workspace) {
	rootCollapsed := s.restore.rootCollapsed
	if s.isSection(rootID) {
		rootCollapsed = s.projectCollapsed(rootID)
	}
	if rootCollapsed {
		w.CollapsedProjects = append(w.CollapsedProjects, rootID)
	}
	for _, f := range s.folders {
		w.Folders = append(w.Folders, f.path)
		if s.projectCollapsed(f.path) {
			w.CollapsedProjects = append(w.CollapsedProjects, f.path)
		}
	}
	for _, f := range s.restore.hidden {
		w.Folders = slices.Insert(w.Folders, min(f.index, len(w.Folders)), f.path)
		if f.collapsed {
			w.CollapsedProjects = append(w.CollapsedProjects, f.path)
		}
	}
}

func tabsOut(s *State, tabs []paneTab) []restore.Tab {
	var out []restore.Tab
	for _, t := range tabs {
		if t.terminal != nil {
			if i := slices.Index(s.terms.list, t.terminal); i >= 0 {
				out = append(out, restore.Tab{Terminal: i + 1})
			}
		} else if !isPage(t.path) {
			var view restore.View
			if t.pos != nil {
				view.Scroll = t.pos.scroll
			}
			out = append(out, restore.Tab{Path: t.path, Preview: t.preview, Source: isMarkdown(t.path) && !t.live, View: view})
		}
	}
	return out
}

func shownTabOut(tabs []paneTab, shown int) int {
	if shown < 0 || shown >= len(tabs) {
		return 0
	}
	index := 0
	for i, tab := range tabs {
		if i == shown {
			if tab.terminal != nil || !isPage(tab.path) {
				return index
			}
			return 0
		}
		if tab.terminal != nil || !isPage(tab.path) {
			index++
		}
	}
	return 0
}

func viewOut(sels []editor.Sel, primary, scroll int) restore.View {
	v := restore.View{Scroll: scroll}
	if primary >= 0 && primary < len(sels) {
		c, a := sels[primary].Cursor, sels[primary].Anchor
		v.Line, v.Col, v.AnchorLine, v.AnchorCol = c.Line, c.Col, a.Line, a.Col
	}
	return v
}

// selsOf is a view's selection.
func selsOf(v restore.View) []editor.Sel {
	return []editor.Sel{{Anchor: buffer.Pos{Line: v.AnchorLine, Col: v.AnchorCol}, Cursor: buffer.Pos{Line: v.Line, Col: v.Col}}}
}

// writeState writes the state off the loop when it changed since the last
// write.
func (s *State) writeState(fx flatte.Effects[State]) {
	if s.restore.dir == "" || !s.restore.loaded {
		return
	}
	// Only what is cheap happens here: the drafts' texts are joined and
	// the state marshalled and written off the loop, and only when it
	// changed (the drafts by version).
	w, d := s.snapshotDrafts()
	data, err := json.Marshal(w)
	if err != nil {
		return
	}
	if bytes.Equal(data, s.restore.last) && d.same(s.restore.drafts) {
		return
	}
	s.restore.last, s.restore.drafts = data, d
	k, ticket, checkpoint := s.keeping(w), writes.ticket(), s.restore.checkpoint
	flatte.Go(fx, "state.write",
		func(context.Context) ([]byte, error) {
			d.fill(&k.w)
			return k.write(checkpoint, ticket)
		},
		func(s *State, shared []byte, err error) {
			if s.restore.checkpoint != checkpoint {
				return
			}
			if shared != nil {
				s.space.shared = shared
			}
			if err != nil && bytes.Equal(s.restore.last, data) {
				s.restore.last = nil // try again next time
				s.notice = "Could not keep the workspace state: " + err.Error()
			}
		})
}

// keepState writes the state now, on the loop (quitting, or leaving the
// workspace): it reports whether the state, unsaved edits included, is
// safe.
func (s *State) keepState() bool {
	if s.restore.dir == "" || !s.restore.loaded {
		return false
	}
	shared, err := s.keeping(s.snapshot()).write(s.restore.checkpoint, writes.ticket())
	if shared != nil {
		s.space.shared = shared
	}
	if err != nil {
		s.notice = "Could not keep the workspace state: " + err.Error()
		return false
	}
	return true
}

// stateWrite is a workspace's state to write: into the state folder and, for
// a workspace saved as a file, its name, folders and settings into that
// file when they changed.
type stateWrite struct {
	dir, id, root string
	w             restore.Workspace
	shared        []byte // the file as last read or written
}

func (s *State) keeping(w restore.Workspace) stateWrite {
	return stateWrite{dir: s.restore.dir, id: s.workspaceID(), root: s.rootAbs(), w: w, shared: s.space.shared}
}

// write writes k, returning the workspace file's new content when it
// wrote it.
func (k stateWrite) write(checkpoint *restore.Checkpoint, ticket uint64) ([]byte, error) {
	err := writes.write(restore.StoreFile(k.dir), ticket, func() error { return checkpoint.Save(k.dir, k.id, k.root, k.w) })
	if err != nil || k.w.File == "" {
		return nil, err
	}
	sh := restore.Shared{Name: k.w.Name, Folders: append([]string{k.root}, k.w.Folders...), Settings: k.w.Settings}
	data, err := restore.MarshalShared(k.w.File, sh)
	if err != nil || bytes.Equal(data, k.shared) {
		return nil, err
	}
	return data, restore.WriteShared(k.w.File, sh)
}

// shellHistory is the history a terminal running shell keeps, named name
// (a new name when ""), while state is kept; ok is false otherwise or for
// a shell whose history Penne does not know.
func (s *State) shellHistory(shell, name string) (term.Hist, string, bool) {
	dir, err := s.deps.stateDir()
	if err != nil || dir == "" {
		return term.Hist{}, "", false
	}
	if name == "" {
		var b [6]byte
		rand.Read(b[:])
		name = "penne_" + hex.EncodeToString(b[:]) // fish allows letters, digits and _
	}
	h, ok := term.History(shell, name, filepath.Join(dir, "history"))
	return h, name, ok
}

// applyState puts a saved state back: sizes, tabs and panes (their files
// load, unsaved edits on top), and at launch the terminals.
func (s *State) applyState(w restore.Workspace, terms bool, fx flatte.Effects[State]) {
	s.space.name, s.space.file = w.Name, w.File
	s.applySizes(w)
	s.toolRails = s.railsIn(w.Rails, w.Sides)
	s.setTool(toolFiles, !w.HideTree)
	s.setTool(toolAgents, !w.HideSessions)
	s.setTool(toolOutline, w.OutlineOpen)
	s.setTool(toolProblems, w.ProblemsOpen)
	s.recent = append([]string(nil), w.Recent...)
	s.launched = slices.Clone(w.Launched)
	s.accepted = cloneHistory(w.Accepted)
	s.bookmarks = slices.Clone(w.Bookmarks)
	s.restore.languages = cloneStringMap(w.Languages)
	s.agents.sessions.Restore(s.rootAbs(), w.Sessions)
	s.restore.views = map[string]restore.View{}
	for p, v := range w.Views {
		s.restore.views[p] = v
	}
	var fresh []*terminal // hidden terminals whose shell starts afresh: nothing of what was hidden runs in them
	if terms && len(s.terms.list) == 0 {
		for _, saved := range w.Terms {
			dir := saved.Dir
			if info, err := os.Stat(dir); err != nil || !info.IsDir() || !filepath.IsAbs(dir) {
				dir = s.rootAbs()
			}
			tm := s.startTerminal(dir, saved.History, saved.Session, fx)
			tm.label = saved.Label
			if saved.Hidden && (saved.Session == "" || tm.session != saved.Session) {
				fresh = append(fresh, tm)
			}
		}
	}
	hasFiles := false
	for i := range s.panes {
		hasFiles = hasFiles || paneHasFile(&s.panes[i])
	}
	if !hasFiles {
		terminalRefs := s.terms.list
		if !terms {
			terminalRefs = nil
		}
		paneMap := make([]int, max(len(w.Panes), 1))
		for i := range paneMap {
			paneMap[i] = -1
		}
		s.panes = nil
		placed := map[*terminal]bool{}
		if len(w.Panes) > 0 {
			for i, saved := range w.Panes[:min(len(w.Panes), maxPanes+maxTermPanes)] {
				tabs := tabsIn(saved.Tabs, terminalRefs, placed)
				if len(tabs) == 0 && saved.Path != "" {
					tabs = []paneTab{{path: saved.Path}}
				}
				if !terms && len(tabs) == 0 && hasTerminalRefs([]restore.Pane{saved}) {
					continue
				}
				shown := min(max(saved.Shown, 0), len(tabs)-1)
				if saved.Path != "" {
					if j := slices.IndexFunc(tabs, func(tab paneTab) bool { return tab.terminal == nil && tab.path == saved.Path }); j >= 0 {
						shown = j
					}
				}
				if len(tabs) == 0 {
					shown = -1
				}
				view := saved.View
				paneMap[i] = len(s.panes)
				pane := paneState{viewID: len(s.panes) + 1, tabs: tabs, shown: shown, viewPos: viewPos{scroll: saved.View.Scroll}, restored: &view}
				if h := saved.Hidden - 1; h >= 0 && h < len(terminalRefs) && slices.ContainsFunc(tabs, func(tab paneTab) bool { return tab.terminal == terminalRefs[h] }) {
					pane.hidden = terminalRefs[h] // shown again with the terminals
				}
				s.panes = append(s.panes, pane)
			}
		} else {
			tabs := tabsIn(w.Tabs, terminalRefs, placed)
			shown := 0
			if len(tabs) == 0 {
				shown = -1
			}
			if w.Path != "" {
				if i := slices.IndexFunc(tabs, func(tab paneTab) bool { return tab.terminal == nil && tab.path == w.Path }); i >= 0 {
					shown = i
				} else {
					tabs = append(tabs, paneTab{path: w.Path})
					shown = len(tabs) - 1
				}
			}
			s.panes = []paneState{{viewID: s.viewBase + 1, tabs: tabs, shown: shown}}
			paneMap[0] = 0
			if v, ok := w.Views[w.Path]; ok {
				s.panes[0].restored = &v
			}
		}
		if len(s.panes) == 0 {
			s.panes = []paneState{{viewID: s.viewBase + 1, shown: -1}}
			paneMap[0] = 0
		}
		editorPanes := len(s.panes)
		if !terms && len(s.terms.list) > 0 {
			tabs := make([]paneTab, len(s.terms.list))
			for i, tm := range s.terms.list {
				tabs[i] = paneTab{terminal: tm}
			}
			shown := min(max(s.terms.cur, 0), len(tabs)-1)
			s.panes = append(s.panes, paneState{viewID: len(s.panes) + 1, tabs: tabs, shown: shown})
		}
		s.pane = min(max(w.Pane, 0), max(editorPanes-1, 0))
		if !terms {
			w.Layout = restore.RemapSplit(w.Layout, paneMap)
			w.Splits = restore.RemapSplit(w.Splits, paneMap)
			w.TermSplits = nil
			w.TermShown = nil
		}
		if terms && len(w.Panes) > 0 && !hasTerminalRefs(w.Panes) && !slices.ContainsFunc(w.Terms, func(t restore.Term) bool { return t.Hidden }) {
			s.restoreLegacyTerminalTabs(w)
		} else if terms && len(w.Panes) == 0 && len(s.terms.list) > 0 {
			s.restoreLegacyTerminalTabs(w)
		}
	} else {
		for _, p := range w.Panes {
			s.mergeRestoredTabs(p.Tabs)
		}
		s.mergeRestoredTabs(w.Tabs)
	}
	s.applyProjects(w, fx)
	s.restore.unsaved = map[string]keptText{}
	for p, text := range w.Unsaved {
		s.restore.unsaved[p] = keptText{text, w.Bases[p]}
		if !s.tabbed(p) { // its tab was closed while it could not load
			i := s.editorPaneIndex()
			s.pane = i
			s.setActiveTabs(append(s.activeTabs(), paneTab{path: p}))
			if s.activePane().shown < 0 {
				s.activePane().shown = len(s.activePane().tabs) - 1
			}
		}
	}
	// Load what shows, and every unsaved file (its edits must not wait for
	// a click).
	want := map[string]bool{}
	for p := range w.Unsaved {
		want[p] = true
	}
	shown := ""
	if s.activePane().shownPath() == "" && s.tabIndex(w.Path) >= 0 {
		shown = w.Path
		want[shown] = true
	}
	for _, p := range s.panes {
		if p.terminal() == nil && p.shownPath() != "" {
			want[p.shownPath()] = true
		}
	}
	for p := range want {
		s.loadRestored(p, fx)
	}
	if s.panes[s.pane].terminal() == nil {
		s.lastEditorView = s.panes[s.pane].viewID
		s.lastEditorPath = s.panes[s.pane].shownPath()
	}
	if shown != "" {
		s.setCurrentFile(s.files[shown])
		s.focus.Select(int(PaneEditor))
	}
	if terms && len(s.terms.list) > 0 {
		s.terms.open = w.TermOpen
		if s.panes[s.pane].terminal() != nil {
			s.showTerminal(s.panes[s.pane].terminal())
		} else if len(s.terms.list) > 0 {
			s.terms.cur = min(max(w.Term, 0), len(s.terms.list)-1)
		}
	}
	s.restoreWorkspaceLayout(w, terms)
	for _, tm := range fresh {
		s.placeTerminal(tm, false)
	}
}

// mergeRestoredTabs adds the saved file tabs to the active pane, after the
// tabs opened while the session was being read.
func (s *State) mergeRestoredTabs(tabs []restore.Tab) {
	for _, t := range tabs {
		if t.Terminal == 0 && t.Path != "" && !s.tabbed(t.Path) {
			tab := restoredPaneTab(t)
			tab.preview = tab.preview && s.previewIndex() < 0
			s.setActiveTabs(append(s.activeTabs(), tab))
		}
	}
}

// applyProjects adds the saved projects to the tree, collapsed as they
// were. One the workspace's folder holds, or is in, is kept aside.
func (s *State) applyProjects(w restore.Workspace, fx flatte.Effects[State]) {
	s.restore.rootCollapsed = slices.Contains(w.CollapsedProjects, rootID)
	root := realPath(s.rootAbs())
	for i, path := range w.Folders {
		if includesFolder(root, path) || includesFolder(path, root) {
			s.restore.hidden = append(s.restore.hidden, hiddenProject{
				path: path, index: i, collapsed: slices.Contains(w.CollapsedProjects, path),
			})
			continue
		}
		s.addFolder(path, "", fx)
	}
	for _, id := range w.CollapsedProjects {
		if s.isSection(id) {
			delete(s.treeWatch.pendingExpanded, id)
			if s.expanded(id) {
				s.tree.Toggle(id)
			}
		}
	}
}

func hasTerminalRefs(panes []restore.Pane) bool {
	for _, pane := range panes {
		for _, tab := range pane.Tabs {
			if tab.Terminal > 0 {
				return true
			}
		}
	}
	return false
}

func (s *State) restoreLegacyTerminalTabs(w restore.Workspace) {
	if len(s.terms.list) == 0 {
		return
	}
	groups := make([]int, len(s.terms.list))
	maxGroup := 0
	valid := true
	for i := range s.terms.list {
		if i >= len(w.Terms) || w.Terms[i].Pane < 0 || w.Terms[i].Pane >= maxTermPanes {
			valid = false
			break
		}
		groups[i] = w.Terms[i].Pane
		maxGroup = max(maxGroup, groups[i])
	}
	used := map[int]bool{}
	if valid {
		for _, group := range groups {
			used[group] = true
		}
		valid = len(used) == maxGroup+1
	}
	if !valid {
		clear(groups)
		maxGroup = 0
	}
	for group := 0; group <= maxGroup; group++ {
		var tabs []paneTab
		shown := -1
		for i, tm := range s.terms.list {
			if groups[i] != group {
				continue
			}
			if shown < 0 {
				shown = len(tabs)
			}
			tabs = append(tabs, paneTab{terminal: tm})
		}
		if group < len(w.TermShown) {
			index := w.TermShown[group]
			if index >= 0 && index < len(s.terms.list) && groups[index] == group {
				shown = slices.IndexFunc(tabs, func(tab paneTab) bool { return tab.terminal == s.terms.list[index] })
			}
		}
		if len(tabs) > 0 {
			s.panes = append(s.panes, paneState{viewID: len(s.panes) + 1, tabs: tabs, shown: shown})
		}
	}
}

func (s *State) restoreWorkspaceLayout(w restore.Workspace, terms bool) {
	termN := len(s.terminalOnlyPanes())
	editorN := len(s.panes) - termN
	if editorN < 0 {
		editorN = 0
	}
	if w.Layout != nil {
		var b splitBox
		if hasLegacyTermLeaves(*w.Layout) {
			b = legacySplitIn(*w.Layout, editorN, terms)
		} else {
			b = splitIn(*w.Layout)
		}
		if validPaneTree(b, len(s.panes)) {
			s.splits = b
			s.restore.fit = fitWorkspace
			return
		}
	}
	editors := splitsIn(w.Splits, editorN)
	if terms && termN > 0 && !hasTerminalRefs(w.Panes) {
		terminals := splitsIn(w.TermSplits, termN)
		offsetPanes(&terminals, editorN)
		frameH := s.frameH
		if frameH <= 0 {
			frameH = panelRows + minEditorRows + 2
		}
		rows := s.sizes.terminal().termRows
		if rows <= 0 {
			rows = s.termRows(frameH)
		}
		termWeight := float64(rows + 1)
		editorWeight := float64(max(frameH-rows-2, minEditorRows))
		editors.Weight, terminals.Weight = editorWeight, termWeight
		s.splits = splitBox{Down: true, Weight: editorWeight + termWeight, Kids: []splitBox{editors, terminals}}
	} else {
		s.splits = splitsIn(w.Splits, len(s.panes))
	}
	s.restore.fit = fitWorkspace
}

func hasLegacyTermLeaves(split restore.Split) bool {
	if split.Term {
		return true
	}
	for _, child := range split.Kids {
		if hasLegacyTermLeaves(child) {
			return true
		}
	}
	return false
}

func legacySplitIn(saved restore.Split, editorN int, terms bool) splitBox {
	if len(saved.Kids) == 0 {
		if saved.Term {
			if !terms {
				return emptyBox()
			}
			return leafBox(editorN + saved.Pane)
		}
		return leafBox(saved.Pane)
	}
	b := splitBox{Down: saved.Down, Weight: float64(saved.Weight)}
	for _, child := range saved.Kids {
		if box := legacySplitIn(child, editorN, terms); !box.empty() {
			b.Kids = append(b.Kids, box)
		}
	}
	switch len(b.Kids) {
	case 0:
		return emptyBox()
	case 1:
		b.Kids[0].Weight = b.weight()
		return b.Kids[0]
	default:
		return b
	}
}

func offsetPanes(b *splitBox, offset int) {
	if b.leaf() {
		b.Pane += offset
		return
	}
	for i := range b.Kids {
		offsetPanes(&b.Kids[i], offset)
	}
}

func validPaneTree(b splitBox, panes int) bool {
	if panes == 0 {
		return b.empty()
	}
	if !validSplitShape(b) {
		return false
	}
	seen := make([]bool, panes)
	for _, ref := range b.refs() {
		if ref.Pane < 0 || ref.Pane >= panes || seen[ref.Pane] {
			return false
		}
		seen[ref.Pane] = true
	}
	return len(b.refs()) == panes
}

func validSplitShape(b splitBox) bool {
	if b.leaf() {
		return true
	}
	if b.empty() || len(b.Kids) < 2 {
		return false
	}
	for _, child := range b.Kids {
		if !validSplitShape(child) {
			return false
		}
	}
	return true
}

// tabsIn is a saved pane's tabs. A terminal is in one tab only, so one
// that placed already holds (a layout saved while two tabs held it) is
// dropped.
func tabsIn(tabs []restore.Tab, terminals []*terminal, placed map[*terminal]bool) []paneTab {
	var out []paneTab
	for _, tab := range tabs {
		if tab.Terminal > 0 {
			if i := tab.Terminal - 1; i < len(terminals) && !placed[terminals[i]] {
				placed[terminals[i]] = true
				out = append(out, paneTab{terminal: terminals[i]})
			}
		} else if tab.Path != "" {
			out = append(out, restoredPaneTab(tab))
		}
	}
	return out
}

func restoredPaneTab(tab restore.Tab) paneTab {
	out := paneTab{path: tab.Path, preview: tab.Preview, live: isMarkdown(tab.Path) && !tab.Source, restoredPos: tab.View.Scroll != 0}
	if tab.View.Scroll != 0 {
		out.pos = &viewPos{scroll: tab.View.Scroll}
	}
	return out
}

// loadRestored loads path off the loop as a restored buffer: its kept text,
// if any, goes over the file on disk as one undoable edit — or, the file
// gone, becomes a new unsaved file — and its view goes back. Kept text stays
// kept until it is in a buffer.
func (s *State) loadRestored(path string, fx flatte.Effects[State]) {
	kept, dirty := s.restore.unsaved[path]
	if f, ok := s.files[path]; ok {
		if f.ready() {
			s.applyKept(f)
			s.restoreView(f)
			s.colorize(f, fx)
		}
		return // already open, or loading
	}
	s.files[path] = loadingFile(path)
	root := s.root
	lang, _ := s.languageFor(path)
	type result struct {
		l   loaded
		doc editor.Doc
	}
	flatte.Go(fx, "state.file:"+path,
		func(ctx context.Context) (result, error) {
			l, err := loadFile(ctx, root, path, lang)
			switch {
			case err == nil && !dirty:
				return result{l: l}, nil
			case errors.Is(err, fs.ErrNotExist) && dirty:
				l = loaded{file: workspace.File{Endings: workspace.Endings{FinalNewline: true}}, text: buffer.New([]string{""}), lang: lang, origin: originIn(ctx, root, path)}
			case err != nil:
				return result{}, err
			}
			// The history starts at the disk's text: undo goes back to it.
			doc := editor.New(l.text)
			doc.ReplaceText(l.text.WithLines(strings.Split(kept.text, "\n")))
			l.text = doc.Text()
			l.lang, l.colors, l.large = lang, nil, largeText(l.text)
			if !l.large {
				l.colors = colorsFor(path, l.text, lang)
			}
			if l.colors != nil {
				jobs := l.colors.Want(0, passLines)
				l.colors.Apply(jobs, syntax.RunJobsForLanguage(path, lang, jobs, nil))
			}
			return result{l, doc}, nil
		},
		func(s *State, r result, err error) {
			old, ok := s.files[path]
			if s.root != root || !ok || !old.loading {
				return // the workspace changed meanwhile
			}
			if err != nil {
				s.fileFailed(path)
				if s.activePane().shownPath() == path && s.activePane().terminal() == nil {
					s.setCurrentFile(failedFile(path, err))
				}
				if dirty {
					s.notice = "Unsaved changes to " + path + " are kept, but could not be restored: " + err.Error()
				}
				return
			}
			f := r.l.openFile(path, nil, s.tabStops())
			if dirty {
				f.doc = r.doc
				s.appliedKept(f, kept)
			}
			s.fileLoaded(f, fx)
			if s.activePane().shownPath() == path && s.activePane().terminal() == nil {
				s.setCurrentFile(f)
			}
			s.jump(f)
			s.colorize(f, fx)
		})
}

// applyKept puts f's kept text, if any, in its buffer, as one undoable edit.
func (s *State) applyKept(f *openFile) {
	kept, ok := s.restore.unsaved[f.path]
	if !ok {
		return
	}
	f.doc.ReplaceText(f.doc.Text().WithLines(strings.Split(kept.text, "\n")))
	if !f.light() {
		f.colors = colorsFor(f.path, f.doc.Text(), f.lang)
	}
	s.appliedKept(f, kept)
}

func (s *State) appliedKept(f *openFile, kept keptText) {
	delete(s.restore.unsaved, f.path)
	// Edited over another version than is there now: the check of the disk
	// finds the two differ, and asks.
	if b, err := hex.DecodeString(kept.base); err == nil && len(b) == len(f.ver.Sum) && [len(f.ver.Sum)]byte(b) != f.ver.Sum {
		f.ver = workspace.Version{Sum: [len(f.ver.Sum)]byte(b)}
	}
}

// restoreView puts a restored file's cursor and scroll back, once.
func (s *State) restoreView(f *openFile) bool {
	if !f.ready() {
		return false
	}
	var restored bool
	if v, ok := s.restore.views[f.path]; ok {
		restored = true
		f.doc.SetSelsForView(editor.UnshownView, selsOf(v), 0)
		for i := range s.panes {
			p := &s.panes[i]
			if p.terminal() != nil || !slices.ContainsFunc(p.tabs, func(tab paneTab) bool { return tab.terminal == nil && tab.path == f.path }) || p.restored != nil {
				continue
			}
			s.ensurePaneView(p, f)
			f.doc.SetSelsForView(p.viewID, selsOf(v), 0)
			if p.shownPath() == f.path {
				if tab := p.shownTabRef(); tab == nil || !tab.restoredPos || tab.pos == nil {
					p.scroll = min(max(v.Scroll, 0), max(f.doc.Lines()-1, 0))
				}
			}
		}
		delete(s.restore.views, f.path)
	}
	for i := range s.panes {
		p := &s.panes[i]
		if p.terminal() != nil || p.shownPath() != f.path {
			continue
		}
		if tab := p.shownTabRef(); tab != nil && tab.restoredPos && tab.pos != nil {
			p.viewPos, tab.pos = *tab.pos, nil
			tab.restoredPos = false
			restored = true
		}
	}
	for i := range s.panes {
		p := &s.panes[i]
		if p.terminal() != nil || !slices.ContainsFunc(p.tabs, func(tab paneTab) bool { return tab.terminal == nil && tab.path == f.path }) || p.restored == nil {
			continue
		}
		s.ensurePaneView(p, f)
		f.doc.SetSelsForView(p.viewID, selsOf(*p.restored), 0)
		p.scroll = min(max(p.restored.Scroll, 0), max(f.doc.Lines()-1, 0))
		p.restored = nil
		restored = true
	}
	return restored
}

func sizesOut(z paneSizes) restore.Sizes {
	return restore.Sizes{TreeW: restore.Cells(z.treeW), SessionsW: restore.Cells(z.sessionsW), StackL: restore.Cells(z.stackL), StackR: restore.Cells(z.stackR), SettingsW: restore.Cells(z.settingsW)}
}

func sizesIn(z restore.Sizes) paneSizes {
	return paneSizes{treeW: int(z.TreeW), sessionsW: int(z.SessionsW), termRows: int(z.TermRows), stackL: int(z.StackL), stackR: int(z.StackR), settingsW: int(z.SettingsW)}
}

// applySizes puts the saved pane sizes back, a terminal's and a window's
// (a state without the window's gives the terminal's to both). The split
// shares are fitted to the frame once it is laid out.
func (s *State) applySizes(w restore.Workspace) {
	term, win := sizesIn(w.Sizes), sizesIn(w.Sizes)
	if w.Window != nil {
		win = sizesIn(*w.Window)
	}
	s.sizes.paneSizes, s.sizes.other = term, win
	if s.sizes.window {
		s.sizes.paneSizes, s.sizes.other = win, term
	}
	s.restore.fit = fitWorkspace
}

func splitOut(b splitBox) restore.Split {
	out := restore.Split{Down: b.Down, Pane: b.Pane, Weight: restore.Share(b.Weight)}
	for _, k := range b.Kids {
		out.Kids = append(out.Kids, splitOut(k))
	}
	return out
}

func splitIn(s restore.Split) splitBox {
	b := splitBox{Down: s.Down, Pane: s.Pane, Weight: float64(s.Weight)}
	for _, k := range s.Kids {
		b.Kids = append(b.Kids, splitIn(k))
	}
	return b
}

// splitsIn is the saved split layout for n panes, or the panes side by
// side when none was saved or it does not hold each pane exactly once.
func splitsIn(s *restore.Split, n int) splitBox {
	if s != nil {
		b := splitIn(*s)
		order := b.leaves()
		sorted := slices.Sorted(slices.Values(order))
		ok := len(order) == n
		for i, p := range sorted {
			ok = ok && p == i
		}
		if ok {
			return b
		}
	}
	if n <= 0 {
		return emptyBox()
	}
	if n == 1 {
		return leafBox(0)
	}
	row := splitBox{Weight: 1}
	for i := range n {
		row.Kids = append(row.Kids, leafBox(i))
	}
	return row
}
