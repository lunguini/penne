package app

import (
	"image/color"
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// railGroup is one of the side bars' four groups of tool buttons, as in
// IntelliJ's stripes: a top group's tools open as side panes on its side,
// a bottom group's in the bottom area (the left group's on its left).
type railGroup int

const (
	groupLeftTop railGroup = iota
	groupLeftBottom
	groupRightTop
	groupRightBottom
	railGroups
)

// railGroupNames are the groups as saved; railGroupLabels as the Move to
// menu shows them.
var (
	railGroupNames  = [railGroups]string{"left", "left.bottom", "right", "right.bottom"}
	railGroupLabels = [railGroups]string{"Left Top", "Left Bottom", "Right Top", "Right Bottom"}
)

func (g railGroup) left() bool   { return g == groupLeftTop || g == groupLeftBottom }
func (g railGroup) bottom() bool { return g == groupLeftBottom || g == groupRightBottom }

// across is the other side's group at g's level.
func (g railGroup) across() railGroup {
	if g.left() {
		return g + 2
	}
	return g - 2
}

// railLayout is the tool IDs in each group, in order. The zero layout is
// the tools' home groups, in the tools table's order.
type railLayout [railGroups][]string

func (l railLayout) isZero() bool {
	for _, ids := range l {
		if ids != nil {
			return false
		}
	}
	return true
}

// homeRails is the layout the tools come with.
func homeRails() railLayout {
	var l railLayout
	for _, t := range toolTable() {
		l[t.home] = append(l[t.home], t.id)
	}
	return l
}

// railOrder is the layout the bars show: the user's, else the home one.
func (s *State) railOrder() railLayout {
	if s.toolRails.isZero() {
		return homeRails()
	}
	return s.toolRails
}

// groupOf is the group tool id's button is in.
func (s *State) groupOf(id string) railGroup {
	for g, ids := range s.railOrder() {
		if slices.Contains(ids, id) {
			return railGroup(g)
		}
	}
	if t, ok := s.toolFor(id); ok {
		return t.home
	}
	return groupLeftTop
}

// railOthers is group g's tools but the one being dragged: the buttons a
// drop goes between.
func (s *State) railOthers(g railGroup) []string {
	ids := s.railOrder()[g]
	if d := s.railDrag; d.hold.moved && d.id != "" {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == d.id })
	}
	return ids
}

// moveToolTo puts tool id's button in group g before the slot-th of the
// group's other tools (at its end when slot is out of range). It reports
// whether anything moved.
func (s *State) moveToolTo(id string, g railGroup, slot int) bool {
	if _, ok := s.toolFor(id); !ok || g < 0 || g >= railGroups {
		return false
	}
	before := s.railOrder()
	l := before
	for i := range l {
		l[i] = slices.DeleteFunc(slices.Clone(l[i]), func(x string) bool { return x == id })
	}
	if slot < 0 || slot > len(l[g]) {
		slot = len(l[g])
	}
	l[g] = slices.Insert(l[g], slot, id)
	if sameRails(l, homeRails()) {
		l = railLayout{}
	}
	s.toolRails = l
	return !sameRails(s.railOrder(), before)
}

