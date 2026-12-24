package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// maxMatches caps how many matches a search lists (and highlights).
const maxMatches = 10_000

// Layout IDs of the find bar's parts.
const (
	idFindQuery   = "find.query"
	idFindReplace = "find.replace"
	idFindCase    = "find.case"
	idFindRegex   = "find.regex"
	idFindWord    = "find.word"
	idFindPrev    = "find.prev"
	idFindNext    = "find.next"
	idReplaceOne  = "find.replace1"
	idReplaceAll  = "find.replaceAll"
	idFindClose   = "find.close"
)

// findBar is a find bar's own state, the editor's and a terminal's: its
// fields, toggles and which control has focus.
type findBar struct {
	open, replacing bool   // shown; replace row shown
	focused         bool   // keys go to the bar rather than the code
	at              string // the focused control's ID (idFindQuery when "")
	query, repl     flatui.TextField
	opts            editor.SearchOptions
}

// findState is the editor's find bar and the matches for the current
// file's text, recomputed when any of them change.
type findState struct {
	findBar

	matches   []editor.Match
	truncated bool
	err       error // an invalid regex
	current   int   // index of the selected match; -1 none

	// key is what matches were computed for; a change recomputes them.
	key      findKey
	searcher *editor.Searcher // compiled for key's query and options

	// edit is the last text edit since the matches were computed, and
	// edits how many there were: exactly one lets syncFind re-search only
	// the edited lines (any other count searches in full).
	edit  editor.Edit
	edits int

	// searching: a full search of a long file is running off the loop for
	// key; jumpWhenDone selects the first match when it lands.
	searching    bool
	jumpWhenDone bool
}

// noteEdit records an edit to the current file's text.
func (f *findState) noteEdit(e editor.Edit) { f.edit, f.edits = e, f.edits+1 }

type findKey struct {
	path    string
	version uint64
	query   string
	opts    editor.SearchOptions
}

// findShown reports the find bar on screen: open, over a file (a page,
// Settings or a diff, has no text to search; the bar comes back with the
// file).
func (s *State) findShown() bool { return s.find.open && s.currentFile().ready() }

// openFind shows the bar with focus in the query (seeded from a one-line
// selection), all of it selected so typing replaces it.
func (s *State) openFind(replacing bool, fx flatte.Effects[State]) {
	f := &s.find
	if q := s.currentFile().doc.SeedQuery(); q != "" {
		s.cancelFieldPaste(&f.query)
		f.query = flatui.TextField{}
		f.query.InsertText(q)
	}
	f.open, f.focused, f.at = true, true, idFindQuery
	f.replacing = f.replacing || replacing
	f.query.SelectAll()
	f.key = findKey{} // recompute
	s.requestFind(true, fx)
}

func (s *State) closeFind() {
	s.cancelFieldPaste(&s.find.query, &s.find.repl)
	s.find.open, s.find.focused = false, false
}

// requestFind brings the matches up to date like syncFind, except that a
// full search of a long file runs off the loop (status "Searching…") and
// lands later. Interactive paths (typing the query, toggles, edits) use it;
// actions that need the matches now (step, replace) use syncFind.
func (s *State) requestFind(jump bool, fx flatte.Effects[State]) {
	f := &s.find
	file := s.currentFile()
	if !f.open || !file.ready() {
		return
	}
	k := s.findKeyNow()
	if k == f.key && f.searching {
		f.jumpWhenDone = f.jumpWhenDone || jump
		return // the running search is for exactly this
	}
	if k == f.key && !jump || f.canUpdate(k, jump) || file.doc.Lines() <= s.deps.asyncFindLines {
		s.syncFind(jump)
		return
	}
	searcher, err := editor.NewSearcher(f.query.Value, f.opts)
	f.key, f.edits = k, 0
	f.searcher, f.err, f.matches, f.truncated, f.current = searcher, err, nil, false, -1
	if err != nil || f.query.Value == "" {
		f.searching = false
		return
	}
	f.searching, f.jumpWhenDone = true, jump
	text := file.doc.Text()
	flatte.Latest(fx, "find.search",
		func(context.Context) (found, error) {
			ms, truncated := searcher.FindAll(text, maxMatches)
			return found{ms, truncated}, nil
		},
		func(s *State, r found, _ error) {
			f := &s.find
			if !f.searching || f.key != k || s.findKeyNow() != k {
				return // superseded, or already searched synchronously
			}
			f.searching, f.matches, f.truncated = false, r.ms, r.truncated
			s.placeCurrent(f.jumpWhenDone)
		})
}

