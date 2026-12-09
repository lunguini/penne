package app

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

// The completion popup's side panel: the selected item's detail and
// documentation, beside the list. A moment after the selection rests
// (completionDocDelay) the item is resolved off the loop (a server's
// completionItem/resolve fills in what its list left out) and its
// documentation parsed as Quick Documentation's is (docTextOf), then
// drawn with markdown.Blocks. Typing never waits for it: a newer
// selection drops the answer out.

const (
	idCompletionDoc        = "completion.doc"
	idCompletionDocScroll  = "completion.doc.scroll"
	idCompletionDocContent = "completion.doc.content"
	idCompletionDocBlocks  = "completion.doc.blocks:"
	completionDocDelay     = 120 * time.Millisecond
	completionDocColumns   = 52 // the panel's width, at most
	completionDocMin       = 30 // and at least
	completionDocRows      = 14 // its height, at most
	completionDocNarrowest = 20 // narrower than this, it is not shown
)

// completionPanel is the side panel's state: the item it is for, the
// pause before it is asked, and what it shows once ready.
type completionPanel struct {
	item   int // the item's index in completion.items, -1: none
	wait   *flatte.Scope
	ready  bool
	detail string
	source string // the documentation as written, which the panel's height follows
	text   docText
	scroll glide
}

// stop drops the pause in flight, if any.
func (p *completionPanel) stop() {
	if p.wait != nil {
		p.wait.Cancel()
		p.wait = nil
	}
}

// completionSelected follows the selection: a newly selected item's panel
// is asked for once the selection rests.
func (s *State) completionSelected(fx flatte.Effects[State]) {
	c := &s.completion
	item := -1
	if c.cursor < len(c.hits) {
		item = c.hits[c.cursor].Index
	}
	if item == c.panel.item && (c.panel.ready || c.panel.wait != nil) {
		return
	}
	c.panel.stop()
	c.panel = completionPanel{item: item}
	if item < 0 {
		return
	}
	seq, it := c.seq, c.items[item]
	scope := flatte.NewScope(fx, "completion.doc.wait")
	c.panel.wait = scope
	_ = flatte.ScopeEvery(scope, fx, completionDocDelay, func(s *State, _ time.Time) {
		scope.Cancel()
		c := &s.completion
		if c.panel.wait != scope {
			return
		}
		c.panel.wait = nil
		flatte.Latest(fx, "completion.doc", func(ctx context.Context) (completionPanel, error) {
			return completionPanelOf(ctx, it), nil
		}, func(s *State, p completionPanel, _ error) {
			c := &s.completion
			if !c.open || c.seq != seq || c.panel.item != item || c.panel.wait != nil {
				return
			}
			p.item, p.ready = item, true
			c.panel = p
		})
	})
}

// completionPanelOf is it's panel, resolved (a failed resolve keeps what
// the item has) and parsed.
func completionPanelOf(ctx context.Context, it completionItem) completionPanel {
	info := completionInfo{detail: it.detail, doc: it.doc, md: it.md}
	if it.resolve != nil {
		if r, err := it.resolve(ctx); err == nil {
			if r.detail != "" {
				info.detail = r.detail
			}
			if r.doc != "" {
				info.doc, info.md = r.doc, r.md
			}
		}
	}
	doc, detail := strings.TrimSpace(info.doc), strings.TrimSpace(info.detail)
	if first, ok := firstCodeLine(doc); ok && detail != "" && strings.TrimSpace(first) == detail {
		detail = "" // the documentation shows it (a template's expansion)
	}
	return completionPanel{detail: detail, source: doc, text: docTextOf(doc, info.md)}
}

// firstCodeLine is the first line in doc's opening code fence (ok false:
// doc does not open with one).
func firstCodeLine(doc string) (string, bool) {
	if !strings.HasPrefix(doc, "```") {
		return "", false
	}
	_, rest, _ := strings.Cut(doc, "\n")
	line, _, _ := strings.Cut(rest, "\n")
	return line, true
}

