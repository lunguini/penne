package app

import (
	"image/color"

	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

const (
	dropLayerID = "drop.layer"
	dropHalfID  = "drop.half"
	// ghostAlpha is the dragged tab's opacity: the page shows a little.
	ghostAlpha = 235
)

// dropView adds the split preview to a pane: its translucent half (or all
// of it) with an accent edge, once the pointer settles. The strip's
// insertion line is the strip's own (kit.Tabs.InsertAt, tabStripLayout).
func (s *State) dropView(hint tabDrop, box layout.Col, g bool, pal *theme.Palette) layout.Node {
	if hint.zone != dropNone && hint.zone != dropStrip && hint.settled && g {
		if hl := dropPaneHighlight(hint.zone, box.ID, pal); hl != nil {
			box.Children = append(box.Children, hl)
		}
	}
	return box
}

// dropPaneHighlight is the split preview: a see-through layer over the pane
// (anchored to it, Grow(1): its size in this frame) holding the pane's
// translucent half, or all of it for a drop into the pane.
func dropPaneHighlight(zone dropZone, paneID string, pal *theme.Palette) layout.Node {
	box := layout.Box{
		Background:  color.NRGBA{R: pal.Accent.R, G: pal.Accent.G, B: pal.Accent.B, A: 40},
		Border:      layout.BorderNormal,
		BorderColor: pal.Accent,
	}
	fill := layout.Col{NodeBase: layout.NodeBase{ID: dropHalfID, W: layout.Grow(1), H: layout.Grow(1), NoPadding: true, Box: box}}
	spacer := &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}}
	var kids []layout.Node
	across := true
	switch zone {
	case dropInto:
		kids = []layout.Node{fill}
	case dropLeft:
		kids = []layout.Node{fill, spacer}
	case dropRight:
		kids = []layout.Node{spacer, fill}
	case dropTop:
		kids, across = []layout.Node{fill, spacer}, false
	case dropBottom:
		kids, across = []layout.Node{spacer, fill}, false
	default:
		return nil
	}
	base := layout.NodeBase{
		ID: dropLayerID, Overlay: true, Anchor: paneID, At: &layout.Point{},
		W: layout.Grow(1), H: layout.Grow(1), NoPadding: true,
		Box: layout.Box{Background: color.Transparent},
	}
	if across {
		return layout.Row{NodeBase: base, Children: kids}
	}
	return layout.Col{NodeBase: base, Children: kids}
}

// dragGhost is the dragged tab lifted off the strip, following the pointer
// below and right of it, so the insertion line under the pointer stays
// visible. It is a window's: a terminal has no layer that lets the strip
// show through.
func (s *State) dragGhost(g bool, pal *theme.Palette) layout.Node {
	d := s.tabDrag
	if !g || !d.hold.moved || d.at < 0 || d.at >= len(s.activeTabs()) {
		return nil
	}
	return ghostBox(d.x, d.y, d.rect, pal, s.dragGhostFace()) // the tab as pressed (the press event's TargetRect)
}

// ghostBox is a tab dragged with the pointer at x, y, the size r it was
// pressed at, showing face.
func ghostBox(x, y float64, r layout.Rect, pal *theme.Palette, face layout.Node) layout.Node {
	w, h := r.W, r.H
	if w <= 0 || h <= 0 {
		return nil
	}
	return layout.Col{
		NodeBase: layout.NodeBase{
			Overlay: true, At: &layout.Point{X: x + 1, Y: y + 1},
			W: layout.Fixed(w), H: layout.Fixed(h),
			PadLeft: 1, PadRight: 1, NoPadding: true,
			Box: layout.Box{
				Background:  color.NRGBA{R: pal.Raised.R, G: pal.Raised.G, B: pal.Raised.B, A: ghostAlpha},
				Border:      layout.BorderRounded,
				BorderColor: pal.Accent,
			},
		},
		Align:    layout.AlignCenter,
		Children: []layout.Node{face},
	}
}

// dragGhostFace is the lifted tab's title, as the strip draws it.
func (s *State) dragGhostFace() layout.Node {
	tabs := s.activeTabs()
	tab := tabs[s.tabDrag.at]
	label, italic := s.tabFace(tab, s.allTabs())
	return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		kit.Icon(s.tabIcon(tab), layout.ColorSecondary), // sized, as the strip's: a bare Icon gave way to the label
		layout.Label{Text: label, Style: layout.TextStyle{Italic: italic}, Truncate: true},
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
	s.tabDrag = tabDrag{
		hold: pointerHold{held: true, moved: true},
		at:   0,
		rect: layout.Rect{W: 16, H: 1},
		x:    40, y: 12,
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
