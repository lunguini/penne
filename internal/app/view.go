package app

import (
	"fmt"
	"github.com/lunguini/penne/internal/syntax"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/editor"
)

// Layout IDs. Panes and bodies are named so the host reports their geometry
// (LayoutEvent) and routes the pointer to them (MouseEvent.Target).
const (
	idTreePane     = "tree"
	idTreeBody     = "tree.body"
	idTreeRows     = "tree.rows" // a window's scrolled rows, under the pinned folders
	idEditorPane   = "editor"
	idEditorBody   = "editor.body"
	idEditorBar    = "editor.bar"
	idSessionsPane = "sessions"
	idAddFolder    = "tree.add"
	treeRowPrefix  = "tree:"
	// treeChevronPrefix is a project row's chevron, which alone folds it
	// on a single click.
	treeChevronPrefix = "tree.chevron:"
	treePinPrefix     = "tree.pin:" // a pinned (sticky) folder at the tree's top
)

// Pane widths in columns (terminal cells; columns of the UI font in a
// window).
const (
	treeMinW, treeMaxW         = 24, 36
	sessionsMinW, sessionsMaxW = 28, 40
	sessionsHideBelow          = 100 // narrower frames hide the sessions pane
)

// TitleBarPoints is the header's height in a window: the window's title
// bar strip (window.Options.TitleBarHeight), so all of it drags the window
// and the window buttons sit in its middle (macOS lays them out in a 40-point
// bar).
const TitleBarPoints = 40

// Window chrome, in points. The title bar is hidden (cmd/penne sets
// HideTitleBar), so the header row is the title bar and leaves the window
// buttons' corner clear.
const (
	titleBarH       = TitleBarPoints
	trafficLightsW  = 78
	separatorPoints = 1
	paneGapPoints   = 6 // between panes, where there is no border
	iconGapPoints   = 4
)

var (
	body    = layout.TextStyle{}
	subtle  = layout.TextStyle{Role: layout.TextSubtle}
	strong  = layout.TextStyle{Bold: true}
	caption = layout.TextStyle{Role: layout.TextSubtle, Size: 11, Bold: true}
)

// View renders the frame as a layout tree. It is pure: it reads state and
// never mutates it.
func View(s *State, ctx flatte.RenderContext) flatte.Frame {
	g, pal := ctx.Graphical, palette(ctx)
	var editorCol layout.Node = s.editorArea(g, pal)
	if s.terms.open {
		editorCol = layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{editorCol, hsplit(idSplitTerm, g), s.terminalPanel(g, ctx.Height, pal)}}
	}
	var cols []layout.Node
	if g {
		cols = append(cols, s.toolBar(true))
	}
	if side := s.sideColumn(true, ctx.Width, ctx.Height, g, pal); side != nil {
		cols = append(cols, side, vsplit(idSplitTree, g))
	}
	cols = append(cols, editorCol)
	if side := s.sideColumn(false, ctx.Width, ctx.Height, g, pal); side != nil {
		cols = append(cols, vsplit(idSplitSessions, g), side)
	}
	if g {
		if s.railTools(false) || s.railDrag.id != "" {
			cols = append(cols, s.toolBar(false))
		} else { // an empty right bar gives way, but for a button dragged there
			cols = append(cols, layout.Col{NodeBase: layout.NodeBase{W: layout.Points(paneGapPoints), H: layout.Grow(1)}})
		}
	}
	kids := []layout.Node{
		s.header(g),
		layout.Row{NodeBase: layout.NodeBase{H: layout.Grow(1)}, Children: cols},
		s.status(g),
	}
	switch s.activeOverlay() {
	case overlayQuick:
		kids = slices.Insert(kids, 1, pickerAnchor(idQuickAnchor, ctx.Width, g))
		kids = append(kids, s.quickPanel(ctx.Width, g, pal))
	case overlayLanguage:
		kids = slices.Insert(kids, 1, pickerAnchor(idLanguageAnchor, ctx.Width, g))
		kids = append(kids, s.languagePanel(ctx.Width, g, pal))
	case overlayBranches:
		kids = append(kids, s.branchPanel(ctx.Width, ctx.Height, g))
	case overlaySymbols:
		kids = append(kids, s.diffSymbolsPanel(ctx.Width, g, pal, s.shownDiff()))
	case overlayDiffOverflow:
		kids = append(kids, s.diffOverflowPanel(ctx.Width, g, s.shownDiff()))
	case overlayFont:
		kids = append(kids, s.fontPanel(ctx.Width, g))
	}
	root := layout.Col{Children: kids}
	pointer := flatte.PointerShapeDefault
	if s.terms.hover != nil {
		pointer = flatte.PointerShapeHand
	}
	return flatte.Frame{Root: root, Title: s.title(), Translucent: s.settings.cfg.Appearance.Translucent, Theme: s.settings.frameTheme(),
		Appearance: s.settings.frameAppearance(), CursorStyle: s.frameCursorStyle(), Pointer: pointer}
}

