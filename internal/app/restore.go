package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/workspace"
)

// stateDir is where workspace state lives (beside the settings); "" turns
// restoring off. Tests point it elsewhere.
var stateDir = func() (string, error) {
	p, err := config.Path()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "state"), nil
}

// autosaveEvery is how often changed state is written, so a crash loses
// little.
const autosaveEvery = 5 * time.Second

// restoring is the state restore: where it is kept, what was last written,
// and the views of restored files still to load.
type restoring struct {
	started   bool
	dir       string // "" when off
	loaded    bool   // the root's state was read, so writing replaces nothing unread
	last      []byte // the state as last written (unchanged state is not rewritten)
	views     map[string]restore.View
	unsaved   map[string]keptText // edits kept for files still to load
	languages map[string]string
	fit       fitting // restored split shares still to fit to the frame
}

// keptText is a file's unsaved text, and the SHA-256 of the version it edits.
type keptText struct{ text, base string }

// startRestore reads the workspace's state, applies it (terminals too,
// at launch), and keeps writing it as it changes.
func (s *State) startRestore(terms bool, fx flatte.Effects[State]) {
	dir, err := stateDir()
	if err != nil || dir == "" {
		return
	}
	s.restore.dir = dir
	s.loadState(terms, fx)
	_ = flatte.Every(fx, "state.autosave", autosaveEvery, func(s *State, _ time.Time) { s.writeState(fx) })
}

// loadState reads the current root's state off the loop and applies it.
func (s *State) loadState(terms bool, fx flatte.Effects[State]) {
	dir, root := s.restore.dir, s.rootAbs()
	flatte.Go(fx, "state.load",
		func(context.Context) (restore.Workspace, error) {
			w, ok, err := restore.Load(dir, root)
			if errors.Is(err, restore.ErrDamaged) {
				aside, aerr := restore.SetAside(dir, root)
				if aerr != nil {
					return w, errors.Join(errors.New("it is damaged"), aerr)
				}
				return w, setAsideError{aside, err}
			}
			if !ok && err == nil {
				err = fs.ErrNotExist
			}
			if err == nil {
				for path := range w.Languages {
					if !restoreLanguagePathExists(root, path) {
						delete(w.Languages, path)
					}
				}
			}
			return w, err
		},
		func(s *State, w restore.Workspace, err error) {
			if s.rootAbs() != root {
				return // another folder opened meanwhile
			}
			if err != nil {
				// Not read and still there: nothing is written over it.
				s.restore.loaded = errors.Is(err, fs.ErrNotExist) || errors.As(err, new(setAsideError))
				if !errors.Is(err, fs.ErrNotExist) {
					s.notice = "Could not restore the workspace: " + err.Error()
				}
				return
			}
			s.restore.loaded = true
			s.applyState(w, terms, fx)
		})
}

// setAsideError is a damaged state file, moved to path.
type setAsideError struct {
	path string
	err  error
}

func (e setAsideError) Error() string { return e.err.Error() + " (kept as " + e.path + ")" }

func restoreLanguagePathExists(root, path string) bool {
	name := path
	if !filepath.IsAbs(name) {
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return false
		}
		name = filepath.Join(root, filepath.FromSlash(name))
	}
	_, err := os.Stat(name)
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}

