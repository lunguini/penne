package app

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/term"
)

// A commit git did not make (a hook refused it) says so in the Commit pane
// with the end of what was printed, which mostly says why. All of it opens
// in a tab, where the places it names are links.

// outputTab is that tab. A language server's log is one too (serverlog.go).
const outputTab = "\x00output"

// outputOf is the page of lines a tab shows (nil: another tab).
func (s *State) outputOf(tab string) *outputPage {
	switch tab {
	case outputTab:
		return s.output
	case serverLogTab:
		return s.serverLog.page
	}
	return nil
}

// Layout IDs of the failed commit and of its output's tab.
const (
	idCommitOutput   = "commit.output" // Show Output
	idOutputView     = "output.view"
	idOutputContent  = "output.content"
	outputLinkPrefix = "output.link:" // <line>:<which of the line's places>
)

const (
	failedLines = 6    // of the output in the Commit pane, at most
	outputCut   = 2000 // a line's runes that are shown
)

// outputPage is the output's tab.
type outputPage struct {
	lines  []string        // tabs expanded
	places [][]term.Placed // what each line names, found once: lines do not change after
	top    string          // the repository's: what relative places are from
	pos    int             // the first line shown
	list   flatui.List     // the line ↩ opens the first place of
}

// commitFailed keeps what a failed commit printed, and shows it in the tab
// when that is open.
func (s *State) commitFailed(top, output string) {
	lines := outputLines(output, codeStyle{tabs: s.tabStops()})
	s.commit.failed, s.commit.failedTop = lines, top
	s.commit.messageShown = false // a low pane scrolls to it and the message
	if s.output != nil {
		s.output = newOutputPage(lines, top)
	}
}

// outputLines is what a program printed as lines to show: no control
// characters, tabs expanded as style has them.
func outputLines(output string, style codeStyle) []string {
	var lines []string
	for line := range strings.SplitSeq(strings.Trim(agent.PlainCode(output), "\n"), "\n") {
		lines = append(lines, strings.TrimRight(ansi.Strip(renderLine(line, nil, lineSel{}, style)), " "))
	}
	return lines
}

// newOutputPage finds what each line names, and starts on the first line
// that names a place.
func newOutputPage(lines []string, top string) *outputPage {
	p := &outputPage{lines: lines, top: top, places: make([][]term.Placed, len(lines))}
	p.list.SetCount(len(lines))
	for i, line := range lines {
		p.places[i] = term.PlacesIn(line)
	}
	if i := slices.IndexFunc(p.places, func(places []term.Placed) bool { return len(places) > 0 }); i >= 0 {
		p.list.Select(i)
	}
	return p
}

// failedShown is the lines of the failed commit that the Commit pane shows:
// the last ones with something on them, fewer in a short pane.
func (s *State) failedShown() []string {
	c := &s.commit
	if c.failed == nil || c.failedTop != c.work.Top {
		return nil
	}
	room := s.paneRoom(toolCommit)
	fit := int(room) - 10 // a terminal's: beside the header, three rows, the form and its own heading
	if s.line > 0 {
		size := s.design().Size
		fit = int((room - size.Bar - 3*size.Row - 4*size.Control) / s.line)
	}
	n := min(max(fit, 2), failedLines)
	var shown []string
	for i := len(c.failed) - 1; i >= 0 && len(shown) < n; i-- {
		if strings.TrimSpace(c.failed[i]) != "" {
			shown = append(shown, c.failed[i])
		}
	}
	slices.Reverse(shown)
	return shown
}

// commitFailedRoom is the height that takes of the pane, as paneRoom has it.
func (s *State) commitFailedRoom() float64 {
	n := len(s.failedShown())
	switch {
	case s.commit.failed == nil || s.commit.failedTop != s.commit.work.Top:
		return 0
	case s.line <= 0:
		return float64(n + 1)
	}
	return s.design().Size.Control + float64(n)*s.line
}

func (s *State) commitFailedNode(g bool) layout.Node {
	if s.commit.failed == nil || s.commit.failedTop != s.commit.work.Top {
		return nil
	}
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	said := layout.Label{Text: "Commit failed", Style: layout.TextStyle{Color: layout.ColorDanger}, Truncate: true}
	head := func(label string, grow bool) layout.Node {
		base, title := layout.NodeBase{H: h, Gap: 1}, said
		if grow {
			base.W, title.W = layout.Grow(1), layout.Grow(1)
		}
		return layout.Row{NodeBase: base, Align: layout.AlignCenter, Children: []layout.Node{title,
			textAction(idCommitOutput, label, "Everything the commit printed, its files and lines as links", layout.TextStyle{Color: layout.ColorAccent}, true)}}
	}
	kids := []layout.Node{layout.Fit{Preferred: head("Show Output", true), Measure: head("Show Output", false), Fallback: head("Output", true)}}
	for _, line := range s.failedShown() {
		kids = append(kids, layout.Label{NodeBase: layout.NodeBase{Tooltip: line}, Text: line, Style: layout.TextStyle{Role: layout.TextCode}, Truncate: true})
	}
	base := layout.NodeBase{W: layout.Grow(1)}
	if g { // off the line over the form
		base.PadBottom = 1
	}
	return inset(layout.Col{NodeBase: base, Children: kids})
}

