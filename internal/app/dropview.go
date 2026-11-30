package app

import (
	"image/color"
	"strconv"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// dropAnchorPrefix starts the ID of the zero-height node a drop preview is
// anchored to: at a pane's top, so an overlay anchored to it lands there.
const (
	dropAnchorPrefix = "drop.anchor:"
	dropLayerID      = "drop.layer"
	dropHalfID       = "drop.half"
)

// overlayInk is fully transparent but not color.Transparent: a GUI then
// treats the box as its overlay layer's own decoration and paints it (nothing,
// at alpha 0) instead of clearing the layer, so the pane shows through. A
// terminal never draws these previews.
var overlayInk = color.NRGBA{R: 1, A: 0}

// dropView adds the drop preview to a pane: an insertion line in its tab
// strip, or a translucent half-pane with an accent edge for a split. The
// line is immediate; the split preview waits for the pointer to settle.
func (s *State) dropView(hint tabDrop, box layout.Col, g bool, pal *theme.Palette) layout.Node {
	switch {
	case hint.zone == dropStrip:
		x, ok := s.slotX(hint.pane, hint.slot)
		if !ok {
			return box
		}
		strip := s.paneStripRect(hint.pane)
		x = min(max(x-float64(strip.X), 0), float64(max(strip.W-1, 0))) // the anchor row is in the pane
		anchor := dropAnchorPrefix + box.ID
		box.Children = append([]layout.Node{s.dropAnchorRow(anchor, x)}, box.Children...)
		box.Children = append(box.Children, s.dropMarker(anchor, hint.pane, g, pal))
		return box
	case hint.zone != dropNone && hint.settled && g:
		anchor := dropAnchorPrefix + box.ID
		box.Children = append([]layout.Node{s.dropAnchorRow(anchor, 0)}, box.Children...)
		if hl := s.dropPaneHighlight(anchor, hint.zone, box.ID, pal); hl != nil {
			box.Children = append(box.Children, hl)
		}
		return box
	}
	return box
}

// dropAnchorRow is a zero-height row whose ID'd end sits at the pane's top,
// x from its left: an overlay anchored to it lands there. x is in the
// layout's units, relative to the strip.
func (s *State) dropAnchorRow(id string, x float64) layout.Node {
	n := int(max(x, 0))
	return layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(0), NoPadding: true}, Children: []layout.Node{
		&layout.Spacer{NodeBase: layout.NodeBase{W: layout.Fixed(n)}},
		layout.Col{NodeBase: layout.NodeBase{ID: id, W: layout.Fixed(1), H: layout.Fixed(0)}},
	}}
}

// slotX is where the line for slot falls in pane's strip: between the tabs
// before and after it, or at an end. It is in the layout's units.
func (s *State) slotX(pane, slot int) (float64, bool) {
	if slot < 0 {
		return 0, false
	}
	rects := s.visibleTabRects(pane)
	if slot > len(rects) || len(rects) == 0 {
		return 0, false
	}
	if slot == 0 {
		return float64(rects[0].X), true
	}
	if slot == len(rects) {
		return float64(rects[len(rects)-1].X + rects[len(rects)-1].W), true
	}
	return (float64(rects[slot-1].X+rects[slot-1].W) + float64(rects[slot].X)) / 2, true
}

// dropMarker is the insertion line between tabs: a thin accent bar over the
// strip at the slot.
func (s *State) dropMarker(anchor string, pane int, g bool, pal *theme.Palette) layout.Node {
	strip := s.paneStripRect(pane)
	w, h := layout.Fixed(1), layout.Fixed(max(strip.H, 1))
	if g {
		w = layout.Points(2) // a window's line is finer than a cell
	}
	return layout.Col{NodeBase: layout.NodeBase{
		Overlay: true, Anchor: anchor, W: w, H: h, NoPadding: true,
		Box: layout.Box{Background: pal.Accent},
	}}
}

// dropPaneHighlight is the split preview: the pane's translucent half (or
// all of it, for a drop into the pane) with an accent edge, on a layer that
// lets the pane show through.
func (s *State) dropPaneHighlight(anchor string, zone dropZone, paneID string, pal *theme.Palette) layout.Node {
	r, ok := s.splitRects[paneID]
	if !ok || r.W <= 0 || r.H <= 0 {
		return nil
	}
	ow, oh := r.W, r.H
	size := layout.Fixed
	box := layout.Box{
		Background:  color.NRGBA{R: pal.Accent.R, G: pal.Accent.G, B: pal.Accent.B, A: 40},
		Border:      layout.BorderNormal,
		BorderColor: pal.Accent,
	}
	fill := func(w, h layout.Size) layout.Node {
		return layout.Col{NodeBase: layout.NodeBase{ID: dropHalfID, W: w, H: h, NoPadding: true, Box: box}}
	}
	spacer := &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}}
	var inside layout.Node
	switch zone {
	case dropInto:
		inside = fill(layout.Grow(1), layout.Grow(1))
	case dropLeft:
		inside = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}, Children: []layout.Node{fill(layout.Grow(1), layout.Grow(1)), spacer}}
	case dropRight:
		inside = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}, Children: []layout.Node{spacer, fill(layout.Grow(1), layout.Grow(1))}}
	case dropTop:
		inside = layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}, Children: []layout.Node{fill(layout.Grow(1), layout.Grow(1)), spacer}}
	case dropBottom:
		inside = layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}, Children: []layout.Node{spacer, fill(layout.Grow(1), layout.Grow(1))}}
	default:
		return nil
	}
	return layout.Col{NodeBase: layout.NodeBase{
		ID: dropLayerID, Overlay: true, Anchor: anchor, W: size(ow), H: size(oh), NoPadding: true,
		Box: layout.Box{Background: overlayInk},
	}, Children: []layout.Node{inside}}
}

