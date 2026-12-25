package app

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
)

// Resting on the code shows what is known of it: its problems, and under
// them the type and documentation of the name there, which the language
// server is asked for once the pointer has rested (Editor ▸ Documentation on
// hover; Quick Documentation asks the same of the caret).
const (
	diagnosticHoverDelay = 500 * time.Millisecond
	idDiagnosticAnchor   = "diagnostic.anchor"
	idDiagnosticPanel    = "diagnostic.panel"
	idDiagnosticScroll   = idDiagnosticPanel + ".scroll"  // what is said, when it does not fit
	idDiagnosticContent  = idDiagnosticPanel + ".content" // the scrolled column
	idDiagnosticDoc      = idDiagnosticPanel + ".doc:"
)

type diagnosticHoverState struct {
	scope    *flatte.Scope
	file     *openFile
	pane     int
	line     int
	pointerX int
	pointerY int
	anchor   buffer.Pos
	items    []diagnostic
	link     string  // where the link under the pointer leads
	word     [2]int  // the name under the pointer, in bytes of the line; none: equal
	version  uint64  // the document's, which doc is of
	doc      docText // the name's documentation; none yet, or none at all: no blocks
	popup    bool
	scroll   glide // what is scrolled past, when it does not fit
}

// says reports that the hover has something to show.
func (h *diagnosticHoverState) says() bool {
	return len(h.items) > 0 || len(h.doc.doc.Blocks) > 0 || h.link != ""
}

func (s *State) stopDiagnosticHover() {
	if s.diagnosticHover.scope != nil {
		s.diagnosticHover.scope.Cancel()
	}
	s.diagnosticHover = diagnosticHoverState{}
}

// recheckDiagnosticHover closes the hover, open or on its way, when f was
// told of its problems again and one it is about is no longer among them.
// Told the same, as servers do whenever another file changes, it stays.
func (s *State) recheckDiagnosticHover(f *openFile) {
	h := &s.diagnosticHover
	if h.file != f {
		return
	}
	now := f.diagnostics.line(h.line)
	for _, item := range h.items {
		if !slices.ContainsFunc(now, func(d diagnostic) bool { return d.sameAs(item) }) {
			s.stopDiagnosticHover()
			return
		}
	}
}

func (s *State) diagnosticItemsAt(f *openFile, line, col, x int) []diagnostic {
	items := f.diagnostics.line(line)
	if x < s.gutterCols(f.doc.Lines()) {
		return append([]diagnostic(nil), items...)
	}
	var under []diagnostic
	for _, item := range items {
		if item.from < item.to && col >= item.from && col < item.to {
			under = append(under, item)
		}
	}
	return under
}

