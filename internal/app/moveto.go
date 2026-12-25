package app

import (
	"context"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/workspace"
)

// Move to Folder…: the folder a file or folder of Files goes to, picked from
// those of its project or typed; one that is not there is made.
const (
	idMoverPanel   = "mover.panel"
	idMoverQuery   = "mover.query"
	idMoverAnchor  = "mover.anchor"
	moverRowPrefix = "mover:"
	moverRows      = 12
	maxMoveFolders = 20_000 // listed; past them a folder is typed
)

type movePicker struct {
	open      bool
	stateRoot string
	root      string // the project folder, absolute
	from      string // what moves, below root
	query     flatui.TextField
	folders   []string // below root, "" the project itself
	hits      []fuzzy.Hit
	made      string // the folder typed that is not there ("": none), the last row
	listScroll
}

// moveFileItem is the File menu's Move to Folder….
func (s *State) moveFileItem() flatte.MenuItem {
	item := s.commandItem(mMoveFile)
	id := s.filesTree().CursorID()
	item.Disabled = id == "" || s.isSection(id) || strings.HasSuffix(id, placeholderSuffix)
	return item
}

func (s *State) openMover(id string, fx flatte.Effects[State]) {
	switch {
	case s.scanning:
		s.notice = "Files are still scanning"
		return
	case s.fileOp != nil || id == "" || s.isSection(id) || strings.HasSuffix(id, placeholderSuffix):
		return
	}
	root, rel, ok := s.treeLocation(id)
	if !ok || rel == "" {
		return
	}
	s.closeOverlay()
	s.treeEdit = nil
	s.mover = movePicker{open: true, stateRoot: s.root, root: root, from: rel}
	entries, listed, prefix := s.entries, s.index.files[rootID], ""
	if f := s.folderOf(id); f != nil {
		entries, listed, prefix = f.entries, s.index.files[f.path], f.path+"/"
	}
	dir := s.dirs[id]
	flatte.Latest(fx, "files.folders", func(ctx context.Context) ([]string, error) {
		return moveFolders(ctx, entries, listed, prefix, rel, dir), nil
	}, func(s *State, folders []string, err error) {
		if q := &s.mover; err == nil && q.open && q.root == root && q.from == rel {
			q.folders = folders
			q.rank()
		}
	})
}

func (s *State) closeMover() {
	s.cancelFieldPaste(&s.mover.query)
	s.mover = movePicker{}
}

// moveFolders are the folders from may go to: those of the tree read so far
// and those the files listed are in, without its own and, of a folder,
// those in it. It runs off the loop.
func moveFolders(ctx context.Context, entries workspace.Entry, listed []string, prefix, from string, dir bool) []string {
	seen := map[string]bool{pathParent(from): true}
	var out []string
	add := func(folder string) {
		if seen[folder] || len(out) >= maxMoveFolders || dir && (folder == from || strings.HasPrefix(folder, from+"/")) {
			return
		}
		seen[folder] = true
		out = append(out, folder)
	}
	add("")
	var walk func(entries []workspace.Entry)
	walk = func(entries []workspace.Entry) {
		for _, e := range entries {
			if e.Dir && !e.Ignored && ctx.Err() == nil {
				add(strings.TrimPrefix(e.Path, prefix))
				walk(e.Children)
			}
		}
	}
	walk(entries.Children)
	for _, file := range listed {
		for folder := pathParent(strings.TrimPrefix(file, prefix)); folder != "" && !seen[folder]; folder = pathParent(folder) {
			add(folder)
		}
		if ctx.Err() != nil {
			break
		}
	}
	slices.Sort(out)
	return out
}

