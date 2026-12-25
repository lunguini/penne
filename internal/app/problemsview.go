package app

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
)

// The Problems tool window: every problem found in the project, by file,
// under severity filters and "current file only". A file a tab has open
// shows its diagnostics as the editor has them (moving with edits); any
// other file shows what was last found in it (problemsState.elsewhere).

const (
	idProblemsPane    = "problems"
	idProblemsView    = "problems.view"
	idProblemsContent = "problems.content"
	idProblemsCurrent = "problems.current"
	idProblemsLint    = "problems.lint"
	problemsRowPrefix = "problems.row:"
	problemsSevPrefix = "problems.severity:"
	// maxProblemFiles bounds the files kept from elsewhere: a server that
	// reports a whole monorepo keeps the first this many.
	maxProblemFiles = 2000
)

// problemsState is the Problems window's state, its one write site this
// file (and the linters' and servers' folds through found).
type problemsState struct {
	// elsewhere is what was found in each file, by who found it (a
	// server's language, a linter), as they reported it: lines from 0,
	// UTF-16 columns. A file open in a tab shows its own diagnostics
	// instead.
	elsewhere   map[string]map[string][]lsp.Diagnostic
	hide        map[int]bool // severities filtered out, by their row of severities
	currentOnly bool
	sel         string          // the selected row's key
	folded      map[string]bool // files folded shut, by path
	scroll      glide
	lines       listLines
	fixes       problemFixes        // the selected problem's quick fixes, when asked
	pulling     map[serviceKey]bool // servers asked for their workspace report, until it lands
	linting     map[string]bool     // linters running, by name
	lintAgain   map[string]bool     // and asked to run again once they land
	gen         uint64              // counts changes to elsewhere
	keys        []string            // the rows lines sizes, as last measured
	heights     map[string]float64  // each row's height in lines, as drawn at heightsAt's width
	heightsAt   int                 // the list's width in columns when they were drawn
	reveal      bool                // the selection is to be shown whole once it is measured
	memo        *problemsMemo       // projectProblems as of the last Handle
}

// problemsMemo is every problem by file and their counts, for one
// problemsSignature: the rail's badge and the window read it on every
// frame.
type problemsMemo struct {
	sig    problemsSignature
	all    map[string][]problem
	counts []int
}

// problemsSignature changes whenever what projectProblems reads does:
// what was found elsewhere, and each open file's diagnostics.
type problemsSignature struct {
	gen, files, changes, items, own uint64
}

// problemsSignature is the signature of what projectProblems would read
// now.
func (s *State) problemsSignature() problemsSignature {
	sig := problemsSignature{gen: s.problems.gen, files: uint64(len(s.files))}
	for _, f := range s.files {
		sig.changes += f.diagnostics.changes
		sig.items += uint64(len(f.diagnostics.items))
		if ownsProblems(f) {
			sig.own++
		}
	}
	return sig
}

// memoProblems keeps projectProblems for the frames to come (Handle's,
// after the event's changes): the view reads it, or works it out for
// itself when it is stale.
func (s *State) memoProblems() {
	sig := s.problemsSignature()
	if m := s.problems.memo; m != nil && m.sig == sig {
		return
	}
	all := s.buildProblems()
	s.problems.memo = &problemsMemo{sig: sig, all: all, counts: countProblems(all)}
}

// countProblems counts all by severity.
func countProblems(all map[string][]problem) []int {
	return severityCounts(slices.Collect(maps.Values(all))...)
}

// problem is a diagnostic of a file the list shows; its columns are bytes
// of an open file's line, or UTF-16 units of the line on disk (utf16).
type problem struct {
	path  string
	utf16 bool
	diagnostic
}

// key names the problem in its file, for the selection to follow it: by
// its line, not its column, which the file's opening turns from UTF-16
// units to bytes.
func (p problem) key() string {
	return fmt.Sprintf("%s\x00%d\x00%s\x00%s", p.path, p.line, p.source, p.message)
}

// problemRow is a row of the list: a file's (its counts by severity) or a
// problem's.
type problemRow struct {
	key     string
	path    string
	file    bool
	counts  []int
	problem problem
}

