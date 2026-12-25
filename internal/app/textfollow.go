package app

import (
	"context"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/editor"
)

// Whatever is tied to a line of an open file follows it by one rule,
// editor.Hunks.At, however the text changed: typed, undone, refactored, or
// read again from the disk, in this window or another. The document tells
// what became of its lines (editor.Doc.TakeChange, its carets, folds and
// marks moved already), and followText hands that to lineFollowers. A new
// thing that keeps a line is a row there, and a case of
// TestEverythingFollowsItsLine.

// lineFollower moves one kind of thing with the lines of a text that
// changed: what the document holds once (doc), or what each window that has
// the file open holds itself (window). What a window holds for a file it
// does not have open too says so in closed: nothing follows that file's
// text, so what Penne writes there says what became of the lines
// (followClosed).
type lineFollower struct {
	name   string
	doc    func(f *openFile, c editor.TextChange)
	window func(s *State, f *openFile, c editor.TextChange)
	closed closedFollower
}

// closedFollower is a lineFollower's part in files that are not open: in
// tells of the paths it holds lines of, and move moves those of the file at
// path, of so many lines now.
type closedFollower struct {
	in   func(s *State, tell func(path string))
	move func(s *State, path string, hs editor.Hunks, lines int)
}

// lineFollowers run in order: the scroll positions are fitted to the text
// as it shows, so after what decides that.
var lineFollowers = []lineFollower{
	{name: "colors", doc: func(f *openFile, c editor.TextChange) {
		if e := c.Hunks.Edit(); f.colors != nil && e.Lines > 0 {
			f.colors.Edit(f.doc.Text(), e.From, e.To+1, e.From+e.Lines)
		}
	}},
	{name: "live Markdown", doc: followLive},
	{name: "semantic tokens", doc: func(f *openFile, c editor.TextChange) { f.tokens.edit(c.Hunks) }},
	{name: "problems", doc: func(f *openFile, c editor.TextChange) { f.diagnostics.edit(c.Hunks) }},
	{name: "inlay hints", doc: func(f *openFile, c editor.TextChange) { f.inlays.edit(c.Hunks, f.doc.Text()) }},
	{name: "swatches", doc: func(f *openFile, c editor.TextChange) { f.extras.colors.edit(c.Hunks, f.doc.Text()) }},
	{name: "blame", doc: func(f *openFile, c editor.TextChange) { f.blame.edit(c.Hunks) }},
	{name: "fold ranges", doc: func(f *openFile, c editor.TextChange) {
		f.structure.folds = editor.ShiftFolds(f.structure.folds, c.Hunks)
	}},
	{name: "symbols", doc: func(f *openFile, c editor.TextChange) { f.structure.follow(c.Hunks) }},
	{name: "change markers", window: func(_ *State, f *openFile, c editor.TextChange) { f.marks.follow(c, f.doc.Text(), f.doc.Version()) }},
	{name: "Go Back", window: (*State).shiftNavigation, closed: closedFollower{(*State).tellPlaces, (*State).movePlaces}},
	{name: "closed files", window: (*State).followViews, closed: closedFollower{(*State).tellViews, (*State).moveKeptViews}},
	{name: "bookmarks", window: (*State).shiftBookmarks, closed: closedFollower{(*State).tellBookmarks, (*State).moveBookmarks}},
	{name: "search results", window: (*State).shiftHits, closed: closedFollower{(*State).tellHits, (*State).moveHits}},
	{name: "find matches", window: (*State).followFind},
	{name: "scroll", window: (*State).followScroll},
}

// followText moves everything tied to f's lines with c, what became of its
// text, in every window.
func (s *State) followText(f *openFile, c editor.TextChange) {
	for _, fo := range lineFollowers {
		if fo.doc != nil {
			fo.doc(f, c)
			continue
		}
		for _, w := range s.windowsNow() {
			if g := w.s.fileOf(f.fileDoc); g != nil {
				fo.window(w.s, g, c)
			}
		}
	}
}

// tellServer gives f's text to its language server now, once a change of it
// is whole: one that lands by itself (a rename, a file read again) has no
// event after it to do so (syncLanguage). What was said of a text the tab no
// longer shows goes first, or the answer would go with it.
func (s *State) tellServer(f *openFile) {
	for _, w := range s.windowsNow() {
		g := w.s.fileOf(f.fileDoc)
		if g == nil || g.lspVersion == 0 {
			continue
		}
		w.s.holdStale()
		if svc := w.s.servingService(g); svc != nil {
			w.s.syncLanguageText(svc, g)
		}
	}
}

// closedMarks are the files, by absolute path, that some window does not
// have open and holds lines of (lineFollower.closed).
func (s *State) closedMarks() map[string]bool {
	out := map[string]bool{}
	for _, w := range s.windowsNow() {
		for _, fo := range lineFollowers {
			if fo.closed.in == nil {
				continue
			}
			fo.closed.in(w.s, func(path string) {
				if disk := w.s.diskPath(path); disk != "" && w.s.files[path] == nil {
					out[disk] = true
				}
			})
		}
	}
	return out
}

// followClosed is followText for the file at disk, of so many lines now, in
// the windows that do not have it open.
func (s *State) followClosed(disk string, hs editor.Hunks, lines int) {
	for _, w := range s.windowsNow() {
		path := nameIn(w.s.rootAbs(), disk)
		if w.s.files[path] != nil {
			continue
		}
		for _, fo := range lineFollowers {
			if fo.closed.move != nil {
				fo.closed.move(w.s, path, hs, lines)
			}
		}
	}
}

