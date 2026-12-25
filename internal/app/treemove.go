package app

import (
	"image/color"
	"strings"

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
	toggled bool   // the press opened or closed it: undone when it is dragged
	over    string // the row it would go into
	on      bool   // it may go there
	x, y    float64
}

// movable reports a row that can be moved: a file or folder of a project.
func (s *State) movable(id string) bool {
	return id != "" && !s.isSection(id) && !strings.HasSuffix(id, placeholderSuffix) && s.fileOp == nil && !s.scanning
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
	case s.root != op.stateRoot || !s.treeRootLive(op.root) || s.fileOp != nil:
		s.notice = "Files changed meanwhile: " + pathBase(op.from) + " was not moved"
	case s.targetOpen(op.root, op.to, op.from):
		s.notice = "A file with that name is already open"
	default:
		s.startMove(op, fx)
	}
}

// holdTreeRow is a press on row id, which may become a drag.
func (s *State) holdTreeRow(id string, toggled bool, m flatte.MouseEvent) {
	s.treeDrag = treeDrag{}
	if m.Action == flatte.MousePress && m.Clicks < 2 && s.movable(id) {
		s.treeDrag = treeDrag{id: id, toggled: toggled}
		s.treeDrag.hold.press(m, moveDragThreshold)
	}
}

func (s *State) dragTreeRow(m flatte.MouseEvent, fx flatte.Effects[State]) {
	d := &s.treeDrag
	if m.Button != flatte.MouseLeft {
		s.treeDrag = treeDrag{}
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
	d.over, d.on = s.treeDropAt(m.Target)
	d.on = d.on && s.movesInto(d.id, d.over)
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
	s.treeDrag = treeDrag{}
	if d.hold.moved && d.on {
		s.moveInto(d.id, d.over, fx)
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
		return s.treeCut != "" && s.fileOp == nil && !s.scanning && id != ""
	}
	return s.movable(id)
}

// cutTree marks the row at the cursor to be moved by the next paste in
// Files; the system's clipboard keeps what it has.
func (s *State) cutTree() { s.treeCut = s.filesTree().CursorID() }

func (s *State) pasteTree(fx flatte.Effects[State]) {
	id := s.treeCut
	s.treeCut = ""
	s.moveInto(id, s.filesTree().CursorID(), fx)
}

// pasteItem is Paste in row id's menu.
func (s *State) pasteItem(id string) flatte.MenuItem {
	item := action(actPastePath, id, "Paste")
	item.Disabled = s.treeCut == "" || !s.movesInto(s.treeCut, id)
	return item
}