// found keeps what origin (a server, a linter) found in path (a tab
// path); none forgets it.
func (p *problemsState) found(path, origin string, items []lsp.Diagnostic) {
	byOrigin := p.elsewhere[path]
	if len(items) == 0 {
		p.gen++
		if byOrigin != nil {
			delete(byOrigin, origin)
			if len(byOrigin) == 0 {
				delete(p.elsewhere, path)
			}
		}
		return
	}
	if byOrigin == nil {
		if len(p.elsewhere) >= maxProblemFiles {
			return
		}
		if p.elsewhere == nil {
			p.elsewhere = map[string]map[string][]lsp.Diagnostic{}
		}
		byOrigin = map[string][]lsp.Diagnostic{}
		p.elsewhere[path] = byOrigin
	}
	byOrigin[origin] = items
	p.gen++
}

// problemPath is the tab path (uriPath) of a document a server rooted at
// root names, when it is in the workspace or that root: the Problems
// window lists no file of a module cache or the standard library.
func (s *State) problemPath(u, root string) (string, bool) {
	path := s.uriPath(u)
	if !filepath.IsAbs(path) {
		return path, true
	}
	_, ok := within(root, path)
	return path, ok
}

// projectProblems is every problem by file: an open file's as the editor
// has them (once its server has answered for it), any other's as last
// found, each once by its place, message and source.
func (s *State) projectProblems() map[string][]problem {
	if m := s.problems.memo; m != nil && m.sig == s.problemsSignature() {
		return m.all
	}
	return s.buildProblems()
}

// ownsProblems reports an open file that lists its own diagnostics: its
// server has answered for it, or something found a problem in it.
func ownsProblems(f *openFile) bool {
	return f.ready() && (f.diagnostics.answered || len(f.diagnostics.items) > 0)
}

// buildProblems is projectProblems worked out anew.
func (s *State) buildProblems() map[string][]problem {
	out := map[string][]problem{}
	own := ownsProblems
	for path, f := range s.files {
		if own(f) {
			for _, d := range f.diagnostics.items {
				out[path] = append(out[path], problem{path: path, diagnostic: d})
			}
		}
	}
	for path, byOrigin := range s.problems.elsewhere {
		if f, open := s.files[path]; open && own(f) {
			continue // the editor's, which move with its edits
		}
		for _, items := range byOrigin {
			for _, item := range items {
				out[path] = append(out[path], problem{path: path, utf16: true, diagnostic: wireDiagnostic(item)})
			}
		}
	}
	for path, items := range out {
		slices.SortStableFunc(items, func(a, b problem) int {
			return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.from, b.from), cmp.Compare(a.severity, b.severity))
		})
		out[path] = slices.CompactFunc(items, func(a, b problem) bool {
			return a.line == b.line && a.from == b.from && a.to == b.to && a.message == b.message && a.source == b.source
		})
	}
	return out
}

// wireDiagnostic is a problem as a server or linter reported it, on its
// first line, in its own (UTF-16) columns.
func wireDiagnostic(item lsp.Diagnostic) diagnostic {
	to := int(item.Range.End.Character)
	if item.Range.End.Line != item.Range.Start.Line {
		to = int(item.Range.Start.Character)
	}
	return diagnostic{line: int(item.Range.Start.Line), from: int(item.Range.Start.Character), to: to, severity: item.Severity, message: item.Message, src: item, source: item.Source, code: item.Code}
}

// problemsTotal counts every problem, unfiltered, by severity: the rail's
// badge.
func (s *State) problemsTotal() []int {
	if m := s.problems.memo; m != nil && m.sig == s.problemsSignature() {
		return m.counts
	}
	return countProblems(s.buildProblems())
}

// problemRows is the list as the filters leave it: each file with a
// problem shown (by path), then its problems unless folded.
func (s *State) problemRows() []problemRow {
	all := s.projectProblems()
	paths := make([]string, 0, len(all))
	for path := range all {
		if s.problems.currentOnly && path != s.currentFile().path {
			continue
		}
		paths = append(paths, path)
	}
	slices.Sort(paths)
	var rows []problemRow
	for _, path := range paths {
		var shown []problem
		for _, p := range all[path] {
			if !s.problems.hide[severityAt(p.severity)] {
				shown = append(shown, p)
			}
		}
		if len(shown) == 0 {
			continue
		}
		rows = append(rows, problemRow{key: path, path: path, file: true, counts: severityCounts(shown)})
		if s.problems.folded[path] {
			continue
		}
		for _, p := range shown {
			rows = append(rows, problemRow{key: p.key(), path: path, problem: p})
		}
	}
	return rows
}

