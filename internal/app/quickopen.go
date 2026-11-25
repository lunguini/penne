package app

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/workspace"
)

// Quick open (⌘P): a fuzzy file finder over the scanned workspace.
const (
	idQuickOpen      = "qo"
	idQuickOpenQuery = "qo.query"
	idQuickAnchor    = "qo.anchor"
	quickRowPrefix   = "qo:"

	quickRows   = 12  // result rows shown at once
	quickLimit  = 200 // results ranked and kept
	quickWidth  = 84  // panel columns, at most
	recentFiles = 20  // opened files remembered for the empty query
)

// quickOpen is the finder's state. paths is a snapshot of the workspace's
// files taken when it opens (recently opened first), never mutated
// afterwards, so ranking can read it off the loop.
type quickOpen struct {
	open          bool
	generation    uint64
	stale         bool
	pending       bool
	pendingPath   string
	pendingCursor int
	pendingTop    int
	names         map[string]string // the files of added folders, by how they are listed
	places        map[string]place  // choosing between these (choosePlace), not going to a file
	query         flatui.TextField
	paths         []string
	ignored       []bool // parallel to paths

	hits    []quickHit
	rankedQ string // the query hits were ranked for
	cursor  int    // index into hits
	top     int    // first hit shown
}

// quickHit is a ranked path.
type quickHit struct {
	path    string
	ignored bool
	pos     []int // matched rune indexes into path
}

// openQuick shows the finder with an empty query listing recent files.
func (s *State) openQuick() {
	s.closeLanguage()
	s.closeBranches()
	q := &s.quick
	q.generation++
	q.open = true
	q.stale, q.pending = false, false
	q.query = flatui.TextField{}
	q.paths, q.ignored, q.names = s.quickCandidates()
	q.cursor, q.top = 0, 0
	q.hits, q.rankedQ = rankQuick(q.paths, q.ignored, ""), ""
	// Enter on the empty query goes back to the previous file.
	if len(q.hits) > 1 && (q.hits[0].path == s.file.path || q.names[q.hits[0].path] == s.file.path && s.file.path != "") {
		q.cursor = 1
	}
}

func (s *State) closeQuick() {
	s.quick = quickOpen{generation: s.quick.generation + 1}
}

// quickCandidates lists every file in the scanned tree: recently opened
// ones first (most recent first), then the rest in tree order. Files under
// ignored folders that were never expanded are not known yet, so they are
// not listed.
func (s *State) quickCandidates() (paths []string, ignored []bool, names map[string]string) {
	seen := map[string]bool{}
	names = map[string]string{}
	// An added folder's file is listed (and matched) as "folder: path".
	listed := func(p string) string {
		if f := s.folderOf(p); f != nil {
			n := f.name + ": " + strings.TrimPrefix(p, f.path+"/")
			names[n] = p
			return n
		}
		return p
	}
	for _, p := range s.recent {
		if !seen[p] {
			seen[p] = true
			paths, ignored = append(paths, listed(p)), append(ignored, s.ignored[p])
		}
	}
	var walk func(es []workspace.Entry)
	walk = func(es []workspace.Entry) {
		for _, e := range es {
			switch {
			case e.Dir:
				walk(e.Children)
			case !seen[e.Path]:
				paths, ignored = append(paths, listed(e.Path)), append(ignored, e.Ignored)
			}
		}
	}
	walk(s.entries.Children)
	for _, f := range s.folders {
		walk(f.entries.Children)
	}
	return paths, ignored, names
}

// rankQuick ranks paths for query: project files first, gitignored ones
// after them, quickLimit in all.
func rankQuick(paths []string, ignored []bool, query string) []quickHit {
	var hits []quickHit
	for _, wantIgnored := range []bool{false, true} {
		var idx []int
		var sub []string
		for i, p := range paths {
			if ignored[i] == wantIgnored {
				idx, sub = append(idx, i), append(sub, p)
			}
		}
		for _, h := range fuzzy.Rank(query, sub, quickLimit-len(hits)) {
			hits = append(hits, quickHit{path: paths[idx[h.Index]], ignored: wantIgnored, pos: h.Pos})
		}
		if len(hits) >= quickLimit {
			break
		}
	}
	return hits
}

// rerank ranks for the current query off the loop; a newer query
// supersedes it.
func (s *State) rerank(fx flatte.Effects[State]) {
	q := &s.quick
	q.generation++
	q.stale, q.pending = false, false
	generation := q.generation
	paths, ignored, query := q.paths, q.ignored, q.query.Value
	flatte.Latest(fx, "quickopen.rank",
		func(context.Context) ([]quickHit, error) { return rankQuick(paths, ignored, query), nil },
		func(s *State, hits []quickHit, _ error) {
			if s.quick.open && s.quick.query.Value == query && s.quick.generation == generation {
				s.quick.hits, s.quick.rankedQ = hits, query
				s.quick.cursor, s.quick.top = 0, 0
			}
		})
}

