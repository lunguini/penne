package app

import (
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/workspace"
)

// Breadcrumbs: a slim bar over (or under) the code with the file's folders
// and name, then the definitions around the caret (a type, its method). A
// segment opens a list of its siblings to jump to: the folder's other
// entries, or the other definitions at its level.

const (
	idCrumbBar     = "crumb.bar"
	crumbSep       = "crumb.sep"  // + the separator's index
	idCrumbMore    = "crumb.more" // the "…" for segments that do not fit
	crumbPrefix    = "crumb:"     // + the segment's index
	idCrumbMenu    = "crumb.menu" // the sibling list
	crumbListID    = "crumb.row"
	crumbRowPrefix = crumbListID + ":" // + the row's index
	crumbMenuRows  = 12                // rows the list shows before it scrolls
)

type crumbKind int

const (
	crumbFolder crumbKind = iota
	crumbFile
	crumbSymbol
)

// crumb is one segment of the bar.
type crumb struct {
	kind  crumbKind
	label string
	path  string // a folder's or file's path as the tree names it
	// symbol is a definition's index in the file's scopes; -1 for a
	// receiver type the file does not define (its name only).
	symbol int
	listed bool // it has siblings to list
}

// crumbRow is one row of the sibling list.
type crumbRow struct {
	label   string
	meta    string
	path    string // a path row's target
	dir     bool
	glyph   string // a definition's kind mark; the row is a definition when set
	line    int    // a definition row's place, 0-based; col in bytes
	col     int
	current bool // the segment the list hangs from
}

// crumbMenu is the open sibling list: the bar's pane and segment, its rows,
// the selection and the first row shown.
type crumbMenu struct {
	open  bool
	pane  int
	index int // the segment it hangs from
	rows  []crumbRow
	list  flatui.List
}

// crumbsAt reports where the bar sits: above the code, or below it.
func (s *State) crumbsAt() (above, below bool) {
	switch s.settings.cfg.Editor.Breadcrumbs {
	case config.BreadcrumbsOff:
		return false, false
	case config.BreadcrumbsBottom:
		return false, true
	}
	return true, false
}

// crumbs are the bar's segments: the file's path, then the definitions
// around the caret.
func (v paneView) crumbs() []crumb {
	s, f := v.state, v.file
	out := s.pathCrumbs(f.path)
	if f.light() || !f.structure.loaded {
		return out
	}
	x := f.structure.scopes
	var chain []int
	for _, i := range x.at(f.doc.Cursor().Line, false) {
		if k := x.syms[i].Kind; scopeKind(k) || k == symbols.KindField || k == symbols.KindInterfaceMethod {
			chain = append(chain, i)
		}
	}
	if len(chain) > 0 {
		if recv := x.receiver(chain[0]); recv != "" { // a method of a type declared elsewhere
			c := crumb{kind: crumbSymbol, label: recv, symbol: -1}
			for i, sym := range x.syms {
				if x.parent[i] < 0 && sym.Name == recv && symbols.TypeKind(sym.Kind) {
					c.symbol, c.listed = i, true
					break
				}
			}
			out = append(out, c)
		}
	}
	for _, i := range chain {
		out = append(out, crumb{kind: crumbSymbol, label: x.syms[i].Name, symbol: i, listed: true})
	}
	return out
}

// pathCrumbs are path's folders and file name. A file in the workspace's
// own tree or an added folder lists its siblings from the scan; a file
// from elsewhere shows where it is, unlisted.
func (s *State) pathCrumbs(path string) []crumb {
	if path == "" {
		return nil
	}
	var out []crumb
	dir, top := parentPath(path), ""
	switch folder := s.folderOf(path); {
	case folder != nil:
		out = append(out, crumb{kind: crumbFolder, label: folder.name, path: folder.path})
		top, dir = folder.path, strings.TrimPrefix(strings.TrimPrefix(dir, folder.path), "/")
		if path == folder.path {
			return out
		}
	case strings.HasPrefix(path, "/"):
		for _, part := range strings.Split(strings.TrimPrefix(s.trail(path), "/"), "/") {
			if part != "" {
				out = append(out, crumb{kind: crumbFolder, label: part})
			}
		}
		return append(out, crumb{kind: crumbFile, label: baseName(path), path: path})
	}
	at := top
	for _, part := range strings.Split(dir, "/") {
		if part == "" {
			continue
		}
		if at != "" {
			at += "/"
		}
		at += part
		out = append(out, crumb{kind: crumbFolder, label: part, path: at, listed: true})
	}
	return append(out, crumb{kind: crumbFile, label: baseName(path), path: path, listed: true})
}

