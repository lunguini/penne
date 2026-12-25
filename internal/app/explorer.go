package app

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/workspace"
)

// Finding one's way in the Files tree: its folding commands, the way to the
// open file, and what of the tree comes back after a restart.

const (
	idTreeCollapse = "tree.collapseAll"
	idTreeExpand   = "tree.expand"
	idTreeOpened   = "tree.opened"
)

// maxExpand is how many folders Expand opens at once: a larger one would be
// a list nobody reads.
const maxExpand = 500

// treeActions are the Files header's own: find the open file, open what the
// selected folder holds, fold everything.
func (s *State) treeActions() []layout.Node {
	return []layout.Node{
		kit.Action{ID: idTreeOpened, Icon: layout.IconTarget, Tooltip: s.tip("Select opened file", mSelectOpened), Disabled: s.openedID() == ""}.Layout(),
		kit.Action{ID: idTreeExpand, Icon: layout.IconExpandAll, Tooltip: s.tip("Expand selected folder", mExpandFolder)}.Layout(),
		kit.Action{ID: idTreeCollapse, Icon: layout.IconCollapseAll, Tooltip: s.tip("Collapse all", mCollapseAll)}.Layout(),
	}
}

// openedID is the shown file as the tree names it ("": a page, a terminal,
// no file, or one outside the workspace's folders).
func (s *State) openedID() string {
	p := s.currentFile().path
	if p == "" || isPage(p) || strings.HasPrefix(p, "/") && s.folderOf(p) == nil {
		return ""
	}
	return p
}

// selectOpened shows the open file in Files, whatever was folded.
func (s *State) selectOpened(fx flatte.Effects[State]) {
	id := s.openedID()
	if id == "" {
		s.notice = "No file of this workspace is open"
		return
	}
	s.showInFiles(id, fx)
}

// collapseTree folds every folder; the workspace's own rows stay open while
// it has several.
func (s *State) collapseTree() {
	s.endTreeFind()
	var keep []string
	if len(s.folders) > 0 {
		keep = append(keep, rootID)
		for _, f := range s.folders {
			keep = append(keep, f.path)
		}
	}
	s.treeWatch.pendingExpanded = nil
	s.revealWant, s.treeFrac = "", 0
	s.tree.CollapseAll(keep...)
}

// expandTree opens the selected folder (a file's own) and the folders in it,
// but not what git ignores or what was never read.
func (s *State) expandTree(fx flatte.Effects[State]) {
	s.endTreeFind()
	id := s.tree.CursorID()
	if id == "" {
		return
	}
	if !s.dirs[id] {
		id = parentID(id)
		if id == rootID && len(s.folders) == 0 { // a file at the top: the whole tree
			id = ""
		}
	}
	if s.pending[id] { // reading it opens it
		if !s.expanded(id) {
			s.toggle(id, fx)
		}
		return
	}
	in := &s.entries
	if f := s.folderOf(id); f != nil {
		in = &f.entries
	}
	if id != "" && id != rootID && id != in.Path {
		if f := s.folderOf(id); f == nil || f.path != id {
			in = findEntry(in, id)
		}
	}
	if in == nil {
		return
	}
	ids, all := foldersIn(in, []string{id}, maxExpand)
	s.tree.Expand(ids...)
	if !all {
		s.notice = "Opened the first " + strconv.Itoa(maxExpand) + " folders"
	}
}

// foldersIn adds the folders under e to ids, nearest first, up to most; it
// reports whether that was all of them.
func foldersIn(e *workspace.Entry, ids []string, most int) ([]string, bool) {
	level := []*workspace.Entry{e}
	for len(level) > 0 {
		var next []*workspace.Entry
		for _, e := range level {
			for i := range e.Children {
				c := &e.Children[i]
				if !c.Dir || c.Ignored || c.Pending || len(c.Children) == 0 {
					continue
				}
				if len(ids) >= most {
					return ids, false
				}
				ids, next = append(ids, c.Path), append(next, c)
			}
		}
		level = next
	}
	return ids, true
}

// follow shows path in the tree as it opens, when Files is set to follow the
// open file. A filter being typed is left alone.
func (s *State) follow(path string) {
	if !s.settings.cfg.Files.NoFollow {
		s.reveal(path)
	}
}

// followOpened is follow for a file that came to show some other way (the
// next tab, another pane, a closed tab's neighbour). While a filter shows
// the tree is left alone, and the file is not counted as followed: run
// after each event, this follows it as the filter ends.
func (s *State) followOpened() {
	id := s.openedID()
	if id == s.treeShown || s.scanning || s.treeFind.active && id != "" {
		return
	}
	s.treeShown = id
	if id != "" && s.tree.CursorID() != id {
		s.follow(id)
	}
}

// joinFolders makes each chain of folders that hold nothing but the next one
// into one row, called by the whole chain and named by its last folder.
// joined tells, for each folder that lost its row, which row has it.
func (s *State) joinFolders(nodes []flatui.TreeNode, joined map[string]string) []flatui.TreeNode {
	out := make([]flatui.TreeNode, len(nodes))
	for i, n := range nodes {
		var passed []string
		for len(n.Children) == 1 && s.dirs[n.ID] && !s.isProject(n.ID) {
			c := n.Children[0]
			if !s.dirs[c.ID] || s.isProject(c.ID) {
				break
			}
			passed = append(passed, n.ID)
			n = flatui.TreeNode{ID: c.ID, Label: path.Join(n.Label, c.Label), Children: c.Children}
		}
		for _, id := range passed {
			joined[id] = n.ID
		}
		n.Children = s.joinFolders(n.Children, joined)
		out[i] = n
	}
	return out
}