// completionPanelView is the side panel beside the list (width wide, its
// left edge left columns from the frame's), on its right where it fits,
// else its left; nil while there is nothing to show.
func (s *State) completionPanelView(left float64, width, frameW int, g bool) layout.Node {
	p := &s.completion.panel
	if !p.ready || p.detail == "" && len(p.text.doc.Blocks) == 0 {
		return nil
	}
	var body []layout.Node
	content := 0 // the widest line, in columns
	if p.detail != "" {
		body = append(body, layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1, PadTop: 1, PadBottom: 1},
			Text: p.detail, Style: layout.TextStyle{Role: layout.TextCode}, Wrap: true})
		for line := range strings.SplitSeq(p.detail, "\n") {
			content = max(content, utf8.RuneCountInString(line))
		}
	}
	if len(p.text.doc.Blocks) > 0 {
		if len(body) > 0 {
			body = append(body, layout.Rule{Hairline: true})
		}
		body = append(body, s.docBlocks(p.text.doc, g, idCompletionDocBlocks))
		content = max(content, p.text.width)
	}
	// Beside the list on the side with more room (the right when both
	// fit), no wider than that room.
	gap := 0.5
	if !g {
		gap = 0
	}
	right, leftRoom := float64(frameW)-left-float64(width)-gap, left-gap
	panelW := min(max(content+4, completionDocMin), completionDocColumns)
	at := layout.Point{X: float64(width) + gap}
	if right < float64(panelW) && leftRoom > right {
		panelW = min(panelW, int(leftRoom))
		at.X = -gap - float64(panelW)
	} else {
		panelW = min(panelW, int(right))
	}
	if panelW < completionDocNarrowest {
		return nil // no room beside the list
	}
	h := completionDocLines(panelW-4, g, false, p.detail) + completionDocLines(panelW-4, g, true, p.source)
	border := 1 // a window's border and hairline are thin
	if !g {
		border = 2
		if p.detail != "" && p.source != "" {
			h++ // the hairline between them
		}
	}
	h = min(h, completionDocRows) + border
	scroll := s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: idCompletionDocScroll, W: layout.Grow(1), H: layout.Grow(1)},
		Child:    layout.Col{NodeBase: layout.NodeBase{ID: idCompletionDocContent}, Children: body},
	}, p.scroll)
	panel := kit.Popover{ID: idCompletionDoc, Anchor: idCompletion, Width: layout.Fixed(panelW), Children: []layout.Node{scroll}}.Layout()
	// Placed from the list's top-left, as tall as it says: kit.Popover
	// places only under its Anchor.
	if col, ok := panel.(layout.Col); ok {
		col.At, col.H = &at, layout.Fixed(h)
		return col
	}
	return panel
}

// completionDocMouse scrolls the side panel by the wheel over it; a
// press on it is the popup's.
func (s *State) completionDocMouse(m flatte.MouseEvent) bool {
	if m.Target != idCompletionDoc && !strings.HasPrefix(m.Target, idCompletionDoc+".") {
		return false
	}
	if m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown {
		s.glideBy(&s.completion.panel.scroll, m, idCompletionDocScroll, idCompletionDocContent)
	}
	return true
}

// completionDocLines is about how many lines text (prose: documentation,
// else code) takes wrapped at columns, with its inset: a line above and
// below in a terminal; in a window (g) less, and prose in its proportional
// face fits about a third more letters than the code cells. A fence line
// is a code block's padding.
func completionDocLines(columns int, g, prose bool, text string) int {
	if text == "" {
		return 0
	}
	lines, fences := 2, 0
	switch {
	case g && prose:
		columns, lines = columns*4/3, 0
	case g:
		lines = 1
	}
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, "```") {
			fences++
			continue
		}
		lines += 1 + utf8.RuneCountInString(line)/max(columns, 1)
	}
	if g { // a window pads a code block by half a line
		return lines + fences/2
	}
	return lines + fences
}
