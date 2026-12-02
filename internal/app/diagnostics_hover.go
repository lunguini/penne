package app

import (
	"image/color"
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
}

func (s *State) stopDiagnosticHover() {
	if s.diagnosticHover.scope != nil {
		s.diagnosticHover.scope.Cancel()
	}
	s.diagnosticHover = diagnosticHoverState{}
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
	x, y, _, ok := v.positionPoint(h.anchor, g)
	if !ok {
		return nil
	}
	mark := layout.Col{NodeBase: layout.NodeBase{
		ID: idDiagnosticAnchor, Overlay: true, Anchor: v.id(idEditorBody), At: &layout.Point{X: x, Y: y},
		W: layout.Fixed(1), H: layout.Fixed(1), NoPadding: true, Box: layout.Box{Background: color.Transparent},
	}}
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
		heading := layout.Row{NodeBase: layout.NodeBase{H: layout.RowSize(), Gap: 1, PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{
			layout.Label{Text: severity.noun, Style: layout.TextStyle{Color: severityColor(item.severity), Bold: true}},
			layout.Label{Text: strings.Join(meta, " · "), Style: layout.TextStyle{Role: layout.TextMeta}, Truncate: true},
		}}
		children = append(children, heading,
			layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1, PadBottom: 1}, Text: item.message, Wrap: true})
		if i+1 < len(h.items) {
			children = append(children, layout.Rule{})
		}
	}
	return []layout.Node{mark, kit.Popover{ID: idDiagnosticPanel, Anchor: idDiagnosticAnchor, Width: pickerWidth(frameW, g), Children: children}.Layout()}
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

func (s *State) hideDiagnosticOnScroll(m flatte.MouseEvent) {
	if m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown {
		s.hideDiagnosticOnKey()
	}
}