// followFind searches the changed lines again and moves the matches below.
func (s *State) followFind(f *openFile, c editor.TextChange) {
	if !s.showsFile(f) {
		return
	}
	s.find.noteEdit(c.Hunks.Edit())
	if s.find.open && s.find.canUpdate(s.findKeyNow(), false) {
		s.syncFind(false)
	}
}

// followScroll keeps what every pane shows of f where it is as lines come
// and go above it, and the view within the text. A view at the very top
// stays there.
func (s *State) followScroll(f *openFile, c editor.TextChange) {
	move := func(p *viewPos) {
		if p.scroll == 0 && p.frac == 0 && p.col == 0 {
			return
		}
		at, fate := c.Hunks.At(p.scroll)
		p.scroll = min(at, f.doc.Lines()-1)
		if fate == editor.Gone {
			p.frac, p.col = 0, 0
		}
		p.col = f.doc.Text().Clamp(buffer.Pos{Line: p.scroll, Col: p.col}).Col // the top row's start, in a line that may be shorter
	}
	for i := range s.panes {
		p := &s.panes[i]
		if p.posOf == f.path {
			move(&p.viewPos)
		}
		for j := range p.tabs {
			if t := &p.tabs[j]; t.terminal == nil && t.path == f.path && t.pos != nil {
				move(t.pos)
			}
		}
	}
	s.clampPanes()
	for i := range s.panes {
		if v := s.paneView(i); i != s.pane && v.file.openFile == f { // the active one follows its caret
			v.fitAcross()
		}
	}
}

// clampPanes keeps every pane's view within its file: a text, how tall its
// lines are, or the pane's own size changed.
func (s *State) clampPanes() {
	for i := range s.panes {
		p := &s.panes[i]
		if v := s.paneView(i); p.terminal() == nil && v.file.ready() && p.posOf == v.file.path && v.file.doc != nil {
			v.clampScroll()
		}
	}
}

// lineHunks is a diff's edit script as what became of the lines.
func lineHunks(ops []diff.Op) editor.Hunks {
	var out editor.Hunks
	for _, op := range ops {
		n := len(out)
		switch {
		case op.Kind == diff.Equal:
		case n > 0 && out[n-1].A1 == op.A0 && out[n-1].B1 == op.B0:
			out[n-1].A1, out[n-1].B1 = op.A1, op.B1
		default:
			out = append(out, editor.Hunk{A0: op.A0, A1: op.A1, B0: op.B0, B1: op.B1})
		}
	}
	return out
}

// textHunks is what became of the lines of before in after (none once ctx has
// ended).
func textHunks(ctx context.Context, before, after buffer.Text) editor.Hunks {
	return lineHunks(diff.LinesContext(ctx, before.LinesRange(nil, 0, before.Lines()), after.LinesRange(nil, 0, after.Lines())))
}

// servedHunks are what search results in f have followed: the text the
// servers and searches go by (openFile.serverText), which is the disk's
// while the tab is stale.
type servedHunks struct {
	disk *buffer.Text // the disk's text they stand in (nil: the document's)
	back editor.Hunks // from it to the document's
}

// shiftHits keeps the search results, which are worked through while the
// code changes, at their lines.
func (s *State) shiftHits(f *openFile, c editor.TextChange) {
	hs := c.Hunks
	if f.hits.disk != nil { // the tab was stale: it shows the disk's text now, or was edited
		if hs = nil; editor.HunksBetween(*f.hits.disk, f.doc.Text()) != nil {
			hs = f.hits.back.Then(c.Hunks)
		}
		f.hits = servedHunks{}
	}
	s.moveHits(f.path, hs, f.doc.Lines())
}

// syncHits moves the search results of a file that became stale to the
// disk's lines, and back when it no longer is.
func (s *State) syncHits() {
	for _, f := range s.files {
		if !f.ready() {
			continue
		}
		was := f.hits
		if _, disk := f.serverText(); disk == was.disk {
			continue
		} else if f.hits = (servedHunks{}); disk != nil {
			f.hits = servedHunks{disk: disk, back: f.disk.toDoc(f)}
		}
		s.moveHits(f.path, was.back.Then(f.hits.back.Inverse()), f.doc.Lines())
	}
}

// tellHits tells of the files the search results are in.
func (s *State) tellHits(tell func(path string)) {
	last := "" // a file's hits are together
	for i := range s.search.rows {
		if path := s.search.rows[i].path; path != last {
			tell(path)
			last = path
		}
	}
}

// moveHits moves the search results in the file at path, open or not.
func (s *State) moveHits(path string, hs editor.Hunks, _ int) {
	if !hs.Moves() {
		return
	}
	for i := range s.search.rows {
		r := &s.search.rows[i]
		if r.kind != searchHit || r.path != path {
			continue
		}
		m := &r.hit.Match
		m.From.Line, _ = hs.At(m.From.Line)
		m.To.Line, _ = hs.At(m.To.Line)
	}
}

// afterEdit is afterFileEdit for the current file.
func (s *State) afterEdit(e editor.Edit, fx flatte.Effects[State]) {
	s.afterFileEdit(s.currentFile().openFile, e, fx)
}

// afterFileEdit follows an edit the user made in f, or had made: what is
// tied to its lines moves with them, and what an edit starts is started.
// e only says whether there was one; the document knows what it did.
func (s *State) afterFileEdit(f *openFile, e editor.Edit, fx flatte.Effects[State]) {
	if c, ok := f.doc.TakeChange(); ok {
		s.followText(f, c)
	}
	if e.Lines == 0 { // nothing changed
		return
	}
	s.syncChanges(fx)
	f.saveErr = nil
	s.keepTab(f.path) // an edited preview stays
	s.colorize(f, fx)
	s.noteEditForAutoSave(fx)
	s.tellServer(f)
}
