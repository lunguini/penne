package app

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// Layout IDs. Panes and bodies are named so the host reports their geometry
// (LayoutEvent) and routes the pointer to them (MouseEvent.Target).
const (
	idTreePane     = "tree"
	idTreeBody     = "tree.body"
	idEditorPane   = "editor"
	idEditorBody   = "editor.body"
	idSessionsPane = "sessions"
	treeRowPrefix  = "tree:"
)

// Pane widths in columns (terminal cells; lines of the UI font in a window).
const (
	treeMinW, treeMaxW         = 22, 34
	sessionsMinW, sessionsMaxW = 26, 38
	sessionsHideBelow          = 100 // narrower frames hide the sessions pane
)

// gutterFg is the line-number colour: a mid grey that reads on light and
// dark backgrounds alike. Everything else takes the host theme's colours
// through text roles, so the app follows the system appearance in a window.
var gutterFg color.Color = lipgloss.Color("244")

var (
	body   = layout.TextStyle{}
	subtle = layout.TextStyle{Role: layout.TextSubtle}
	strong = layout.TextStyle{Bold: true}
)

// View renders the frame as a layout tree. It is pure: it reads state and
// never mutates it.
func View(s *State, ctx flatte.RenderContext) flatte.Frame {
	w := ctx.Width
	panes := []layout.Node{s.treePane(w), s.editorPane()}
	if w >= sessionsHideBelow {
		panes = append(panes, s.sessionsPane(w))
	}
	root := layout.Col{Children: []layout.Node{
		s.header(),
		layout.Row{NodeBase: layout.NodeBase{H: layout.Grow(1), Gap: 1}, Children: panes},
		s.status(),
	}}
	return flatte.Frame{Root: root, Title: s.title()}
}

func (s *State) title() string {
	name := baseName(s.root)
	if s.file.path != "" {
		return s.file.path + " — " + name
	}
	return name + " — Penne"
}

func (s *State) header() layout.Node {
	var info string
	switch {
	case s.scanning:
		info = "scanning…"
	case s.scanErr != nil:
		info = "scan failed"
	case s.truncated:
		info = fmt.Sprintf("%d+ entries (truncated)", s.fileCount)
	default:
		info = fmt.Sprintf("%d entries", s.fileCount)
	}
	return layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}, Children: []layout.Node{
		layout.Label{Runs: []layout.Run{
			{Text: "penne", Style: strong},
			{Text: "  ·  ", Style: subtle},
			{Text: baseName(s.root), Style: body},
		}, Truncate: true},
		layout.NewSpacer(),
		layout.Label{Text: info, Style: subtle},
	}}
}

func (s *State) status() layout.Node {
	runs := []layout.Run{{Text: s.focused().String(), Style: strong}}
	if s.file.path != "" && s.file.err == nil && !s.file.loading {
		n := len(s.file.lines)
		runs = append(runs,
			layout.Run{Text: "  ·  ", Style: subtle},
			layout.Run{Text: fmt.Sprintf("lines %d–%d of %d",
				min(s.file.scroll+1, n), min(s.file.scroll+s.editorRows, n), n), Style: subtle})
	}
	return layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}, Children: []layout.Node{
		layout.Label{Runs: runs, Truncate: true},
		layout.NewSpacer(),
		layout.Label{Text: "tab focus  ↑↓ move  enter open", Style: subtle, Truncate: true},
	}}
}

// pane is a bordered column with a title line over a growing body.
func pane(id string, w layout.Size, title string, focused bool, body layout.Node) layout.Node {
	st := subtle
	if focused {
		st = strong
	}
	return layout.Col{
		NodeBase: layout.NodeBase{ID: id, W: w, Bordered: true},
		Children: []layout.Node{
			layout.Label{NodeBase: layout.NodeBase{H: layout.Fixed(1), PadLeft: 1}, Text: title, Style: st, Truncate: true},
			body,
		},
	}
}