// entriesIn lists directory dir as the tree names it, from the scan: the
// entries the Files tree shows (Hide patterns applied). ok is false for a
// folder the scan has not read.
func (s *State) entriesIn(dir string) (entries []workspace.Entry, ok bool) {
	var e *workspace.Entry
	switch folder := s.folderOf(dir); {
	case folder != nil && dir == folder.path:
		e = &folder.entries
	case folder != nil:
		e = findEntry(&folder.entries, dir)
	case strings.HasPrefix(dir, "/"):
		return nil, false
	default:
		e = findEntry(&s.entries, dir)
	}
	if e == nil || e.Pending {
		return nil, false
	}
	for _, c := range e.Children {
		if !s.hiddenEntry(c) {
			entries = append(entries, c)
		}
	}
	return entries, true
}

// crumbBar is the bar's node, nil when the file has no segments. Segments
// that do not fit give way from the left: the full path, then fewer
// folders after a "…", down to the last segment (layout.Fit measures each
// in the host's font).
func (v paneView) crumbBar(g bool) layout.Node {
	cs := v.crumbs()
	if len(cs) == 0 {
		return nil
	}
	s := v.state
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	sep := func(i int) layout.Node {
		return layout.Icon{NodeBase: layout.NodeBase{ID: v.id(crumbSep + strconv.Itoa(i))}, Name: layout.IconChevronRight, Text: "›", Style: subtle}
	}
	open := s.crumbs.open && s.crumbs.pane == v.index
	row := func(from int) layout.Node {
		kids := []layout.Node{}
		if from > 0 {
			kids = append(kids, layout.Label{NodeBase: layout.NodeBase{ID: v.id(idCrumbMore), PadLeft: 1, PadRight: 1}, Text: "…", Style: subtle}, sep(from-1))
		}
		for i := from; i < len(cs); i++ {
			kids = append(kids, v.crumbNode(cs[i], i, i == len(cs)-1, open && s.crumbs.index == i))
			if i < len(cs)-1 {
				kids = append(kids, sep(i))
			}
		}
		return layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(1)}, Align: layout.AlignCenter, Children: kids}
	}
	node := row(len(cs) - 1)
	for from := len(cs) - 2; from >= 0; from-- {
		node = layout.Fit{Preferred: row(from), Fallback: node}
	}
	return layout.Row{NodeBase: layout.NodeBase{ID: v.id(idCrumbBar), W: layout.Grow(1), H: h, PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{node}}
}

// crumbNode is segment i: clickable when it has siblings to list.
func (v paneView) crumbNode(c crumb, i int, last, open bool) layout.Node {
	label := c.label
	if c.kind == crumbSymbol && c.symbol >= 0 { // the kind's mark, as the Outline writes it
		label = symbolKindGlyph(v.file.structure.scopes.syms[c.symbol].Kind) + " " + c.label
	}
	style := layout.TextStyle{Color: layout.ColorSecondary}
	if last {
		style = layout.TextStyle{}
	}
	nb := layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1, NoPadding: true}
	if c.listed {
		nb.ID, nb.Box = v.id(crumbPrefix+strconv.Itoa(i)), layout.Box{Round: true, Interactive: true, Selected: open}
	}
	return layout.Row{NodeBase: nb, Align: layout.AlignCenter, Children: []layout.Node{layout.Label{Text: label, Style: style, Truncate: true}}}
}

// crumbAt is the bar's segment i for pane's file.
func (s *State) crumbAt(pane, i int) (crumb, bool) {
	cs := s.paneView(pane).crumbs()
	if i < 0 || i >= len(cs) {
		return crumb{}, false
	}
	return cs[i], true
}

// openCrumbs lists the siblings of segment i of pane's bar.
func (s *State) openCrumbs(pane, i int) {
	c, ok := s.crumbAt(pane, i)
	if !ok || !c.listed {
		return
	}
	v := s.paneView(pane)
	m := crumbMenu{open: true, pane: pane, index: i}
	switch c.kind {
	case crumbSymbol:
		x := v.file.structure.scopes
		for _, j := range x.siblings(c.symbol) {
			sym := x.syms[j]
			m.rows = append(m.rows, crumbRow{label: sym.Name, meta: quickSymbolKind(sym.Kind), glyph: symbolKindGlyph(sym.Kind), line: sym.Line, col: sym.Col, current: j == c.symbol})
		}
	default:
		entries, ok := s.entriesIn(parentPath(c.path))
		if !ok {
			return
		}
		for _, e := range entries {
			m.rows = append(m.rows, crumbRow{label: e.Name, path: e.Path, dir: e.Dir, current: e.Path == c.path})
		}
	}
	if len(m.rows) == 0 {
		return
	}
	m.list.SetCount(len(m.rows))
	m.list.SetHeight(crumbMenuRows)
	for j, row := range m.rows {
		if row.current {
			m.list.Select(j)
		}
	}
	m.list.Scroll(max(m.list.Cursor()-crumbMenuRows/2, 0) - m.list.Offset())
	s.closeOverlay()
	s.crumbs = m
}

