package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/vcs"
)

// A history tab lists the commits that changed a file (Git ▸ Show
// History), or some of its lines (Show History for Selection), newest
// first; a click or Enter opens what the commit changed in the file.
const historyPrefix = "\x00history:"

// Layout IDs of the history page.
const (
	idHistoryView    = "history.view"
	idHistoryContent = "history.content"
	historyRowPrefix = "history.row:"
	historyLimit     = 500
)

// historyList is one history tab: a file's, or its lines from..to
// (1-based; to 0: all of it).
type historyList struct {
	path     string
	from, to int
	loading  bool
	err      error
	commits  []vcs.CommitInfo
	list     flatui.List
	scroll   glide

	local    bool          // Local History: Penne's kept versions, not commits (localhistory.go)
	folder   bool          // a folder's local history: its files deleted since
	versions []keptVersion // the kept versions, newest first
}

// count is how many rows the list has.
func (hl *historyList) count() int {
	if hl.local {
		return len(hl.versions)
	}
	return len(hl.commits)
}

// label is the name displayed on a history row, for type-to-select.
func (hl *historyList) label(i int) string {
	if hl.folder {
		return hl.versions[i].entry.Path
	}
	if hl.local {
		return hl.versions[i].entry.Label
	}
	return hl.commits[i].Summary
}

func historyKey(path string, from, to int) string {
	if to == 0 {
		return path
	}
	return path + "\x00" + strconv.Itoa(from) + "-" + strconv.Itoa(to)
}

// dayTimeLayout is a commit's (or stash's) date and time as the blame's
// hover and the Commit pane show it; a day alone is time.DateOnly.
const dayTimeLayout = "2006-01-02 15:04"

func historyOf(tab string) (string, bool) { return strings.CutPrefix(tab, historyPrefix) }

// shownHistory is the history the editor shows, or nil.
func (s *State) shownHistory() *historyList {
	return pageOf(s.histories, historyPrefix, s.currentPath())
}

func (v paneView) shownHistory() *historyList {
	return pageOf(v.state.histories, historyPrefix, v.file.path)
}

// showHistory opens the current file's history; with lines, the history
// of the selected lines (the caret's line without a selection).
func (s *State) showHistory(lines bool, fx flatte.Effects[State]) {
	f := s.currentFile()
	path := f.path
	if key, ok := diffOf(path); ok {
		path, _ = splitDiffKey(key)
	}
	if path == "" || isPage(path) {
		s.notice = "Open a file to see its history"
		return
	}
	from, to := 0, 0
	if lines && f.ready() {
		from, to = selectedLineSpan(f.doc)
	}
	s.openHistory(path, from, to, fx)
}

// openHistory shows path's history (its lines from..to when to > 0),
// listing it afresh.
func (s *State) openHistory(path string, from, to int, fx flatte.Effects[State]) {
	key := historyKey(path, from, to)
	if s.histories == nil {
		s.histories = map[string]*historyList{}
	}
	hl := &historyList{path: path, from: from, to: to, loading: true}
	hl.list.SetMultiple(true) // two to compare
	s.histories[key] = hl
	root, file := s.root, onDisk(s.root, path)
	flatte.Latest(fx, "history:"+key,
		func(ctx context.Context) ([]vcs.CommitInfo, error) {
			return fileHistory(ctx, root, file, from, to, historyLimit)
		},
		func(s *State, commits []vcs.CommitInfo, err error) {
			if s.root != root || s.histories[key] != hl {
				return
			}
			hl.loading, hl.err, hl.commits = false, err, commits
			hl.list.SetCount(hl.count())
		})
	s.openTab(historyPrefix+key, true, fx)
}

func (s *State) dropHistory(tab string) {
	if key, ok := s.closedPage(historyPrefix, tab); ok {
		delete(s.histories, key)
	}
}

// historyName is a history tab's label.
func historyName(key string, open []string) string {
	title := "History · "
	if rest, ok := strings.CutPrefix(key, "\x01"); ok {
		title, key = "Local History · ", rest
	}
	path, lines, ok := strings.Cut(key, "\x00")
	if !ok || lines == "/" {
		return title + distinctName(path, open)
	}
	return title + distinctName(path, open) + ":" + strings.Replace(lines, "-", "–", 1)
}

