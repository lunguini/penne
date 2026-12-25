package app

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/symbols"
)

const (
	idOutlinePane    = "outline"
	idOutlineFilter  = "outline.filter"
	idOutlineView    = "outline.view"
	idOutlineContent = "outline.content"
	outlineRowPrefix = "outline.row:"
)

// outlineState is the Outline pane: its filter, the row picked (the
// caret's while the pane is not focused), the types folded shut, and a memo
// of the rows the current file's symbols make.
type outlineState struct {
	filter        flatui.TextField
	filterFocused bool
	filtered      string // the filter the row picked is the first match of
	selected      string
	caret         string // the row last marked for the caret
	collapsed     map[string]bool
	collapses     int // counts changes to collapsed, for the memo
	scroll        glide
	memo          *outlineMemo
	// lines is the pane's height and a row's, as the last LayoutEvent laid
	// them out (measureLists): the view draws the rows in view by them,
	// as the tree does by its height.
	lines listLines
}

// outlineMemo is the rows built for one set of symbols, filter and
// collapsed types: the pane reads them on every frame and keystroke.
type outlineMemo struct {
	symbols   []symbols.Symbol
	filter    string
	collapses int
	rows      []outlineRow
}

type outlineRow struct {
	key      string
	symbol   symbols.Symbol
	depth    int
	children bool
	open     bool
}

func outlineSymbolKey(sym symbols.Symbol) string {
	return fmt.Sprintf("%s:%d:%d:%s", sym.Kind, sym.Line, sym.Col, sym.Name)
}

// outlineRows are the current file's symbols as the pane's rows, built
// once for each parse, filter and collapse (Handle's: it keeps the memo;
// the view reads shownOutlineRows).
func (s *State) outlineRows() []outlineRow {
	f := s.currentFile()
	if !f.ready() || !f.structure.loaded {
		return nil
	}
	o, syms := &s.outline, f.structure.symbols
	if m := o.memo; m != nil && sameSymbols(m.symbols, syms) && m.filter == o.filter.Value && m.collapses == o.collapses {
		return m.rows
	}
	o.memo = &outlineMemo{symbols: syms, filter: o.filter.Value, collapses: o.collapses, rows: buildOutlineRows(f.structure.scopes, o.filter.Value, o.collapsed)}
	return o.memo.rows
}

// shownOutlineRows is outlineRows for the view, which writes nothing: the
// memo Handle built, or rows built for this frame alone when it is stale.
func (s *State) shownOutlineRows() []outlineRow {
	f := s.currentFile()
	if !f.ready() || !f.structure.loaded {
		return nil
	}
	o, syms := &s.outline, f.structure.symbols
	if m := o.memo; m != nil && sameSymbols(m.symbols, syms) && m.filter == o.filter.Value && m.collapses == o.collapses {
		return m.rows
	}
	return buildOutlineRows(f.structure.scopes, o.filter.Value, o.collapsed)
}

// measureLists records the height of each long list and of a row in it, in
// lines, from the layout just adopted (points: a window's).
func (s *State) measureLists(points map[string]layout.PointRect) {
	if _, shown := s.rects[idOutlineView]; shown { // else its rows, all the file's, are not made
		outline := s.shownOutlineRows()
		s.measureList(&s.outline.lines, points, idOutlineView, len(outline), s.outline.scroll, func(i int) string { return outlineRowPrefix + outline[i].key })
	}
	shown := s.search.shown()
	s.measureList(&s.search.lines, points, idSearchView, len(shown), s.search.scroll, func(i int) string { return searchRowPrefix + strconv.Itoa(shown[i]) })
	c := &s.commit
	s.measureList(&c.lines, points, idCommitView, len(c.rows), c.scroll, func(i int) string { return commitRowPrefix + strconv.Itoa(i) })
	s.measureGitLog(points)
}

func sameSymbols(a, b []symbols.Symbol) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// setCollapsed opens or shuts type key's children.
func (o *outlineState) setCollapsed(key string, shut bool) {
	if o.collapsed[key] == shut {
		return
	}
	if o.collapsed == nil {
		o.collapsed = map[string]bool{}
	}
	if shut {
		o.collapsed[key] = true
	} else {
		delete(o.collapsed, key)
	}
	o.collapses++
}

