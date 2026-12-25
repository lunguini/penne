package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/restore"
)

// autosaveEvery is how often changed state is written, so a crash loses
// little.
const autosaveEvery = 5 * time.Second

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
		HideTree: !s.toolOn(toolFiles), HideSessions: !s.toolOn(toolAgents) && !s.agents.awaited, ShowSessions: s.toolOn(toolAgents), OutlineOpen: s.toolOn(toolOutline), ProblemsOpen: s.toolOn(toolProblems), TermOpen: s.terms.open, Term: s.terms.cur,
		Recent: append([]string(nil), s.recent...), Closed: s.closedOut(), Launched: slices.Clone(s.launched), Sessions: s.agents.sessions.Keep(s.rootAbs()),
		Bookmarks: slices.Clone(s.bookmarks),
		Languages: cloneStringMap(s.restore.languages), Indents: maps.Clone(s.restore.indents), Accepted: cloneHistory(s.accepted),
		Name: s.space.name, File: s.space.file, Settings: s.space.settings,
	}
	w.Branches = s.keptBranches()
	w.Reviewed, w.Comments = s.keptReviews(w.Sessions), s.keptComments(w.Sessions)
	w.Looked, w.Rounds = s.keptLooks(w.Sessions), s.keptRounds(w.Sessions)
	w.Messages = s.keptMessages(w.Sessions)
	w.Opinions = s.keptOpinions(w.Sessions)
	s.snapshotProjects(&w)
	w.Tree = s.treeOut()
	w.Rails, w.Log = s.railsOut(), s.logOut()
	if s.currentFile().path != "" && !isPage(s.currentFile().path) {
		w.Path = s.currentFile().path
	}
	w.Pane = s.pane
	for _, v := range s.panes {
		var sels []editor.Sel
		var folds []editor.Fold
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
			folds = f.doc.FoldsForView(v.viewID)
		} else if v.restored != nil {
			sels, folds = selsOf(*v.restored), foldsOf(*v.restored)
		}
		p := restore.Pane{Tabs: tabsOut(s, v.tabs), Shown: shownTabOut(v.tabs, v.shown), View: viewOut(sels, primary, v.scroll, folds)}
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
		folds := f.doc.FoldsForView(editor.UnshownView)
		scroll := 0
		for _, pane := range s.panes {
			if slices.ContainsFunc(pane.tabs, func(tab paneTab) bool { return tab.terminal == nil && tab.path == path }) {
				sels, primary = f.doc.SelsForView(pane.viewID)
				folds = f.doc.FoldsForView(pane.viewID)
				if pane.shownPath() == path {
					scroll = pane.scroll
				}
				break
			}
		}
		w.Views[path] = viewOut(sels, primary, scroll, folds)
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

func viewOut(sels []editor.Sel, primary, scroll int, folds []editor.Fold) restore.View {
	v := restore.View{Scroll: scroll}
	for _, f := range folds {
		v.Folds = append(v.Folds, [2]int{f.Start, f.End})
	}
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

// foldsOf is a view's folds.
func foldsOf(v restore.View) []editor.Fold {
	var out []editor.Fold
	for _, f := range v.Folds {
		out = append(out, editor.Fold{Start: f[0], End: f[1]})
	}
	return out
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
	err := s.tryKeepState()
	if err != nil && !errors.Is(err, errNoState) {
		s.notice = "Could not keep the workspace state: " + err.Error()
	}
	return err == nil
}

// errNoState is a window whose state is not kept at all: Penne has no
// folder for it, or could not read what is there.
var errNoState = errors.New("Penne's state folder cannot be used")

// tryKeepState is keepState with why it failed.
func (s *State) tryKeepState() error {
	if s.restore.dir == "" || !s.restore.loaded {
		return errNoState
	}
	shared, err := s.keeping(s.snapshot()).write(s.restore.checkpoint, writes.ticket())
	if shared != nil {
		s.space.shared = shared
	}
	return err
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

func sizesOut(z paneSizes) restore.Sizes {
	return restore.Sizes{TreeW: restore.Cells(z.treeW), SessionsW: restore.Cells(z.sessionsW), StackL: restore.Cells(z.stackL), StackR: restore.Cells(z.stackR), SettingsW: restore.Cells(z.settingsW), LogTreeW: restore.Cells(z.logTreeW)}
}

func splitOut(b splitBox) restore.Split {
	out := restore.Split{Down: b.Down, Pane: b.Pane, Weight: restore.Share(b.Weight)}
	for _, k := range b.Kids {
		out.Kids = append(out.Kids, splitOut(k))
	}
	return out
}