// problemsPane is the Problems tool window.
func (s *State) problemsPane(frameW int, g bool) layout.Node {
	focused := s.focused() == PaneProblems
	total := s.problemsTotal()
	n := 0
	for _, c := range total {
		n += c
	}
	current := kit.Action{ID: idProblemsCurrent, Icon: layout.IconFile, Tooltip: "Current file only: off"}
	if s.problems.currentOnly {
		current.Color, current.Tooltip = layout.ColorAccent, "Current file only: on"
	}
	meta := ""
	if n > 0 {
		meta = strconv.Itoa(n)
	}
	actions := []layout.Node{current.Layout()}
	switch {
	case len(s.problems.linting) > 0:
		actions = slices.Insert(actions, 0, kit.Action{Icon: layout.IconEllipsis, Tooltip: "Running linters…"}.Layout())
	case s.lintersOn():
		actions = slices.Insert(actions, 0, kit.Action{ID: idProblemsLint, Icon: layout.IconPlay, Tooltip: s.tip("Run Linters", mRunLinters)}.Layout())
	}
	header := kit.PaneHeader{Title: "Problems", Meta: meta, Actions: actions, Bare: true, Active: focused}.Layout()
	// A chip per severity there is, its count on its tint; one filtered
	// out is its mark greyed.
	var chips []layout.Node
	for i, row := range severities {
		hidden := s.problems.hide[i]
		if total[i] == 0 && !hidden {
			continue
		}
		id, what := problemsSevPrefix+strconv.Itoa(i), strconv.Itoa(total[i])+" "+row.noun+plural(total[i])
		if hidden { // greyed, without its tint and count
			chips = append(chips, kit.Action{ID: id, Icon: row.icon, Color: layout.ColorDisabled, Tooltip: what + " hidden: click to show them"}.Layout())
			continue
		}
		chips = append(chips, kit.Chip{ID: id, Icon: row.icon, Text: strconv.Itoa(total[i]), Tone: row.tone, Tooltip: what + " shown: click to hide them"}.Layout())
	}
	var filters layout.Node = layout.Col{}
	if len(chips) > 0 {
		filters = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1, PadBottom: 1, Gap: 1, PanePadding: true}, Align: layout.AlignCenter, Children: chips}
	}

	rows := s.problemRows()
	var kids []layout.Node
	switch {
	case n == 0:
		kids = []layout.Node{inset(emptyState("No problems", "What language servers find in the project shows here, by file; linters too, once on in Settings ▸ Languages.", true))}
	case len(rows) == 0:
		kids = []layout.Node{inset(note("No problems match the filters."))}
	}
	first, end, above, below := s.problemLines(rows).spans(len(rows), s.problems.scroll.at)
	kids = append(kids, s.spacerLines(above))
	for i, row := range rows[first:end] {
		kids = append(kids, s.problemRowNode(row, first+i, s.treeWidth(frameW), focused, g))
	}
	kids = append(kids, s.spacerLines(below))
	content := layout.Col{NodeBase: layout.NodeBase{ID: idProblemsContent, W: layout.Grow(1)}, Children: kids}
	view := inPane(s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idProblemsView, W: layout.Grow(1), H: layout.Grow(1)}, Child: content}, s.problems.scroll))
	return layout.Col{NodeBase: layout.NodeBase{ID: idProblemsPane, W: layout.Fixed(s.treeWidth(frameW)), H: layout.Grow(1), Box: s.paneBox()}, Children: []layout.Node{
		header,
		filters,
		hrule(g),
		view,
	}}
}

// problemRowNode is a file's row (its icon, name and folder, its counts)
// or a problem's (its severity's mark, the message, who said it, and
// where).
func (s *State) problemRowNode(row problemRow, index, cols int, focused, g bool) layout.Node {
	r := kit.ListRow{ID: problemsRowPrefix + strconv.Itoa(index), Selected: row.key == s.problems.sel, Active: focused, Plain: true}
	if row.file {
		name := baseName(row.path)
		r.Disclosure = kit.DisclosureOpen
		if s.problems.folded[row.path] {
			r.Disclosure = kit.DisclosureClosed
		}
		n := 0
		for _, c := range row.counts {
			n += c
		}
		r.KeepEnd, r.Tooltip = kit.NameEnd(name), row.path+": "+countsText(row.counts)
		r.Trailing = []layout.Node{kit.Badge{Text: strconv.Itoa(n), Tone: severityTone(row.counts)}.Layout()}
		if g {
			r.Icon, r.IconColor = fileIcon(row.path), s.fileIconColor(row.path)
		}
		return fileRowFit(r, row.path, func(dir string) []layout.Run {
			runs := []layout.Run{{Text: name, Style: body}}
			if dir != "" {
				runs = append(runs, layout.Run{Text: "  " + dir, Style: subtle})
			}
			return runs
		})
	}
	return s.problemLine(row, r, cols)
}