// syncOutline keeps the shown Outline on the current file's symbols, the
// caret's row marked and in view.
func (s *State) syncOutline(fx flatte.Effects[State]) {
	if !s.toolOn(toolOutline) || !s.visible(PaneOutline) {
		return
	}
	f := s.currentFile()
	if !f.ready() {
		return
	}
	if !f.structure.loaded {
		s.structureNow(f.openFile, fx) // the pane shows nothing until a parse lands
	} else {
		s.ensureStructure(f.openFile, fx)
	}
	if f.structure.loaded {
		s.pickOutlineMatch() // and the memo the view reads
		s.revealOutlineCaret()
	}
}

// currentOutlineSymbol is the innermost definition around the caret, from
// the latest parse.
func (s *State) currentOutlineSymbol() (symbols.Symbol, bool) {
	f := s.currentFile()
	if !f.ready() || !f.structure.loaded {
		return symbols.Symbol{}, false
	}
	line := f.doc.Cursor().Line
	best, found := symbols.Symbol{}, false
	for _, sym := range f.structure.symbols { // in source order: a nested one comes after its parent
		if sym.Line > line {
			break
		}
		if line <= sym.EndLine {
			best, found = sym, true
		}
	}
	return best, found
}

// revealOutlineCaret marks the row of the definition around the caret (its
// type's row while the type is shut) and scrolls it into view, when the
// caret has moved to another definition. While the pane has focus, its
// own pick stays.
func (s *State) revealOutlineCaret() {
	sym, ok := s.currentOutlineSymbol()
	if !ok {
		return
	}
	rows := s.outlineRows()
	index := outlineRowIndex(rows, outlineSymbolKey(sym))
	if index < 0 && sym.Container != "" {
		if parent, found := s.outlineTypeKey(sym.Container); found {
			index = outlineRowIndex(rows, parent)
		}
	}
	if index < 0 || s.focused() == PaneOutline || s.outline.caret == rows[index].key {
		return // the filter hides it, the pane is browsed, or it is marked
	}
	s.outline.selected, s.outline.caret = rows[index].key, rows[index].key
	s.revealOutlineRow(index)
}

// pickOutlineMatch picks the filter's first match when the filter has
// changed: the first row that has its text, not the type it is shown under.
// Cleared, the pick stays where it was.
func (s *State) pickOutlineMatch() {
	o, rows := &s.outline, s.outlineRows()
	if o.filter.Value == o.filtered {
		return
	}
	o.filtered = o.filter.Value
	query := outlineQuery(o.filtered)
	index := slices.IndexFunc(rows, func(r outlineRow) bool { return query != "" && outlineMatch(r.symbol, query) })
	if index < 0 {
		index = outlineRowIndex(rows, o.selected)
	}
	if index >= 0 {
		o.selected = rows[index].key
		s.revealOutlineRow(index)
	}
}

// outlineQuery is the filter's text as names are matched with it.
func outlineQuery(filter string) string { return strings.ToLower(strings.TrimSpace(filter)) }

func outlineMatch(sym symbols.Symbol, query string) bool {
	return strings.Contains(strings.ToLower(sym.Name), query)
}

func (s *State) outlineTypeKey(name string) (string, bool) {
	for _, row := range s.outlineRows() {
		if row.children && row.symbol.Name == name {
			return row.key, true
		}
	}
	return "", false
}

func outlineRowIndex(rows []outlineRow, key string) int {
	for i, row := range rows {
		if row.key == key {
			return i
		}
	}
	return -1
}

func (s *State) revealOutlineRow(index int) {
	rows := s.outlineRows()
	if index < 0 || index >= len(rows) {
		return
	}
	s.outline.scroll.at = s.outline.lines.reveal(s.outline.scroll.at, index, s.line <= 0)
}

