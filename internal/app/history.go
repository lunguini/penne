package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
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
	sel      int
	scroll   glide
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
	return pageOf(s.histories, historyPrefix, s.currentFile().path)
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
		a, b, ok := f.doc.Selection()
		if !ok {
			a, b = f.doc.Cursor(), f.doc.Cursor()
		}
		from, to = a.Line+1, b.Line+1
		if b.Col == 0 && b.Line > a.Line {
			to-- // a selection ending at a line's start leaves that line out
		}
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
	s.histories[key] = hl
	root, file := s.root, onDisk(s.root, path)
	flatte.Latest(fx, "history:"+key,
		func(ctx context.Context) ([]vcs.CommitInfo, error) {
			return vcs.History(ctx, file, from, to, historyLimit)
		},
		func(s *State, commits []vcs.CommitInfo, err error) {
			if s.root != root || s.histories[key] != hl {
				return
			}
			hl.loading, hl.err, hl.commits = false, err, commits
		})
	s.openTab(historyPrefix+key, true, fx)
}

func (s *State) dropHistory(tab string) {
	if key, ok := s.closedPage(historyPrefix, tab); ok {
		delete(s.histories, key)
	}
}

// historyName is a history tab's label.
func historyName(key string) string {
	path, lines, ok := strings.Cut(key, "\x00")
	if !ok {
		return "History · " + baseName(path)
	}
	return "History · " + baseName(path) + ":" + strings.Replace(lines, "-", "–", 1)
}

// openHistoryRow opens what row i's commit changed in the file.
func (s *State) openHistoryRow(hl *historyList, i int, fx flatte.Effects[State]) {
	if i < 0 || i >= len(hl.commits) {
		return
	}
	hl.sel = i
	s.openDiff(hl.path, commitRev(hl.commits[i].Hash), false, fx)
}

// historyClick opens a row's commit.
func (s *State) historyClick(target string, fx flatte.Effects[State]) bool {
	hl := s.shownHistory()
	n, ok := strings.CutPrefix(target, historyRowPrefix)
	if hl == nil || !ok {
		return false
	}
	if i, err := strconv.Atoi(n); err == nil {
		s.openHistoryRow(hl, i, fx)
	}
	return true
}

// historyKeyEvent moves through the list; Enter opens a commit.
func (s *State) historyKeyEvent(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	hl := s.shownHistory()
	if hl == nil {
		return false
	}
	if k.Key == flatte.KeyEnter {
		s.openHistoryRow(hl, hl.sel, fx)
		return true
	}
	sel, ok := listKeyMove(k.Key, hl.sel, len(hl.commits), max(s.rects[idHistoryView].H-1, 1))
	if !ok {
		return false
	}
	hl.sel = sel
	view, content := s.glideLines(idHistoryView, idHistoryContent)
	hl.scroll.at = revealRow(hl.scroll.at, hl.sel, len(hl.commits), view, content, s.line <= 0)
	return true
}

// mouseHistoryScroll scrolls the list under the wheel.
func (s *State) mouseHistoryScroll(m flatte.MouseEvent) bool {
	if m.Button != flatte.MouseWheelUp && m.Button != flatte.MouseWheelDown {
		return false
	}
	hl := s.shownHistory()
	if hl == nil || m.Target != idHistoryView && m.Target != idHistoryContent && !strings.HasPrefix(m.Target, historyRowPrefix) {
		return false
	}
	s.glideBy(&hl.scroll, m, idHistoryView, idHistoryContent)
	return true
}

// historyPageAt is the list: a heading, then a commit a row (subject,
// short hash, author and date).
func (s *State) historyPageAt(v paneView, hl *historyList, g bool) layout.Node {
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
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	what := strconv.Itoa(len(hl.commits)) + " " + pluralWord(len(hl.commits), "commit", "commits") + " changed " + hl.path
	if hl.to > 0 {
		what += ", lines " + strconv.Itoa(hl.from) + "–" + strconv.Itoa(hl.to)
	}
	head := layout.Row{NodeBase: layout.NodeBase{H: h, PadLeft: 2, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: what, Style: subtle, Truncate: true},
	}}
	focused := v.focused()
	rows := make([]layout.Node, 0, len(hl.commits))
	for i, c := range hl.commits {
		rows = append(rows, kit.ListRow{
			ID: v.id(historyRowPrefix) + strconv.Itoa(i), Title: c.Summary, Meta: c.Short(), Selected: i == hl.sel, Active: focused,
			Tooltip:  c.Hash + "\n" + c.Author + " <" + c.Email + ">",
			Trailing: []layout.Node{layout.Label{Text: c.Author + "  " + c.When.Format(time.DateOnly), Style: subtle}},
		}.Layout())
	}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{
		head, hrule(g),
		s.scrolled(layout.Scroll{
			NodeBase: layout.NodeBase{ID: v.id(idHistoryView), W: layout.Grow(1), H: layout.Grow(1)},
			Child:    layout.Col{NodeBase: layout.NodeBase{ID: v.id(idHistoryContent), W: layout.Grow(1), PanePadding: true}, Children: rows},
		}, hl.scroll),
	}}
}