// findTwins notes the files of one folder that only their endings tell apart:
// Table.vue and Table.spec.ts.
func (s *State) findTwins(es []workspace.Entry) {
	first := make(map[string]string, len(es)) // by stem, the first file with it
	for _, e := range es {
		end := kit.NameEnd(e.Name)
		if e.Dir || end == 0 {
			continue
		}
		stem := e.Name[:len(e.Name)-end]
		if other, ok := first[stem]; ok {
			s.twins[other], s.twins[e.Path] = true, true
		} else {
			first[stem] = e.Path
		}
	}
}

// nameEnd is how much of a file's name stays at its end when it is cut off:
// nothing where its icon says as much, so that the room goes to the name; its
// ending where that is what sets it apart (a twin beside it, .d.ts, a test) or
// no icon of its own tells the kind, as in a terminal.
func (s *State) nameEnd(row flatui.TreeRow, icons bool) int {
	end := kit.NameEnd(row.Label)
	if ext := len(path.Ext(row.Label)); !icons || end > ext || s.twins[row.ID] || fileIcon(row.Label) == layout.IconFile {
		return end
	}
	return 0
}

// treeRowOf is the ID of the row that stands for id in the tree: its own, or the
// joined folders' it is in the middle of.
func (s *State) treeRowOf(id string) string {
	if row, ok := s.joined[id]; ok && !s.treeFind.active {
		return row
	}
	return id
}

// litLevel is the level (kit.ListRow.LitLevel) of the folder whose line is
// marked beside row: the lines lead from the workspace down to the open
// file, each from its folder's row to the next one's. 0: none.
func (s *State) litLevel(row flatui.TreeRow) int {
	id := s.openedID()
	if id == "" || s.treeFind.active || row.Depth == 0 {
		return 0
	}
	at, ok := s.tree.IndexOf(row.ID)
	if !ok {
		return 0
	}
	next, ok := s.tree.IndexOf(id)
	for !ok { // folded away: the lines lead to the folder it is in
		if id = parentID(id); id == "" || id == rootID {
			return 0
		}
		next, ok = s.tree.IndexOf(s.treeRowOf(id))
	}
	for at <= next {
		if id = parentID(id); id == "" {
			return 0
		}
		up, shown := s.tree.IndexOf(s.treeRowOf(id))
		if !shown || up == next { // the tree's top has no row; a joined folder's is its last's
			if id == rootID {
				return 0
			}
			continue
		}
		if up < at {
			return s.tree.VisibleRows()[up].Depth + 1
		}
		next = up
	}
	return 0
}

// treeOut is the tree as it is left: the open folders, the row at the top
// and the selected one.
func (s *State) treeOut() *restore.Tree {
	if s.scanning || s.scanErr != nil || s.noFolder || s.restore.tree != nil {
		return s.restore.tree // not shown yet: as it was
	}
	rows := s.tree.VisibleRows()
	t := &restore.Tree{Selected: s.tree.CursorID()}
	for _, r := range rows {
		if r.Expanded && !s.isSection(r.ID) { // those are in CollapsedProjects
			t.Open = append(t.Open, r.ID)
		}
	}
	for id := range s.treeWatch.pendingExpanded { // not read yet
		t.Open = append(t.Open, id)
	}
	slices.Sort(t.Open)
	t.Open = slices.Compact(t.Open)
	if off := s.tree.Offset(); off > 0 && off < len(rows) {
		t.First = rows[off].ID
	}
	return t
}

// treeIn opens the folders a saved tree had open, as they are read, and
// keeps where it was scrolled for fitTree.
func (s *State) treeIn(t *restore.Tree) {
	if t == nil {
		return
	}
	s.restore.tree = t
	if s.treeWatch.pendingExpanded == nil {
		s.treeWatch.pendingExpanded = map[string]bool{}
	}
	for _, id := range t.Open {
		s.treeWatch.pendingExpanded[id] = true
	}
	if !s.scanning && s.scanErr == nil {
		s.rebuildTree()
	}
	s.fitTree()
}

// fitTree puts the restored tree's selection and scroll place back, once its
// rows and its height are known.
func (s *State) fitTree() {
	t := s.restore.tree
	if t == nil || s.scanning || s.treeRows <= 0 || len(s.tree.VisibleRows()) == 0 {
		return
	}
	s.restore.tree, s.treeShown = nil, s.openedID() // it stays scrolled away if it was
	s.tree.SetHeight(s.treeRows)
	if i, ok := s.tree.IndexOf(t.Selected); ok {
		s.tree.SelectVisible(i)
	}
	if i, ok := s.tree.IndexOf(t.First); ok {
		s.tree.Scroll(i - s.tree.Offset())
	} else if t.First == "" {
		s.tree.Scroll(-s.tree.Offset())
	}
}