// outlinePane is the Outline side pane: the current file's definitions as
// a tree under a filter field, the caret's row marked.
func (s *State) outlinePane(frameW int, g bool) layout.Node {
	focused := s.focused() == PaneOutline
	filter := s.outline.filter.Layout(idOutlineFilter, focused && s.outline.filterFocused)
	filter.Placeholder, filter.W = "Filter symbols", layout.Grow(1)
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	var rows []layout.Node
	f := s.currentFile()
	switch {
	case !f.ready():
		rows = []layout.Node{inset(emptyState("No outline", "Open a source file to see its definitions here.", true))}
	case !f.structure.loaded:
		rows = []layout.Node{inset(note("Reading symbols…"))}
	case len(f.structure.symbols) == 0:
		rows = []layout.Node{inset(emptyState("No symbols", "This file has no definitions to list.", true))}
	default:
		outline := s.shownOutlineRows()
		if len(outline) == 0 {
			rows = []layout.Node{inset(note("No matching symbols."))}
		}
		first, end, per := s.outline.lines.window(len(outline), s.outline.scroll.at)
		rows = append(rows, s.listSpacer(first, per))
		for _, row := range outline[first:end] {
			rows = append(rows, outlineRowNode(row, row.key == s.outline.selected, focused, g))
		}
		rows = append(rows, s.listSpacer(len(outline)-end, per))
	}
	content := layout.Col{NodeBase: layout.NodeBase{ID: idOutlineContent, W: layout.Grow(1)}, Children: rows}
	view := inPane(s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idOutlineView, W: layout.Grow(1), H: layout.Grow(1)}, Child: content}, s.outline.scroll))
	field := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PanePadding: true}, Children: []layout.Node{
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: h, PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{filter}},
	}}
	return layout.Col{NodeBase: layout.NodeBase{ID: idOutlinePane, W: layout.Fixed(s.sessionsWidth(frameW)), H: layout.Grow(1), Box: s.paneBox()}, Children: []layout.Node{
		sectionTitle("Outline", focused),
		field,
		hrule(g),
		view,
	}}
}

// listLines is a long scrolled list's height and a row's, in lines, as
// Handle recorded them from the last LayoutEvent (measureList): a view
// draws the rows in view by them (window), never reading the last frame.
// A list whose rows differ in height also has each row's (sized; see
// listheights.go), and its methods there place, page and reveal by them.
type listLines struct {
	view, row float64
	sized     rowHeights
}

// measureList records in l the height of the list laid out as viewID, its
// n rows scrolled to at, and a row's: called from adoptLayout. A row's
// height is that of the rows drawn (rowID names them), never the content's
// over n: a short list's content fills the view, and a long one's is mostly
// spacers sized by the last height recorded. With no row drawn, or the list
// not laid out, what was recorded stays.
func (s *State) measureList(l *listLines, points map[string]layout.PointRect, viewID string, n int, at glide, rowID func(int) string) {
	span := func(id string) (top, bottom float64, ok bool) {
		if r, ok := points[id]; ok && s.line > 0 {
			return r.Y / s.line, (r.Y + r.H) / s.line, true
		}
		r, ok := s.rects[id]
		return float64(r.Y), float64(r.Y + r.H), ok
	}
	top, bottom, ok := span(viewID)
	if !ok {
		return
	}
	first, end, _ := l.window(n, at.at) // the rows this frame drew
	l.view = bottom - top
	for ; first < end; first++ {
		if top, _, ok = span(rowID(first)); ok {
			break
		}
	}
	for ; end > first; end-- {
		if _, bottom, ok = span(rowID(end - 1)); ok && bottom > top {
			l.row = (bottom - top) / float64(end-first)
			return
		}
	}
}

// window is the rows of n worth drawing at scroll, first to end: those
// in view, and per, a row's height in lines. Layout walks and paints every
// node of a scrolled list, which a thousand rows make too slow for a
// keystroke, so the rows out of view are spacers of their height
// (listSpacer).
func (l listLines) window(n int, scroll float64) (first, end int, per float64) {
	per = max(l.row, 1)
	if l.view <= 0 {
		return 0, min(n, maxRenderedLines), per
	}
	scroll = min(scroll, max(float64(n)*per-l.view, 0)) // the list may have got shorter
	page := int(math.Ceil(l.view / per))
	top := int(scroll / per)
	return min(top, n), min(top+page+1, n), per
}

// page is how many rows a page key moves: the rows in view less one, so
// the row picked stays on screen. A window's rows are taller than a line.
func (l listLines) page() int {
	return max(int(l.view/max(l.row, 1))-1, 1)
}

// listSpacer holds the room of n rows per lines tall, or nothing.
func (s *State) listSpacer(n int, per float64) layout.Node {
	h := layout.Fixed(n)
	if s.line > 0 { // a window: rows are taller than a line
		h = layout.Points(int(math.Round(float64(n) * per * s.line)))
	}
	return layout.Col{NodeBase: layout.NodeBase{H: h}}
}

// inset steps a note inside a pane's body in line with its title, as a
// row's own inset does.
func inset(n layout.Node) layout.Node {
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1}, Children: []layout.Node{n}}
}

