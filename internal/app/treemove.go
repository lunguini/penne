package app

import (
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// Moving a file or folder of Files by hand: dragged onto a folder (or a file
// in it), or cut and pasted there. Both end in moveInto, as Move to Folder…
// does (moveto.go), and so in startMove.

const idTreeGhost = "tree.ghost"

// treeDrag is a row of Files held down, or dragged.
type treeDrag struct {
	hold    pointerHold
	id      string
	opens   bool     // a file: it opens when it is let go undragged
	toggled bool     // the press opened or closed it: undone when it is dragged
	over    string   // the row it would go into
	on      bool     // it may go there
	sprung  []string // the folders opened to go into: closed again unless it goes there
	x, y    float64
}

// movable reports a row that can be moved: a file or folder of a project.
func (s *State) movable(id string) bool {
	return id != "" && !s.isSection(id) && !strings.HasSuffix(id, placeholderSuffix) && !s.scanning
}

// folderAt is the folder a drop or a paste at row id goes to: the row's own,
// or the one its file is in.
func (s *State) folderAt(id string) (root, folder string, ok bool) {
	id = strings.TrimSuffix(id, placeholderSuffix)
	root, folder, ok = s.treeLocation(id)
	if ok && folder != "" && !s.dirs[id] {
		folder = pathParent(folder)
	}
	return root, folder, ok
}

// movesInto reports whether id can go to the folder at row at: not where it
// is, nor into itself, nor to another project.
func (s *State) movesInto(id, at string) bool {
	root, from, ok := s.treeLocation(id)
	to, folder, there := s.folderAt(at)
	return ok && there && root == to && from != "" && folder != pathParent(from) && folder != from && !strings.HasPrefix(folder, from+"/")
}

// moveInto moves id to the folder at row at.
func (s *State) moveInto(id, at string, fx flatte.Effects[State]) {
	root, from, ok := s.treeLocation(id)
	to, folder, there := s.folderAt(at)
	switch {
	case !ok || !there || from == "" || root == to && folder == pathParent(from):
		return
	case root != to:
		s.notice = pathBase(from) + " can only be moved within its own project"
		return
	case folder == from || strings.HasPrefix(folder, from+"/"):
		s.notice = "A folder cannot be moved into itself"
		return
	}
	s.moveTo(&treeOperation{kind: treeRename, stateRoot: s.root, root: root, from: from}, folder, fx)
}

// moveTo starts op, a move to folder.
func (s *State) moveTo(op *treeOperation, folder string, fx flatte.Effects[State]) {
	op.to = pathJoin(folder, pathBase(op.from))
	switch {
	case s.fileOpBusy():
	case s.root != op.stateRoot || !s.treeRootLive(op.root):
		s.notice = "Files changed meanwhile: " + pathBase(op.from) + " was not moved"
	case s.targetOpen(op.root, op.to, op.from):
		s.notice = "A file with that name is already open"
	default:
		s.startMove(op, fx)
	}
}

// holdTreeRow is a press on row id, which may become a drag. A file opens
// when it is let go (opens), its row selected meanwhile.
func (s *State) holdTreeRow(id string, opens, toggled bool, m flatte.MouseEvent) {
	s.endTreeDrag("", false)
	if m.Clicks < 2 && s.movable(id) {
		s.treeDrag = treeDrag{id: id, opens: opens, toggled: toggled}
		s.treeDrag.hold.press(m, moveDragThreshold)
	}
}

// holdsTreeRow reports whether a press on row id waits for its release.
func (s *State) holdsTreeRow(id string) bool { return s.treeDrag.hold.held && s.treeDrag.id == id }

// endTreeDrag lets go of what is held in Files. The folders opened on the way
// close again, but for those on the way to the row at, when it goes there.
func (s *State) endTreeDrag(at string, goes bool) {
	s.treeSpring.stop()
	s.treeEdge.stop()
	d := s.treeDrag
	s.treeDrag = treeDrag{}
	tree := s.filesTree()
	for _, id := range slices.Backward(d.sprung) {
		if goes && (at == id || strings.HasPrefix(at, id+"/")) {
			continue
		}
		if treeExpanded(tree, id) {
			tree.Toggle(id)
		}
	}
}

func (s *State) dragTreeRow(m flatte.MouseEvent, fx flatte.Effects[State]) {
	d := &s.treeDrag
	if m.Button != flatte.MouseLeft {
		s.endTreeDrag("", false)
		return
	}
	was := d.hold.moved
	if !d.hold.move(m) {
		return
	}
	if !was && d.toggled {
		s.toggle(d.id, fx)
	}
	d.x, d.y = m.Point()
	over, on := s.treeDropAt(m.Target)
	s.treeOver(over, on, fx)
	s.edgeOfTree(s.treeEdgeAt(m.X, m.Y), edgeDelay, fx)
}

// treeOver has what is dragged over row id (on: there is one). A closed
// folder that it may go into opens after a while.
func (s *State) treeOver(id string, on bool, fx flatte.Effects[State]) {
	d := &s.treeDrag
	d.over, d.on = id, on && s.movesInto(d.id, id)
	tree := s.filesTree()
	if !on || !s.expandable[id] || treeExpanded(tree, id) || id == d.id {
		s.treeSpring.stop()
		return
	}
	s.treeSpring.start(fx, "files.drag.spring", springDelay, id, func(s *State) {
		if d := &s.treeDrag; d.hold.moved && d.over == id && !treeExpanded(s.filesTree(), id) {
			s.toggle(id, fx)
			d.sprung = append(d.sprung, id)
		}
	})
}

// treeEdgeAt is which way the tree scrolls for a pointer at (x, y): up at its
// first row or above, down at its last or below, else not (0).
func (s *State) treeEdgeAt(x, y int) int {
	body := s.rects[idTreeBody]
	switch {
	case x < body.X || x >= body.X+body.W:
		return 0
	case y <= body.Y:
		return -1
	case y >= body.Y+body.H-1:
		return 1
	}
	return 0
}

// edgeOfTree scrolls the tree a row by, after wait, and goes on while the
// pointer stays. The row that comes under it is where the drag is then.
func (s *State) edgeOfTree(by int, wait time.Duration, fx flatte.Effects[State]) {
	if by == 0 {
		s.treeEdge.stop()
		return
	}
	s.treeEdge.start(fx, "files.drag.edge", wait, strconv.Itoa(by), func(s *State) {
		tree := s.filesTree()
		was := tree.Offset()
		tree.Scroll(by)
		s.treeFrac = 0
		if !s.treeDrag.hold.moved || tree.Offset() == was {
			return
		}
		if at, ok := tree.IndexOf(s.treeDrag.over); ok {
			rows := tree.VisibleRows()
			s.treeOver(rows[min(max(at+tree.Offset()-was, 0), len(rows)-1)].ID, true, fx)
		}
		s.edgeOfTree(by, edgeStep, fx)
	})
}

// treeDropAt is the row under the pointer; under the rows it is the project.
func (s *State) treeDropAt(target string) (id string, ok bool) {
	for _, prefix := range []string{treeRowPrefix, treePinPrefix, treeChevronPrefix} {
		if id, ok := strings.CutPrefix(target, prefix); ok {
			return id, true
		}
	}
	return "", overTreeBody(target) && len(s.folders) == 0
}

func (s *State) dropTreeRow(m flatte.MouseEvent, fx flatte.Effects[State]) {
	if s.treeDrag.hold.moved {
		s.dragTreeRow(flatte.MouseEvent{Button: flatte.MouseLeft, X: m.X, Y: m.Y, Target: m.Target}, fx) // where it is let go
	}
	d := s.treeDrag
	goes := d.hold.moved && d.on
	s.endTreeDrag(d.over, goes)
	switch {
	case goes:
		s.moveInto(d.id, d.over, fx)
	case !d.hold.moved && d.opens:
		s.openTreeRow(d.id, false, fx)
	}
}

// openTreeRow is a click on row id: a folder folds, a file opens.
func (s *State) openTreeRow(id string, keep bool, fx flatte.Effects[State]) {
	s.activate(id, keep, fx)
	if s.treeFind.active {
		s.focus.Select(int(PaneTree))
	}
}

// dropsInto reports that what is dragged would go into the folder of row id.
func (s *State) dropsInto(id string) bool {
	d := s.treeDrag
	if !d.hold.moved || !d.on {
		return false
	}
	root, folder, ok := s.folderAt(d.over)
	at, rel, there := s.treeLocation(id)
	return ok && there && s.dirs[id] && root == at && folder == rel
}

// treeGhost is the dragged row's name beside the pointer; a window's only,
// as the tab's.
func (s *State) treeGhost(g bool, pal *theme.Palette) layout.Node {
	d := s.treeDrag
	if !g || !d.hold.moved {
		return nil
	}
	icon, tint := fileIcon(d.id), s.fileIconColor(d.id)
	if s.dirs[d.id] {
		icon, tint = layout.IconFolderClosed, s.folderIconColor()
	}
	return layout.Row{
		NodeBase: layout.NodeBase{ID: idTreeGhost, Overlay: true, At: &layout.Point{X: d.x + 1, Y: d.y + 1}, H: layout.ControlSize(), PadLeft: 1, PadRight: 1, Gap: 1,
			Box: layout.Box{Background: color.NRGBA{R: pal.Raised.R, G: pal.Raised.G, B: pal.Raised.B, A: ghostAlpha}, Border: layout.BorderRounded, BorderColor: pal.Accent}},
		Align:    layout.AlignCenter,
		Children: []layout.Node{kit.Icon(icon, tint), layout.Label{Text: pathBase(d.id)}},
	}
}

// canCutTree is Cut (paste: Paste) in Files.
func (s *State) canCutTree(paste bool) bool {
	id := s.filesTree().CursorID()
	if paste {
		return s.treeCut != "" && !s.scanning && id != ""
	}
	return s.movable(id)
}

// cutTree marks row id of Files to be moved by the next paste there; the
// system's clipboard keeps what it has.
func (s *State) cutTree(id string) { s.treeCut = id }

// pasteTree moves what was cut to row target.
func (s *State) pasteTree(target string, fx flatte.Effects[State]) {
	if s.fileOpBusy() { // what was cut stays so
		return
	}
	id := s.treeCut
	s.treeCut = ""
	s.moveInto(id, target, fx)
}

// pasteItem is Paste in row id's menu.
func (s *State) pasteItem(id string) flatte.MenuItem {
	item := action(actPastePath, id, "Paste")
	item.Disabled = s.treeCut == "" || !s.movesInto(s.treeCut, id)
	return item
}

const (
	springDelay = 700 * time.Millisecond // how long a folder is held under what is dragged before it opens
	edgeDelay   = 300 * time.Millisecond // how long the tree's edge is, before it scrolls
	edgeStep    = 60 * time.Millisecond  // a row each
)