// problemMessageLines is how many lines a problem's message wraps to at
// most in the list; the tooltip has the rest.
const problemMessageLines = 3

// problemBrief is a problem's message in about room characters: from its
// start, and where what is wrong is said at its end (a compiler's last line,
// or what follows its last colon), that end too. What is left out is "…".
func problemBrief(message string, room int) string {
	var lines []string
	for line := range strings.Lines(message) {
		if words := strings.Join(strings.Fields(line), " "); words != "" {
			lines = append(lines, words)
		}
	}
	whole := strings.Join(lines, " ")
	if utf8.RuneCountInString(whole) <= room {
		return whole
	}
	first, last := lines[0], ""
	if n := len(lines); n > 1 {
		last = lines[n-1]
	} else if at := lastClause(first); at > 0 {
		first, last = strings.TrimRight(first[:at], " "), strings.TrimLeft(first[at:], " ")
	}
	left := room - utf8.RuneCountInString(last)
	if last == "" || left < room/3 { // an end as long as that is no summary of it
		return cutWords(whole, room)
	}
	if utf8.RuneCountInString(first) <= left {
		return first + " … " + last
	}
	return cutWords(first, left) + " " + last
}

// lastClause is where in line what follows its last colon begins (0: it has
// none): "cannot use x as T value: missing method Close". A colon in quotes
// is of the code quoted.
func lastClause(line string) int {
	at, quotes := 0, 0
	for i := range len(line) {
		switch line[i] {
		case '\'', '"', '`':
			if i == 0 || i+1 == len(line) || !wordByteAt(line, i-1) || !wordByteAt(line, i+1) { // no apostrophe
				quotes++
			}
		case ':':
			if quotes%2 == 0 && strings.HasPrefix(line[i:], ": ") {
				at = i + 1
			}
		}
	}
	return at
}

func wordByteAt(s string, i int) bool { return s[i] >= 0x80 || buffer.WordRune(rune(s[i])) }

// cutWords is the start of s, at most n characters with the "…" that says so,
// cut between words where one is near.
func cutWords(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	cut := string(runes[:max(n-1, 0)])
	if at := strings.LastIndexByte(cut, ' '); at > len(cut)*2/3 {
		cut = cut[:at]
	}
	return cut + "…"
}

// problemLine is a problem's row: its severity's mark, the message wrapped
// to problemMessageLines with its line:column at the first line's end, and
// who said it (source and code) quietly under it. kit.ListRow is one line
// tall, so the row is laid out here as a ListRow lays out (its inset,
// selection and hover), each text line at a row's height.
func (s *State) problemLine(row problemRow, r kit.ListRow, cols int) layout.Node {
	p := row.problem
	sev := severities[severityAt(p.severity)]
	// Wrapping leaves some of each line empty; the place stands beside it.
	message := problemBrief(p.message, max(problemMessageLines*(cols-problemRowInset)*9/10, 24))
	by := strings.TrimSpace(p.source + " " + p.code)
	tip := p.message
	if by != "" {
		tip += "\n" + by
	}
	// Half a row's room above and below the text, as a one-line row's
	// centring gives it; none in a terminal, where a line is a row.
	half := func() layout.Node { return layout.Col{NodeBase: layout.NodeBase{H: layout.Points(4).Cells(0)}} }
	first := layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Children: []layout.Node{
		layout.Scroll{NodeBase: layout.NodeBase{W: layout.Grow(1)}, MaxH: layout.Fixed(problemMessageLines),
			Child: layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: message, Wrap: true}},
		layout.Label{Text: s.problemPlace(p), Style: layout.TextStyle{Role: layout.TextMeta}},
	}}
	text := []layout.Node{half(), first}
	if by != "" {
		text = append(text, layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: by, Style: layout.TextStyle{Role: layout.TextMeta}, Truncate: true})
	}
	text = append(text, half())
	box := layout.Box{Round: true, Interactive: true}
	switch {
	case r.Selected && r.Active:
		box.Selected = true
	case r.Selected:
		box.Fill = layout.FillSelectionInactive
	}
	return layout.Row{
		NodeBase: layout.NodeBase{ID: r.ID, W: layout.Grow(1), Gap: 1, PadLeft: 1 + problemIndent, PadRight: 1, Box: box, Tooltip: tip},
		Children: []layout.Node{
			layout.Col{Children: []layout.Node{half(), kit.Icon(sev.icon, sev.color)}}, // the mark on the first line
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: text},
		},
	}
}