// outlineRowNode is a definition's row: its kind's mark and its name. Only
// a type says its kind in a word too, as one mark stands for structs,
// interfaces and the rest; the tooltip has every kind's word.
func outlineRowNode(row outlineRow, selected, focused, g bool) layout.Node {
	sym := row.symbol
	mark, kind := symbolKindGlyph(sym.Kind), quickSymbolKind(sym.Kind)
	r := kit.ListRow{
		ID: outlineRowPrefix + row.key, Title: sym.Name, Glyph: mark,
		Indent: row.depth * 2, Tooltip: kind + " " + sym.Name,
		Selected: selected, Active: focused, Plain: true,
		Disclosure: kit.DisclosureLeaf,
	}
	if !g { // a terminal's icon column is wider than a mark needs
		r.Title, r.Glyph = mark+" "+sym.Name, ""
	}
	if symbols.TypeKind(sym.Kind) {
		r.Meta = kind
	}
	if row.children {
		r.Disclosure = kit.DisclosureClosed
		if row.open {
			r.Disclosure = kit.DisclosureOpen
		}
	}
	return r.Layout()
}

// outlineKey handles a key while the Outline has focus: arrows move and
// open or shut a type, Enter jumps, Escape returns to the editor. Typing a
// name narrows the rows to it, its first match picked; there ↑, ↓ and the
// pages still move the pick, Enter jumps to it, and Escape clears the
// filter. It reports whether it used the key.
func (s *State) outlineKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	o := &s.outline
	if o.filterFocused {
		switch k.Key {
		case flatte.KeyTab:
			o.filterFocused = false
			return false // Tab moves focus as anywhere else
		case flatte.KeyEscape:
			s.clearOutlineFilter()
			return true
		case flatte.KeyEnter, flatte.KeyUp, flatte.KeyDown, flatte.KeyPageUp, flatte.KeyPageDown:
		default:
			return s.inputEvent(k, fx)
		}
	} else if printableTreeQuery(k) && k.Rune != ' ' {
		o.filterFocused = true
		if k.Rune == '/' { // to the filter, as it is
			return true
		}
		o.filter.SelectAll() // a new name
		return s.inputEvent(k, fx)
	}
	if k.Key == flatte.KeyEscape {
		s.focusEditor()
		return true
	}
	rows := s.outlineRows()
	if len(rows) == 0 {
		return o.filterFocused
	}
	index := max(outlineRowIndex(rows, o.selected), 0)
	row := rows[index]
	switch k.Key {
	case flatte.KeyEnter:
		if o.filterFocused {
			s.clearOutlineFilter()
		}
		s.jumpOutlineRow(row)
		return true
	case flatte.KeyLeft:
		switch {
		case row.children && row.open:
			o.setCollapsed(row.key, true)
		case row.depth > 0:
			for index > 0 && rows[index].depth >= row.depth { // up to what it is under
				index--
			}
		}
	case flatte.KeyRight:
		if row.children && !row.open {
			o.setCollapsed(row.key, false)
		}
	default:
		var list flatui.List
		list.SetCount(len(rows))
		list.SetHeight(s.outline.lines.page())
		list.Select(index)
		if !list.Handle(idOutlineView, k) {
			return false
		}
		index = list.Cursor()
	}
	rows = s.outlineRows() // a type opened or shut
	index = min(max(index, 0), len(rows)-1)
	o.selected = rows[index].key
	s.revealOutlineRow(index)
	return true
}

// clearOutlineFilter lists every row again, the keyboard on them.
func (s *State) clearOutlineFilter() {
	s.cancelFieldPaste(&s.outline.filter)
	s.outline.filter, s.outline.filterFocused = flatui.TextField{}, false
}

func (s *State) jumpOutlineRow(row outlineRow) {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	s.focus.Select(int(PaneEditor))
	f.doc.SetCursor(buffer.Pos{Line: row.symbol.Line, Col: row.symbol.Col}, false)
	s.ensureVisible()
}

func (s *State) outlineClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Button != flatte.MouseLeft {
		return false
	}
	if m.Target == idOutlineFilter {
		s.focus.Select(int(PaneOutline))
		s.outline.filterFocused = true
		s.inputEvent(m, fx)
		return true
	}
	if strings.HasPrefix(m.Target, outlineRowPrefix) {
		key := strings.TrimPrefix(m.Target, outlineRowPrefix)
		rows := s.outlineRows()
		if index := outlineRowIndex(rows, key); index >= 0 {
			s.outline.selected = key
			s.jumpOutlineRow(rows[index])
		}
		return true
	}
	if m.Target == idOutlinePane || m.Target == idOutlineView || m.Target == idOutlineContent {
		s.focus.Select(int(PaneOutline))
		s.outline.filterFocused = false
		return true
	}
	return false
}

