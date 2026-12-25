package app

import (
	"slices"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/restore"
)

// What a closed tab leaves behind: where its file's view stood, so that the
// file opens there again however it is opened (restoring.views, as after a
// restart), and the tab itself, for Reopen Closed Tab (State.closedTabs).

const (
	maxClosedTabs  = 50  // the tabs Reopen Closed Tab steps back through
	maxClosedViews = 200 // the closed files whose place is kept
)

// closedTab is a tab that was closed: what it showed, and the pane (place.view)
// and index it was at. A file's line is its kept view's, not the place's.
type closedTab struct {
	place
	at     int
	source bool // a Markdown file shown as plain source
}

// keepView keeps where tab t of pane p stands in its file, for when the file
// is opened again. It runs before the tab goes.
func (s *State) keepView(p *paneState, t paneTab) {
	if t.terminal != nil || t.path == "" || isPage(t.path) {
		return
	}
	v, known := s.restore.views[t.path]
	switch f := s.files[t.path]; {
	case f != nil && f.ready():
		id := p.viewID
		if !f.doc.HasView(id) {
			id = editor.UnshownView
		}
		sels, primary := f.doc.SelsForView(id)
		v = viewOut(sels, primary, 0, f.doc.FoldsForView(id))
	case p.restored != nil && p.shownPath() == t.path:
		v = *p.restored
	case !known:
		return // it never loaded: there is no place
	}
	switch {
	case t.pos != nil:
		v.Scroll = t.pos.scroll
	case p.posOf == t.path && p.restored == nil:
		v.Scroll = p.scroll
	}
	if s.restore.views == nil {
		s.restore.views = map[string]restore.View{}
	}
	last, closed, oldest := 0, 0, ""
	for path, o := range s.restore.views {
		if o.Closed == 0 || path == t.path {
			continue
		}
		closed++
		last = max(last, o.Closed)
		if oldest == "" || o.Closed < s.restore.views[oldest].Closed {
			oldest = path
		}
	}
	if closed >= maxClosedViews {
		delete(s.restore.views, oldest)
	}
	v.Closed = last + 1
	s.restore.views[t.path] = v
}

// takeView puts tab t, new in the active pane, where its file was left, when
// the file is loaded already (another pane has it); one still to load gets
// its place as it lands (restoreView).
func (s *State) takeView(t *paneTab) {
	f, v := s.files[t.path], s.restore.views[t.path]
	if v.Closed == 0 || !f.ready() {
		return
	}
	p := s.activePane()
	s.ensurePaneView(p, f)
	restoreInView(f, p.viewID, v)
	t.pos = &viewPos{scroll: min(max(v.Scroll, 0), max(f.doc.Lines()-1, 0))}
	delete(s.restore.views, t.path)
}

// noteClosed keeps tab i of the active pane for Reopen Closed Tab. It runs
// before the tab goes.
func (s *State) noteClosed(i int) {
	p := s.activePane()
	t := p.tabs[i]
	if t.terminal != nil || t.path == "" {
		return
	}
	c := closedTab{place: place{path: t.path}, at: i, source: isMarkdown(t.path) && !t.live}
	if isPage(t.path) {
		if t.path != settingsTab {
			_, diff := diffOf(t.path)
			if !diff && !s.pageOpen(t.path) {
				return // a merge or a commit's output: over with its tab
			}
			if dv := pageOf(s.diffs, diffPrefix, t.path); dv != nil && dv.err == nil {
				if at := s.diffPlace(dv); at.path != "" { // else not read yet: from its top
					c.place = at
				}
			} else if diff {
				return // it has nothing to show
			} else if cl := pageOf(s.changes, changesPrefix, t.path); cl != nil {
				c.review = cl.reviewID()
			}
		}
	}
	c.view = p.viewID
	s.closedTabs = append(s.closedTabs, c)
	if n := len(s.closedTabs) - maxClosedTabs; n > 0 {
		s.closedTabs = slices.Delete(s.closedTabs, 0, n)
	}
}

// reopened takes path out of the closed tabs: it has one again.
func (s *State) reopened(path string) {
	s.closedTabs = slices.DeleteFunc(s.closedTabs, func(c closedTab) bool { return c.path == path })
}