// rank matches the folders to what is typed. A path of no folder is one to
// make.
func (q *movePicker) rank() {
	typed := strings.TrimSpace(q.query.Value)
	q.hits = fuzzy.Rank(typed, q.folders, 0)
	q.cursor, q.top, q.made = 0, 0, ""
	folder := path.Clean(strings.Trim(strings.ReplaceAll(typed, `\`, "/"), "/"))
	if typed == "" || q.folders == nil || folder == "." || folder == pathParent(q.from) || slices.Contains(q.folders, folder) {
		return
	}
	if _, err := validTreeName(treeCreateDir, folder); err == nil && folder != q.from && !strings.HasPrefix(folder, q.from+"/") {
		q.made = folder
	}
}

// count is how many rows there are.
func (q *movePicker) count() int {
	if q.made != "" {
		return len(q.hits) + 1
	}
	return len(q.hits)
}

func (q *movePicker) move(n, rows int) {
	q.listScroll.move(n, q.count())
	q.reveal(q.cursor, rows)
}

func (s *State) moverKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	q := &s.mover
	switch {
	case k.Key == flatte.KeyEscape:
		s.closeMover()
	case k.Key == flatte.KeyEnter && k.Mod == 0:
		s.chooseMove(q.cursor, fx)
	default:
		if n, ok := listStep(k, s.popoverRows(moverRows, 2)); ok {
			q.move(n, s.popoverRows(moverRows, 2))
			return
		}
		s.inputEvent(k, fx)
	}
}

func (s *State) moverMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	q := &s.mover
	switch {
	case q.wheel(m, q.count(), s.popoverRows(moverRows, 2)):
	case m.Target == idMoverQuery:
		s.inputEvent(m, fx)
	case m.Action != flatte.MousePress || m.Button != flatte.MouseLeft:
	case m.Target == idMoverPanel:
	case strings.HasPrefix(m.Target, moverRowPrefix):
		if i, ok := listRowOf(m.Target, moverRowPrefix); ok {
			s.chooseMove(i, fx)
		}
	default:
		s.closeMover()
	}
}

// chooseMove moves what the picker is for to the folder of row i.
func (s *State) chooseMove(i int, fx flatte.Effects[State]) {
	q := s.mover
	if i < 0 || i >= q.count() {
		return
	}
	op := &treeOperation{kind: treeRename, stateRoot: q.stateRoot, root: q.root, from: q.from}
	folder := q.made
	if i < len(q.hits) {
		folder = q.folders[q.hits[i].Index]
	} else {
		op.folder = folder
	}
	op.to = pathJoin(folder, pathBase(q.from))
	s.closeMover()
	switch {
	case s.root != q.stateRoot || !s.treeRootLive(q.root) || s.fileOp != nil:
		s.notice = "Files changed meanwhile: " + pathBase(q.from) + " was not moved"
		return
	case s.targetOpen(q.root, op.to, q.from):
		s.notice = "A file with that name is already open"
		return
	}
	s.startMove(op, fx)
}

func (s *State) moverPanel(frameW int, g bool, _ *theme.Palette) layout.Node {
	q := &s.mover
	in := q.query.Layout(idMoverQuery, true)
	in.Placeholder, in.W = "Move "+pathBase(q.from)+" to folder", layout.Grow(1)
	var rows []kit.ListRow
	for i := q.top; i < min(q.top+s.popoverRows(moverRows, 2), q.count()); i++ {
		row := kit.ListRow{ID: moverRowPrefix + strconv.Itoa(i), Selected: i == q.cursor, Icon: layout.IconFolderClosed, IconColor: s.folderIconColor()}
		switch {
		case i == len(q.hits):
			row.Title, row.Meta = q.made, "New folder"
		case q.folders[q.hits[i].Index] == "":
			row.Title = baseName(q.root)
		default:
			row.Title = q.folders[q.hits[i].Index]
		}
		rows = append(rows, row)
	}
	empty := "No matching folders"
	if q.folders == nil {
		empty = "Reading folders…"
	}
	return kit.Popover{ID: idMoverPanel, Anchor: idMoverAnchor, Width: pickerWidth(frameW, g), Field: in, FieldIcon: layout.IconSearch, Rows: rows, Empty: empty}.Layout()
}
