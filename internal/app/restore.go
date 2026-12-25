package app

import (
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

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/workspace"
)

// restoring is the state restore: where it is kept, what was last written,
// and the views of restored files still to load.
type restoring struct {
	started    bool
	dir        string // "" when off
	checkpoint *restore.Checkpoint
	pending    bool   // the session is being read, or about to be: what was open is not known
	loaded     bool   // the session was read, so writing replaces nothing unread
	last       []byte // the state as last written (unchanged state is not rewritten)
	drafts     drafts // and its unsaved buffers
	views      map[string]restore.View
	unsaved    map[string]keptText // edits kept for files still to load
	languages  map[string]string
	indents    map[string]int // a level's spaces chosen by path, 0 a tab
	// hidden are added projects the workspace's folder holds or is in,
	// kept in their place in the session's list.
	hidden        []hiddenProject
	rootCollapsed bool    // the workspace folder's section collapsed, while it has none
	fit           fitting // restored split shares still to fit to the frame
	// tree is how the file tree was left, until its rows are there (fitTree).
	tree *restore.Tree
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
	s.restore.pending = false
	defer s.followLoading(fx)
	dir, err := s.deps.stateDir()
	if err != nil || dir == "" {
		s.openScanned(fx)
		return
	}
	s.restore.dir = dir
	if !s.noFolder { // nothing to read or keep until a folder opens (switchTo)
		s.loadState(terms, fx)
	}
	s.lookEvery(autosaveEvery, (*State).writeState, fx)
}

// loadState reads the session joined with the current workspace's state
// off the loop and applies it.
func (s *State) loadState(terms bool, fx flatte.Effects[State]) {
	dir, root, id, file := s.restore.dir, s.rootAbs(), s.workspaceID(), s.space.file
	checkpoint := new(restore.Checkpoint)
	s.restore.checkpoint, s.restore.pending = checkpoint, true
	s.followLoading(fx)
	type result struct {
		workspace restore.Workspace
		found     bool
		project   json.RawMessage // the root's own settings layer
		shared    []byte          // the workspace file as read
		kept      []restore.Info  // the workspaces kept, for the switcher and the launcher
		find      restore.Place   // where the Find window was put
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
			for path := range w.Indents {
				if !restoreLanguagePathExists(root, path) {
					delete(w.Indents, path)
				}
			}
			return result{workspace: w, found: ok, project: project, shared: shared, kept: keptWorkspaces(dir), find: restore.LoadPlace(dir, idFindWin), warning: warning}, nil
		},
		func(s *State, r result, err error) {
			if s.restore.checkpoint != checkpoint {
				return // another folder opened meanwhile
			}
			s.restore.pending = false
			defer s.followLoading(fx)
			s.applyFindPlace(r.find)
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
			} else { // forgotten, but for what the user wrote in its reviews
				s.agents.sessions.Restore(root, r.workspace.Sessions)
				s.restoreComments(r.workspace)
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
	s.logIn(w.Log)
	s.setTool(toolFiles, !w.HideTree)
	// Saves from before ShowSessions had it open unless it was closed.
	s.setTool(toolAgents, !w.HideSessions && (w.ShowSessions || len(w.Sessions) > 0))
	s.agents.awaited = !w.HideSessions && !s.toolOn(toolAgents)
	s.setTool(toolOutline, w.OutlineOpen)
	s.setTool(toolProblems, w.ProblemsOpen)
	s.recent = append([]string(nil), w.Recent...)
	s.launched = slices.Clone(w.Launched)
	s.accepted = cloneHistory(w.Accepted)
	s.bookmarks = slices.Clone(w.Bookmarks)
	s.restore.languages, s.restore.indents = cloneStringMap(w.Languages), maps.Clone(w.Indents)
	s.agents.sessions.Restore(s.rootAbs(), w.Sessions)
	s.restoreBranches(w.Branches, fx)
	s.restoreReviews(w.Reviewed)
	s.restoreLooks(w.Looked, w.Rounds)
	s.restoreComments(w)
	s.restoreOpinions(w.Opinions, fx)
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
		views := make([]int, len(paneMap))
		for i, p := range paneMap {
			if p >= 0 {
				views[i] = s.panes[p].viewID
			}
		}
		s.closedTabs = closedIn(w.Closed, views)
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
		s.closedTabs = closedIn(w.Closed, nil) // the saved panes are gone: each reopens in the pane shown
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
		if s.lastEditorPath != "" { // work goes on where it was
			s.focus.Select(int(PaneEditor))
		}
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
	s.treeIn(w.Tree)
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
	near := s.showsAt(path)
	s.followLoading(fx)
	type result struct {
		l   loaded
		doc editor.Doc
	}
	flatte.Go(fx, "state.file:"+path,
		func(ctx context.Context) (result, error) {
			l, err := loadFile(ctx, root, path, lang, near)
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
			l.lang = lang
			l.color(path, near)
			return result{l, doc}, nil
		},
		func(s *State, r result, err error) {
			defer s.followLoading(fx)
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
			f := s.openedFile(r.l, path, nil)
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
	f.doc.TakeChange() // what was kept with it has these lines
	delete(s.restore.unsaved, f.path)
	// Edited over another version than is there now: the check of the disk
	// finds the two differ, and asks.
	if b, err := hex.DecodeString(kept.base); err == nil && len(b) == len(f.ver.Sum) && [len(f.ver.Sum)]byte(b) != f.ver.Sum {
		f.ver = workspace.Version{Sum: [len(f.ver.Sum)]byte(b)}
	}
}

// restoreInView puts v's selection and folds in view id of f. A fold that
// reaches past the file's end is of another version of it.
func restoreInView(f *openFile, id int, v restore.View) {
	f.doc.SetSelsForView(id, selsOf(v), 0)
	f.doc.SetFoldsForView(id, slices.DeleteFunc(foldsOf(v), func(r editor.Fold) bool { return r.End >= f.doc.Lines() }))
}

// restoreView puts a restored file's cursor and scroll back, once.
func (s *State) restoreView(f *openFile) bool {
	if !f.ready() {
		return false
	}
	var restored bool
	if v, ok := s.restore.views[f.path]; ok {
		restored = true
		restoreInView(f, editor.UnshownView, v)
		for i := range s.panes {
			p := &s.panes[i]
			if p.terminal() != nil || !slices.ContainsFunc(p.tabs, func(tab paneTab) bool { return tab.terminal == nil && tab.path == f.path }) || p.restored != nil {
				continue
			}
			s.ensurePaneView(p, f)
			restoreInView(f, p.viewID, v)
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
		restoreInView(f, p.viewID, *p.restored)
		p.scroll = min(max(p.restored.Scroll, 0), max(f.doc.Lines()-1, 0))
		p.restored = nil
		restored = true
	}
	return restored
}