func (s *State) title() string {
	name := filepath.Base(s.project())
	if s.settingsShown() {
		return "Settings — " + name
	}
	if cl := s.shownChanges(); cl != nil {
		return s.tabName(s.file.path) + " — " + name
	}
	if key, ok := diffOf(s.file.path); ok {
		p, _ := splitDiffKey(key)
		return "Changes: " + tildePath(p) + " — " + name
	}
	if s.file.path != "" {
		dot := ""
		if s.file.ready() && s.file.doc.Dirty() {
			dot = "● "
		}
		return dot + tildePath(s.file.path) + " — " + name
	}
	return name + " — Penne"
}

// header is the title bar in a window (taller, clear of the window
// buttons) and a one-line bar in a terminal.
func (s *State) header(g bool) layout.Node {
	var info string
	switch {
	case s.scanning:
		info = "Scanning…"
	case s.scanErr != nil:
		info = "Scan failed"
	case s.truncated:
		info = fmt.Sprintf("%d+ files (not all shown)", s.fileCount)
	}
	base := layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}
	var lead []layout.Node
	if g {
		base = layout.NodeBase{H: layout.Points(titleBarH), PadRight: 1}
		sp := layout.NewSpacer()
		sp.W = layout.Points(trafficLightsW)
		lead = append(lead, sp)
	}
	// The branch is beside the project it is of.
	left := []layout.Node{layout.Label{NodeBase: layout.NodeBase{Tooltip: tildePath(s.project())}, Text: filepath.Base(s.project()), Style: strong, Truncate: true}}
	if s.branches.info.Top != "" {
		left = append(left, s.branchButton(g))
	}
	left = append(left, layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1}, Text: info, Style: subtle, Truncate: true})
	children := append(lead,
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Align: layout.AlignCenter, Children: left},
		s.goToFileButton(g),
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Align: layout.AlignCenter, Children: []layout.Node{
			layout.NewSpacer(), s.titleToolbar(g),
		}},
	)
	return layout.Row{NodeBase: base, Align: layout.AlignCenter, Children: children}
}

// status is the bottom bar: a notice and the cursor on the left; the
// file's language, line endings and encoding on the right (a terminal,
// which has no menus, keeps the key hints instead).
func (s *State) status(g bool) layout.Node {
	var left []layout.Run
	if s.notice != "" {
		left = append(left, layout.Run{Text: s.notice, Style: strong}, layout.Run{Text: "   ", Style: subtle})
	}
	if f := s.file; f.ready() {
		c := f.doc.Cursor()
		left = append(left, layout.Run{Text: fmt.Sprintf("Ln %d, Col %d", c.Line+1, editor.DisplayCol(f.doc.Line(c.Line), c.Col)+1), Style: subtle})
		switch {
		case f.saving:
			left = append(left, layout.Run{Text: "   Saving…", Style: subtle})
		case f.saveErr != nil:
			left = append(left, layout.Run{Text: "   Save failed: " + f.saveErr.Error(), Style: strong})
		}
	}
	right := "^P go to file   ^S save   M-d changes   Tab: switch pane"
	if f := s.file; !g && f.ready() {
		left = append(left, layout.Run{Text: "   " + syntax.DisplayName(f.lang), Style: subtle})
		if s.focused() != PaneTerminal {
			right = "^P go to file   ^S save   M-d changes   F6 language   Tab: switch pane"
		}
	}
	var rightNodes []layout.Node
	if g {
		right = ""
		if f := s.file; f.ready() {
			eol := "LF"
			if f.doc.Text().CRLF() {
				eol = "CRLF"
			}
			rightNodes = []layout.Node{
				layout.Button{NodeBase: layout.NodeBase{ID: idLanguageStatus, Tooltip: "Choose language"}, Label: syntax.DisplayName(f.lang) + " ▾", Plain: true, Style: subtle},
				layout.Label{Text: "   " + eol + "   UTF-8", Style: subtle},
			}
		}
	}
	// One line in a terminal; in a window the bar height every other bar
	// has, inset like the pane headers.
	nb := layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}
	if g {
		nb = layout.NodeBase{H: layout.BarSize(), PadLeft: 2, PadRight: 2}
	}
	children := []layout.Node{
		layout.Label{Runs: left, Truncate: true},
		layout.NewSpacer(),
	}
	if g {
		children = append(children, layout.Row{Align: layout.AlignCenter, Children: rightNodes})
	} else {
		children = append(children, layout.Label{Text: right, Style: subtle, Truncate: true})
	}
	return layout.Row{NodeBase: nb, Align: layout.AlignCenter, Children: children}
}