func (s *State) closeCrumbs() { s.crumbs = crumbMenu{} }

// crumbClick handles a press on a segment of the bar (the active pane's:
// a press in another pane has made it active first).
func (s *State) crumbClick(m flatte.MouseEvent) bool {
	rest, ok := strings.CutPrefix(m.Target, crumbPrefix)
	if !ok || m.Button != flatte.MouseLeft || m.Action != flatte.MousePress {
		return false
	}
	if i, err := strconv.Atoi(rest); err == nil {
		s.openCrumbs(s.pane, i)
		s.focus.Select(int(PaneEditor))
	}
	return true
}

// chooseCrumb goes to the list's row i: a file opens, a folder is shown in
// the Files tree, a definition is jumped to.
func (s *State) chooseCrumb(i int, fx flatte.Effects[State]) {
	m := s.crumbs
	if i < 0 || i >= len(m.rows) {
		return
	}
	row := m.rows[i]
	s.closeCrumbs()
	s.focus.Select(int(PaneEditor))
	switch {
	case row.glyph != "":
		s.openAt(place{path: s.paneView(m.pane).file.path, line: row.line + 1, col: row.col + 1}, fx)
	case row.dir:
		s.reveal(row.path)
	default:
		s.openAt(place{path: row.path}, fx)
	}
}

func (s *State) crumbsKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	m := &s.crumbs
	if k.Key == flatte.KeyEnter && k.Mod == 0 {
		s.chooseCrumb(m.list.Cursor(), fx)
		return
	}
	m.list.Label = func(i int) string { return m.rows[i].label }
	if m.list.Handle(crumbListID, k) {
		return
	}
	s.closeCrumbs() // Escape, or a key the list has no use for
}

func (s *State) crumbsMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	menu := &s.crumbs
	if isWheel(m.Button) {
		m.Target = crumbListID // the open popover owns the wheel
		if !m.HasPrecise {
			m.Scroll = wheelBy(m)
		}
	}
	if menu.list.Handle(crumbListID, m) {
		if m.Action == flatte.MousePress && m.Button == flatte.MouseLeft && strings.HasPrefix(m.Target, crumbRowPrefix) && m.Target != crumbListID+":bar" {
			s.chooseCrumb(menu.list.Cursor(), fx)
		}
		return
	}
	if m.Action != flatte.MousePress || m.Button != flatte.MouseLeft {
		return
	}
	if m.Target != idCrumbMenu && m.Target != crumbListID {
		s.closeCrumbs()
	}
}

// crumbsView is the sibling list: rows under the segment it hangs from.
func (s *State) crumbsView(frameW int) layout.Node {
	m := &s.crumbs
	var rows []kit.ListRow
	for i := m.list.Offset(); i < min(m.list.Offset()+m.list.Height(), len(m.rows)); i++ {
		row := m.rows[i]
		r := kit.ListRow{ID: crumbRowPrefix + strconv.Itoa(i), Title: row.label, Meta: row.meta, Selected: i == m.list.Cursor(), Active: true, Plain: true, Strong: row.current}
		switch {
		case row.glyph != "":
			r.Glyph, r.Code = row.glyph, true
		case row.dir:
			r.Icon = layout.IconFolder
		default:
			r.Icon, r.KeepEnd = fileIcon(row.path), kit.NameEnd(row.label)
		}
		rows = append(rows, r)
	}
	popover := kit.Popover{ID: idCrumbMenu, Anchor: s.paneLayoutID(m.pane, crumbPrefix+strconv.Itoa(m.index)), Width: popoverWidth(frameW, 40, 24), Rows: rows}
	if m.list.Count() > m.list.Height() {
		items := make([]layout.Node, 0, len(rows))
		for _, row := range rows {
			row.Menu = true
			items = append(items, row.Layout())
		}
		popover.Rows = nil
		popover.List = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{
			layout.Col{NodeBase: layout.NodeBase{ID: crumbListID, W: layout.Grow(1)}, Children: items},
			m.list.Bar(crumbListID),
		}}
	}
	return popover.Layout()
}