// openHistoryRow opens what row i's commit changed in the file.
func (s *State) openHistoryRow(hl *historyList, i int, fx flatte.Effects[State]) {
	if hl.local {
		s.openLocalRow(hl, i, fx)
		return
	}
	if i < 0 || i >= len(hl.commits) {
		return
	}
	hl.list.Select(i)
	c := hl.commits[i]
	s.openDiff(hl.path, commitChange(c), false, fx)
	dv := s.diffs[diffKey(hl.path, commitChange(c))]
	if dv == nil {
		return
	}
	dv.dropPart()
	if c.Lines != ([2]vcs.LineSpan{}) { // a history of some lines: the commit's change to those
		dv.part = &[2]lineRun{runOf(c.Lines[0]), runOf(c.Lines[1])}
		dv.all, dv.open, dv.pos = false, nil, 0
		dv.foldVersion++
	}
}

func runOf(sp vcs.LineSpan) lineRun { return lineRun{sp.From - 1, sp.From - 1 + sp.N} }

// historyClick opens a row's commit; with ⌘ or ⇧ it selects the row too.
func (s *State) historyClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	hl := s.shownHistory()
	i, ok := rowOf(m.Target, historyRowPrefix)
	if hl == nil || !ok {
		return false
	}
	if !hl.local && m.Mod&(flatte.ModSuper|flatte.ModShift) != 0 {
		hl.list.Handle(strings.TrimSuffix(historyRowPrefix, ":"), m)
		return true
	}
	s.openHistoryRow(hl, i, fx)
	return true
}

// What a commit's row in a file's history offers, and two selected ones:
// their argument is the file and what to compare, a line each.
const (
	actHistoryOpen    = "history.previous"
	actHistoryCompare = "history.compare"
	actHistoryCopy    = "history.copy"
)

// chosenTwo is the comparison of the two commits selected, the older first
// ("": not two).
func (hl *historyList) chosenTwo() string {
	two := hl.list.Selection()
	if hl.local || len(two) != 2 || two[1] >= len(hl.commits) {
		return ""
	}
	older, newer := hl.commits[two[1]], hl.commits[two[0]]
	return namedRev(older.Names[1], newer.Names[1], older.Hash+".."+newer.Hash)
}

// historyMenu is row i's menu, or the two selected rows'.
func historyMenu(hl *historyList, i int) []flatte.MenuItem {
	if hl == nil || hl.local || i >= len(hl.commits) {
		return nil
	}
	c := hl.commits[i]
	if two := hl.chosenTwo(); two != "" && hl.list.IsSelected(i) {
		return []flatte.MenuItem{action(actHistoryCompare, hl.path+"\n"+two, "Compare Selected Commits")}
	}
	copyHash := action(actHistoryCopy, c.Hash, "Copy Hash")
	copyHash.Keys = []flatte.KeyEvent{copyHashKey}
	return []flatte.MenuItem{
		action(actHistoryOpen, hl.path+"\n"+commitChange(c), "Compare with Previous"),
		action(actHistoryCompare, hl.path+"\n"+commitVersion(c), "Compare with Working Copy"),
		menuSep, copyHash,
	}
}

func (s *State) historyAction(act, arg string, fx flatte.Effects[State]) {
	if act == actHistoryCopy {
		fx.SetClipboard(arg)
		return
	}
	path, rev, _ := strings.Cut(arg, "\n")
	if hl := s.shownHistory(); act == actHistoryOpen && hl != nil && hl.path == path {
		if i := slices.IndexFunc(hl.commits, func(c vcs.CommitInfo) bool { return commitChange(c) == rev }); i >= 0 {
			s.openHistoryRow(hl, i, fx) // at the history's lines
			return
		}
	}
	s.openDiff(path, rev, false, fx)
}

// compareChosen compares the two commits selected in hl, or the one with
// the working copy.
func (s *State) compareChosen(hl *historyList, fx flatte.Effects[State]) {
	rev := hl.chosenTwo()
	if i := hl.list.Cursor(); rev == "" && i < len(hl.commits) {
		rev = commitVersion(hl.commits[i])
	}
	if rev != "" {
		s.openDiff(hl.path, rev, false, fx)
	}
}