// openOutput shows the whole output in its tab.
func (s *State) openOutput(fx flatte.Effects[State]) {
	if s.commit.failed == nil {
		return
	}
	s.output = newOutputPage(s.commit.failed, s.commit.failedTop)
	s.openTab(outputTab, true, fx)
	s.focus.Select(int(PaneEditor))
}

func (s *State) dropOutput(tab string) {
	if _, ok := s.closedPage(outputTab, tab); ok {
		s.output = nil
	}
	if _, ok := s.closedPage(serverLogTab, tab); ok {
		s.dropServerLog()
	}
}

func (s *State) shownOutput() *outputPage { return s.outputOf(s.currentFile().path) }

func (v paneView) shownOutput() *outputPage { return v.state.outputOf(v.file.path) }

// outputPageAt is the output, the lines from pos that the pane has room for.
func (s *State) outputPageAt(v paneView, p *outputPage) layout.Node {
	rows := v.rows
	if rows <= 0 {
		rows = maxRenderedLines
	}
	style := layout.TextStyle{Role: layout.TextCode}
	link := layout.TextStyle{Role: layout.TextCode, Color: layout.ColorAccent, Underline: true}
	var kids []layout.Node
	for i := p.pos; i < min(p.pos+rows, len(p.lines)); i++ {
		text := []rune(p.lines[i])
		if len(text) > outputCut {
			text = append(text[:outputCut:outputCut], '…')
		}
		var runs []layout.Run
		done := 0
		for n, place := range p.places[i] {
			if place.From >= len(text) {
				break // past what the line shows
			}
			to := min(place.To, len(text))
			runs = append(runs, layout.Run{Text: string(text[done:place.From]), Style: style},
				layout.Run{Text: string(text[place.From:to]), Style: link, ID: v.id(outputLinkPrefix) + strconv.Itoa(i) + ":" + strconv.Itoa(n)})
			done = to
		}
		rest := string(text[done:])
		if len(text) == 0 {
			rest = " " // an empty line keeps its row
		}
		var line layout.Node = layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Runs: append(runs, layout.Run{Text: rest, Style: style}), Wrap: true, Selectable: true}
		if i == p.list.Cursor() && v.focused() {
			line = layout.Row{NodeBase: layout.NodeBase{Box: layout.Box{Fill: layout.FillSelection}}, Children: []layout.Node{line}}
		}
		kids = append(kids, line)
	}
	return layout.Scroll{
		NodeBase: layout.NodeBase{ID: v.id(idOutputView), W: layout.Grow(1), H: layout.Grow(1)},
		Child:    layout.Col{NodeBase: layout.NodeBase{ID: v.id(idOutputContent), W: layout.Grow(1), PanePadding: true}, Children: kids},
	}
}

// scroll moves the first line shown by n, and pos stays in the output.
func (p *outputPage) scroll(n int) { p.pos = max(min(p.pos+n, len(p.lines)-1), 0) }

// outputKey moves a line at a time or a page (the view following) and opens
// the line's place (↩).
func (s *State) outputKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	p := s.shownOutput()
	if p == nil || k.Mod != 0 {
		return false
	}
	if k.Key == flatte.KeyEnter {
		s.openOutputPlace(p, p.list.Cursor(), 0, fx)
		return true
	}
	page := max(s.editorRows-1, 1)
	p.list.SetHeight(page)
	if !p.list.Handle(idOutputView, k) {
		return false
	}
	i := p.list.Cursor()
	p.pos = max(min(p.pos, i), i-page+1)
	return true
}

func (s *State) outputClick(target string, fx flatte.Effects[State]) bool {
	at, ok := strings.CutPrefix(target, outputLinkPrefix)
	p := s.shownOutput()
	if !ok || p == nil {
		return false
	}
	line, which, _ := strings.Cut(at, ":")
	i, err := strconv.Atoi(line)
	n, err2 := strconv.Atoi(which)
	if err == nil && err2 == nil {
		s.focus.Select(int(PaneEditor))
		p.list.Select(i)
		s.openOutputPlace(p, i, n, fx)
	}
	return true
}

// openOutputPlace opens place n of line i.
func (s *State) openOutputPlace(p *outputPage, i, n int, fx flatte.Effects[State]) {
	if i < 0 || i >= len(p.lines) {
		return
	}
	places := p.places[i]
	if n < 0 || n >= len(places) {
		return
	}
	home, _ := s.deps.homeDir()
	root := s.rootAbs()
	s.openFound(linkSearch{root: root, home: home, bases: []string{filepath.Clean(p.top), root}, repos: []string{p.top, root}}, places[n].Links, fx)
}

func (s *State) mouseOutputScroll(m flatte.MouseEvent) bool {
	p := s.shownOutput()
	if p == nil || !isWheel(m.Button) || !strings.HasPrefix(m.Target, "output.") {
		return false
	}
	switch m.Button {
	case flatte.MouseWheelUp:
		p.scroll(-3)
	case flatte.MouseWheelDown:
		p.scroll(3)
	}
	return true
}