func sameRails(a, b railLayout) bool {
	for i := range a {
		if !slices.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

// placeTool moves tool id to group g at slot and shows it there; the
// layout is kept.
func (s *State) placeTool(id string, g railGroup, slot int, fx flatte.Effects[State]) {
	if !s.moveToolTo(id, g, slot) {
		return
	}
	if t, ok := s.toolFor(id); ok && !t.isOpen(s) {
		t.toggle(s, fx)
	}
	s.writeState(fx)
}

// resetToolLayout puts every tool button back in its home group.
func (s *State) resetToolLayout(fx flatte.Effects[State]) {
	s.toolRails = railLayout{}
	s.writeState(fx)
}

// railsOut is the layout as saved: nil for the home one.
func (s *State) railsOut() map[string][]string {
	if s.toolRails.isZero() {
		return nil
	}
	out := map[string][]string{}
	for g, ids := range s.toolRails {
		out[railGroupNames[g]] = slices.Clone(ids)
	}
	return out
}

// railsIn reads a saved layout: rails by group name, or, from a save
// before the groups, the side panes moved to the other side ("left" or
// "right" by tool ID). Unknown groups and tools are dropped; a tool the
// save does not place goes to the end of its home group.
func (s *State) railsIn(rails map[string][]string, sides map[string]string) railLayout {
	var l railLayout
	seen := map[string]bool{}
	put := func(g railGroup, id string) {
		if _, ok := s.toolFor(id); ok && !seen[id] {
			seen[id] = true
			l[g] = append(l[g], id)
		}
	}
	if rails != nil {
		for g, name := range railGroupNames {
			for _, id := range rails[name] {
				put(railGroup(g), id)
			}
		}
	} else {
		for _, t := range toolTable() {
			g := t.home
			switch side := sides[t.id]; {
			case t.home.bottom(): // the bottom panel's tools did not move
			case side == "left":
				g = groupLeftTop
			case side == "right":
				g = groupRightTop
			}
			put(g, t.id)
		}
	}
	for _, t := range toolTable() {
		put(t.home, t.id)
	}
	if sameRails(l, homeRails()) {
		return railLayout{}
	}
	return l
}

// railDrag is a side bar button held: a click shows or hides its tool on
// release; dragged, the button leaves its place, a ghost of it follows the
// pointer, and over a bar an accent line shows where it would land: in
// group to, before its slot-th other button.
type railDrag struct {
	hold pointerHold
	id   string
	x, y int // the pointer
	over bool
	to   railGroup
	slot int
}

// lands reports the drop line goes before group g's i-th other button.
func (d railDrag) lands(g railGroup, i int) bool {
	return d.hold.moved && d.over && d.to == g && d.slot == i
}

// dragRailButton follows the pointer while a side bar button is held.
func (s *State) dragRailButton(m flatte.MouseEvent) {
	d := &s.railDrag
	d.x, d.y = m.X, m.Y
	if !d.hold.move(m) {
		return
	}
	d.to, d.slot, d.over = s.railDropAt(m.X, m.Y)
}

// dropRailButton ends a side bar button's hold: a click toggles its tool,
// a drop on a bar moves it there.
func (s *State) dropRailButton(m flatte.MouseEvent, fx flatte.Effects[State]) {
	d := s.railDrag
	d.hold.move(m)
	moved := d.hold.moved
	s.railDrag = railDrag{id: d.id, hold: d.hold} // the drop finds the place without the button
	to, slot, over := s.railDropAt(m.X, m.Y)
	s.railDrag = railDrag{}
	switch {
	case !moved:
		s.toggleTool(d.id, fx)
	case over:
		s.placeTool(d.id, to, slot, fx)
	}
}

// cancelRailDrag lets go of a held button, moving nothing (Escape).
func (s *State) cancelRailDrag() { s.railDrag = railDrag{} }

// railDropAt is where a button dropped at (x, y) would go: the group of
// the bar under it (a side's column counts as its top group's end) and
// the slot among the group's other buttons, which their middles divide.
// A bar's two groups meet half way down it, or past the top group's last
// button and before the bottom group's first.
func (s *State) railDropAt(x, y int) (railGroup, int, bool) {
	for _, left := range []bool{true, false} {
		rail, side, top, foot := idRailLeft, idSideLeft, groupLeftTop, groupLeftBottom
		if !left {
			rail, side, top, foot = idRailRight, idSideRight, groupRightTop, groupRightBottom
		}
		if s.rects[side].Contains(x, y) {
			return top, len(s.railOthers(top)), true
		}
		r := s.rects[rail]
		if !r.Contains(x, y) {
			continue
		}
		tops, foots := s.railOthers(top), s.railOthers(foot)
		meet := r.Y + r.H/2
		if n := len(tops); n > 0 {
			b := s.rects[toolPrefix+tops[n-1]]
			meet = max(meet, b.Y+b.H)
		}
		if len(foots) > 0 {
			meet = min(meet, s.rects[toolPrefix+foots[0]].Y)
		}
		g, ids := top, tops
		if y >= meet {
			g, ids = foot, foots
		}
		slot := 0
		for _, id := range ids {
			if b := s.rects[toolPrefix+id]; 2*y >= 2*b.Y+b.H {
				slot++
			}
		}
		return g, slot, true
	}
	return 0, 0, false
}

// railInsertLine is where a dragged button would land: an accent bar
// across the side bar, as a tab strip's insertion line.
func railInsertLine() layout.Node {
	return layout.Col{NodeBase: layout.NodeBase{ID: idRailInsert, W: layout.ControlSize(), H: layout.Points(2), NoPadding: true, Box: layout.Box{Fill: layout.FillAccentMark, Round: true}}}
}

// railGhost is the dragged button lifted off its bar, following the
// pointer below and right of it so the drop line stays in sight; a
// window's only, as the tab's.
func (s *State) railGhost(g bool, pal *theme.Palette) layout.Node {
	d := s.railDrag
	t, ok := s.toolFor(d.id)
	if !g || !d.hold.moved || !ok {
		return nil
	}
	return layout.Row{
		NodeBase: layout.NodeBase{
			ID: idRailGhost, Overlay: true, At: &layout.Point{X: float64(d.x + 1), Y: float64(d.y + 1)},
			W: layout.ControlSize(), H: layout.ControlSize(), NoPadding: true,
			Box: layout.Box{
				Background:  color.NRGBA{R: pal.Raised.R, G: pal.Raised.G, B: pal.Raised.B, A: ghostAlpha},
				Border:      layout.BorderRounded,
				BorderColor: pal.Accent,
			},
		},
		Align:    layout.AlignCenter,
		Children: []layout.Node{layout.Icon{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Name: t.icon, Style: subtle}},
	}
}

// Layout IDs of the drop line and the dragged button's ghost.
const (
	idRailInsert = "rail.insert"
	idRailGhost  = "rail.ghost"
)

// moveToolMenu is a side bar button's Move to submenu: the four groups,
// its own checked.
func (s *State) moveToolMenu(id string) flatte.MenuItem {
	in := s.groupOf(id)
	items := make([]flatte.MenuItem, 0, railGroups)
	for g := range railGroups {
		it := action(actMoveTool, id+"|"+railGroupNames[g], railGroupLabels[g])
		it.Checked = g == in
		items = append(items, it)
	}
	return flatte.MenuItem{Label: "Move to", Items: items}
}

// moveToolAction runs a Move to item: arg is the tool and the group.
func (s *State) moveToolAction(arg string, fx flatte.Effects[State]) {
	id, name, _ := strings.Cut(arg, "|")
	if g := slices.Index(railGroupNames[:], name); g >= 0 {
		s.placeTool(id, railGroup(g), -1, fx)
	}
}