func (s *State) treePane(frameW int, g bool, p *theme.Palette) layout.Node {
	w := layout.Fixed(s.treeWidth(frameW))
	focused := s.focused() == PaneTree
	var rows []layout.Node
	switch {
	case s.scanning:
		rows = []layout.Node{note("Scanning…")}
	case s.scanErr != nil:
		rows = []layout.Node{note("Cannot read folder: " + s.scanErr.Error())}
	case len(s.tree.VisibleRows()) == 0:
		if s.treeEdit != nil && s.treeEdit.kind != treeRename {
			rows = []layout.Node{s.treeEditNode(0, g, focused)}
		} else {
			rows = []layout.Node{note("Empty folder")}
		}
	default:
		rows = s.treeRowNodes(g, focused, p)
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: idTreePane, W: w, Box: paneBox}, Children: []layout.Node{
		kit.PaneHeader{Title: s.filesTitle(), Bare: true, Active: focused, Actions: []layout.Node{
			kit.Action{ID: idAddFolder, Icon: layout.IconPlus, Glyph: "+", Tooltip: "Add a folder of another project"}.Layout(),
		}}.Layout(),
		layout.Col{NodeBase: layout.NodeBase{ID: idTreeBody, W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Children: rows},
	}}
}

func (s *State) treeRowNodes(g, focused bool, p *theme.Palette) []layout.Node {
	visible := s.tree.VisibleRows()
	start := min(s.tree.Offset(), len(visible))
	limit := s.treeRows
	if limit <= 0 {
		limit = maxRenderedLines
	}
	end := min(start+limit, len(visible))
	cursor := s.tree.CursorID()
	rows := make([]layout.Node, 0, end-start)
	// The folders of the rows at the top that scrolled above them stay
	// pinned there, over the rows they replace.
	pinned := s.tree.Pinned()
	for _, row := range pinned {
		rows = append(rows, s.treeRowNode(row, treePinPrefix, cursor, g, focused))
		if s.treeEdit != nil && s.treeEdit.kind != treeRename && s.treeEdit.parent == row.ID {
			rows = append(rows, s.treeEditNode(row.Depth+1, g, focused))
		}
	}
	if g && len(pinned) > 0 {
		// A hairline under the pins tells them from the rows scrolling by.
		rows = append(rows, layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(separatorPoints), Box: layout.Box{Fill: layout.FillSeparator}}})
	}
	if s.treeEdit != nil && s.treeEdit.kind != treeRename && s.treeEdit.parent == "" {
		rows = append(rows, s.treeEditNode(0, g, focused))
	}
	fixed, shift := len(rows), s.treeShift()
	if shift > 0 {
		end = min(end+1, len(visible)) // the row coming in at the bottom
	}
	for _, row := range visible[min(start+len(pinned), end):end] {
		rows = append(rows, s.treeRowNode(row, treeRowPrefix, cursor, g, focused))
		if s.treeEdit != nil && s.treeEdit.kind != treeRename && s.treeEdit.parent == row.ID {
			rows = append(rows, s.treeEditNode(row.Depth+1, g, focused))
		}
	}
	if !g {
		return rows
	}
	// In a window the rows glide under the pinned folders: a Scroll shows
	// them shift points up, clipped at the pins and the body's inset.
	moving := layout.Scroll{NodeBase: layout.NodeBase{ID: idTreeRows, W: layout.Grow(1), H: layout.Grow(1)}, OffsetPoints: shift,
		Child: layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: rows[fixed:]}}
	return append(rows[:fixed:fixed], moving)
}