// problemIndent is a problem row's step in from its file's row (in a
// kit.ListRow's Indent steps): its mark under the file's chevron, so the
// message has the room.
const problemIndent = 1

// problemRowInset is what of the pane's columns a problem's message does not
// have: the row's insets, its mark and its place.
const problemRowInset = 14

// problemPlace is where p is, as line:column from 1 (characters of an open
// file's line; UTF-16 units of one on disk).
func (s *State) problemPlace(p problem) string {
	col := p.from
	if f, ok := s.files[p.path]; ok && !p.utf16 && f.ready() && p.line < f.doc.Lines() {
		line := f.doc.Line(p.line)
		col = utf8.RuneCountInString(line[:min(p.from, len(line))])
	}
	return strconv.Itoa(p.line+1) + ":" + strconv.Itoa(col+1)
}

// severityCountNodes is counts (severityCounts) as each severity's mark
// and number, those it has: the problems indicator's and a file row's.
func severityCountNodes(counts []int) []layout.Node {
	var out []layout.Node
	for i, n := range counts {
		if n == 0 {
			continue
		}
		row := severities[i]
		out = append(out, layout.Row{Align: layout.AlignCenter, Children: []layout.Node{
			kit.Icon(row.icon, row.color),
			layout.Label{Text: strconv.Itoa(n), Style: layout.TextStyle{Role: layout.TextMeta, Color: row.color}},
		}})
	}
	return out
}

// problemRowIndex is the row of rows with key (-1: none).
func problemRowIndex(rows []problemRow, key string) int {
	return slices.IndexFunc(rows, func(r problemRow) bool { return r.key == key })
}

// selectProblemRow selects row i of rows and keeps it in view.
func (s *State) selectProblemRow(rows []problemRow, i int, fx flatte.Effects[State]) {
	if i < 0 || i >= len(rows) {
		return
	}
	s.problems.sel = rows[i].key
	s.problems.reveal = true // again once the row is drawn and measured
	s.problems.scroll.at = s.problemLines(rows).reveal(s.problems.scroll.at, i, s.line <= 0)
	s.askProblemFixes(rows[i], fx)
}

// openProblem shows a problem's place in its file (a file row: its
// first); the keyboard goes to the editor when focus says so.
func (s *State) openProblem(row problemRow, focus bool, fx flatte.Effects[State]) {
	p := row.problem
	if row.file {
		ps := s.projectProblems()[row.path]
		if len(ps) == 0 {
			return
		}
		p = ps[0]
	}
	s.openAt(place{path: p.path, line: p.line + 1, col: p.from + 1, utf16: p.utf16, onDisk: p.utf16}, fx)
	if focus {
		s.focus.Select(int(PaneEditor))
	} else {
		s.focus.Select(int(PaneProblems))
	}
}

// problemsKey handles a key while the Problems window has focus: the
// arrows (or j/k) move, ←/→ fold and open a file, Enter goes to the
// problem, Escape returns to the editor.
func (s *State) problemsKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	if k.Key == flatte.KeyEscape {
		s.focusEditor()
		return true
	}
	rows := s.problemRows()
	if len(rows) == 0 {
		return false
	}
	i := max(problemRowIndex(rows, s.problems.sel), 0)
	row := rows[i]
	switch {
	case k.Key == flatte.KeyUp || isRune(k, 'k'):
		i--
	case k.Key == flatte.KeyDown || isRune(k, 'j'):
		i++
	case k.Key == flatte.KeyPageUp:
		i = s.problemLines(rows).pageFrom(i, len(rows), -1)
	case k.Key == flatte.KeyPageDown:
		i = s.problemLines(rows).pageFrom(i, len(rows), 1)
	case k.Key == flatte.KeyHome:
		i = 0
	case k.Key == flatte.KeyEnd:
		i = len(rows) - 1
	case k.Key == flatte.KeyEnter:
		s.openProblem(row, true, fx)
		return true
	case k.Key == flatte.KeyLeft || isRune(k, 'h'):
		if !row.file {
			for i > 0 && !rows[i].file {
				i--
			}
		} else {
			s.foldProblems(row.path, true)
		}
	case k.Key == flatte.KeyRight || isRune(k, 'l'):
		if row.file {
			s.foldProblems(row.path, false)
		}
	default:
		return false
	}
	rows = s.problemRows()
	s.selectProblemRow(rows, min(max(i, 0), len(rows)-1), fx)
	return true
}

