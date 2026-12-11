package app

import (
	"slices"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

// railWindow is the fixture in a window, with a process-less terminal
// open at the editors' foot.
func railWindow(t *testing.T) *flatest.Driver[State] {
	t.Helper()
	d := launchWindow(t, copyFixture(t))
	withTerminal(t, d)
	return d
}

// laidOut is id's area in the frame shown now.
func laidOut(t *testing.T, d *flatest.Driver[State], id string) layout.Rect {
	t.Helper()
	r, ok := frameLayout(d).Rects[id]
	if !ok || r.W == 0 || r.H == 0 {
		t.Fatalf("%s is not laid out:\n%s", id, frameText(d.Frame()))
	}
	return r
}

// holdRail presses tool id's button and moves the pointer past the drag
// threshold to (x, y), where it stays held.
func holdRail(t *testing.T, d *flatest.Driver[State], id string, x, y int) {
	t.Helper()
	b := laidOut(t, d, toolPrefix+id)
	bx, by := b.X+b.W/2, b.Y+b.H/2
	d.Send(flatte.MouseEvent{X: bx, Y: by, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: bx + 3, Y: by + 3, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
}

// dropRail drags tool id's button to (x, y) and lets go there.
func dropRail(t *testing.T, d *flatest.Driver[State], id string, x, y int) {
	t.Helper()
	holdRail(t, d, id, x, y)
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
}

// onRail is a point on a side bar: at the top of button id (a drop goes
// before it), or, for "", in the bar's bottom group past its last button.
func onRail(t *testing.T, d *flatest.Driver[State], left bool, id string) (int, int) {
	t.Helper()
	rail := idRailRight
	if left {
		rail = idRailLeft
	}
	r := laidOut(t, d, rail)
	if id == "" {
		return r.X + r.W/2, r.Y + r.H - 1
	}
	b := laidOut(t, d, toolPrefix+id)
	return r.X + r.W/2, b.Y
}

// A button dragged within its group goes where the line showed it would,
// the line and a ghost of it showing while it is held.
func TestARailButtonReorders(t *testing.T) {
	t.Parallel()
	d := railWindow(t)
	s := d.State()
	x, y := onRail(t, d, true, "files")
	holdRail(t, d, "commit", x, y)
	line, files := laidOut(t, d, idRailInsert), laidOut(t, d, toolPrefix+"files")
	if line.Y > files.Y || line.X+line.W < files.X {
		t.Fatalf("drop line %+v is not above Files %+v", line, files)
	}
	laidOut(t, d, idRailGhost)
	if _, ok := frameLayout(d).Rects[toolPrefix+"commit"]; ok {
		t.Fatal("the dragged button stayed in its bar")
	}
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
	if got := s.railOrder()[groupLeftTop]; len(got) < 2 || got[0] != "commit" || got[1] != "files" {
		t.Fatalf("left top group: %v", got)
	}
	if _, ok := frameLayout(d).Rects[idRailInsert]; ok {
		t.Fatal("the drop line outlived the drag")
	}
	if c, f := laidOut(t, d, toolPrefix+"commit"), laidOut(t, d, toolPrefix+"files"); c.Y >= f.Y {
		t.Fatalf("Commit %+v is not above Files %+v", c, f)
	}
}

// A side tool dropped in a bottom group opens in the bottom area under
// the editors, and the terminal there shares it, left or right as its
// group says; a click on the moved button still hides it.
func TestToolsOpenInTheBottomArea(t *testing.T) {
	t.Parallel()
	d := railWindow(t)
	s := d.State()
	x, y := onRail(t, d, true, "terminal")
	dropRail(t, d, "problems", x, y)
	if g := s.groupOf("problems"); g != groupLeftBottom || !s.toolOn(toolProblems) {
		t.Fatalf("problems: group %v, hidden %v", g, !s.toolOn(toolProblems))
	}
	if got := s.railOrder()[groupLeftBottom]; !slices.Equal(got, []string{"problems", "terminal", "log"}) {
		t.Fatalf("left bottom group: %v", got)
	}
	area, problems := laidOut(t, d, idBottomArea), laidOut(t, d, idProblemsPane)
	if !area.Contains(problems.X, problems.Y) {
		t.Fatalf("problems %+v is not in the bottom area %+v", problems, area)
	}
	if editor := laidOut(t, d, splitBoxPrefix+pathString(nil)); editor.Y+editor.H > area.Y {
		t.Fatalf("the editors %+v reach into the bottom area %+v", editor, area)
	}
	dock := laidOut(t, d, idTermDock)
	if !area.Contains(dock.X, dock.Y) || dock.X < problems.X+problems.W {
		t.Fatalf("terminal %+v is not right of problems %+v in the bottom area", dock, problems)
	}
	// The terminal to the right bar's bottom: the bottom area's right.
	x, y = onRail(t, d, false, "")
	dropRail(t, d, "terminal", x, y)
	if s.groupOf("terminal") != groupRightBottom || !s.terms.open {
		t.Fatalf("terminal: group %v, open %v", s.groupOf("terminal"), s.terms.open)
	}
	laidOut(t, d, toolPrefix+"terminal")
	if dock, problems = laidOut(t, d, idTermDock), laidOut(t, d, idProblemsPane); dock.X < problems.X+problems.W {
		t.Fatalf("terminal %+v is not at the bottom right of problems %+v", dock, problems)
	}
	// Problems hidden: the terminal is alone at the bottom, in the editors'
	// split again.
	clickTarget(t, d, toolPrefix+"problems")
	if s.toolOn(toolProblems) {
		t.Fatal("a click on the moved button did not hide problems")
	}
	if _, ok := frameLayout(d).Rects[idBottomArea]; ok {
		t.Fatal("the bottom area stayed with the terminal alone")
	}
	if !s.termsInWorkspace() {
		t.Fatal("the terminal alone left the editors' split")
	}
	laidOut(t, d, idTermBody)
}

// The terminal dropped on a bar's top group opens as that side's pane,
// at a side's width, out of the editors' split.
func TestTheTerminalDocksOnASide(t *testing.T) {
	t.Parallel()
	d := railWindow(t)
	s := d.State()
	x, y := onRail(t, d, false, "agents")
	dropRail(t, d, "terminal", x, y)
	if got := s.railOrder()[groupRightTop]; len(got) == 0 || got[0] != "terminal" {
		t.Fatalf("right top group: %v", got)
	}
	side, dock := laidOut(t, d, idSideRight), laidOut(t, d, idTermDock)
	if !side.Contains(dock.X, dock.Y) || dock.W > side.W {
		t.Fatalf("terminal %+v is not in the right side %+v", dock, side)
	}
	if !side.Contains(laidOut(t, d, idTermBody).X, laidOut(t, d, idTermBody).Y) {
		t.Fatal("the terminal's screen is not on the right side")
	}
	for _, p := range s.workspaceTree().leaves() {
		if s.panes[p].terminalOnly() {
			t.Fatalf("terminal pane %d is still in the editors' split", p)
		}
	}
	// Its button hides and shows it there.
	clickTarget(t, d, toolPrefix+"terminal")
	if s.terms.open || s.rightShown(s.frameW) && slices.Contains(s.sidePanes(false, s.frameW), "terminal") {
		t.Fatal("the terminal button did not hide the docked terminal")
	}
	clickTarget(t, d, toolPrefix+"terminal")
	if !slices.Contains(s.sidePanes(false, s.frameW), "terminal") {
		t.Fatal("the terminal did not come back on the right")
	}
}

// Escape lets go of a dragged button: nothing moves, nothing toggles.
func TestEscapeCancelsARailDrag(t *testing.T) {
	t.Parallel()
	d := railWindow(t)
	s := d.State()
	x, y := onRail(t, d, false, "")
	holdRail(t, d, "files", x, y)
	if !s.railDrag.over || s.railDrag.to != groupRightBottom {
		t.Fatalf("not over the right bottom group: %+v", s.railDrag)
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
	if !s.toolRails.isZero() || !s.toolOn(toolFiles) {
		t.Fatalf("after Escape: rails %v, files hidden %v", s.toolRails, !s.toolOn(toolFiles))
	}
	if _, ok := frameLayout(d).Rects[idRailGhost]; ok {
		t.Fatal("the ghost outlived Escape")
	}
}

// A bar button's Move to menu puts it in any group without a drag.
func TestMoveToMenu(t *testing.T) {
	t.Parallel()
	d := railWindow(t)
	s := d.State()
	menu := ContextMenu(s, toolPrefix+"terminal")
	if len(menu) != 1 || menu[0].Label != "Move to" || len(menu[0].Items) != int(railGroups) || !menu[0].Items[groupLeftBottom].Checked {
		t.Fatalf("terminal button menu: %+v", menu)
	}
	d.Send(flatte.MenuEvent{ID: menu[0].Items[groupLeftTop].ID})
	d.Settle()
	if s.groupOf("terminal") != groupLeftTop || !slices.Contains(s.sidePanes(true, s.frameW), "terminal") {
		t.Fatalf("terminal: group %v, left side %v", s.groupOf("terminal"), s.sidePanes(true, s.frameW))
	}
	side := laidOut(t, d, idSideLeft)
	if dock := laidOut(t, d, idTermDock); !side.Contains(dock.X, dock.Y) {
		t.Fatalf("terminal %+v is not on the left side %+v", dock, side)
	}
}

// The arrangement is kept with the workspace and comes back at the next
// launch; View ▸ Reset Tool Window Layout puts every button home.
func TestRailsAreKeptAndReset(t *testing.T) {
	t.Parallel()
	d := railWindow(t)
	s := d.State()
	s.moveToolTo("terminal", groupRightBottom, 0)
	s.moveToolTo("outline", groupLeftBottom, 0)
	s.moveToolTo("commit", groupLeftTop, 0)
	want := s.railOrder()
	w := s.snapshot()
	if w.Rails == nil || w.Sides != nil {
		t.Fatalf("saved: rails %v, sides %v", w.Rails, w.Sides)
	}
	s.toolRails = railLayout{}
	s.applyState(w, false, flatte.Effects[State]{})
	if !sameRails(s.railOrder(), want) {
		t.Fatalf("restored %v, want %v", s.railOrder(), want)
	}
	d.Send(flatte.MenuEvent{ID: mResetToolLayout})
	d.Settle()
	if !s.toolRails.isZero() || s.groupOf("terminal") != groupLeftBottom {
		t.Fatalf("after reset: %v", s.toolRails)
	}
	if w := s.snapshot(); w.Rails != nil {
		t.Fatalf("the home layout was saved: %v", w.Rails)
	}
}

// A save from before the groups keeps its moved side panes; a save
// naming unknown groups or tools loses only those, and every tool keeps a
// place.
func TestOldAndBadRailSaves(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	l := s.railsIn(nil, map[string]string{"agents": "left", "files": "right", "terminal": "right", "outline": "up"})
	if !slices.Equal(l[groupLeftTop], []string{"agents", "search", "problems", "commit"}) || !slices.Equal(l[groupRightTop], []string{"files", "outline"}) || !slices.Equal(l[groupLeftBottom], []string{"terminal", "log"}) {
		t.Fatalf("migrated: %v", l)
	}
	l = s.railsIn(map[string][]string{"right.bottom": {"terminal", "nope", "terminal"}, "middle": {"files"}}, nil)
	if !slices.Equal(l[groupRightBottom], []string{"terminal"}) || !slices.Contains(l[groupLeftTop], "files") || len(slices.Concat(l[:]...)) != len(toolTable()) {
		t.Fatalf("read: %v", l)
	}
	if !s.railsIn(nil, nil).isZero() {
		t.Fatal("no save is not the home layout")
	}
}

// The border above the bottom area drags its height, kept as the
// terminal's rows; a double-click puts it back.
func TestTheBottomAreaResizes(t *testing.T) {
	t.Parallel()
	d := railWindow(t)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: menuIDOf(t, ContextMenu(s, toolPrefix+"problems"), groupRightBottom)})
	d.Settle()
	before := laidOut(t, d, idBottomArea).H
	b := laidOut(t, d, idSplitBottom)
	x, y := b.X+b.W/2, b.Y
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: x, Y: y - 4, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: x, Y: y - 4, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
	if got := laidOut(t, d, idBottomArea).H; got != before+4 {
		t.Fatalf("bottom area %d rows after dragging 4 up from %d", got, before)
	}
	b = laidOut(t, d, idSplitBottom)
	d.Send(flatte.MouseEvent{X: b.X + b.W/2, Y: b.Y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 2})
	d.Send(flatte.MouseEvent{X: b.X + b.W/2, Y: b.Y, Button: flatte.MouseLeft, Action: flatte.MouseRelease, Clicks: 2})
	d.Settle()
	if got := laidOut(t, d, idBottomArea).H; got != before || s.sizes.termRows != 0 {
		t.Fatalf("double-click left %d rows (size %d), want %d", got, s.sizes.termRows, before)
	}
}

// menuIDOf is a Move to menu's item for group g.
func menuIDOf(t *testing.T, menu []flatte.MenuItem, g railGroup) string {
	t.Helper()
	if len(menu) == 0 || len(menu[0].Items) != int(railGroups) {
		t.Fatalf("no Move to menu: %+v", menu)
	}
	return menu[0].Items[g].ID
}

// The buttons' places come back at the next launch.
func TestRailsOutliveARelaunch(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root, stateAt(dir))
	s := d.State()
	d.Send(flatte.MenuEvent{ID: menuIDOf(t, ContextMenu(s, toolPrefix+"terminal"), groupRightBottom)})
	d.Send(flatte.MenuEvent{ID: menuIDOf(t, ContextMenu(s, toolPrefix+"files"), groupRightTop)})
	d.Settle()
	want := s.railOrder()
	if !s.keepState() {
		t.Fatal("not kept")
	}
	d.Close()
	d = launch(t, root, stateAt(dir))
	if got := d.State().railOrder(); !sameRails(got, want) {
		t.Fatalf("relaunched with %v, want %v", got, want)
	}
}