func (s *State) mouseOutlineScroll(m flatte.MouseEvent) bool {
	return s.glideList(&s.outline.scroll, m, idOutlineView, idOutlineContent, outlineRowPrefix, idOutlinePane)
}

// buildOutlineRows are the rows of the parse's symbols, nested as its scopes
// say (structureCache.scopes, found once per parse): a type with its fields
// and methods under it, and a function with what is defined in it, those
// whose names have query in them with what they are under.
func buildOutlineRows(scopes scopeIndex, query string, collapsed map[string]bool) []outlineRow {
	all := scopes.syms
	query = outlineQuery(query)
	groups := make(map[string]*outlineGroup)
	inner := map[string][]symbols.Symbol{} // by the function's row
	var roots []outlineRow
	for _, sym := range all {
		if !symbols.TypeKind(sym.Kind) {
			continue
		}
		key := outlineSymbolKey(sym)
		groups[sym.Name] = &outlineGroup{symbol: sym, key: key}
	}
	for i, sym := range all {
		if in := scopes.parent[i]; in >= 0 && sym.Container == all[in].Name && !symbols.TypeKind(all[in].Kind) && !symbols.TypeKind(sym.Kind) && (sym.Member || outlineTopLevelKind(sym.Kind)) {
			key := outlineSymbolKey(all[in])
			inner[key] = append(inner[key], sym)
			continue
		}
		if sym.Container != "" && groups[sym.Container] == nil && sym.Kind == symbols.KindMethod {
			// Methods of a type declared in another file gather under its
			// name, at the first one.
			recv := symbols.Symbol{Name: sym.Container, Kind: symbols.KindType, Line: sym.Line, Col: sym.Col, EndLine: sym.EndLine}
			groups[sym.Container] = &outlineGroup{symbol: recv, key: "recv:" + sym.Container}
		}
		if sym.Container != "" {
			if group := groups[sym.Container]; group != nil {
				group.children = append(group.children, sym)
				continue
			}
		}
		if sym.Container == "" || outlineTopLevelKind(sym.Kind) {
			if symbols.TypeKind(sym.Kind) {
				continue
			}
			roots = append(roots, outlineRow{key: outlineSymbolKey(sym), symbol: sym})
		}
	}
	for _, group := range groups {
		sort.SliceStable(group.children, func(i, j int) bool { return symbolBefore(group.children[i], group.children[j]) })
		inner[group.key] = append(group.children, inner[group.key]...)
		roots = append(roots, outlineRow{key: group.key, symbol: group.symbol})
	}
	sort.SliceStable(roots, func(i, j int) bool { return symbolBefore(roots[i].symbol, roots[j].symbol) })
	var rows []outlineRow
	var add func(row outlineRow, all bool) bool // all: what it is under matches
	add = func(row outlineRow, all bool) bool {
		all = all || outlineMatch(row.symbol, query)
		match := all
		children := inner[row.key]
		row.children = len(children) > 0
		row.open = row.children && !collapsed[row.key]
		at := len(rows)
		rows = append(rows, row)
		if row.open || query != "" {
			for _, child := range children {
				if add(outlineRow{key: outlineSymbolKey(child), symbol: child, depth: row.depth + 1}, all) {
					match = true
				}
			}
		}
		if !match {
			rows = rows[:at]
		}
		return match
	}
	for _, root := range roots {
		add(root, query == "")
	}
	return rows
}

type outlineGroup struct {
	symbol   symbols.Symbol
	key      string
	children []symbols.Symbol
}

func symbolBefore(a, b symbols.Symbol) bool {
	if a.Line != b.Line {
		return a.Line < b.Line
	}
	if a.Col != b.Col {
		return a.Col < b.Col
	}
	return a.Name < b.Name
}

func outlineTopLevelKind(kind string) bool {
	switch kind {
	case symbols.KindFunction, symbols.KindConstructor, symbols.KindConstant, symbols.KindVariable:
		return true
	}
	return symbols.TypeKind(kind)
}