// foldProblems folds a file's problems shut (or opens them).
func (s *State) foldProblems(path string, shut bool) {
	if !shut {
		delete(s.problems.folded, path)
		return
	}
	if s.problems.folded == nil {
		s.problems.folded = map[string]bool{}
	}
	s.problems.folded[path] = true
}

// problemsClick handles a press in the Problems window: a filter flips, a
// file row folds or opens, a problem row goes to the problem (the
// keyboard stays in the list).
func (s *State) problemsClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Action != flatte.MousePress || m.Button != flatte.MouseLeft && m.Button != flatte.MouseRight {
		return false
	}
	target := m.Target
	if n, ok := rowOf(target, problemsSevPrefix); ok && n < len(severities) {
		if m.Button == flatte.MouseLeft {
			if s.problems.hide == nil {
				s.problems.hide = map[int]bool{}
			}
			s.problems.hide[n] = !s.problems.hide[n]
		}
		return true
	}
	if target == idProblemsLint {
		if m.Button == flatte.MouseLeft {
			s.runLinters(fx)
		}
		return true
	}
	if target == idProblemsCurrent {
		if m.Button == flatte.MouseLeft {
			s.problems.currentOnly = !s.problems.currentOnly
		}
		return true
	}
	if i, ok := listRowOf(target, problemsRowPrefix); ok {
		rows := s.problemRows()
		if i >= len(rows) {
			return true
		}
		s.focus.Select(int(PaneProblems))
		s.selectProblemRow(rows, i, fx)
		if m.Button != flatte.MouseLeft {
			return true // a host without menus of its own
		}
		if rows[i].file {
			s.foldProblems(rows[i].path, !s.problems.folded[rows[i].path])
			return true
		}
		s.openProblem(rows[i], false, fx)
		return true
	}
	if target == idProblemsPane || target == idProblemsView || target == idProblemsContent {
		s.focus.Select(int(PaneProblems))
		return true
	}
	return false
}

// mouseProblemsScroll scrolls the list under the wheel.
func (s *State) mouseProblemsScroll(m flatte.MouseEvent) bool {
	return s.glideList(&s.problems.scroll, m, idProblemsView, idProblemsContent, problemsRowPrefix, idProblemsPane)
}

// measureProblems records the list's height and a row's from the last
// layout, for the rows in view (adoptLayout).
func (s *State) measureProblems() {
	if !s.toolOn(toolProblems) {
		return
	}
	p := &s.problems
	rows := s.problemRows()
	old, oldKeys := p.lines, p.keys
	view, _ := s.glideLines(idProblemsView, idProblemsContent)
	width := s.rects[idProblemsView].W
	if p.heightsAt != width {
		p.heights, p.heightsAt = map[string]float64{}, width // rewrapped: measure again
	}
	// The rows drawn give their own heights; the others are estimated
	// until they are.
	shown := make(map[string]bool, len(rows))
	for i, row := range rows {
		shown[row.key] = true
		if h, ok := s.rowLines(problemsRowPrefix + strconv.Itoa(i)); ok && i < len(oldKeys) && oldKeys[i] == row.key {
			p.heights[row.key] = h
		}
	}
	maps.DeleteFunc(p.heights, func(key string, _ float64) bool { return !shown[key] }) // rows gone or filtered out
	keys := make([]string, len(rows))
	for i, row := range rows {
		keys[i] = row.key
	}
	p.lines.view = view
	lines := s.problemLines(rows)
	// What showed at the view's top stays there as estimates turn into
	// measures above it.
	at := p.scroll.at
	if len(oldKeys) > 0 && old.varied() {
		top := old.rowAt(len(oldKeys), at)
		rowTop, _ := old.rowSpan(top)
		if j := slices.Index(keys, oldKeys[top]); j >= 0 {
			newTop, _ := lines.rowSpan(j)
			at = newTop + at - rowTop
		}
	}
	p.lines, p.keys = lines, keys
	p.scroll.at = clampScrollOffset(at, p.lines.total(len(rows))-view)
	if p.reveal {
		if i := problemRowIndex(rows, p.sel); i >= 0 {
			p.scroll.at = p.lines.reveal(p.scroll.at, i, s.line <= 0)
			_, measured := p.heights[p.sel]
			p.reveal = !measured // until its own height is known
		} else {
			p.reveal = false
		}
	}
}