type found struct {
	ms        []editor.Match
	truncated bool
}

func (s *State) findKeyNow() findKey {
	return findKey{s.currentFile().path, s.currentFile().doc.Version(), s.find.query.Value, s.find.opts}
}

// canUpdate reports whether k differs from the searched key only by one
// edit, which Update re-searches in place: a keystroke then costs the same
// in a 100k-line file as in a small one.
func (f *findState) canUpdate(k findKey, jump bool) bool {
	return !jump && !f.searching && f.searcher != nil && f.err == nil && f.edits == 1 &&
		k.path == f.key.path && k.query == f.key.query && k.opts == f.key.opts
}

// syncFind recomputes matches now when the query, options, file, or text
// changed. jump selects the first match at or after the cursor (an
// incremental search); otherwise the current match is kept by position.
func (s *State) syncFind(jump bool) {
	f := &s.find
	file := s.currentFile()
	if !f.open || !file.ready() {
		return
	}
	k := s.findKeyNow()
	if k == f.key && !jump && !f.searching {
		return
	}
	incremental := f.canUpdate(k, jump)
	f.key, f.edits, f.searching = k, 0, false
	if incremental {
		f.matches, f.truncated = f.searcher.Update(f.matches, f.truncated, file.doc.Text(), f.edit, maxMatches)
	} else {
		searcher, err := editor.NewSearcher(f.query.Value, f.opts)
		f.searcher, f.err, f.matches, f.truncated = searcher, err, nil, false
		if err != nil {
			f.current = -1
			return
		}
		f.matches, f.truncated = searcher.FindAll(file.doc.Text(), maxMatches)
	}
	s.placeCurrent(jump)
}

// placeCurrent picks the current match from the selection and, for a jump,
// selects it.
func (s *State) placeCurrent(jump bool) {
	f, file := &s.find, s.currentFile()
	from, _, _ := file.doc.Selection()
	if !jump {
		from = file.doc.Anchor()
		if a, c := file.doc.Anchor(), file.doc.Cursor(); c.Less(a) {
			from = c
		}
	}
	f.current = editor.At(f.matches, from)
	if jump {
		s.selectMatch()
	}
}

// selectMatch selects the current match in the editor and scrolls to it.
func (s *State) selectMatch() {
	f := &s.find
	if f.current < 0 || f.current >= len(f.matches) {
		return
	}
	m := f.matches[f.current]
	s.currentFile().doc.Select(m.From, m.To)
	s.ensureVisible()
}

// stepMatch moves to the next (+1) or previous (-1) match, wrapping.
func (s *State) stepMatch(dir int) {
	f := &s.find
	if !s.currentFile().ready() {
		return
	}
	if !f.open {
		s.openFind(false, flatte.Effects[State]{})
	}
	s.syncFind(false)
	n := len(f.matches)
	if n == 0 {
		return
	}
	// From the cursor, so moving it between steps is respected.
	c := s.currentFile().doc.Cursor()
	switch {
	case dir > 0:
		f.current = editor.At(f.matches, c)
		if f.current >= 0 && f.matches[f.current].From == s.selectionStart() && s.hasSelection() {
			f.current = (f.current + 1) % n
		}
	default:
		f.current = n - 1
		start := s.selectionStart()
		for i := n - 1; i >= 0; i-- {
			if f.matches[i].From.Less(start) {
				f.current = i
				break
			}
		}
	}
	s.selectMatch()
}

func (s *State) selectionStart() buffer.Pos {
	from, _, _ := s.currentFile().doc.Selection()
	return from
}

func (s *State) hasSelection() bool {
	_, _, ok := s.currentFile().doc.Selection()
	return ok
}