// snapshot is the workspace's state now.
func (s *State) snapshot() restore.Workspace {
	w := restore.Workspace{
		Tabs: tabsOut(s.activeTabs()), Views: map[string]restore.View{}, Unsaved: map[string]string{}, Bases: map[string]string{},
		Sizes: sizesOut(s.sizes.terminal()), Window: new(sizesOut(s.sizes.windowed())),
		HideTree: s.hideTree, HideSessions: s.hideSessions, TermOpen: s.terms.open, Term: s.terms.cur,
		Recent: append([]string(nil), s.recent...), Sessions: s.agents.sessions.Keep(s.rootAbs()),
		Languages: cloneStringMap(s.restore.languages),
	}
	for _, f := range s.folders {
		w.Folders = append(w.Folders, f.path)
	}
	for _, row := range s.tree.VisibleRows() {
		if row.Depth == 0 && s.isSection(row.ID) && !row.Expanded && !s.treeWatch.pendingExpanded[row.ID] {
			w.CollapsedProjects = append(w.CollapsedProjects, row.ID)
		}
	}
	for id, side := range s.toolSides {
		if w.Sides == nil {
			w.Sides = map[string]string{}
		}
		w.Sides[id] = map[toolSide]string{sideLeft: "left", sideRight: "right"}[side]
	}
	if !isPage(s.currentFile().path) {
		w.Path = s.currentFile().path
	}
	w.Pane = s.pane
	for _, v := range s.panes {
		var sels []editor.Sel
		primary := 0
		if f := s.files[v.path]; f != nil && f.ready() {
			sels, primary = f.doc.SelsForView(v.viewID)
		} else if v.restored != nil {
			sels = selsOf(*v.restored)
		}
		p := restore.Pane{Tabs: tabsOut(v.tabs), View: viewOut(sels, primary, v.scroll)}
		if !isPage(v.path) {
			p.Path = v.path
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
			if slices.ContainsFunc(pane.tabs, func(tab editorTab) bool { return tab.path == path }) {
				sels, primary = f.doc.SelsForView(pane.viewID)
				if pane.path == path {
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
			w.Unsaved[path] = strings.Join(t.LinesRange(nil, 0, t.Lines()), "\n")
		}
	}
	for path, v := range s.restore.views { // restored files not loaded yet
		if _, ok := w.Views[path]; !ok {
			w.Views[path] = v
		}
	}
	for path, k := range s.restore.unsaved { // nor their edits
		if f := s.files[path]; f != nil && f.ready() && f.doc.Dirty() {
			continue
		}
		w.Unsaved[path] = k.text
		delete(w.Bases, path)
		if k.base != "" {
			w.Bases[path] = k.base
		}
	}
	for _, tm := range s.terms.list { // ended shells too: they come back fresh, history kept
		w.Terms = append(w.Terms, restore.Term{Dir: tm.restoreDir(), Label: tm.label, History: tm.histName, Pane: tm.pane})
	}
	if len(s.splits.refs()) > 1 || len(s.splits.leavesOf(true)) > 0 {
		sp := splitOut(s.splits)
		w.Layout = &sp
	}
	if len(s.splits.leavesOf(true)) > 1 {
		for _, p := range s.splits.leavesOf(true) {
			w.TermShown = append(w.TermShown, slices.Index(s.terms.list, s.terms.shownIn(p)))
		}
	}
	return w
}

func tabsOut(tabs []editorTab) []restore.Tab {
	var out []restore.Tab
	for _, t := range tabs {
		if !isPage(t.path) { // pages (Settings, diffs, lists) are not kept
			out = append(out, restore.Tab{Path: t.path, Preview: t.preview})
		}
	}
	return out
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
	w := s.snapshot()
	data, err := json.Marshal(w)
	if err != nil || bytes.Equal(data, s.restore.last) {
		return
	}
	s.restore.last = data
	dir, root, ticket := s.restore.dir, s.rootAbs(), writes.ticket()
	flatte.Go(fx, "state.write",
		func(context.Context) (struct{}, error) {
			return struct{}{}, writes.write(restore.File(dir, root), ticket, func() error { return restore.Save(dir, root, w) })
		},
		func(s *State, _ struct{}, err error) {
			if err != nil {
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
	dir, root, w := s.restore.dir, s.rootAbs(), s.snapshot()
	if err := writes.write(restore.File(dir, root), writes.ticket(), func() error { return restore.Save(dir, root, w) }); err != nil {
		s.notice = "Could not keep the workspace state: " + err.Error()
		return false
	}
	return true
}

// shellHistory is the history a terminal running shell keeps, named name
// (a new name when ""), while state is kept; ok is false otherwise or for
// a shell whose history Penne does not know.
func shellHistory(shell, name string) (term.Hist, string, bool) {
	dir, err := stateDir()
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
	s.applySizes(w)
	s.toolSides = nil
	for id, side := range w.Sides {
		switch side {
		case "left":
			s.moveTool(id, sideLeft)
		case "right":
			s.moveTool(id, sideRight)
		}
	}
	s.hideTree, s.hideSessions = w.HideTree, w.HideSessions
	s.recent = append([]string(nil), w.Recent...)
	s.restore.languages = cloneStringMap(w.Languages)
	s.agents.sessions.Restore(s.rootAbs(), w.Sessions)
	s.restore.views = map[string]restore.View{}
	for p, v := range w.Views {
		s.restore.views[p] = v
	}
	if len(s.activeTabs()) == 0 && len(s.panes) == 1 && s.activePane().path == "" {
		if len(w.Panes) > 0 {
			s.panes = nil
			for i, p := range w.Panes[:min(len(w.Panes), maxPanes)] {
				view := p.View
				s.panes = append(s.panes, editorPaneState{
					viewID: i + 1, tabs: tabsIn(p.Tabs), path: p.Path, scroll: p.View.Scroll,
					restored: &view,
				})
			}
			s.pane = min(max(w.Pane, 0), len(s.panes)-1)
			s.splits = splitsIn(w.Splits, len(s.panes))
		} else {
			s.setActiveTabs(tabsIn(w.Tabs))
			s.activePane().path = w.Path
			if v, ok := w.Views[w.Path]; ok {
				s.activePane().restored = &v
			}
		}
	}
	for _, p := range w.Folders {
		s.addFolder(p, "", fx)
	}
	for _, id := range w.CollapsedProjects {
		if s.isSection(id) {
			delete(s.treeWatch.pendingExpanded, id)
			if s.expanded(id) {
				s.tree.Toggle(id)
			}
		}
	}
	s.restore.unsaved = map[string]keptText{}
	for p, text := range w.Unsaved {
		s.restore.unsaved[p] = keptText{text, w.Bases[p]}
		if !s.tabbed(p) { // its tab was closed while it could not load
			s.setActiveTabs(append(s.activeTabs(), editorTab{path: p}))
		}
	}
	// Load what shows, and every unsaved file (its edits must not wait for
	// a click).
	want := map[string]bool{}
	for p := range w.Unsaved {
		want[p] = true
	}
	shown := ""
	if s.activePane().path == "" && s.tabIndex(w.Path) >= 0 {
		shown = w.Path
		want[shown] = true
	}
	for _, p := range s.panes {
		if p.path != "" {
			want[p.path] = true
		}
	}
	for p := range want {
		s.loadRestored(p, fx)
	}
	if shown != "" {
		s.setCurrentFile(s.files[shown])
		s.focus.Select(int(PaneEditor))
	}
	if terms && len(s.terms.list) == 0 {
		for _, t := range w.Terms {
			dir := t.Dir
			if info, err := os.Stat(dir); err != nil || !info.IsDir() || !filepath.IsAbs(dir) {
				dir = s.rootAbs()
			}
			tm := s.startTerminal(dir, t.History, fx)
			tm.label = t.Label
		}
	}
	if terms && len(s.terms.list) > 0 {
		s.restoreTermPanes(w)
		s.terms.show(s.terms.list[min(max(w.Term, 0), len(s.terms.list)-1)])
		s.terms.open = w.TermOpen
	}
	s.restoreWorkspaceLayout(w, terms)
}

// restoreTermPanes puts the restored terminals back in their saved panes.
// Invalid pane indexes fall back to one terminal pane.
func (s *State) restoreTermPanes(w restore.Workspace) {
	t := &s.terms
	if len(t.list) != len(w.Terms) {
		return
	}
	n := 0
	held := map[int]bool{}
	for _, tm := range w.Terms {
		if tm.Pane < 0 || tm.Pane >= maxTermPanes {
			n = 1
			break
		}
		held[tm.Pane] = true
		n = max(n, tm.Pane+1)
	}
	if n == 0 {
		n = 1
	}
	if len(held) != n {
		n = 1
		held = map[int]bool{0: true}
	}
	t.panes = make([]termPane, n)
	for i, tm := range t.list {
		pane := w.Terms[i].Pane
		if pane < 0 || pane >= n || !held[pane] {
			pane = 0
		}
		tm.pane = pane
	}
	for p, i := range w.TermShown {
		if p < n && i >= 0 && i < len(t.list) && t.list[i].pane == p {
			t.at(p).shown = t.list[i]
		}
	}
}

// restoreWorkspaceLayout loads the shared tree or converts the two legacy
// trees into the old editor-above-terminal arrangement.
func (s *State) restoreWorkspaceLayout(w restore.Workspace, terms bool) {
	editorN := len(s.panes)
	if editorN == 0 {
		switch {
		case len(w.Panes) > 0:
			editorN = len(w.Panes)
		case w.Layout != nil && len(splitIn(*w.Layout).leavesOf(false)) == 0 && len(w.Tabs) == 0 && w.Path == "":
			editorN = 0
		default:
			editorN = 1
		}
	}
	termN := 0
	if terms {
		termN = len(s.terms.panes)
	}
	if w.Layout != nil {
		b := splitIn(*w.Layout)
		if !terms {
			b = withoutTerminals(b)
		}
		if validWorkspaceTree(b, editorN, termN) {
			s.splits = b
			s.restore.fit = fitWorkspace
			return
		}
	}
	editor := splitsIn(w.Splits, editorN)
	if terms && termN > 0 {
		var terminals splitBox
		if w.TermSplits != nil {
			terminals = splitsIn(w.TermSplits, termN)
			markTermTree(&terminals)
		} else if termN == 1 {
			terminals = termLeafBox(0)
		} else {
			terminals = splitBox{Weight: 1}
			for i := range termN {
				terminals.Kids = append(terminals.Kids, termLeafBox(i))
			}
		}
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
		editor.Weight, terminals.Weight = editorWeight, termWeight
		s.splits = splitBox{Down: true, Weight: editorWeight + termWeight, Kids: []splitBox{editor, terminals}}
	} else {
		s.splits = editor
	}
	s.restore.fit = fitWorkspace
}

func markTermTree(b *splitBox) {
	if b.leaf() {
		b.Term = true
		return
	}
	for i := range b.Kids {
		markTermTree(&b.Kids[i])
	}
}

func validWorkspaceTree(b splitBox, editors, terminals int) bool {
	if b.empty() {
		return editors == 0 && terminals == 0
	}
	if !validSplitShape(b) {
		return false
	}
	seenEditor, seenTerminal := make(map[int]bool), make(map[int]bool)
	for _, ref := range b.refs() {
		seen := seenEditor
		n := editors
		if ref.Term {
			seen, n = seenTerminal, terminals
		}
		if ref.Pane < 0 || ref.Pane >= n || seen[ref.Pane] {
			return false
		}
		seen[ref.Pane] = true
	}
	return len(seenEditor) == editors && len(seenTerminal) == terminals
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

func tabsIn(tabs []restore.Tab) []editorTab {
	var out []editorTab
	for _, t := range tabs {
		out = append(out, editorTab{path: t.Path, preview: t.Preview})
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
	s.files[path] = &openFile{path: path, loading: true}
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
				l = loaded{file: workspace.File{FinalNewline: true}, text: buffer.New([]string{""}), lang: lang, origin: originIn(ctx, root, path)}
			case err != nil:
				return result{}, err
			}
			// The history starts at the disk's text: undo goes back to it.
			doc := editor.New(l.text)
			doc.ReplaceText(l.text.WithLines(strings.Split(kept.text, "\n")))
			l.text = doc.Text()
			l.lang, l.colors = lang, nil
			if l.colors = colorsFor(path, l.text, lang); l.colors != nil {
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
				delete(s.files, path)
				if s.loadFailed == nil {
					s.loadFailed = map[string]bool{}
				}
				s.loadFailed[path] = true
				if s.activePane().path == path {
					s.setCurrentFile(&openFile{path: path, err: err})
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
			s.files[path] = f
			if current, _ := s.languageFor(path); current != f.lang {
				s.setFileLanguage(f, current, fx)
			}
			s.restoreView(f)
			s.ensureViewsForFile(f)
			if s.activePane().path == path {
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
	f.colors = colorsFor(f.path, f.doc.Text(), f.lang)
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
func (s *State) restoreView(f *openFile) {
	if !f.ready() {
		return
	}
	if v, ok := s.restore.views[f.path]; ok {
		f.doc.SetSelsForView(editor.UnshownView, selsOf(v), 0)
		for i := range s.panes {
			p := &s.panes[i]
			if p.path != f.path || p.restored != nil {
				continue
			}
			s.ensurePaneView(p, f)
			f.doc.SetSelsForView(p.viewID, selsOf(v), 0)
			p.scroll = min(max(v.Scroll, 0), max(f.doc.Lines()-1, 0))
		}
		delete(s.restore.views, f.path)
	}
	for i := range s.panes {
		p := &s.panes[i]
		if p.path != f.path || p.restored == nil {
			continue
		}
		s.ensurePaneView(p, f)
		f.doc.SetSelsForView(p.viewID, selsOf(*p.restored), 0)
		p.scroll = min(max(p.restored.Scroll, 0), max(f.doc.Lines()-1, 0))
		p.restored = nil
	}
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
	out := restore.Split{Down: b.Down, Pane: b.Pane, Weight: restore.Share(b.Weight), Term: b.Term}
	for _, k := range b.Kids {
		out.Kids = append(out.Kids, splitOut(k))
	}
	return out
}

func splitIn(s restore.Split) splitBox {
	b := splitBox{Down: s.Down, Pane: s.Pane, Weight: float64(s.Weight), Term: s.Term}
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
	row := splitBox{Weight: 1}
	for i := range n {
		row.Kids = append(row.Kids, leafBox(i))
	}
	return row
}