// historyKeyEvent moves through the list; Enter opens a commit, or compares
// the two selected with ⇧ and the arrows.
func (s *State) historyKeyEvent(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	hl := s.shownHistory()
	if hl == nil {
		return false
	}
	switch {
	case !hl.local && isCopyHash(k):
		if i := hl.list.Cursor(); i < len(hl.commits) {
			fx.SetClipboard(hl.commits[i].Hash)
		}
		return true
	case k.Key == flatte.KeyEnter && hl.chosenTwo() != "":
		s.compareChosen(hl, fx)
		return true
	case k.Key == flatte.KeyEnter:
		s.openHistoryRow(hl, hl.list.Cursor(), fx)
		return true
	}
	hl.list.SetHeight(max(s.rects[idHistoryView].H-1, 1))
	hl.list.Label = hl.label
	if !hl.list.Handle(idHistoryView, k) {
		return false
	}
	view, content := s.glideLines(idHistoryView, idHistoryContent)
	hl.scroll.at = revealRow(hl.scroll.at, hl.list.Cursor(), hl.count(), view, content, s.line <= 0)
	return true
}

// mouseHistoryScroll scrolls the list under the wheel.
func (s *State) mouseHistoryScroll(m flatte.MouseEvent) bool {
	hl := s.shownHistory()
	return hl != nil && s.glideList(&hl.scroll, m, idHistoryView, idHistoryContent, historyRowPrefix)
}

// historyPageAt is the list: a heading, then a commit a row (subject,
// short hash, author and date), or a kept version a row.
func (s *State) historyPageAt(v paneView, hl *historyList, g bool) layout.Node {
	if hl.local {
		if n := localHistoryState(hl); n != nil {
			return n
		}
		return s.historyListAt(v, hl, g, localHistoryWhat(hl), s.localHistoryRows(v, hl))
	}
	switch {
	case hl.loading:
		return note("Reading history…")
	case errors.Is(hl.err, vcs.ErrNoRepo):
		return emptyState("Not in a git repository", hl.path+" is in no git repository, so it has no history.", false)
	case hl.err != nil:
		return emptyState("Could not read the history", hl.err.Error(), false)
	case len(hl.commits) == 0:
		return emptyState("No history", "No commit has changed "+baseName(hl.path)+" yet.", false)
	}
	what := strconv.Itoa(len(hl.commits)) + " " + pluralWord(len(hl.commits), "commit", "commits") + " changed " + hl.path
	if hl.to > 0 {
		what += ", lines " + strconv.Itoa(hl.from) + "–" + strconv.Itoa(hl.to)
	}
	focused := v.focused()
	rows := make([]layout.Node, 0, len(hl.commits))
	for i, c := range hl.commits {
		rows = append(rows, kit.ListRow{
			ID: v.id(historyRowPrefix) + strconv.Itoa(i), Title: c.Summary, Meta: c.Short(), Selected: hl.list.IsSelected(i), Active: focused,
			Tooltip:  c.Hash + "\n" + c.Author + " <" + c.Email + ">",
			Trailing: []layout.Node{layout.Label{Text: c.Author + "  " + c.When.Format(time.DateOnly), Style: subtle}},
		}.Layout())
	}
	return s.historyListAt(v, hl, g, what, rows)
}

// historyListAt is a history tab's heading (what) over its rows.
func (s *State) historyListAt(v paneView, hl *historyList, g bool, what string, rows []layout.Node) layout.Node {
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	head := layout.Row{NodeBase: layout.NodeBase{H: h, PadLeft: 2, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: what, Style: subtle, Truncate: true},
	}}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{
		head, hrule(g),
		s.scrolled(layout.Scroll{
			NodeBase: layout.NodeBase{ID: v.id(idHistoryView), W: layout.Grow(1), H: layout.Grow(1)},
			Child:    layout.Col{NodeBase: layout.NodeBase{ID: v.id(idHistoryContent), W: layout.Grow(1), PanePadding: true}, Children: rows},
		}, hl.scroll),
	}}
}
