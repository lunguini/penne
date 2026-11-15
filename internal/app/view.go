package app

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"
)

// metrics is the frame geometry shared by Handle (scroll/height bookkeeping)
// and View (composition), so the two cannot disagree.
type metrics struct {
	treeW, sessionsW int // 0 hides the pane
	bodyRows         int // content rows below each pane's title
}

const (
	chromeRows   = 3   // header + pane titles + status bar
	sessionsMinW = 100 // narrower frames hide the sessions pane
)

func measure(w, h int) metrics {
	m := metrics{bodyRows: max(h-chromeRows, 0)}
	m.treeW = min(max(w/5, 18), 32)
	if w >= sessionsMinW {
		m.sessionsW = min(max(w/5, 24), 36)
	}
	return m
}

type palette struct {
	text, muted, faint, accent, divider, warn color.Color
}

// The baseline palette: colour carries meaning (focus, attention, muted
// chrome); everything else is plain text.
var theme = palette{
	text:    lipgloss.Color("252"),
	muted:   lipgloss.Color("245"),
	faint:   lipgloss.Color("240"),
	accent:  lipgloss.Color("110"),
	divider: lipgloss.Color("237"),
	warn:    lipgloss.Color("180"),
}

var (
	styleText   = lipgloss.NewStyle().Foreground(theme.text)
	styleMuted  = lipgloss.NewStyle().Foreground(theme.muted)
	styleFaint  = lipgloss.NewStyle().Foreground(theme.faint)
	styleAccent = lipgloss.NewStyle().Foreground(theme.accent).Bold(true)
	styleWarn   = lipgloss.NewStyle().Foreground(theme.warn)
	styleCursor = lipgloss.NewStyle().Foreground(theme.text).Background(lipgloss.Color("236")).Bold(true)
)

// View renders the frame. It is pure: it reads state and never mutates it.
func View(s *State, ctx flatte.RenderContext) flatte.Frame {
	w, h := ctx.Width, s.height
	if w <= 0 || h <= 0 {
		return flatte.Frame{}
	}
	m := measure(w, h)

	panes := []layout.Node{s.treePane(m)}
	panes = append(panes, divider(), s.editorPane())
	if m.sessionsW > 0 {
		panes = append(panes, divider(), s.sessionsPane(m))
	}

	root := layout.Col{Children: []layout.Node{
		line(s.header(w)),
		layout.Row{NodeBase: layout.NodeBase{H: layout.Grow(1)}, Children: panes},
		line(s.status(w)),
	}}
	content, _ := layout.SolveAndCompose(root, w, h)
	return flatte.Frame{Content: content, Title: s.title()}
}

func (s *State) title() string {
	name := baseName(s.root)
	if s.file.path != "" {
		return s.file.path + " — " + name
	}
	return name + " — penne"
}

func (s *State) header(w int) string {
	left := styleAccent.Render("penne") + styleFaint.Render("  ·  ") + styleText.Render(baseName(s.root))
	var right string
	switch {
	case s.scanning:
		right = styleMuted.Render("scanning…")
	case s.scanErr != nil:
		right = styleWarn.Render("scan failed")
	case s.truncated:
		right = styleWarn.Render(fmt.Sprintf("%d+ entries (truncated)", s.fileCount))
	default:
		right = styleMuted.Render(fmt.Sprintf("%d entries", s.fileCount))
	}
	return " " + spread(left, right, w-2) + " "
}

func (s *State) status(w int) string {
	left := styleAccent.Render(s.focused().String())
	if s.file.path != "" && s.file.err == nil && !s.file.loading {
		left += styleFaint.Render("  ·  ") + styleMuted.Render(fmt.Sprintf("lines %d–%d of %d",
			min(s.file.scroll+1, len(s.file.lines)),
			min(s.file.scroll+measure(w, s.height).bodyRows, len(s.file.lines)),
			len(s.file.lines)))
	}
	help := styleFaint.Render("tab focus  ↑↓ move  enter open  ^q quit")
	return " " + spread(left, help, w-2) + " "
}