// problemLines is the list's rows placed by their heights: as drawn at
// the list's width, else estimated (estimateProblemRow).
func (s *State) problemLines(rows []problemRow) listLines {
	p := &s.problems
	heights := make([]float64, len(rows))
	for i, row := range rows {
		if h, ok := p.heights[row.key]; ok {
			heights[i] = h
		} else {
			heights[i] = s.estimateProblemRow(row, p.heightsAt)
		}
	}
	return listLines{view: p.lines.view, row: 1, sized: sizeRows(heights)}
}

// rowLines is the height in lines of the row laid out as id, when it was.
func (s *State) rowLines(id string) (float64, bool) {
	if r, ok := s.pointRects[id]; ok && s.line > 0 {
		return r.H / s.line, true
	}
	r, ok := s.rects[id]
	return float64(r.H), ok && r.H > 0
}

// estimateProblemRow is a row's height in lines before it is drawn: a
// file's one row; a problem's message wrapped to the view's width (cols
// columns, about a column a character), at most problemMessageLines, and
// its source's line.
func (s *State) estimateProblemRow(row problemRow, cols int) float64 {
	pad := 0.0
	if s.line > 0 {
		pad = 8 / s.line // the half row above and below the text
	}
	if row.file {
		if s.line > 0 {
			return 24 / s.line // a row's height
		}
		return 1
	}
	room := max(cols-14, 8) // less the inset, the mark and the place
	n := (utf8.RuneCountInString(row.problem.message) + room - 1) / room
	lines := float64(min(max(n, 1), problemMessageLines))
	if strings.TrimSpace(row.problem.source+row.problem.code) != "" {
		lines++
	}
	return lines + pad
}

// problemFixes is the quick fixes the server offers for the selected
// problem of an open file, asked when it is selected, for its context menu.
type problemFixes struct {
	key     string // the problem's
	version uint64 // its file's text when asked
	writes  uint64 // hub.writes then
	actions []lsp.CodeAction
	svc     *languageService
}

// askProblemFixes asks the server serving row's file for the quick fixes
// of its problem, off the loop; a file row, or a file no tab has, has none.
func (s *State) askProblemFixes(row problemRow, fx flatte.Effects[State]) {
	f := s.files[row.path]
	var svc *languageService
	if !row.file && !row.problem.utf16 && f.ready() {
		svc = s.servingService(f)
	}
	if svc == nil {
		s.problems.fixes = problemFixes{}
		return
	}
	version := f.doc.Version()
	if s.problems.fixes.key == row.key && s.problems.fixes.version == version && s.problems.fixes.writes == s.shared().writes {
		return // asked already
	}
	s.problems.fixes = problemFixes{key: row.key, version: version, writes: s.shared().writes}
	s.syncLanguageText(svc, f)
	d, text := row.problem.diagnostic, f.doc.Text()
	item := d.src
	item.Range = lsp.Range{Start: lsp.TextPosition(text, buffer.Pos{Line: d.line, Col: d.from}), End: lsp.TextPosition(text, buffer.Pos{Line: d.line, Col: d.to})}
	query := lsp.CodeActionQuery{URI: s.fileURI(f.path), Version: f.lspVersion, Range: item.Range, Diagnostics: []lsp.Diagnostic{item}}
	key, service := row.key, svc.service
	flatte.Latest(fx, "problems.fixes", func(ctx context.Context) ([]lsp.CodeAction, error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		return service.CodeActions(ctx, query)
	}, func(s *State, actions []lsp.CodeAction, err error) {
		if s.problems.fixes.key != key || s.problems.fixes.version != version || err != nil {
			return
		}
		s.problems.fixes.actions = slices.DeleteFunc(actions, func(a lsp.CodeAction) bool { return a.Source() })
		s.problems.fixes.svc = svc
	})
}

// maxProblemFixes bounds the fixes a problem's menu lists.
const maxProblemFixes = 8