func (s *State) refreshQuickTree(fx flatte.Effects[State]) {
	q := &s.quick
	if !q.open || q.places != nil {
		return
	}
	selected := ""
	oldCursor, oldTop := q.cursor, q.top
	if q.cursor >= 0 && q.cursor < len(q.hits) {
		selected = quickPath(q, q.hits[q.cursor].path)
	}
	if q.pending {
		selected = q.pendingPath
		oldCursor, oldTop = q.pendingCursor, q.pendingTop
	}
	q.paths, q.ignored, q.names = s.quickCandidates()
	query := q.query.Value
	q.stale, q.pending = true, true
	q.pendingPath, q.pendingCursor, q.pendingTop = selected, oldCursor, oldTop
	q.generation++
	generation := q.generation
	paths, ignored := q.paths, q.ignored
	flatte.Latest(fx, "quickopen.rank",
		func(context.Context) ([]quickHit, error) { return rankQuick(paths, ignored, query), nil },
		func(s *State, hits []quickHit, err error) {
			q := &s.quick
			if err != nil || !q.open || q.places != nil || q.query.Value != query || q.generation != generation {
				return
			}
			setQuickHits(q, hits, query, selected, oldCursor, oldTop)
			q.stale, q.pending = false, false
		})
}

func setQuickHits(q *quickOpen, hits []quickHit, query, selected string, cursor, top int) {
	q.hits, q.rankedQ = hits, query
	q.cursor = min(max(cursor, 0), max(len(hits)-1, 0))
	if selected != "" {
		for i, hit := range hits {
			if quickPath(q, hit.path) == selected {
				q.cursor = i
				break
			}
		}
	}
	q.top = min(max(top, 0), max(len(hits)-quickRows, 0))
	if q.cursor < q.top {
		q.top = q.cursor
	} else if q.cursor >= q.top+quickRows {
		q.top = q.cursor - quickRows + 1
	}
}

func quickPath(q *quickOpen, path string) string {
	if real, ok := q.names[path]; ok {
		return real
	}
	return path
}

// fresh makes the hits match the query before acting on them (Enter
// pressed before the background ranking landed).
func (q *quickOpen) fresh() {
	if q.rankedQ != q.query.Value || q.stale {
		hits := rankQuick(q.paths, q.ignored, q.query.Value)
		if q.pending {
			setQuickHits(q, hits, q.query.Value, q.pendingPath, q.pendingCursor, q.pendingTop)
		} else {
			q.hits, q.rankedQ = hits, q.query.Value
			q.cursor, q.top = 0, 0
		}
		q.stale, q.pending = false, false
	}
}

func (s *State) quickKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	q := &s.quick
	switch {
	case k.Key == flatte.KeyEscape:
		s.closeQuick()
	case k.Key == flatte.KeyEnter:
		q.fresh()
		s.quickAccept(q.cursor, fx)
	case k.Key == flatte.KeyUp || (k.Key == flatte.KeyCharacter && k.Mod == flatte.ModCtrl && k.Rune == 'k'):
		q.move(-1)
	case k.Key == flatte.KeyDown || (k.Key == flatte.KeyCharacter && k.Mod == flatte.ModCtrl && k.Rune == 'j'):
		q.move(1)
	case k.Key == flatte.KeyPageUp:
		q.move(-quickRows)
	case k.Key == flatte.KeyPageDown:
		q.move(quickRows)
	case command(k, 'p'):
		q.move(1) // ⌘P again steps down, as in other editors
	case command(k, 'c'):
		if t := q.query.SelectedText(); t != "" {
			fx.SetClipboard(t)
		}
	default:
		before := q.query.Value
		q.query.Edit(k)
		if q.query.Value != before {
			s.rerank(fx)
		}
	}
}

func (s *State) quickPaste(text string, fx flatte.Effects[State]) {
	s.quick.query.InsertText(text)
	s.rerank(fx)
}

// move steps the cursor, clamped, keeping it in the shown window.
func (q *quickOpen) move(n int) {
	if len(q.hits) == 0 {
		return
	}
	q.cursor = min(max(q.cursor+n, 0), len(q.hits)-1)
	switch {
	case q.cursor < q.top:
		q.top = q.cursor
	case q.cursor >= q.top+quickRows:
		q.top = q.cursor - quickRows + 1
	}
	q.rememberPendingSelection()
}

func (q *quickOpen) rememberPendingSelection() {
	if !q.pending {
		return
	}
	q.pendingCursor, q.pendingTop = q.cursor, q.top
	if q.cursor >= 0 && q.cursor < len(q.hits) {
		q.pendingPath = quickPath(q, q.hits[q.cursor].path)
	}
}

// quickAccept opens hit i and closes the finder.
func (s *State) quickAccept(i int, fx flatte.Effects[State]) {
	q := &s.quick
	if i < 0 || i >= len(q.hits) {
		return
	}
	path := q.hits[i].path
	at, chosen := q.places[path]
	if real, ok := q.names[path]; ok {
		path = nameIn(s.root, real)
	}
	s.closeQuick()
	if chosen {
		s.openAt(at, fx)
		return
	}
	s.openTab(path, true, fx)
	s.reveal(path)
}