// treeShift is how far, in points, the tree's rows are past its top row: a
// window's trackpad scrolls them smoothly. None at the end, where no row
// comes in below.
func (s *State) treeShift() float64 {
	if s.treeFrac <= 0 || s.treeRowPts <= 0 || s.treeAtEnd() {
		return 0
	}
	return s.treeFrac * s.treeRowPts
}

// treeAtEnd reports the tree scrolled as far as it goes.
func (s *State) treeAtEnd() bool {
	return s.tree.Offset() >= len(s.tree.VisibleRows())-max(s.treeRows, 1)
}

// overTreeBody reports a target in the tree's body off its rows.
func overTreeBody(target string) bool { return target == idTreeBody || target == idTreeRows }

// treeRowNode is one row of the file tree, ID'd prefix + its path.
func (s *State) treeRowNode(row flatui.TreeRow, prefix, cursor string, g, focused bool) layout.Node {
	placeholder := strings.HasSuffix(row.ID, placeholderSuffix)
	// kit.ListRow: the chevron and icon inside the row's padding, the
	// selection strong while the pane has focus and quiet otherwise;
	// files in secondary text, ignored entries and placeholders dimmed.
	r := kit.ListRow{
		ID: prefix + row.ID, Title: row.Label, Indent: 2 * row.Depth,
		Selected: row.ID == cursor, Active: focused,
		Disclosure: kit.DisclosureLeaf, Italic: placeholder,
		Plain: true, // the selection is its fill, not bold text
	}
	folder := row.Expandable || s.dirs[row.ID] // an empty one has no chevron
	if !folder {
		r.TitleColor = layout.ColorSecondary
		r.KeepEnd = kit.NameEnd(row.Label) // a cut-off name still says what it is
	}
	if s.ignored[row.ID] || placeholder {
		r.TitleColor = ignoredStyle().Color
	}
	// Changed in git: the name in the change's color, a file's letter after it.
	if c, ok := gitColor(s.gitStates[row.ID]); ok && !placeholder {
		if s.settings.cfg.Files.NoGitColors {
			c = layout.ColorSecondary // the letter alone says it
		} else {
			r.TitleColor = c
		}
		if letter := gitLetter(s.gitStates[row.ID]); !folder && letter != "" {
			r.Trailing = append(r.Trailing, layout.Label{Text: letter, Style: layout.TextStyle{Color: c}})
		}
	}
	if row.Expandable {
		r.Disclosure = kit.DisclosureClosed
		if row.Expanded {
			r.Disclosure = kit.DisclosureOpen
		}
	}
	repo := s.repos[row.ID]
	if !g && repo { // a terminal has the chevrons only
		r.Meta = "⎇"
	}
	if g {
		switch {
		case repo:
			r.Icon = layout.IconBranch
		case placeholder:
			r.Icon = layout.IconBlank
		case folder:
			r.Icon = layout.IconFolder
		default:
			r.Icon = layout.IconFile
		}
	}
	n := r.Layout()
	if s.treeEdit != nil && s.treeEdit.kind == treeRename && s.treeEdit.target == row.ID {
		if l, ok := n.(layout.Row); ok {
			at := 0
			if r.Disclosure != kit.DisclosureNone {
				at++
			}
			if r.Icon != layout.IconNone {
				at++
			}
			l.Children[at] = s.treeEdit.name.Layout(idTreeEditName, focused && !s.treeEdit.committing)
			n = l
		}
	}
	if l, ok := n.(layout.Row); ok && s.isSection(row.ID) {
		l.Tooltip = tildePath(s.copyPath(row.ID))
		n = l
	}
	if l, ok := n.(layout.Row); ok && row.Expandable && s.isProject(row.ID) {
		if c, ok := l.Children[0].(layout.Icon); ok {
			c.ID = treeChevronPrefix + row.ID
			l.Children[0] = c
			n = l
		}
	}
	return n
}