// replaceOne replaces the current match (when it is what is selected) and
// moves to the next one.
func (s *State) replaceOne(fx flatte.Effects[State]) {
	f := &s.find
	s.syncFind(false)
	if f.current < 0 || f.current >= len(f.matches) {
		return
	}
	m := f.matches[f.current]
	from, to, _ := s.currentFile().doc.Selection()
	if from != m.From || to != m.To {
		s.selectMatch() // first press selects; the next replaces
		return
	}
	searcher, err := editor.NewSearcher(f.query.Value, f.opts)
	if err != nil {
		return
	}
	text := searcher.Replacement(s.currentFile().doc.Text(), m, f.repl.Value)
	s.afterEdit(s.currentFile().doc.Insert(text), fx)
	s.syncFind(false)
	s.stepMatch(1)
}

// replaceAll replaces every match as one undo step.
func (s *State) replaceAll(fx flatte.Effects[State]) {
	f := &s.find
	s.syncFind(false)
	if len(f.matches) == 0 {
		return
	}
	searcher, err := editor.NewSearcher(f.query.Value, f.opts)
	if err != nil {
		return
	}
	reps := make([]string, len(f.matches))
	for i, m := range f.matches {
		reps[i] = searcher.Replacement(s.currentFile().doc.Text(), m, f.repl.Value)
	}
	n := len(f.matches)
	s.afterEdit(s.currentFile().doc.ReplaceRanges(f.matches, reps, false), fx)
	s.notice = fmt.Sprintf("Replaced %d", n)
	s.syncFind(false)
}

// findKey handles a key while the bar has focus; it reports whether it used
// the key (unused keys fall through to the app's global bindings).
func (s *State) findKeyEvent(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	f := &s.find
	at := f.focusedControl()
	onButton := at != idFindQuery && at != idFindReplace
	switch {
	case k.Key == flatte.KeyEscape:
		s.closeFind()
	case k.Key == flatte.KeyTab && k.Mod.Contains(flatte.ModShift):
		f.stepControl(-1)
	case k.Key == flatte.KeyTab:
		f.stepControl(1)
	case onButton && (k.Key == flatte.KeyEnter || k.Key == flatte.KeyCharacter && k.Rune == ' ' && k.Mod == 0):
		s.pressFindControl(at, fx)
	case onButton && (k.Key == flatte.KeyLeft || k.Key == flatte.KeyRight):
		f.stepControl(map[bool]int{true: -1, false: 1}[k.Key == flatte.KeyLeft])
	case k.Key == flatte.KeyEnter && at == idFindReplace && primary(k):
		s.replaceAll(fx)
	case k.Key == flatte.KeyEnter && at == idFindReplace:
		s.replaceOne(fx)
	case k.Key == flatte.KeyEnter && k.Mod.Contains(flatte.ModShift):
		s.stepMatch(-1)
	case k.Key == flatte.KeyEnter:
		s.stepMatch(1)
	case optionToggle(k, 'c'):
		f.opts.Case = !f.opts.Case
		s.requestFind(true, fx)
	case optionToggle(k, 'r'):
		f.opts.Regex = !f.opts.Regex
		s.requestFind(true, fx)
	case optionToggle(k, 'w'):
		f.opts.Word = !f.opts.Word
		s.requestFind(true, fx)
	case onButton:
		// A button takes no typing: only shortcuts (⌘G and the like) pass
		// on, so a key never lands in the code behind the bar.
		return !k.Mod.Contains(flatte.ModSuper) && !k.Mod.Contains(flatte.ModCtrl)
	case s.inputEvent(k, fx):
	default:
		return false
	}
	return true
}

// findControls is the bar's focus order: Tab walks it, wrapping around.
func (f *findBar) findControls() []string {
	c := []string{idFindQuery, idFindCase, idFindRegex, idFindWord, idFindPrev, idFindNext, idFindClose}
	if f.replacing {
		c = append(c, idFindReplace, idReplaceOne, idReplaceAll)
	}
	return c
}