func (s *State) diagnosticPopover(frameW int, g bool) []layout.Node {
	h := &s.diagnosticHover
	if !h.popup || h.file == nil || h.file != s.currentFile().openFile || s.hoverOff() || !h.says() {
		return nil
	}
	v := s.paneView(h.pane)
	x, y, lineH, ok := v.positionPoint(h.anchor, g)
	if !ok {
		return nil
	}
	mark := v.pointAnchor(idDiagnosticAnchor, x, y)
	var children []layout.Node
	for i, item := range h.items {
		severity := severities[severityAt(item.severity)]
		meta := make([]string, 0, 2)
		if item.source != "" {
			meta = append(meta, item.source)
		}
		if item.code != "" {
			meta = append(meta, item.code)
		}
		heading := layout.Row{NodeBase: layout.NodeBase{H: layout.RowSize(), Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
			layout.Label{Text: severity.noun, Style: layout.TextStyle{Color: severityColor(item.severity), Bold: true}},
			layout.Label{Text: strings.Join(meta, " · "), Style: layout.TextStyle{Role: layout.TextMeta}, Truncate: true},
		}}
		children = append(children, heading,
			layout.Label{NodeBase: layout.NodeBase{PadBottom: 1}, Text: item.message, Wrap: true})
		if i+1 < len(h.items) {
			children = append(children, layout.Rule{})
		}
	}
	width := pickerWidth(frameW, g)
	if h.link != "" {
		children = append(children, layout.Label{Text: h.link, Truncate: true})
		if len(h.items) == 0 {
			width = layout.Fixed(infoWidth(ansi.StringWidth(h.link), v.body.W))
		}
	}
	if doc := h.doc; len(doc.doc.Blocks) > 0 && h.version == h.file.doc.Version() {
		if len(children) > 0 {
			children = append(children, layout.Rule{Hairline: true})
		}
		if len(h.items) == 0 { // as wide as what it says, as Quick Documentation is
			cells := infoWidth(max(doc.width, ansi.StringWidth(h.link)), v.body.W)
			width = layout.Fixed(cells)
			x = max(min(x, float64(v.body.W-cells)), 0)
			mark = v.pointAnchor(idDiagnosticAnchor, x, y)
		}
		said := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: s.docNodes(doc.doc, g, idDiagnosticDoc)}
		if g { // clear of the border, as a problem's text is
			said.PadBottom = 1
		}
		children = append(children, said)
	}
	if len(children) == 0 {
		return nil
	}
	// Taller than the room beside the line (above or below it, inside the
	// border; the editor's rows, as positionPoint has them), the problems
	// scroll; shorter, the Scroll is as tall as they are, as the host
	// measures them.
	room := max(int(max(y, float64(v.rows)-y-lineH))-2, 1)
	children = []layout.Node{s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: idDiagnosticScroll, W: layout.Grow(1)}, MaxH: layout.Fixed(room),
		Child: layout.Col{NodeBase: layout.NodeBase{ID: idDiagnosticContent}, Children: children},
	}, h.scroll)}
	return []layout.Node{mark, kit.Popover{ID: idDiagnosticPanel, Anchor: idDiagnosticAnchor, Width: width, Inset: true, Children: children}.Layout()}
}

// hoverOff reports something over the code that a hover would be in the way
// of: a dialog, a menu, a list or an answer at the caret.
func (s *State) hoverOff() bool {
	return s.activeOverlay() != overlayNone || s.completion.open || s.quickFix.open || s.docInfo.open
}

// nameAt is the name at byte column col of line, which a pointer past its
// end is not on.
func nameAt(line string, col int) (word [2]int) {
	if col < len(line) {
		if r, _ := utf8.DecodeRuneInString(line[max(col, 0):]); buffer.WordRune(r) {
			word[0], word[1], _ = wordRange(line, col)
		}
	}
	return word
}

func (s *State) hoverDiagnosticAt(m flatte.MouseEvent, fx flatte.Effects[State]) {
	s.hoverCode = codeHover{}
	h := &s.diagnosticHover
	if h.popup && (m.Target == idDiagnosticPanel || m.Target == idDiagnosticAnchor || strings.HasPrefix(m.Target, idDiagnosticPanel+".")) {
		return // the pointer may enter the popover to read it
	}
	if m.Target != idEditorBody || m.Action == flatte.MouseRelease || m.Button != flatte.MouseNone || s.hoverOff() {
		s.stopDiagnosticHover()
		return
	}
	f := s.currentFile().openFile
	if f == nil || !f.ready() {
		s.stopDiagnosticHover()
		return
	}
	x, y := s.codeCell(m, m.TargetRect)
	p := s.posAt(x, y)
	s.hoverCode = codeHover{file: f, pos: p}
	items := s.diagnosticItemsAt(f, p.Line, p.Col, x)
	inGutter := x < s.gutterCols(f.doc.Lines())
	var word [2]int
	if svc := s.servingService(f); !inGutter && svc != nil && !s.settings.cfg.Editor.NoHoverDocs {
		word = nameAt(f.doc.Line(p.Line), p.Col)
	}
	leads := ""
	if link, ok := codeLinkAt(f, p); ok && !inGutter && link.leads() {
		if leads = s.linkSays(link); leads != "" {
			word = [2]int{link.from, link.to}
		}
	}
	if len(items) == 0 && word[0] == word[1] {
		s.stopDiagnosticHover()
		return
	}
	if h.file == f && h.line == p.Line && h.version == f.doc.Version() {
		if h.pointerX == m.X && h.pointerY == m.Y {
			return
		}
		if h.popup && word[0] < word[1] && h.word == word && slices.EqualFunc(h.items, items, diagnostic.sameAs) {
			return // still on the name it is about
		}
	}
	s.stopDiagnosticHover()
	scope := flatte.NewScope(fx, "diagnostic.hover")
	anchorCol := p.Col
	switch {
	case inGutter:
		v := s.paneView(s.pane)
		anchorCol = v.atDisplayCol(p.Line, s.activePane().left)
	case word[0] < word[1]:
		anchorCol = word[0]
	}
	s.diagnosticHover = diagnosticHoverState{
		scope: scope, file: f, pane: s.pane, line: p.Line,
		pointerX: m.X, pointerY: m.Y,
		anchor: buffer.Pos{Line: p.Line, Col: anchorCol}, items: items, link: leads, word: word, version: f.doc.Version(),
	}
	_ = flatte.ScopeEvery(scope, fx, diagnosticHoverDelay, func(s *State, _ time.Time) {
		if s.diagnosticHover.scope != scope {
			return
		}
		if s.currentFile().openFile != f || s.hoverOff() || len(items) > 0 && f.diagnostics.version != f.lspVersion || s.diagnosticHover.version != f.doc.Version() {
			s.stopDiagnosticHover()
			return
		}
		s.diagnosticHover.scope.Cancel()
		s.diagnosticHover.scope = nil
		s.diagnosticHover.popup = true
		s.askHoverDoc(fx)
	})
}

