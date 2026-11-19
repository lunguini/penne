package app

import (
	"fmt"
	"github.com/lunguini/penne/internal/syntax"
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/editor"
)

// Layout IDs. Panes and bodies are named so the host reports their geometry
// (LayoutEvent) and routes the pointer to them (MouseEvent.Target).
const (
	idTreePane     = "tree"
	idTreeBody     = "tree.body"
	idEditorPane   = "editor"
	idEditorBody   = "editor.body"
	idEditorBar    = "editor.bar"
	idSessionsPane = "sessions"
	treeRowPrefix  = "tree:"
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
// and the window buttons sit in its middle.
const TitleBarPoints = 38

// Window chrome, in points. The title bar is hidden (cmd/penne sets
// HideTitleBar), so the header row is the title bar and leaves the window
// buttons' corner clear.
const (
	titleBarH       = TitleBarPoints
	trafficLightsW  = 78
	separatorPoints = 1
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
		cols = append(cols, s.toolBar(true), vrule(g))
	}
	if !s.hideTree {
		cols = append(cols, s.treePane(ctx.Width, g, pal), vsplit(idSplitTree, g))
	}
	cols = append(cols, editorCol)
	if ctx.Width >= sessionsHideBelow && !s.hideSessions {
		cols = append(cols, vsplit(idSplitSessions, g), s.sessionsPane(ctx.Width))
	}
	if g {
		cols = append(cols, vrule(g), s.toolBar(false))
	}
	kids := []layout.Node{
		s.header(g),
		hrule(g),
		layout.Row{NodeBase: layout.NodeBase{H: layout.Grow(1)}, Children: cols},
		hrule(g),
		s.status(g),
	}
	if s.quick.open {
		kids = slices.Insert(kids, 1, quickAnchor(ctx.Width))
		kids = append(kids, s.quickPanel(ctx.Width, g, pal))
	}
	root := layout.Col{Children: kids}
	return flatte.Frame{Root: root, Title: s.title(), Translucent: s.settings.cfg.Appearance.Translucent}
}

func (s *State) title() string {
	name := baseName(s.root)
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
		return dot + s.file.path + " — " + name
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
	return layout.Row{NodeBase: base, Align: layout.AlignCenter, Children: append(lead,
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Runs: []layout.Run{
			{Text: baseName(s.root), Style: strong},
			{Text: "   " + info, Style: subtle},
		}, Truncate: true},
		s.goToFileButton(g),
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Align: layout.AlignCenter, Children: []layout.Node{
			layout.NewSpacer(), s.titleToolbar(g),
		}},
	)}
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
	if f := s.file; !g && f.ready() && f.lang != "" {
		left = append(left, layout.Run{Text: "   " + syntax.DisplayName(f.lang), Style: subtle})
	}
	if g {
		right = ""
		if f := s.file; f.ready() {
			eol := "LF"
			if f.crlf {
				eol = "CRLF"
			}
			right = syntax.DisplayName(f.lang) + "   " + eol + "   UTF-8"
		}
	}
	// One line in a terminal; in a window the bar height every other bar
	// has, inset like the pane headers.
	nb := layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}
	if g {
		nb = layout.NodeBase{H: layout.BarSize(), PadLeft: 2, PadRight: 2}
	}
	return layout.Row{NodeBase: nb, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Label{Runs: left, Truncate: true},
		layout.NewSpacer(),
		layout.Label{Text: right, Style: subtle, Truncate: true},
	}}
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
		rows = []layout.Node{note("Empty folder")}
	default:
		rows = s.treeRowNodes(g, focused, p)
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: idTreePane, W: w}, Children: []layout.Node{
		sectionTitle("Files", focused),
		layout.Col{NodeBase: layout.NodeBase{ID: idTreeBody, W: layout.Grow(1), H: layout.Grow(1), PadLeft: 1, PadRight: 1}, Children: rows},
	}}
}

