package app

import (
	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
)

// Large-file mode: a file past these limits opens without what costs more
// than it is worth on that much text (highlighting, language servers,
// inlay hints, the structure, indent guides, soft wrap); editing stays as
// it is. A bar over the code says so, and Turn on anyway lifts it for that
// file while Penne runs.
const (
	largeBytes     = 5 << 20 // the text's size, line breaks not counted
	largeLines     = 100_000
	largeLineChars = 50_000 // one line this long (minified code, a data dump)
)

const idLargeOn = "large.on"

// largeText reports whether t is past a limit of large-file mode.
func largeText(t buffer.Text) bool {
	if t.Len() > largeBytes || t.Lines() > largeLines {
		return true
	}
	for i := range t.Lines() {
		if len(t.Line(i)) > largeLineChars {
			return true
		}
	}
	return false
}

// light reports a file in large-file mode: large, and not turned on anyway.
func (f *openFile) light() bool { return f != nil && f.large && !f.largeOn }

// syntaxOn reports whether f's syntax tree (strings and comments, brackets)
// may be read while typing: not in large-file mode.
func (s *State) syntaxOn(f *openFile) bool { return !f.light() }

// largeBar says the file is in large-file mode, with the way out.
func (v paneView) largeBar(g bool) layout.Node {
	h, btnH := layout.Fixed(1), layout.Fixed(1)
	if g {
		h, btnH = layout.BarSize(), layout.ControlSize()
	}
	return layout.Row{NodeBase: layout.NodeBase{H: h, PadLeft: 1, PadRight: 1, Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: "Large file: some features are off", Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorMuted}, Truncate: true},
		layout.Button{
			NodeBase: layout.NodeBase{ID: v.id(idLargeOn), H: btnH, PadLeft: 1, PadRight: 1, Tooltip: "Highlighting, language servers, inlay hints and guides: slower on a file this size", Box: layout.Box{Round: true, Interactive: true}},
			Label:    "Turn on anyway", Style: layout.TextStyle{Color: layout.ColorAccent}, Plain: true,
		},
	}}
}

// largeClick handles a press on the bar's button.
func (s *State) largeClick(target string, fx flatte.Effects[State]) bool {
	if target != idLargeOn {
		return false
	}
	if f := s.currentFile(); f.light() {
		s.turnOnLarge(f.openFile, fx)
	}
	s.focus.Select(int(PaneEditor))
	return true
}

// turnOnLarge lifts large-file mode for f: it is highlighted and its server
// told of it from the next frame on.
func (s *State) turnOnLarge(f *openFile, fx flatte.Effects[State]) {
	f.largeOn = true
	f.colors, f.coloring = colorsFor(f.path, f.doc.Text(), f.lang), false
	s.ensureStructure(f, fx)
	s.colorize(f, fx)
}