func (s *State) treePane(m metrics) layout.Node {
	title := paneTitle("Files", s.focused() == PaneTree)
	body := fill(func(r layout.Rect) string {
		switch {
		case s.scanning:
			return styleMuted.Render(" Scanning…")
		case s.scanErr != nil:
			return wrapped(styleWarn, "Cannot read folder: "+s.scanErr.Error(), r)
		case len(s.tree.VisibleRows()) == 0:
			return styleMuted.Render(" Empty folder")
		}
		focused := s.focused() == PaneTree
		return s.tree.View(func(row flatui.TreeRow, selected bool) string {
			icon := "  "
			if row.Expandable {
				icon = "▸ "
				if row.Expanded {
					icon = "▾ "
				}
			}
			label := fit(" "+strings.Repeat("  ", row.Depth)+icon+row.Label, r.W)
			switch {
			case selected && focused:
				return styleCursor.Render(pad(label, r.W))
			case selected:
				return styleText.Bold(true).Render(label)
			case row.Expandable:
				return styleText.Render(label)
			}
			return styleMuted.Render(label)
		})
	})
	return layout.Col{
		NodeBase: layout.NodeBase{W: layout.Fixed(m.treeW)},
		Children: []layout.Node{line(title), body},
	}
}

func (s *State) editorPane() layout.Node {
	name := "No file open"
	if s.file.path != "" {
		name = s.file.path
	}
	title := paneTitle(name, s.focused() == PaneEditor)
	body := fill(func(r layout.Rect) string {
		switch {
		case s.file.path == "":
			return styleMuted.Render(" Select a file in the tree and press enter.")
		case s.file.loading:
			return styleMuted.Render(" Loading…")
		case s.file.err != nil:
			return wrapped(styleWarn, fileError(s.file.err), r)
		}
		gutter := len(strconv.Itoa(len(s.file.lines)))
		textW := max(r.W-gutter-3, 0)
		end := min(s.file.scroll+r.H, len(s.file.lines))
		rows := make([]string, 0, end-s.file.scroll)
		for i := s.file.scroll; i < end; i++ {
			num := fmt.Sprintf(" %*d ", gutter, i+1)
			rows = append(rows, styleFaint.Render(num)+" "+styleText.Render(fit(s.file.lines[i], textW)))
		}
		return strings.Join(rows, "\n")
	})
	return layout.Col{
		NodeBase: layout.NodeBase{W: layout.Grow(1)},
		Children: []layout.Node{line(title), body},
	}
}

func (s *State) sessionsPane(m metrics) layout.Node {
	title := paneTitle("Sessions", s.focused() == PaneSessions)
	body := fill(func(r layout.Rect) string {
		return styleMuted.Render(" No agent sessions yet.")
	})
	return layout.Col{
		NodeBase: layout.NodeBase{W: layout.Fixed(m.sessionsW)},
		Children: []layout.Node{line(title), body},
	}
}

func paneTitle(name string, focused bool) string {
	if focused {
		return " " + styleAccent.Render(name)
	}
	return " " + styleMuted.Render(name)
}

// fillNode is a leaf that grows on both axes and renders from its solved
// rect, so content sizing lives in one place (the rect), not in View math.
type fillNode struct {
	layout.NodeBase
	render func(layout.Rect) string
}

func (f fillNode) Render(r layout.Rect) string { return f.render(r) }

func fill(render func(layout.Rect) string) layout.Node {
	return fillNode{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, render: render}
}

func divider() layout.Node {
	return fillNode{
		NodeBase: layout.NodeBase{W: layout.Fixed(1), H: layout.Grow(1)},
		render: func(r layout.Rect) string {
			bar := lipgloss.NewStyle().Foreground(theme.divider).Render("│")
			return strings.TrimSuffix(strings.Repeat(bar+"\n", r.H), "\n")
		},
	}
}

func line(s string) layout.Node {
	return layout.Text{NodeBase: layout.NodeBase{H: layout.Fixed(1)}, String: s}
}

// spread places left and right on one line of width w, truncating left
// first when they do not fit.
func spread(left, right string, w int) string {
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	if lw+rw+1 > w {
		left = fit(left, max(w-rw-1, 0))
		lw = lipgloss.Width(left)
	}
	if lw+rw+1 > w {
		return fit(left, w)
	}
	return left + strings.Repeat(" ", w-lw-rw) + right
}

func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	return ansi.Truncate(s, w-1, "") + "…"
}

// wrapped renders plain text word-wrapped to the rect with a one-cell left
// inset, clipped to the rect's height.
func wrapped(st lipgloss.Style, text string, r layout.Rect) string {
	if r.W < 2 || r.H < 1 {
		return ""
	}
	lines := strings.Split(ansi.Wrap(text, r.W-1, " /"), "\n")
	lines = lines[:min(len(lines), r.H)]
	for i, l := range lines {
		lines[i] = st.Render(" " + l)
	}
	return strings.Join(lines, "\n")
}

func pad(s string, w int) string {
	if d := w - lipgloss.Width(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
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