// isProject reports a tree row that is a project: a repository or a
// whole folder. Its name selects it; its chevron or a double-click folds it.
func (s *State) isProject(id string) bool { return s.repos[id] || s.isSection(id) }

func (s *State) editorPane(g bool, p *theme.Palette) layout.Node {
	var content layout.Node
	switch {
	case s.file.path == "":
		content = s.welcome(g)
	case s.settingsShown():
		content = s.settingsPage(g)
	case s.shownDiff() != nil:
		content = s.diffBody(s.shownDiff(), p)
	case s.shownChanges() != nil:
		content = s.changesPage(s.shownChanges(), g, p)
	case s.file.loading:
		content = note("Loading…")
	case s.file.err != nil:
		content = note(fileError(s.file.err))
	default:
		code := layout.Text{String: s.codeLines(p, !g)}
		if g {
			code.OffsetY = s.file.frac
		}
		if x, y, ok := s.caretCell(); ok && s.focused() == PaneEditor {
			code.Caret = &layout.Caret{X: x, Y: y}
			if g {
				code.Carets = s.extraCarets()
			}
		}
		content = code
	}
	kids, surface := []layout.Node{}, paneBox
	var strip layout.Node
	if s.file.path != "" || len(s.tabs) > 0 {
		// The tabs stand on the surface below them, which is square there.
		strip, surface = s.tabStrip(g), underTabs
		if s.findShown() {
			kids = append(kids, s.findBar(g), hrule(g))
		}
		if f := s.diskFile(); f != nil {
			kids = append(kids, s.diskBar(f, g), hrule(g))
		}
		if dv := s.shownDiff(); dv != nil {
			kids = append(kids, s.diffBar(dv, g, p), hrule(g))
			if o := s.diffOverview(dv, g, p); o != nil {
				kids = append(kids, o, hrule(g))
			}
		}
	}
	var body layout.Node = layout.Col{
		NodeBase: layout.NodeBase{ID: s.id(idEditorBody), W: layout.Grow(1), H: layout.Grow(1)},
		Children: []layout.Node{content},
	}
	switch dv := s.shownDiff(); {
	case s.file.ready():
		body = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{body, s.editorBar()}}
	case dv != nil && !dv.loading && dv.err == nil:
		body = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{body, s.diffScrollBar(dv)}}
	}
	kids = append(kids, body)
	if dv := s.shownDiff(); g && (dv != nil && !dv.loading && dv.err == nil || dv == nil && s.file.ready()) {
		kids = append(kids, s.barX())
	}
	kids = []layout.Node{layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), Box: surface}, Children: kids}}
	if strip != nil {
		kids = slices.Insert(kids, 0, strip)
	}
	return layout.Col{
		NodeBase: layout.NodeBase{ID: s.id(idEditorPane), W: layout.Grow(1), H: layout.Grow(1)},
		Children: kids,
	}
}

func (s *State) sessionsPane(frameW int, g bool) layout.Node {
	w := layout.Fixed(s.sessionsWidth(frameW))
	return layout.Col{NodeBase: layout.NodeBase{ID: idSessionsPane, W: w, Box: paneBox}, Children: []layout.Node{
		sectionTitle("Agents", s.focused() == PaneSessions),
		s.agentsBody(g),
	}}
}

// sectionTitle is a pane's header (kit.PaneHeader): its caption at the bar
// height, brighter while the pane has focus.
func sectionTitle(text string, focused bool) layout.Node {
	return kit.PaneHeader{Title: text, Bare: true, Active: focused}.Layout()
}

func note(text string) layout.Node {
	return layout.Label{NodeBase: layout.NodeBase{PadLeft: 1}, Text: text, Style: subtle, Wrap: true}
}

// emptyState is a pane with nothing to show (kit.EmptyState): inline at
// the top of a sidebar, centered in a page.
func emptyState(title, hint string, inline bool, actions ...layout.Node) layout.Node {
	return kit.EmptyState{Title: title, Hint: hint, Inline: inline, Actions: actions}.Layout()
}

