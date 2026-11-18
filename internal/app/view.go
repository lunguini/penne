package app

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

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
	g := ctx.Graphical
	var editorCol layout.Node = s.editorPane(g, ctx.Appearance)
	if s.terms.open {
		editorCol = layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{editorCol, hsplit(idSplitTerm, g), s.terminalPanel(g, ctx.Height)}}
	}
	var cols []layout.Node
	if !s.hideTree {
		cols = append(cols, s.treePane(ctx.Width, g, ctx.Appearance), vsplit(idSplitTree, g))
	}
	cols = append(cols, editorCol)
	if ctx.Width >= sessionsHideBelow && !s.hideSessions {
		cols = append(cols, vsplit(idSplitSessions, g), s.sessionsPane(ctx.Width))
	}
	kids := []layout.Node{
		s.header(g),
		hrule(g),
		layout.Row{NodeBase: layout.NodeBase{H: layout.Grow(1)}, Children: cols},
		hrule(g),
		s.status(),
	}
	if s.quick.open {
		kids = slices.Insert(kids, 1, quickAnchor(ctx.Width))
		kids = append(kids, s.quickPanel(ctx.Width, g, ctx.Appearance))
	}
	root := layout.Col{Children: kids}
	return flatte.Frame{Root: root, Title: s.title()}
}

func (s *State) title() string {
	name := baseName(s.root)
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
		info = fmt.Sprintf("%d+ items (truncated)", s.fileCount)
	default:
		info = fmt.Sprintf("%d items", s.fileCount)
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
			layout.NewSpacer(), s.toolbar(g),
		}},
	)}
}

func (s *State) status() layout.Node {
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
		if s.file.lang != "" {
			left = append(left, layout.Run{Text: "   " + s.file.lang, Style: subtle})
		}
	}
	return layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Label{Runs: left, Truncate: true},
		layout.NewSpacer(),
		layout.Label{Text: "⌘P go to file   ⌘S save   Tab: switch pane", Style: subtle, Truncate: true},
	}}
}

func (s *State) treePane(frameW int, g bool, a flatte.Appearance) layout.Node {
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
		rows = s.treeRowNodes(g, focused, a)
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: idTreePane, W: w}, Children: []layout.Node{
		sectionTitle("Files", focused),
		layout.Col{NodeBase: layout.NodeBase{ID: idTreeBody, W: layout.Grow(1), H: layout.Grow(1), PadLeft: 1, PadRight: 1}, Children: rows},
	}}
}

func (s *State) treeRowNodes(g, focused bool, a flatte.Appearance) []layout.Node {
	dim := ignoredStyle(a)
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

func (s *State) editorPane(g bool, a flatte.Appearance) layout.Node {
	var content layout.Node
	switch {
	case s.file.path == "":
		content = emptyState("No file open", "Choose a file in the sidebar.")
	case s.file.loading:
		content = note("Loading…")
	case s.file.err != nil:
		content = note(fileError(s.file.err))
	default:
		code := layout.Text{String: s.codeLines(a, !g)}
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
		kids = append(kids, s.editorHeader(g), hrule(g))
		if s.find.open {
			kids = append(kids, s.findBar(g), hrule(g))
		}
	}
	var body layout.Node = layout.Col{
		NodeBase: layout.NodeBase{ID: idEditorBody, W: layout.Grow(1), H: layout.Grow(1)},
		Children: []layout.Node{content},
	}
	if s.file.ready() {
		body = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{body, s.editorBar()}}
	}
	kids = append(kids, body)
	return layout.Col{
		NodeBase: layout.NodeBase{ID: idEditorPane, W: layout.Grow(1), H: layout.Grow(1), Box: layout.Box{Fill: layout.FillField}},
		Children: kids,
	}
}

// editorHeader names the open file, with its folder as a breadcrumb.
func (s *State) editorHeader(g bool) layout.Node {
	dir, name := parentPath(s.file.path), baseName(s.file.path)
	runs := []layout.Run{{Text: name, Style: strong}}
	if s.file.ready() && s.file.doc.Dirty() {
		runs = append(runs, layout.Run{Text: " ●", Style: subtle})
	}
	if dir != "" {
		runs = append(runs, layout.Run{Text: "   " + strings.ReplaceAll(dir, "/", " › "), Style: subtle})
	}
	kids := []layout.Node{}
	if g {
		kids = append(kids, layout.Icon{NodeBase: layout.NodeBase{W: layout.Fixed(2)}, Name: layout.IconFile, Style: subtle}, gap(iconGapPoints))
	}
	kids = append(kids, layout.Label{Runs: runs, Truncate: true})
	h := layout.Fixed(1)
	if g {
		h = layout.Points(34)
	}
	return layout.Row{NodeBase: layout.NodeBase{H: h, PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: kids}
}

func (s *State) sessionsPane(frameW int) layout.Node {
	w := layout.Fixed(s.sessionsWidth(frameW))
	return layout.Col{NodeBase: layout.NodeBase{ID: idSessionsPane, W: w}, Children: []layout.Node{
		sectionTitle("Agents", s.focused() == PaneSessions),
		emptyState("No agent sessions", "Agent sessions you start will show here, with their status."),
	}}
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
	st := lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	line := st.Render(r.glyph)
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

// ignoredStyle dims gitignored entries below the theme's subtle text: still
// readable, clearly not project source.
func ignoredStyle(a flatte.Appearance) layout.TextStyle {
	if a.Dark() {
		return layout.TextStyle{Fg: lipgloss.Color("#5f646d")}
	}
	return layout.TextStyle{Fg: lipgloss.Color("#a9adb3")}
}