// focusedControl is the control keys go to (the query when none is set or
// the set one is gone, as the replace row hidden).
func (f *findBar) focusedControl() string {
	for _, id := range f.findControls() {
		if id == f.at {
			return id
		}
	}
	return idFindQuery
}

// stepControl moves the bar's focus d controls along, wrapping.
func (f *findBar) stepControl(d int) {
	c := f.findControls()
	i := 0
	for j, id := range c {
		if id == f.focusedControl() {
			i = j
		}
	}
	f.at = c[(i+d+len(c))%len(c)]
	switch f.at { // a field takes focus with its text selected, as in a browser
	case idFindQuery:
		f.query.SelectAll()
	case idFindReplace:
		f.repl.SelectAll()
	}
}

// optionToggle is ⌥⌘<r>: the find bar's option toggles (⌥ alone types a
// character on macOS).
func optionToggle(k flatte.KeyEvent, r rune) bool {
	return k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModAlt) && k.Mod.Contains(flatte.ModSuper) &&
		(k.Rune == r || k.Rune == r-'a'+'A')
}

// findMouse handles a press on the bar; it reports whether the press was
// the bar's.
func (s *State) findMouse(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if !s.findShown() {
		return false
	}
	switch m.Target {
	case idFindQuery:
		s.focusInput(idFindQuery, fx)
		s.inputEvent(m, fx)
	case idFindReplace:
		s.focusInput(idFindReplace, fx)
		s.inputEvent(m, fx)
	case idFindCase, idFindRegex, idFindWord, idFindPrev, idFindNext, idReplaceOne, idReplaceAll, idFindClose:
		s.pressFindControl(m.Target, fx)
	default:
		return false
	}
	return true
}

// pressFindControl does what the bar's button id does (clicked, or Enter
// or Space while it has focus).
func (s *State) pressFindControl(id string, fx flatte.Effects[State]) {
	f := &s.find
	switch id {
	case idFindCase:
		f.opts.Case = !f.opts.Case
		s.requestFind(true, fx)
	case idFindRegex:
		f.opts.Regex = !f.opts.Regex
		s.requestFind(true, fx)
	case idFindWord:
		f.opts.Word = !f.opts.Word
		s.requestFind(true, fx)
	case idFindPrev:
		s.stepMatch(-1)
	case idFindNext:
		s.stepMatch(1)
	case idReplaceOne:
		s.replaceOne(fx)
	case idReplaceAll:
		s.replaceAll(fx)
	case idFindClose:
		s.closeFind()
	}
}

// findStatus is the bar's count: "3 of 12", "No results", or the regex
// error.
func (s *State) findStatus() string {
	f := &s.find
	cur := -1
	if f.current >= 0 && f.current < len(f.matches) {
		from, to, _ := s.currentFile().doc.Selection()
		if m := f.matches[f.current]; m.From == from && m.To == to {
			cur = f.current
		}
	}
	return findCount(f.query.Value, f.err, f.searching, len(f.matches), f.truncated, cur)
}

// findCount is a find bar's count of n matches (truncated: more not
// counted) with current one shown (-1: none): "3 of 12", "12 results",
// "No results", or what stands in for a count.
func findCount(query string, err error, searching bool, n int, truncated bool, current int) string {
	switch {
	case err != nil:
		return "Invalid pattern"
	case searching:
		return "Searching…"
	case query == "":
		return ""
	case n == 0:
		return "No results"
	}
	more := ""
	if truncated {
		more = "+"
	}
	if current < 0 {
		return fmt.Sprintf("%d%s %s", n, more, pluralWord(n, "result", "results"))
	}
	return fmt.Sprintf("%d of %d%s", current+1, n, more)
}

// findBarNode is the editor's bar's layout.
func (s *State) findBarNode(g bool) layout.Node {
	return s.findBarOf(&s.find.findBar, s.findStatus(), func(id string) string { return id }, g)
}