// paneBox is the one surface of every view (files, editor, agents,
// terminals): the window's ground, shaded. underTabs is it below a strip of
// tabs, which stand on its top.
var (
	paneBox   = layout.Box{Fill: layout.FillShade, Round: true, Tight: true}
	underTabs = layout.Box{Fill: layout.FillShade, Round: true, Flat: layout.SideTop}
)

// hrule separates the bars of one pane: a hairline in
// the theme's separator colour in a window, nothing in a terminal.
func hrule(g bool) layout.Node {
	if g {
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(separatorPoints), Box: layout.Box{Fill: layout.FillSeparator}}}
	}
	return layout.Col{NodeBase: layout.NodeBase{H: layout.Fixed(0)}}
}

// vrule separates side-by-side parts of one pane: a hairline in a window,
// a column of │ in a terminal.
func vrule(g bool) layout.Node {
	if g {
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Points(separatorPoints), H: layout.Grow(1), Box: layout.Box{Fill: layout.FillSeparator}}}
	}
	return rule{NodeBase: layout.NodeBase{W: layout.Fixed(1), H: layout.Grow(1)}, glyph: "│"}
}

// rule is a terminal divider drawn from its solved rect.
type rule struct {
	layout.NodeBase
	glyph string
}

func (r rule) Render(rc layout.Rect) string {
	line := layout.TextStyle{Color: layout.ColorDisabled}.Render(r.glyph)
	return strings.TrimSuffix(strings.Repeat(line+"\n", max(rc.H, 0)), "\n")
}

// maxRenderedLines bounds the rows rendered per frame before the first
// LayoutEvent reports the real height; the compositor clips the excess.
const maxRenderedLines = 400

func baseName(p string) string {
	p = strings.TrimRight(strings.ReplaceAll(p, "\\", "/"), "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 && i < len(p)-1 {
		return p[i+1:]
	}
	if p == "" {
		return "/"
	}
	return p
}

// gap is fixed horizontal space in points (a window) — a cell in a terminal.
func gap(points int) layout.Node {
	sp := layout.NewSpacer()
	sp.W = layout.Points(points)
	return sp
}

// ignoredStyle dims gitignored entries below the theme's secondary text:
// still readable, clearly not project source.
func ignoredStyle() layout.TextStyle { return layout.TextStyle{Color: layout.ColorDisabled} }

// welcome is the editor with no file open: the ways to open one, as
// buttons (kit.EmptyState) naming their shortcut.
func (s *State) welcome(g bool) layout.Node {
	type way struct{ id, what, keys string }
	ways := []way{{mGoToFile, "Go to file", "⌘P"}, {mOpen, "Open a file", "⌘O"}, {mOpenFolder, "Open a folder", "⇧⌘O"}, {mToggleTerm, "Terminal", "⌘J"}}
	hint := "Open a file to start, or pick one in the sidebar."
	if !g {
		ways = []way{{mGoToFile, "Go to file", "^P"}, {mOpen, "Open a file", "^O"}}
		hint = "Open a file to start, or press Enter on one in the sidebar."
	}
	var buttons []layout.Node
	for i, w := range ways {
		buttons = append(buttons, layout.Button{NodeBase: layout.NodeBase{ID: welcomePrefix + w.id}, Label: w.what + "  " + w.keys, Default: i == 0})
	}
	width := s.editorBody.W // the last layout's pane width; zero means not laid out yet
	var actions []layout.Node
	switch {
	case width <= 0 || width < welcomePairCols:
		actions = append(actions, layout.Col{NodeBase: layout.NodeBase{Gap: 1}, Children: buttons})
	case width < welcomeRowCols && len(buttons) > 2:
		actions = append(actions, layout.Col{NodeBase: layout.NodeBase{Gap: 1}, Children: []layout.Node{
			layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Children: buttons[:2]},
			layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Children: buttons[2:]},
		}})
	default:
		actions = buttons
	}
	return emptyState("No file open", hint, false, actions...)
}

const (
	welcomePairCols = 39
	welcomeRowCols  = 78
)

// welcomePrefix marks a Welcome action: the menu command it runs.
const welcomePrefix = "welcome:"

// welcomeClick runs a Welcome action's menu command.
func (s *State) welcomeClick(target string, fx flatte.Effects[State]) bool {
	id, ok := strings.CutPrefix(target, welcomePrefix)
	if ok {
		s.menu(id, fx)
	}
	return ok
}
