package app

import (
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

// Go to Line (⌘L): a prompt under the title bar for a line, or a line and
// a column, with the line it names shown under it, as IntelliJ's ⌘L has.
// Enter goes there as a jump, so Go Back returns.
const (
	idGoToLineAnchor = "gotoline.anchor"
	idGoToLinePanel  = "gotoline.panel"
	idGoToLineField  = "gotoline.field"
	goToLineColumns  = 60 // the prompt's width, at most
	goToLinePoints   = 420
)

type goToLinePrompt struct {
	open  bool
	path  string
	query flatui.TextField
}

// openGoToLine asks for a line of the current file.
func (s *State) openGoToLine(_ flatte.Effects[State]) {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	s.closeOverlay()
	s.focus.Select(int(PaneEditor))
	s.goToLine = goToLinePrompt{open: true, path: f.path}
}

func (s *State) closeGoToLine() {
	s.cancelFieldPaste(&s.goToLine.query)
	s.goToLine = goToLinePrompt{}
}

func (s *State) goToLineKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	switch {
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		s.closeGoToLine()
	case k.Key == flatte.KeyEnter && k.Mod == 0:
		s.goToLineAccept(fx)
	default:
		s.inputEvent(k, fx)
	}
}

func (s *State) goToLineMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	switch {
	case m.Target == idGoToLineField:
		s.inputEvent(m, fx)
	case m.Button != flatte.MouseLeft:
	case m.Action != flatte.MousePress && m.Action != flatte.MouseRelease:
	case m.Target == idGoToLinePanel:
	default:
		s.closeGoToLine()
	}
}

// goToLineAccept goes to the line the query names, when it names one: a
// number past the end is the last line, a column past the line's end its
// last character.
func (s *State) goToLineAccept(fx flatte.Effects[State]) {
	p := s.goToLine
	f := s.currentFile()
	s.closeGoToLine()
	if !f.ready() || strings.TrimSpace(p.query.Value) == "" {
		return
	}
	line, col, ok := parseLineQuery(p.query.Value, f.doc.Lines())
	if !ok {
		s.notice = "Go to Line takes a line number, or line:column"
		return
	}
	if col > 0 {
		col = f.doc.Tabs().ColAt(f.doc.Line(line-1), col-1) + 1 // a display column, as the line shows it
	}
	s.openAt(place{path: p.path, line: line, col: col}, fx)
}

// parseLineQuery reads "12" or "12:34" (a dot for the colon too) as the
// line and the display column, both from 1, the line kept to the lines
// there are (col 0: none).
func parseLineQuery(text string, lines int) (line, col int, ok bool) {
	text = strings.TrimSpace(text)
	if i := strings.IndexAny(text, ":."); i >= 0 {
		var err error
		if col, err = strconv.Atoi(text[i+1:]); err != nil || col < 0 {
			return 0, 0, false
		}
		text = text[:i]
	}
	line, err := strconv.Atoi(text)
	if err != nil || line < 0 {
		return 0, 0, false
	}
	return min(max(line, 1), lines), col, true
}

// goToLineHint is what the prompt says under its field: the line the query
// names and its text, or why it names none.
func (s *State) goToLineHint() string {
	p := &s.goToLine
	f := s.currentFile()
	if !f.ready() {
		return ""
	}
	text := strings.TrimSpace(p.query.Value)
	if text == "" {
		return "Line " + strconv.Itoa(f.doc.Cursor().Line+1) + " of " + strconv.Itoa(f.doc.Lines())
	}
	line, col, ok := parseLineQuery(text, f.doc.Lines())
	if !ok {
		return "A line number, or line:column"
	}
	hint := "Line " + strconv.Itoa(line) + " of " + strconv.Itoa(f.doc.Lines())
	if col > 0 {
		hint += ", column " + strconv.Itoa(col)
	}
	if source := strings.TrimSpace(f.doc.Line(line - 1)); source != "" {
		hint += "  ·  " + source
	}
	return hint
}

// goToLinePanel is the prompt: its field, and the hint under it.
func (s *State) goToLinePanel(frameW int, g bool) layout.Node {
	in := s.goToLine.query.Layout(idGoToLineField, true)
	in.Placeholder = "Line, or line:column"
	return kit.Popover{ID: idGoToLinePanel, Anchor: idGoToLineAnchor, Width: promptWidth(frameW, g), Field: in, Footer: s.goToLineHint()}.Layout()
}

// promptWidth is the width of a one-line prompt (narrower than a picker):
// goToLineColumns, less in a narrow frame, and at most goToLinePoints in
// a window.
func promptWidth(frameW int, g bool) layout.Size {
	w := layout.Fixed(min(goToLineColumns, max(frameW-8, 20)))
	if g {
		w = w.AtMost(goToLinePoints)
	}
	return w
}

// openGoToSymbol opens the launcher on the project's symbols, as typing
// "#" there does: IntelliJ's ⌘O and ⌥⌘O go to a class and a symbol, and
// Penne's symbols are both.
func (s *State) openGoToSymbol(fx flatte.Effects[State]) {
	s.openQuickMode(quickProjectSymbols)
	s.quick.query.InsertText("#")
	s.rerank(fx)
}