// askHoverDoc asks the language server about the name the pointer rests on;
// what it says shows under the name's problems. No answer is no word.
func (s *State) askHoverDoc(fx flatte.Effects[State]) {
	h := &s.diagnosticHover
	f, version := h.file, h.version
	svc := s.servingService(f)
	if h.word[0] == h.word[1] || svc == nil {
		return
	}
	s.syncLanguageText(svc, f)
	at := buffer.Pos{Line: h.line, Col: h.word[0]}
	query, service := lsp.PositionQuery{URI: s.fileURI(f.path), Version: f.lspVersion, At: lsp.TextPosition(f.doc.Text(), at)}, svc.service
	flatte.Latest(fx, "edit.hover", func(ctx context.Context) (docAnswer, error) {
		return hoverAnswer(ctx, service, query)
	}, func(s *State, res docAnswer, err error) {
		h := &s.diagnosticHover
		if err != nil || res.empty(docDocumentation) || !h.popup || h.file != f || h.version != version || h.line != at.Line || h.word[0] != at.Col {
			return
		}
		h.doc = res.docs[0]
	})
}

func (s *State) hideDiagnosticOnKey() {
	if s.diagnosticHover.popup || s.diagnosticHover.scope != nil {
		s.stopDiagnosticHover()
	}
}

// diagnosticWheel scrolls the popover's problems by the wheel over them
// and reports that it took the event; a wheel elsewhere closes it.
func (s *State) diagnosticWheel(m flatte.MouseEvent) bool {
	if !isWheel(m.Button) {
		return false
	}
	if h := &s.diagnosticHover; h.popup && (m.Target == idDiagnosticPanel || strings.HasPrefix(m.Target, idDiagnosticPanel+".")) {
		s.glideBy(&h.scroll, m, idDiagnosticScroll, idDiagnosticContent)
		return true
	}
	s.hideDiagnosticOnKey()
	return false
}

// ProblemsForSnapshot shows the caret line's problems in the hover, as
// a rested pointer would (with the language server's diagnostics).
func (s *State) ProblemsForSnapshot() { s.problemsShot = true }

// problemsNow opens the hover on the caret line's problems for the
// snapshot.
func (s *State) problemsNow() {
	f := s.currentFile()
	if !s.problemsShot || !f.ready() {
		return
	}
	caret := f.doc.Cursor()
	if items := f.diagnostics.line(caret.Line); len(items) > 0 {
		s.diagnosticHover = diagnosticHoverState{file: f.openFile, pane: s.pane, line: caret.Line, anchor: caret, items: items, popup: true}
	}
}