// findBarOf is a bar's layout: the query row, and the replace row when
// replacing; status is its count, and id gives each part's layout ID
// (from the editor bar's).
func (s *State) findBarOf(f *findBar, status string, id func(string) string, g bool) layout.Node {
	at := f.focusedControl()
	// Every control in a row is as tall as the field beside it (in a
	// window; a terminal's are one line anyway), and the one-glyph buttons
	// are squares, so the row reads as one strip of equal parts.
	ctlH, square := layout.Fixed(1), layout.Auto()
	if g {
		ctlH, square = layout.ControlSize(), layout.ControlSize()
	}
	// Buttons draw the focus look (a ring in a window, the label reversed
	// in a terminal) while Tab has put the bar's focus on them.
	toggle := func(base, text, tip string, on bool) layout.Node {
		return kit.ToggleButton{ID: id(base), Label: text, Tooltip: tip, On: on, Focused: f.focused && at == base}.Layout()
	}
	// A quiet button; with an icon, the icon in a window and the text in a
	// terminal (the recipe's icon button).
	button := func(base, text, tip string, icon layout.IconName, w layout.Size) layout.Node {
		return layout.Button{
			NodeBase: layout.NodeBase{ID: id(base), W: w, H: ctlH, Tooltip: tip, Box: layout.Box{Round: true, Interactive: true}},
			Icon:     icon, Label: text, Style: subtle, Plain: true, Focused: f.focused && at == base,
		}
	}
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	query := f.query.Layout(id(idFindQuery), f.focused && at == idFindQuery)
	query.Placeholder = "Find"
	query.W, query.H = layout.Grow(1), ctlH
	// The fields stack in one column and the buttons in another, so the
	// find and replace fields line up at the same width.
	line := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{H: h, Gap: 1}, Align: layout.AlignCenter, Children: kids}
	}
	fields := []layout.Node{line(query)}
	options := func(status layout.Node) layout.Node {
		return line(
			toggle(idFindCase, "Aa", "Match case", f.opts.Case),
			toggle(idFindRegex, ".*", "Regular expression", f.opts.Regex),
			toggle(idFindWord, "W", "Whole words", f.opts.Word),
			status,
			button(idFindPrev, "↑", s.tip("Previous match", mFindPrev), layout.IconArrowUp, square),
			button(idFindNext, "↓", s.tip("Next match", mFindNext), layout.IconArrowDown, square),
			button(idFindClose, "✕", "Close  Esc", layout.IconClose, square),
		)
	}
	buttons := []layout.Node{options(layout.Label{Text: status, Style: subtle, Reserve: findStatusRoom})}
	if f.replacing {
		repl := f.repl.Layout(id(idFindReplace), f.focused && at == idFindReplace)
		repl.Placeholder = "Replace"
		repl.W, repl.H = layout.Grow(1), ctlH
		fields = append(fields, line(repl))
		buttons = append(buttons, line(button(idReplaceOne, "Replace", "Replace this match", layout.IconNone, layout.Auto()), button(idReplaceAll, "All", "Replace all matches", layout.IconNone, layout.Auto())))
	}
	base := layout.NodeBase{PadLeft: 1, PadRight: 1, Gap: 1}
	side := layout.Row{NodeBase: base, Children: []layout.Node{
		layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: fields},
		layout.Col{Children: buttons}, // as wide as its buttons
	}}
	// In a narrow pane the buttons go under the fields.
	base.Gap = 0
	under := append(slices.Clone(fields), options(layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: status, Style: subtle, Truncate: true}))
	return layout.Fit{Preferred: side, Measure: layout.Row{NodeBase: side.NodeBase, Children: []layout.Node{fieldRoom(), layout.Col{Children: buttons}}},
		Fallback: layout.Col{NodeBase: base, Children: append(under, buttons[1:]...)}}
}

// fieldRoom is the least width a field keeps beside its controls.
func fieldRoom() layout.Node {
	return &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Points(120).Cells(6)}}
}

// findStatusRoom is the count's least width: room for "Invalid pattern"
// and a long count, so the field does not jump as the count changes, but
// takes the room the count does not need (a fixed width in cells is far
// wider than the text in a window).
var findStatusRoom = []layout.Run{{Text: "Invalid pattern", Style: subtle}, {Text: "8888 of 8888+", Style: subtle}}
