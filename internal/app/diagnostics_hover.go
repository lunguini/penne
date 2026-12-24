package app

import (
	"slices"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
)

const (
	diagnosticHoverDelay = 500 * time.Millisecond
	idDiagnosticAnchor   = "diagnostic.anchor"
	idDiagnosticPanel    = "diagnostic.panel"
	idDiagnosticScroll   = idDiagnosticPanel + ".scroll"  // the problems, when they do not fit
	idDiagnosticContent  = idDiagnosticPanel + ".content" // the scrolled column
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
	popup    bool
	scroll   glide // the problems scrolled past, when they do not fit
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
	if !h.popup || h.file == nil || h.file != s.currentFile().openFile || s.activeOverlay() != overlayNone || s.completion.open || len(h.items) == 0 {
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

func (s *State) hoverDiagnosticAt(m flatte.MouseEvent, fx flatte.Effects[State]) {
	s.hoverCode = codeHover{}
	h := &s.diagnosticHover
	if h.popup && (m.Target == idDiagnosticPanel || m.Target == idDiagnosticAnchor || strings.HasPrefix(m.Target, idDiagnosticPanel+".")) {
		return // the pointer may enter the popover to read it
	}
	if m.Target != idEditorBody || m.Action == flatte.MouseRelease || s.completion.open {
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
	if len(items) == 0 {
		s.stopDiagnosticHover()
		return
	}
	if h.file == f && h.line == p.Line && h.pointerX == m.X && h.pointerY == m.Y {
		return
	}
	s.stopDiagnosticHover()
	scope := flatte.NewScope(fx, "diagnostic.hover")
	anchorCol := p.Col
	if x < s.gutterCols(f.doc.Lines()) {
		v := s.paneView(s.pane)
		display := f.doc.Tabs().ColAt(v.lineText(p.Line), s.activePane().left)
		anchorCol = v.toSrc(p.Line, display)
	}
	s.diagnosticHover = diagnosticHoverState{
		scope: scope, file: f, pane: s.pane, line: p.Line,
		pointerX: m.X, pointerY: m.Y,
		anchor: buffer.Pos{Line: p.Line, Col: anchorCol}, items: items,
	}
	_ = flatte.ScopeEvery(scope, fx, diagnosticHoverDelay, func(s *State, _ time.Time) {
		if s.diagnosticHover.scope != scope {
			return
		}
		if s.currentFile().openFile != f || s.activeOverlay() != overlayNone || f.diagnostics.version != f.lspVersion {
			s.stopDiagnosticHover()
			return
		}
		s.diagnosticHover.scope.Cancel()
		s.diagnosticHover.scope = nil
		s.diagnosticHover.popup = true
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