// quickMouse handles a pointer press while the finder is open: a row
// opens its file, the panel keeps focus, anything else closes it.
func (s *State) quickMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	q := &s.quick
	switch {
	case m.Button == flatte.MouseWheelUp:
		q.top = max(q.top-wheelLines, 0)
		q.rememberPendingSelection()
	case m.Button == flatte.MouseWheelDown:
		q.top = max(min(q.top+wheelLines, len(q.hits)-quickRows), 0)
		q.rememberPendingSelection()
	case m.Button != flatte.MouseLeft:
	case strings.HasPrefix(m.Target, quickRowPrefix):
		if i, err := strconv.Atoi(strings.TrimPrefix(m.Target, quickRowPrefix)); err == nil {
			s.quickAccept(i, fx)
		}
	case m.Target == idQuickOpen || m.Target == idQuickOpenQuery:
	default:
		s.closeQuick()
	}
}

// quickPanel is the finder: a query field over the ranked files, as a
// centered layer above the frame.
func (s *State) quickPanel(frameW int, g bool, p *theme.Palette) layout.Node {
	q := &s.quick
	in := q.query.Layout(idQuickOpenQuery, true)
	in.Placeholder = "Go to file"
	if q.places != nil {
		in.Placeholder = "Which file?"
	}
	in.W = layout.Grow(1)

	var rows []layout.Node
	end := min(q.top+quickRows, len(q.hits))
	for i := q.top; i < end; i++ {
		rows = append(rows, quickRow(i, q.hits[i], i == q.cursor, g, p))
	}
	if len(q.hits) == 0 {
		rows = append(rows, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1}, Text: "No matching files", Style: subtle})
	}
	// kit.Popover: its border band is the inset in a window, so the field
	// and rows add none there; a terminal keeps a cell inside the border.
	field := layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{in}}
	if g {
		field.NodeBase = layout.NodeBase{H: layout.ControlSize(), NoPadding: true}
	}
	return kit.Popover{
		ID: idQuickOpen, Anchor: idQuickAnchor, Width: layout.Fixed(quickPanelWidth(frameW)),
		Children: []layout.Node{
			field,
			&layout.Spacer{NodeBase: layout.NodeBase{H: layout.Points(4)}}, // a line in a terminal
			layout.Col{Children: rows},
		},
	}.Layout()
}

func quickPanelWidth(frameW int) int { return min(quickWidth, max(frameW-8, 20)) }

// quickAnchor is an invisible line under the title bar, centered, that the
// panel hangs from: the field stays put while the list grows and shrinks.
func quickAnchor(frameW int) layout.Node {
	return layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(0)}, Children: []layout.Node{
		layout.NewSpacer(),
		layout.Col{NodeBase: layout.NodeBase{ID: idQuickAnchor, W: layout.Fixed(quickPanelWidth(frameW)), H: layout.Fixed(0)}},
		layout.NewSpacer(),
	}}
}

func quickRow(i int, h quickHit, selected, g bool, p *theme.Palette) layout.Node {
	dir, name := parentPath(h.path), baseName(h.path)
	nameStyle, dirStyle := body, subtle
	if h.ignored {
		nameStyle, dirStyle = ignoredStyle(), ignoredStyle()
	}
	hl := matchStyle()
	nameStart := len([]rune(h.path)) - len([]rune(name))
	runs := highlightRuns(name, nameStart, h.pos, nameStyle, hl)
	if filepath.IsAbs(dir) && len(h.pos) == 0 {
		dir = tildePath(dir)
	}
	if dir != "" {
		runs = append(runs, layout.Run{Text: "  ", Style: dirStyle})
		runs = append(runs, highlightRuns(dir, 0, h.pos, dirStyle, hl)...)
	}
	kids := []layout.Node{}
	gapSteps := 0
	if g { // a 14pt icon a step before the name, as kit rows sit
		kids = append(kids, layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(14)}, Name: layout.IconFile, Style: dirStyle})
		gapSteps = 1
	}
	kids = append(kids, layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Runs: runs, Truncate: true})
	return layout.Row{
		NodeBase: layout.NodeBase{ID: quickRowPrefix + strconv.Itoa(i), H: layout.RowSize(), PadLeft: 1, PadRight: 1, Gap: gapSteps,
			Box: layout.Box{Selected: selected, Round: true, Interactive: true}},
		Align:    layout.AlignCenter,
		Children: kids,
	}
}

// highlightRuns splits text (which starts at rune offset off in the
// matched path) into runs, the matched runes in hl.
func highlightRuns(text string, off int, pos []int, st, hl layout.TextStyle) []layout.Run {
	var runs []layout.Run
	var cur strings.Builder
	curHL := false
	flush := func() {
		if cur.Len() > 0 {
			s := st
			if curHL {
				s = hl
			}
			runs = append(runs, layout.Run{Text: cur.String(), Style: s})
			cur.Reset()
		}
	}
	i := off
	for _, r := range text {
		_, on := slices.BinarySearch(pos, i)
		if on != curHL {
			flush()
			curHL = on
		}
		cur.WriteRune(r)
		i++
	}
	flush()
	return runs
}

// matchStyle marks matched characters: bold in the accent color.
func matchStyle() layout.TextStyle { return layout.TextStyle{Color: layout.ColorAccent, Bold: true} }