// problemsMenu is the menu over a row of the Problems window: go to the
// problem, its quick fixes (as asked when it was selected, else the
// editor's list at it), copy its message.
func (s *State) problemsMenu(target string) []flatte.MenuItem {
	rows := s.problemRows()
	i, ok := listRowOf(target, problemsRowPrefix)
	if !ok || i >= len(rows) {
		return []flatte.MenuItem{s.moveSideItem("problems")}
	}
	row := rows[i]
	if row.file {
		return append(s.fileMenu(row.path), menuSep, s.sendMenu(sendFromProblem+row.key), menuSep, s.moveSideItem("problems"))
	}
	items := []flatte.MenuItem{action(actProblemOpen, row.key, "Go to Problem"), s.sendMenu(sendFromProblem + row.key)}
	fixes := s.problems.fixes
	if f := s.files[row.path]; fixes.key == row.key && f.ready() && fixes.version == f.doc.Version() && len(fixes.actions) > 0 {
		items = append(items, menuSep)
		for j, a := range fixes.actions[:min(len(fixes.actions), maxProblemFixes)] {
			items = append(items, action(actProblemFix, strconv.Itoa(j), a.Title))
		}
	} else if f.ready() && !row.problem.utf16 && s.servingService(f) != nil {
		items = append(items, action(actProblemFixes, row.key, "Show Quick Fixes…"))
	}
	return append(items, menuSep, action(actProblemCopy, row.problem.message, "Copy Message"), menuSep, s.moveSideItem("problems"))
}

// Context menu actions of the Problems window.
const (
	actProblemOpen  = "problem.open"  // arg: the row's key
	actProblemFixes = "problem.fixes" // arg: the row's key
	actProblemFix   = "problem.fix"   // arg: the fix's index in problemsState.fixes
	actProblemCopy  = "problem.copy"  // arg: the message
)

// problemAction runs a Problems context menu action.
func (s *State) problemAction(act, arg string, fx flatte.Effects[State]) {
	switch act {
	case actProblemCopy:
		fx.SetClipboard(arg)
	case actProblemOpen, actProblemFixes:
		rows := s.problemRows()
		i := problemRowIndex(rows, arg)
		if i < 0 {
			return
		}
		s.openProblem(rows[i], true, fx)
		if act == actProblemFixes {
			s.askQuickFixes(fx)
		}
	case actProblemFix:
		j, err := strconv.Atoi(arg)
		fixes := s.problems.fixes
		f := s.problemFile(fixes.key)
		if err != nil || j < 0 || j >= len(fixes.actions) || !f.ready() || f.doc.Version() != fixes.version || fixes.svc == nil {
			s.notice = "The file changed: ask for its fixes again"
			return
		}
		s.resolveAndApply(fixes.svc, fixes.actions[j], editBase{file: f, version: fixes.version, writes: fixes.writes}, fx)
	}
}

// problemFile is the open file of the problem row key names.
func (s *State) problemFile(key string) *openFile {
	rows := s.problemRows()
	if i := problemRowIndex(rows, key); i >= 0 {
		return s.files[rows[i].path]
	}
	return nil
}

// origin is what the Problems window keeps a server's findings under
// (its pulled ones under origin + "/pull").
func (svc *languageService) origin() string { return "lsp:" + svc.key.root + ":" + svc.key.lang }

// forget drops everything origin found, and what was found under it
// (origin + "/…").
func (p *problemsState) forget(origin string) {
	for path, byOrigin := range p.elsewhere {
		for o := range byOrigin {
			if o == origin || strings.HasPrefix(o, origin+"/") {
				p.found(path, o, nil)
			}
		}
	}
}

// toggleProblems shows the Problems window with the keyboard in it, or
// closes it.
func (s *State) toggleProblems(fx flatte.Effects[State]) {
	s.flipTool(toolProblems)
	if !s.toolOn(toolProblems) {
		s.leaveHidden()
		return
	}
	s.focus.Select(int(PaneProblems))
	s.pullWorkspaceProblems(fx)
}

// problemsBadge is the Problems button's count: every problem, in the
// strongest one's color ("" when there are none).
func (s *State) problemsBadge() (string, layout.TextColor) {
	counts := s.problemsTotal()
	n := 0
	for _, c := range counts {
		n += c
	}
	if n == 0 {
		return "", layout.ColorDefault
	}
	for i, c := range counts {
		if c > 0 {
			return compactCount(n), severities[i].color
		}
	}
	return "", layout.ColorDefault
}

// compactCount is n as a badge has room for it: 999 at most, then "1k+".
func compactCount(n int) string {
	if n > 999 {
		return "1k+"
	}
	return strconv.Itoa(n)
}

// severityTone is the badge tone of the strongest severity counts has.
func severityTone(counts []int) kit.Tone {
	for i, c := range counts {
		if c > 0 {
			return severities[i].tone
		}
	}
	return kit.ToneNeutral
}
