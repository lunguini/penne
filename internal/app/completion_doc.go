package app

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/markdown"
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
	completionDocRight     = 20 // room enough on the list's right, narrower than it likes
)

// completionPanel is the side panel's state: the item it is for, the
// pause before it is asked, and what it shows once ready.
type completionPanel struct {
	item   int // the item's index in completion.items, -1: none
	wait   *flatte.Scope
	ready  bool
	detail string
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
	if first, ok := firstCodeLine(doc); ok && detail != "" && strings.HasSuffix(strings.TrimSpace(first), detail) {
		detail = "" // the documentation shows it (a template's expansion)
	}
	return completionPanel{detail: detail, text: docTextOf(doc, info.md)}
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

// completionPanelView is the side panel beside the list (listW wide, its
// left edge left columns from the frame's): on its right, narrowed to the
// room there when that is room enough, else on its left
// (kit.Popover.Beside); as tall as what it says up to completionDocRows
// lines, then scrolling. nil while there is nothing to show, or no room.
func (s *State) completionPanelView(left float64, listW, frameW int, g bool) layout.Node {
	p := &s.completion.panel
	if !p.ready || p.detail == "" && len(p.text.doc.Blocks) == 0 {
		return nil
	}
	tab := s.tabStops().Width()
	doc := expandCodeTabs(p.text.doc, tab)
	content := max(p.text.width, codeWidth(doc)+2) // the widest line, in columns (a code box's inset)
	for line := range strings.SplitSeq(p.detail, "\n") {
		content = max(content, utf8.RuneCountInString(line))
	}
	// The side whose room fits it, the right first; else the side with
	// more room, the panel as wide as that, its code wrapped.
	natural := min(max(content+4, completionDocMin), completionDocColumns)
	right, leftRoom := frameW-int(math.Ceil(left))-listW-1, int(left)-1
	width := natural
	switch {
	case right >= natural, leftRoom >= natural:
	case max(right, leftRoom) >= completionDocRight:
		width = max(right, leftRoom)
	default:
		return nil // no room beside the list
	}
	var body []layout.Node
	if p.detail != "" {
		body = append(body, layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1, PadTop: 1, PadBottom: 1},
			Text: p.detail, Style: layout.TextStyle{Role: layout.TextCode}, Wrap: true})
	}
	if len(doc.Blocks) > 0 {
		if len(body) > 0 {
			body = append(body, layout.Rule{Hairline: true})
		}
		body = append(body, s.docBlocks(wrapCode(doc, width-6, tab), g, idCompletionDocBlocks))
	}
	scroll := s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: idCompletionDocScroll, W: layout.Grow(1)}, MaxH: layout.Fixed(completionDocRows),
		Child: layout.Col{NodeBase: layout.NodeBase{ID: idCompletionDocContent}, Children: body},
	}, p.scroll)
	return kit.Popover{ID: idCompletionDoc, Anchor: idCompletion, Beside: true, Width: layout.Fixed(width), Children: []layout.Node{scroll}}.Layout()
}

// expandCodeTabs is doc with its code blocks' tabs as spaces to the next
// stop (tab wide), so their width is what is drawn; doc is not changed.
func expandCodeTabs(doc markdown.Doc, tab int) markdown.Doc {
	return mapCode(doc, func(lines []string) []string {
		out := make([]string, len(lines))
		for i, line := range lines {
			var b strings.Builder
			col := 0
			for _, r := range line {
				if r == '\t' {
					n := tab - col%max(tab, 1)
					b.WriteString(strings.Repeat(" ", n))
					col += n
					continue
				}
				b.WriteRune(r)
				col++
			}
			out[i] = b.String()
		}
		return out
	})
}

// codeWidth is the widest line of doc's code blocks, in columns.
func codeWidth(doc markdown.Doc) int {
	w := 0
	mapCode(doc, func(lines []string) []string {
		for _, line := range lines {
			w = max(w, utf8.RuneCountInString(line))
		}
		return lines
	})
	return w
}

// wrapCode is doc with its code blocks' lines longer than columns broken
// (at a space where there is one), each part after the first indented a
// tab (tab wide) past its line's own indentation: a preview shows all of
// its code, never cut at the panel's edge. doc is not changed.
func wrapCode(doc markdown.Doc, columns, tab int) markdown.Doc {
	return mapCode(doc, func(lines []string) []string {
		var out []string
		for _, line := range lines {
			indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
			cont := indent + strings.Repeat(" ", tab)
			first := true
			for {
				lead := ""
				if !first {
					lead = cont
				}
				room := columns - utf8.RuneCountInString(lead)
				rs := []rune(line)
				if len(rs) <= room || room < 8 {
					out = append(out, lead+line)
					break
				}
				cut := room
				if sp := strings.LastIndex(string(rs[:room]), " "); sp > len(indent) {
					cut = utf8.RuneCountInString(string(rs[:room])[:sp+1])
				}
				out = append(out, lead+strings.TrimRight(string(rs[:cut]), " "))
				line, first = strings.TrimLeft(string(rs[cut:]), " "), false
			}
		}
		return out
	})
}

// mapCode is doc with each code block's lines (its own, nested ones
// included) replaced by f's; f's lines are drawn plain (no highlight
// spans). doc is not changed.
func mapCode(doc markdown.Doc, f func([]string) []string) markdown.Doc {
	var walk func([]markdown.Block) []markdown.Block
	walk = func(blocks []markdown.Block) []markdown.Block {
		out := slices.Clone(blocks)
		for i := range out {
			if out[i].Kind == markdown.Code {
				out[i].Lines, out[i].Spans = f(out[i].Lines), nil
			}
			if len(out[i].Blocks) > 0 {
				out[i].Blocks = walk(out[i].Blocks)
			}
		}
		return out
	}
	doc.Blocks = walk(doc.Blocks)
	return doc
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