func message(st layout.TextStyle, text string) layout.Node {
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{PadLeft: 1}, Text: text, Style: st, Wrap: true},
	}}
}

func (s *State) treePane(frameW int) layout.Node {
	w := layout.Fixed(min(max(frameW/5, treeMinW), treeMaxW))
	focused := s.focused() == PaneTree
	var content layout.Node
	switch {
	case s.scanning:
		content = message(subtle, "Scanning…")
	case s.scanErr != nil:
		content = message(body, "Cannot read folder: "+s.scanErr.Error())
	case len(s.tree.VisibleRows()) == 0:
		content = message(subtle, "Empty folder")
	default:
		cursor := s.tree.CursorID()
		var rows []layout.Node
		visible := s.tree.VisibleRows()
		start := min(s.tree.Offset(), len(visible))
		end := len(visible)
		if s.treeRows > 0 {
			end = min(start+s.treeRows, end)
		} else {
			end = min(start+maxRenderedLines, end)
		}
		for _, row := range visible[start:end] {
			icon := "  "
			if row.Expandable {
				icon = "▸ "
				if row.Expanded {
					icon = "▾ "
				}
			}
			st := body
			if !row.Expandable {
				st = subtle
			}
			selected := row.ID == cursor
			if selected {
				st = strong
			}
			rows = append(rows, layout.Label{
				NodeBase: layout.NodeBase{
					ID: treeRowPrefix + row.ID, H: layout.Fixed(1), PadLeft: 1,
					Box: layout.Box{Selected: selected && focused, Interactive: true},
				},
				Text:     strings.Repeat("  ", row.Depth) + icon + row.Label,
				Style:    st,
				Truncate: true,
			})
		}
		content = layout.Col{NodeBase: layout.NodeBase{ID: idTreeBody, W: layout.Grow(1), H: layout.Grow(1)}, Children: rows}
	}
	if s.scanning || s.scanErr != nil || len(s.tree.VisibleRows()) == 0 {
		content = layout.Col{NodeBase: layout.NodeBase{ID: idTreeBody, W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{content}}
	}
	return pane(idTreePane, w, "Files", focused, content)
}

func (s *State) editorPane() layout.Node {
	title := "No file open"
	if s.file.path != "" {
		title = s.file.path
	}
	var content layout.Node
	switch {
	case s.file.path == "":
		content = message(subtle, "Select a file in the tree and press enter.")
	case s.file.loading:
		content = message(subtle, "Loading…")
	case s.file.err != nil:
		content = message(body, fileError(s.file.err))
	default:
		content = layout.Text{String: s.codeLines()}
	}
	return pane(idEditorPane, layout.Grow(1), title, s.focused() == PaneEditor,
		layout.Col{NodeBase: layout.NodeBase{ID: idEditorBody, W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{content}})
}

// maxRenderedLines bounds the code rendered per frame before the first
// LayoutEvent reports the real height; the compositor clips the excess.
const maxRenderedLines = 400

// codeLines renders the visible slice with a right-aligned gutter. Code is a
// Text node: a monospace cell grid in every host (Labels use the UI font).
func (s *State) codeLines() string {
	rows := s.editorRows
	if rows <= 0 {
		rows = maxRenderedLines
	}
	end := min(s.file.scroll+rows, len(s.file.lines))
	gutterW := len(strconv.Itoa(len(s.file.lines)))
	num := lipgloss.NewStyle().Foreground(gutterFg)
	out := make([]string, 0, end-s.file.scroll)
	for i := s.file.scroll; i < end; i++ {
		out = append(out, num.Render(fmt.Sprintf(" %*d  ", gutterW, i+1))+s.file.lines[i])
	}
	return strings.Join(out, "\n")
}

func (s *State) sessionsPane(frameW int) layout.Node {
	w := layout.Fixed(min(max(frameW/5, sessionsMinW), sessionsMaxW))
	return pane(idSessionsPane, w, "Sessions", s.focused() == PaneSessions,
		message(subtle, "No agent sessions yet."))
}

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