func (s *State) treeRowNodes(g, focused bool, p *theme.Palette) []layout.Node {
	dim := ignoredStyle()
	visible := s.tree.VisibleRows()
	start := min(s.tree.Offset(), len(visible))
	limit := s.treeRows
	if limit <= 0 {
		limit = maxRenderedLines
	}
	end := min(start+limit, len(visible))
	cursor := s.tree.CursorID()
	rows := make([]layout.Node, 0, end-start)
	for _, row := range visible[start:end] {
		selected := row.ID == cursor
		st := body
		if !row.Expandable {
			st = subtle
		}
		placeholder := strings.HasSuffix(row.ID, placeholderSuffix)
		iconStyle := subtle
		if s.ignored[row.ID] || placeholder {
			st, iconStyle = dim, dim
		}
		if placeholder {
			st.Italic = true
		}
		switch {
		case selected && (s.ignored[row.ID] || placeholder):
			st.Bold = true
		case selected:
			st = strong
		}
		disclosure := layout.Icon{NodeBase: layout.NodeBase{W: layout.Fixed(2)}, Name: layout.IconBlank, Text: "  "}
		if row.Expandable {
			disclosure = layout.Icon{NodeBase: layout.NodeBase{W: layout.Fixed(2)}, Name: layout.IconDisclosureClosed, Text: "▸ ", Style: iconStyle}
			if row.Expanded {
				disclosure.Name, disclosure.Text = layout.IconDisclosureOpen, "▾ "
			}
		}
		kids := []layout.Node{
			layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(2 * row.Depth)}},
			disclosure,
		}
		if g {
			kind := layout.Icon{NodeBase: layout.NodeBase{W: layout.Fixed(2)}, Name: layout.IconFile, Style: iconStyle}
			if placeholder {
				kind.Name = layout.IconBlank
			}
			if row.Expandable {
				kind.Name = layout.IconFolder
			}
			kids = append(kids, kind, gap(iconGapPoints))
		}
		kids = append(kids, layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: row.Label, Style: st, Truncate: true})
		rows = append(rows, layout.Row{
			NodeBase: layout.NodeBase{
				ID: treeRowPrefix + row.ID, H: layout.Fixed(1),
				Box: layout.Box{Selected: selected && focused, Round: true, Interactive: true},
			},
			Align:    layout.AlignCenter,
			Children: kids,
		})
	}
	return rows
}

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
	kids := []layout.Node{}
	if s.file.path != "" {
		kids = append(kids, s.tabStrip(g), hrule(g))
		if s.findShown() {
			kids = append(kids, s.findBar(g), hrule(g))
		}
		if dv := s.shownDiff(); dv != nil {
			kids = append(kids, s.diffBar(dv, g, p), hrule(g))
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
	return layout.Col{
		NodeBase: layout.NodeBase{ID: s.id(idEditorPane), W: layout.Grow(1), H: layout.Grow(1), Box: layout.Box{Fill: layout.FillField}},
		Children: kids,
	}
}

func (s *State) sessionsPane(frameW int) layout.Node {
	w := layout.Fixed(s.sessionsWidth(frameW))
	return layout.Col{NodeBase: layout.NodeBase{ID: idSessionsPane, W: w}, Children: append([]layout.Node{
		sectionTitle("Agents", s.focused() == PaneSessions),
	}, s.agentRows()...)}
}

// sectionTitle is a sidebar heading: small and quiet, brighter when its
// pane has focus.
func sectionTitle(text string, focused bool) layout.Node {
	st := caption
	if focused {
		st.Role = layout.TextBody
	}
	return layout.Label{NodeBase: layout.NodeBase{H: layout.Fixed(1), PadLeft: 2, PadTop: 0}, Text: strings.ToUpper(text), Style: st}
}

func note(text string) layout.Node {
	return layout.Label{NodeBase: layout.NodeBase{PadLeft: 1}, Text: text, Style: subtle, Wrap: true}
}

func emptyState(title, hint string) layout.Node {
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), PadLeft: 2, PadRight: 2, PadTop: 1}, Children: []layout.Node{
		layout.Label{Text: title, Style: body},
		layout.Label{Text: hint, Style: subtle, Wrap: true},
	}}
}

// vrule and hrule separate regions: a hairline in the theme's separator
// colour in a window, a box-drawing line in a terminal.
func vrule(g bool) layout.Node {
	if g {
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Points(separatorPoints), H: layout.Grow(1), Box: layout.Box{Fill: layout.FillSeparator}}}
	}
	return rule{NodeBase: layout.NodeBase{W: layout.Fixed(1), H: layout.Grow(1)}, glyph: "│"}
}

func hrule(g bool) layout.Node {
	if g {
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(separatorPoints), Box: layout.Box{Fill: layout.FillSeparator}}}
	}
	return layout.Col{NodeBase: layout.NodeBase{H: layout.Fixed(0)}}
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

// welcome is the editor with no file open: the ways to open one.
func (s *State) welcome(g bool) layout.Node {
	type way struct{ keys, what string }
	ways := []way{{"⌘P", "Go to file"}, {"⌘O", "Open a file"}, {"⇧⌘O", "Open a folder"}, {"⌘J", "Terminal"}}
	if !g {
		ways = []way{{"^P", "Go to file"}, {"^O", "Open a file"}, {"Enter", "Open the file selected in the sidebar"}}
	}
	rows := []layout.Node{layout.Label{Text: "No file open", Style: body}, layout.Label{}}
	for _, w := range ways {
		rows = append(rows, layout.Row{NodeBase: layout.NodeBase{Gap: 2}, Children: []layout.Node{
			layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(6)}, Text: w.keys, Style: strong},
			layout.Label{Text: w.what, Style: subtle},
		}})
	}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), PadLeft: 2, PadRight: 2, PadTop: 1}, Children: rows}
}