// reopenTab opens the tab closed last again, where it was in the pane it was
// in; one whose file is gone is passed over, with a notice.
func (s *State) reopenTab(fx flatte.Effects[State]) {
	for len(s.closedTabs) > 0 {
		c := s.closedTabs[len(s.closedTabs)-1]
		s.closedTabs = s.closedTabs[:len(s.closedTabs)-1]
		if gone := s.placeGone(c.place); gone != "" {
			s.notice = gone + " no longer exists"
			continue
		}
		s.goToPlacesPane(c.place)
		s.leaveTerminalPane(c.path)
		if s.tabIndex(c.path) >= 0 {
			continue // it is there already
		}
		s.navigationWatch.asked = true // Go Back returns to where the caret was
		switch {
		case c.path == settingsTab:
			s.openSettings(fx)
		case isPage(c.path):
			s.openPlace(c.place, fx)
		default:
			s.follow(c.path)
			s.openTab(c.path, true, fx)
		}
		s.placeReopened(c)
		return
	}
	if s.notice == "" {
		s.notice = s.whyNot(mReopenTab)
	}
}

// reopenItem is Reopen Closed Tab in a tab's menu.
func (s *State) reopenItem() flatte.MenuItem {
	it := s.commandItem(mReopenTab)
	it.Disabled = len(s.closedTabs) == 0
	return it
}

// placeReopened moves c's tab, open again in the active pane, to where it was.
func (s *State) placeReopened(c closedTab) {
	i := s.tabIndex(c.path)
	if i < 0 {
		return
	}
	p := s.activePane()
	t := p.tabs[i]
	t.preview = false
	if isMarkdown(t.path) {
		t.live = !c.source
	}
	at := len(p.tabs) - 1
	if p.viewID == c.view {
		at = min(c.at, at)
	} else {
		at = i // another pane: beside the tab shown, as any file
	}
	p.tabs = slices.Insert(slices.Delete(p.tabs, i, i+1), at, t)
	p.shown = at
}

// followViews keeps the places of closed files on their lines as the text
// changes under them: f, which another pane still has, was edited.
func (s *State) followViews(f *openFile, c editor.TextChange) {
	s.moveKeptViews(f.path, c.Hunks, f.doc.Lines())
}

// tellViews tells of the closed files whose places are kept.
func (s *State) tellViews(tell func(path string)) {
	for path := range s.restore.views {
		tell(path)
	}
}

// moveKeptViews is followViews for the file at path, of so many lines now,
// open or not.
func (s *State) moveKeptViews(path string, hs editor.Hunks, lines int) {
	v, ok := s.restore.views[path]
	if !ok {
		return
	}
	move := func(line *int) {
		at, _ := hs.At(*line)
		*line = min(at, max(lines-1, 0))
	}
	move(&v.Line)
	move(&v.AnchorLine)
	if v.Scroll > 0 { // a view at the top stays there
		move(&v.Scroll)
	}
	folds := editor.ShiftFolds(foldsOf(v), hs)
	v.Folds = nil
	for _, f := range folds {
		v.Folds = append(v.Folds, [2]int{f.Start, f.End})
	}
	s.restore.views[path] = v
}

// closedOut is the closed files' tabs, to save; a page's state does not
// outlive the window.
func (s *State) closedOut() []restore.ClosedTab {
	var out []restore.ClosedTab
	for _, c := range s.closedTabs {
		if !isPage(c.path) {
			pane := slices.IndexFunc(s.panes, func(p paneState) bool { return p.viewID == c.view })
			out = append(out, restore.ClosedTab{Path: c.path, Source: c.source, At: c.at, Pane: pane + 1})
		}
	}
	return out
}

// closedIn is the closed tabs saved; views are the panes' view IDs, in the
// saved order.
func closedIn(saved []restore.ClosedTab, views []int) []closedTab {
	var out []closedTab
	for _, t := range saved {
		c := closedTab{place: place{path: t.Path}, at: max(t.At, 0), source: t.Source}
		if t.Pane > 0 && t.Pane <= len(views) {
			c.view = views[t.Pane-1]
		}
		out = append(out, c)
	}
	return out
}