// dragGhost is the dragged tab lifted off the strip, following the pointer.
// It is a window's: a terminal has no layer that lets the strip show through.
func (s *State) dragGhost(g bool, pal *theme.Palette) layout.Node {
	d := s.tabDrag
	if !g || !d.hold.moved || d.at < 0 || d.at >= len(s.activeTabs()) {
		return nil
	}
	w, h := d.rect.W, d.rect.H
	if w <= 0 || h <= 0 {
		if r, ok := s.rects[s.paneLayoutID(s.pane, tabPrefix+strconv.Itoa(d.at))]; ok {
			w, h = r.W, r.H
		}
	}
	if w <= 0 || h <= 0 {
		return nil
	}
	// Below and right of the pointer, so the insertion line under the
	// pointer stays visible.
	x := max(d.x+1, 0)
	y := max(d.y+1, 0)
	ghost := layout.Col{
		NodeBase: layout.NodeBase{
			W: layout.Fixed(w), H: layout.Fixed(h),
			PadLeft: 1, PadRight: 1, NoPadding: true,
			Box: layout.Box{
				Background:  color.NRGBA{R: pal.Raised.R, G: pal.Raised.G, B: pal.Raised.B, A: 255},
				Border:      layout.BorderRounded,
				BorderColor: pal.Accent,
			},
		},
		Align:    layout.AlignCenter,
		Children: []layout.Node{s.dragGhostFace()},
	}
	return layout.Col{NodeBase: layout.NodeBase{
		Overlay: true, W: layout.Grow(1), H: layout.Grow(1), NoPadding: true,
		Box: layout.Box{Background: overlayInk},
	}, Children: []layout.Node{
		layout.Col{NodeBase: layout.NodeBase{H: layout.Fixed(int(y)), NoPadding: true}},
		layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(h), NoPadding: true}, Children: []layout.Node{
			layout.Col{NodeBase: layout.NodeBase{W: layout.Fixed(int(x)), NoPadding: true}},
			ghost,
		}},
	}}
}

// dragGhostFace is the lifted tab's title, as the strip draws it.
func (s *State) dragGhostFace() layout.Node {
	tab := s.activeTabs()[s.tabDrag.at]
	style := layout.TextStyle{}
	if tab.terminal == nil && tab.preview {
		style = layout.TextStyle{Italic: true}
	}
	return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Icon{Name: s.tabIcon(tab), Style: layout.TextStyle{Color: layout.ColorSecondary}},
		layout.Label{Text: s.tabDrag.label, Style: style, Truncate: true},
	}}
}

// ShowTabDragForSnapshot poses a tab drag for the offscreen snapshot
// command, which has no input loop. kind is a split zone (left, right, top,
// bottom, into), "strip" for an insertion line, or "ghost" for the dragged
// tab alone.
func (s *State) ShowTabDragForSnapshot(kind string) {
	if len(s.panes) == 1 {
		s.splitEditor(dropRight)
	}
	if len(s.panes) < 2 {
		return
	}
	if len(s.panes[1].tabs) == 1 {
		s.panes[1].tabs = append(s.panes[1].tabs, paneTab{path: "other.txt"})
	}
	s.pane = 0
	s.panes[0].shown = 0
	label, _ := s.tabFace(s.panes[0].tabs[0], s.panes[0].tabs)
	s.tabDrag = tabDrag{
		hold: pointerHold{held: true, moved: true},
		at:   0,
		rect: layout.Rect{W: 16, H: 1},
		x:    40, y: 12,
		label: label,
	}
	s.drop = tabDrop{pane: 1, zone: dropStrip, slot: 1, settled: true}
	switch kind {
	case "none":
		s.tabDrag, s.drop = tabDrag{}, tabDrop{}
	case "ghost":
		s.drop = tabDrop{}
	case "left":
		s.drop = tabDrop{pane: 1, zone: dropLeft, settled: true}
	case "right":
		s.drop = tabDrop{pane: 1, zone: dropRight, settled: true}
	case "top":
		s.drop = tabDrop{pane: 1, zone: dropTop, settled: true}
	case "bottom":
		s.drop = tabDrop{pane: 1, zone: dropBottom, settled: true}
	case "into":
		s.drop = tabDrop{pane: 1, zone: dropInto, settled: true}
	}
}
