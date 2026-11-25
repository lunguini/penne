package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

const idTreeEditName = "tree.editName"

type treeOpKind uint8

const (
	treeCreateFile treeOpKind = iota
	treeCreateDir
	treeRename
	treeDuplicate
	treeTrash
)

type treeEdit struct {
	kind       treeOpKind
	root       string // filesystem root for the tree section
	base       string // parent directory, relative to root
	from       string // source path, relative to root
	target     string // source tree ID for a rename
	parent     string // tree ID where a new row is shown
	stateRoot  string
	name       flatui.TextField
	committing bool
}

type treeOperation struct {
	kind      treeOpKind
	stateRoot string
	root      string
	from      string
	to        string
	occupied  []string
	edit      *treeEdit
	files     []*openFile
	paths     []*pathOp
}

type treeOpResult struct {
	tree          workspace.Tree
	created       string
	movedFrom, to string
	scanErr       error
}

type pathOp struct {
	generation atomic.Uint64
	moving     atomic.Bool
}

var (
	fileSystemMu sync.Mutex
	moveToTrash  = workspace.MoveToTrash
	savePath     = workspace.SavePath
	errPathMoved = errors.New("file path changed")
)

func withFileSystemLock[T any](work func() (T, error)) (T, error) {
	fileSystemMu.Lock()
	defer fileSystemMu.Unlock()
	return work()
}

func (s *State) pathOpFor(f *openFile) *pathOp {
	if f.move == nil {
		f.move = &pathOp{}
	}
	return f.move
}

func treeTrashLabel() string {
	if runtime.GOOS == "darwin" {
		return "Move to Trash"
	}
	return "Delete"
}

func (s *State) treeLocation(id string) (root, rel string, ok bool) {
	if id == "" || id == rootID {
		return s.rootAbs(), "", true
	}
	if s.isSection(id) {
		if f := s.folderOf(id); f != nil && f.path == id {
			return f.path, "", true
		}
		return s.rootAbs(), "", true
	}
	if f := s.folderOf(id); f != nil {
		return f.path, strings.TrimPrefix(id, f.path+"/"), true
	}
	if filepath.IsAbs(id) {
		return "", "", false
	}
	return s.rootAbs(), id, true
}

func (s *State) beginTreeEdit(kind treeOpKind, id string) {
	if s.scanning {
		s.notice = "Files are still scanning"
		return
	}
	if s.fileOp != nil || strings.HasSuffix(id, placeholderSuffix) {
		return
	}
	if kind == treeRename && (id == "" || s.isSection(id)) {
		return
	}
	root, rel, ok := s.treeLocation(id)
	if !ok {
		return
	}
	if !s.treeRootScanned(root) {
		s.notice = "Folder is still scanning"
		return
	}
	edit := &treeEdit{kind: kind, root: root, stateRoot: s.root, target: id}
	switch kind {
	case treeRename:
		edit.from, edit.base = rel, pathParent(rel)
		edit.parent = id
		edit.name = renameField(pathBase(rel), s.dirs[id])
	case treeCreateFile, treeCreateDir:
		if id != "" && id != rootID && !s.dirs[id] {
			edit.base, edit.parent = pathParent(rel), treeParentID(root, pathParent(rel), s.rootAbs(), len(s.folders) > 0)
		} else {
			edit.base, edit.parent = rel, id
			if id == "" && len(s.folders) > 0 {
				edit.parent = rootID
			}
		}
		if edit.parent != "" {
			s.expand(edit.parent)
			s.selectTreeID(edit.parent)
			for i, row := range s.tree.VisibleRows() { // the name's row is below it
				if row.ID == edit.parent && s.treeRows > 0 && i-s.tree.Offset() >= s.treeRows-1 {
					s.tree.Scroll(2)
				}
			}
		}
	}
	s.treeEdit = edit
	s.focus.Select(int(PaneTree))
}

func treeParentID(root, rel, workspaceRoot string, sections bool) string {
	if root == workspaceRoot {
		if rel == "" && sections {
			return rootID
		}
		return rel
	}
	if rel == "" {
		return root
	}
	return filepath.Join(root, filepath.FromSlash(rel))
}

func renameField(name string, dir bool) flatui.TextField {
	f := flatui.TextField{}
	f.InsertText(name)
	stemEnd := len(name)
	if !dir {
		if ext := filepath.Ext(name); ext != name {
			stemEnd -= len(ext)
		}
	}
	f.SetCursor(stemEnd)
	f.MoveStartSelecting()
	return f
}

func pathParent(path string) string {
	path = filepath.ToSlash(path)
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[:i]
	}
	return ""
}

func pathBase(path string) string {
	path = filepath.ToSlash(path)
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}
	return path
}

func pathJoin(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}

func (s *State) beginTreeRename(id string) {
	s.beginTreeEdit(treeRename, id)
}

func (s *State) treeEditKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	e := s.treeEdit
	if e == nil || s.focused() != PaneTree {
		return false
	}
	if e.committing {
		return true
	}
	switch k.Key {
	case flatte.KeyEnter:
		s.commitTreeEdit(false, fx)
	case flatte.KeyEscape:
		s.treeEdit = nil
	default:
		if !s.inputEvent(k, fx) && k.Mod.Contains(flatte.ModSuper) {
			return false // Penne's own chords
		}
	}
	return true
}

func (s *State) commitTreeEdit(outside bool, fx flatte.Effects[State]) bool {
	e := s.treeEdit
	if e == nil {
		return true
	}
	if e.committing || s.fileOp != nil {
		return false
	}
	name := e.name.Value
	if e.kind == treeRename && name == e.nameInitial() {
		s.treeEdit = nil
		return true
	}
	if name == "" {
		if outside {
			s.treeEdit = nil
			return true
		}
		s.notice = "Enter a name"
		return false
	}
	name, err := validTreeName(e.kind, name)
	if err != nil {
		s.notice = "Invalid name: " + err.Error()
		return false
	}
	op := &treeOperation{
		kind: e.kind, stateRoot: e.stateRoot, root: e.root,
		from: e.from, edit: e,
	}
	if e.kind == treeRename {
		op.to = pathJoin(e.base, name)
		if s.targetOpen(e.root, op.to, e.from) {
			s.notice = "A file with that name is already open"
			return false
		}
	} else {
		op.to = pathJoin(e.base, name)
		if e.kind == treeCreateFile && s.targetOpen(e.root, op.to, "") {
			s.notice = "A file with that name is already open"
			return false
		}
	}
	e.committing = true
	s.runTreeOperation(op, fx)
	return true
}

func (e *treeEdit) nameInitial() string {
	if e.kind != treeRename {
		return ""
	}
	return pathBase(e.from)
}

func validTreeName(kind treeOpKind, name string) (string, error) {
	name = filepath.ToSlash(name)
	if strings.ContainsRune(name, 0) || name == "." || name == ".." {
		return "", errors.New("choose a file or folder name")
	}
	if kind == treeRename {
		if strings.ContainsRune(name, '/') || name == "" {
			return "", errors.New("a renamed item must have one name")
		}
		return name, nil
	}
	if name == "" || strings.HasPrefix(name, "/") || filepath.IsAbs(filepath.FromSlash(name)) || filepath.VolumeName(filepath.FromSlash(name)) != "" {
		return "", errors.New("choose a path inside this folder")
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("path segments cannot be empty, . or ..")
		}
	}
	return name, nil
}

func (s *State) targetOpen(root, rel, source string) bool {
	target := s.treePath(root, rel)
	sourceID := s.treePath(root, source)
	if target == sourceID {
		return false
	}
	for path := range s.files {
		if path == target || pathWithin(target, path) {
			return true
		}
	}
	for _, tab := range s.tabs {
		if tab.path == target || pathWithin(target, tab.path) {
			return true
		}
	}
	for i, pane := range s.panes {
		if i == s.pane {
			continue
		}
		if pane.path == target || pathWithin(target, pane.path) {
			return true
		}
		for _, tab := range pane.tabs {
			if tab.path == target || pathWithin(target, tab.path) {
				return true
			}
		}
	}
	return false
}

func (s *State) treePath(root, rel string) string {
	if sameTreeRoot(root, s.rootAbs()) {
		return filepath.ToSlash(rel)
	}
	return filepath.Clean(filepath.Join(root, filepath.FromSlash(rel)))
}

func sameTreeRoot(a, b string) bool { return realPath(a) == realPath(b) }

func pathWithin(parent, child string) bool {
	if parent == "" || child == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(parent), filepath.Clean(child))
	return err == nil && filepath.IsLocal(rel) && rel != "."
}

func (s *State) startTreeDuplicate(id string, fx flatte.Effects[State]) {
	if s.scanning {
		s.notice = "Files are still scanning"
		return
	}
	if s.fileOp != nil || id == "" || s.dirs[id] || s.isSection(id) || strings.HasSuffix(id, placeholderSuffix) {
		return
	}
	root, rel, ok := s.treeLocation(id)
	if !ok {
		return
	}
	s.runTreeOperation(&treeOperation{kind: treeDuplicate, stateRoot: s.root, root: root, from: rel, occupied: s.occupiedPaths(root, rel)}, fx)
}

func (s *State) occupiedPaths(root, source string) []string {
	parent := pathParent(source)
	seen := map[string]bool{}
	add := func(path string) {
		if path == "" || isPage(path) {
			return
		}
		var rel string
		if sameTreeRoot(root, s.rootAbs()) {
			if filepath.IsAbs(path) {
				return
			}
			rel = path
		} else {
			if !filepath.IsAbs(path) {
				return
			}
			var err error
			rel, err = filepath.Rel(root, path)
			if err != nil || !filepath.IsLocal(rel) {
				return
			}
			rel = filepath.ToSlash(rel)
		}
		if pathParent(rel) == parent {
			seen[rel] = true
		}
	}
	for path := range s.files {
		add(path)
	}
	for _, tab := range s.tabs {
		add(tab.path)
	}
	for i, pane := range s.panes {
		if i != s.pane {
			add(pane.path)
			for _, tab := range pane.tabs {
				add(tab.path)
			}
		}
	}
	paths := make([]string, 0, len(seen))
	for path := range seen {
		paths = append(paths, path)
	}
	return paths
}

func (s *State) confirmTreeTrash(id string, fx flatte.Effects[State]) {
	if s.scanning {
		s.notice = "Files are still scanning"
		return
	}
	if s.fileOp != nil || id == "" || s.isSection(id) || strings.HasSuffix(id, placeholderSuffix) {
		return
	}
	root, rel, ok := s.treeLocation(id)
	if !ok || rel == "" {
		return
	}
	op := &treeOperation{kind: treeTrash, stateRoot: s.root, root: root, from: rel}
	s.fileOp = op
	dirty := s.dirtyUnder(root, rel)
	label := "Move to Trash"
	title := "Move “" + pathBase(rel) + "” to Trash?"
	message := "This item can be restored from Trash."
	if runtime.GOOS != "darwin" {
		label, title, message = "Delete", "Delete “"+pathBase(rel)+"”?", "This deletion is permanent."
	}
	if dirty {
		message = "This item contains unsaved edits. They will be lost."
	}
	flatte.Alert(fx, "tree.trash.confirm", flatte.AlertDialog{
		Title: title, Message: message, Buttons: []string{label, "Cancel"},
	}, func(s *State, button int, err error) {
		if s.fileOp != op {
			return
		}
		if s.root != op.stateRoot || !s.treeRootLive(op.root) {
			s.fileOp = nil
			return
		}
		if err != nil || button != 0 {
			s.fileOp = nil
			return
		}
		s.runTreeOperation(op, fx)
	})
}

func (s *State) dirtyUnder(root, rel string) bool {
	target := filepath.Clean(filepath.Join(root, filepath.FromSlash(rel)))
	for path, f := range s.files {
		if !f.ready() || !f.doc.Dirty() {
			continue
		}
		abs := onDisk(s.root, path)
		if filepath.Clean(abs) == target || pathWithin(target, abs) {
			return true
		}
	}
	return false
}

func (s *State) treeRootLive(root string) bool {
	if sameTreeRoot(root, s.rootAbs()) {
		return true
	}
	for _, f := range s.folders {
		if filepath.Clean(f.path) == filepath.Clean(root) {
			return true
		}
	}
	return false
}

func (s *State) treeRootScanned(root string) bool {
	if sameTreeRoot(root, s.rootAbs()) {
		return !s.scanning
	}
	for _, f := range s.folders {
		if filepath.Clean(f.path) == filepath.Clean(root) {
			return f.scanned
		}
	}
	return false
}

func (s *State) runTreeOperation(op *treeOperation, fx flatte.Effects[State]) {
	if s.fileOp != nil && s.fileOp != op {
		return
	}
	s.fileOp = op
	s.treeEpoch++
	s.loading = map[string]bool{}
	if op.kind == treeRename || op.kind == treeTrash {
		s.markPathsMoving(op)
	}
	workspaceRoot := s.rootAbs()
	if !sameTreeRoot(op.root, workspaceRoot) {
		flatte.Cancel(fx, "folder.scan:"+op.root)
	}
	flatte.Go(fx, "tree.fileop", func(ctx context.Context) (treeOpResult, error) {
		result, err := withFileSystemLock(func() (treeOpResult, error) {
			var result treeOpResult
			if err := ctx.Err(); err != nil {
				return result, err
			}
			var err error
			switch op.kind {
			case treeCreateFile:
				err = workspace.CreateFile(op.root, op.to)
			case treeCreateDir:
				err = workspace.CreateDir(op.root, op.to)
			case treeRename:
				from := filepath.Join(op.root, filepath.FromSlash(op.from))
				to := filepath.Join(op.root, filepath.FromSlash(op.to))
				result.movedFrom = filepath.Join(realPath(filepath.Dir(from)), filepath.Base(from))
				result.to = filepath.Join(realPath(filepath.Dir(to)), filepath.Base(to))
				err = workspace.Rename(op.root, op.from, op.to)
			case treeDuplicate:
				result.created, err = workspace.DuplicateAvoiding(op.root, op.from, op.occupied)
			case treeTrash:
				err = moveToTrash(op.root, op.from)
			}
			return result, err
		})
		if err != nil {
			return treeOpResult{}, err
		}
		if ctx.Err() != nil {
			return treeOpResult{}, ctx.Err()
		}
		result.tree, result.scanErr = workspace.Scan(op.root, 0)
		if result.scanErr == nil && !sameTreeRoot(op.root, workspaceRoot) {
			prefixPaths(result.tree.Root.Children, op.root)
			result.tree.Root.Path = op.root
		}
		return result, nil
	}, func(s *State, result treeOpResult, err error) {
		if s.fileOp != op {
			return
		}
		s.fileOp = nil
		if s.root != op.stateRoot || !s.treeRootLive(op.root) {
			s.finishPathsMoving(op, false)
			if op.edit != nil && s.treeEdit == op.edit {
				s.treeEdit = nil
			}
			return
		}
		if err != nil {
			s.finishPathsMoving(op, false)
			s.reloadMovingFiles(op, fx)
			if op.edit != nil && s.treeEdit == op.edit {
				op.edit.committing = false
				s.notice = fileOperationNotice(op.kind, err)
			} else {
				s.notice = fileOperationNotice(op.kind, err)
			}
			s.reloadPendingDirs(fx)
			return
		}
		if op.kind == treeRename {
			s.renameTreePaths(op.from, op.to, op.root, result.movedFrom, result.to, fx)
		}
		if op.kind == treeTrash {
			s.closeTrashed(op, fx)
		}
		if result.scanErr == nil {
			s.applyTreeOperationScan(op.root, result.tree)
		} else {
			s.notice = "Could not refresh Files: " + result.scanErr.Error()
		}
		if op.edit != nil && s.treeEdit == op.edit {
			s.treeEdit = nil
		}
		s.finishPathsMoving(op, op.kind == treeTrash)
		changedDir := filepath.Join(op.root, filepath.FromSlash(pathParent(op.from)))
		if op.kind == treeCreateFile || op.kind == treeCreateDir {
			changedDir = filepath.Join(op.root, filepath.FromSlash(op.edit.base))
		}
		s.refreshChanges(changedDir, fx)
		switch op.kind {
		case treeCreateFile:
			id := s.treePath(op.root, op.to)
			s.reveal(id)
			s.openTab(id, true, fx)
		case treeCreateDir:
			if result.scanErr == nil {
				id := s.treePath(op.root, op.to)
				if e := findEntryPath(s.entries, id); e != nil && len(e.Children) == 0 {
					if s.emptyDirs == nil {
						s.emptyDirs = map[string]bool{}
					}
					s.emptyDirs[id] = true
				}
				s.rebuildTree()
				s.reveal(id)
				s.expand(id)
			}
		case treeRename:
			id := s.treePath(op.root, op.to)
			s.reveal(id)
		case treeDuplicate:
			id := s.treePath(op.root, result.created)
			s.reveal(id)
			s.openTab(id, true, fx)
		case treeTrash:
			s.rebuildTree()
		}
		s.reloadPendingDirs(fx)
	})
}

func (s *State) reloadMovingFiles(op *treeOperation, fx flatte.Effects[State]) {
	for _, f := range op.files {
		if f.loading && s.files[f.path] == f && s.tabbed(f.path) {
			s.loadFile(f.path, "file.open", fx)
		}
	}
}

func fileOperationNotice(kind treeOpKind, err error) string {
	if errors.Is(err, fs.ErrExist) {
		return "That name already exists"
	}
	verb := "create"
	switch kind {
	case treeCreateDir:
		verb = "create folder"
	case treeRename:
		verb = "rename"
	case treeDuplicate:
		verb = "duplicate"
	case treeTrash:
		verb = "delete"
	}
	return fmt.Sprintf("Could not %s: %v", verb, err)
}

func (s *State) markPathsMoving(op *treeOperation) {
	for path, f := range s.files {
		if !s.operationPathMatches(op, path) {
			continue
		}
		p := s.pathOpFor(f)
		p.generation.Add(1)
		p.moving.Store(true)
		op.files = append(op.files, f)
		op.paths = append(op.paths, p)
	}
}

func (s *State) finishPathsMoving(op *treeOperation, removed bool) {
	for i, f := range op.files {
		p := op.paths[i]
		p.moving.Store(false)
		if removed {
			f.move = nil
		}
	}
}

func (s *State) operationPathMatches(op *treeOperation, path string) bool {
	abs := onDisk(s.root, path)
	target := filepath.Clean(filepath.Join(op.root, filepath.FromSlash(op.from)))
	return filepath.Clean(abs) == target || pathWithin(target, abs)
}

func (s *State) applyTreeOperationScan(root string, tree workspace.Tree) {
	if sameTreeRoot(root, s.rootAbs()) {
		s.entries = tree.Root
		s.fileCount, s.truncated = tree.Count, tree.Truncated
		s.rebuildTree()
		return
	}
	for _, f := range s.folders {
		if filepath.Clean(f.path) == filepath.Clean(root) {
			f.entries, f.scanned, f.err = tree.Root, true, nil
			s.rebuildTree()
			return
		}
	}
}

func (s *State) renameTreePaths(from, to, root, movedFrom, movedTo string, fx flatte.Effects[State]) {
	oldID, newID := s.treePath(root, from), s.treePath(root, to)
	var expanded []string
	for _, row := range s.tree.VisibleRows() {
		if row.Expanded {
			expanded = append(expanded, remapTreePath(row.ID, oldID, newID))
		}
	}
	remap := func(path string) string {
		if filepath.IsAbs(path) == filepath.IsAbs(oldID) {
			return remapTreePath(path, oldID, newID)
		}
		return path
	}
	s.entries = remapEntries(s.entries, oldID, newID)
	files := make(map[string]*openFile, len(s.files))
	var reload []string
	var renamed []*openFile
	for path, f := range s.files {
		next := remap(path)
		if next != path && f.loading {
			loaded := &openFile{path: next, loading: true}
			files[next] = loaded
			if s.file == f {
				s.file = loaded
			}
			f.move = nil
			reload = append(reload, next)
			continue
		}
		if next != path {
			f.path = next
			f.target = f.target.Renamed(movedFrom, movedTo)
			renamed = append(renamed, f)
		}
		if f.move != nil {
			f.move.moving.Store(false)
		}
		f.origin.Top = remap(f.origin.Top)
		files[next] = f
	}
	s.files = files
	for i := range s.tabs {
		s.tabs[i].path = remapTabPath(s.tabs[i].path, remap)
	}
	for i := range s.panes {
		s.panes[i].path = remapTabPath(s.panes[i].path, remap)
		for j := range s.panes[i].tabs {
			s.panes[i].tabs[j].path = remapTabPath(s.panes[i].tabs[j].path, remap)
		}
	}
	s.file.path = remapTabPath(s.file.path, remap)
	s.recent = remapList(s.recent, remap)
	if len(s.jumps) > 0 {
		jumps := make(map[string]place, len(s.jumps))
		for path, p := range s.jumps {
			path, p.path = remap(path), remap(p.path)
			jumps[path] = p
		}
		s.jumps = jumps
	}
	if len(s.loadFailed) > 0 {
		failed := map[string]bool{}
		for path, value := range s.loadFailed {
			failed[remap(path)] = value
		}
		s.loadFailed = failed
	}
	if len(s.restore.views) > 0 {
		views := map[string]restore.View{}
		for path, value := range s.restore.views {
			views[remap(path)] = value
		}
		s.restore.views = views
	}
	if len(s.restore.unsaved) > 0 {
		unsaved := map[string]keptText{}
		for path, value := range s.restore.unsaved {
			unsaved[remap(path)] = value
		}
		s.restore.unsaved = unsaved
	}
	if len(s.emptyDirs) > 0 {
		dirs := map[string]bool{}
		for path, value := range s.emptyDirs {
			dirs[remap(path)] = value
		}
		s.emptyDirs = dirs
	}
	if len(s.restore.languages) > 0 {
		langs := map[string]string{}
		for path, lang := range s.restore.languages {
			langs[remap(path)] = lang
		}
		s.restore.languages = langs
	}
	for _, f := range renamed {
		if f.ready() {
			lang, _ := s.languageFor(f.path)
			s.setFileLanguage(f, lang, fx)
		}
	}
	s.restore.last = nil
	if next := remap(s.find.key.path); next != s.find.key.path {
		s.find.searching = false
		s.find.key.path, s.find.key.version = next, 0
		s.find.searcher, s.find.matches, s.find.current = nil, nil, -1
	}
	s.remapDiffs(remap, fx)
	for i := range s.folders {
		f := s.folders[i]
		f.entries = remapEntries(f.entries, oldID, newID)
	}
	s.rebuildTree()
	slices.SortFunc(expanded, func(a, b string) int { return strings.Count(a, "/") - strings.Count(b, "/") })
	for _, path := range expanded {
		s.expand(path)
	}
	for _, path := range reload {
		s.loadFile(path, "file.open", fx)
	}
	s.loadPanes(fx)
	s.requestFind(false, fx)
}

func remapTreePath(path, from, to string) string {
	if path == from {
		return to
	}
	if strings.HasPrefix(path, from+"/") {
		return to + strings.TrimPrefix(path, from)
	}
	return path
}

func remapTabPath(tab string, remap func(string) string) string {
	if key, ok := diffOf(tab); ok {
		path, rev := splitDiffKey(key)
		if next := remap(path); next != path {
			return diffTab(diffKey(next, rev))
		}
		return tab
	}
	return remap(tab)
}

func remapList(paths []string, remap func(string) string) []string {
	for i := range paths {
		paths[i] = remap(paths[i])
	}
	return paths
}

func (s *State) remapDiffs(remap func(string) string, fx flatte.Effects[State]) {
	next := make(map[string]*diffView, len(s.diffs))
	var reload []*diffView
	for key, dv := range s.diffs {
		path, rev := splitDiffKey(key)
		newPath := remap(path)
		if newPath != path {
			flatte.Cancel(fx, "diff.semantic:"+key)
			dv.path = newPath
			dv.origin.Top = remap(dv.origin.Top)
			dv.loading, dv.err, dv.computed = false, nil, false
			dv.base, dv.disk, dv.work, dv.ops = vcs.Base{}, nil, nil, nil
			dv.from, dv.ver, dv.colors, dv.coloring = nil, 0, [2]*syntax.Colors{}, [2]bool{}
			dv.open, dv.all = nil, false
			dv.semantic, dv.semanticLang = nil, ""
			dv.semanticSummary, dv.formatCount = "", 0
			dv.rowsCached = [2]bool{}
			dv.semanticGen++
			dv.opsVersion++
			dv.resultVersion++
			dv.semanticOpen, dv.symbols = nil, symbolPicker{}
			newKey := diffKey(newPath, rev)
			next[newKey] = dv
			if s.tabbed(diffTab(newKey)) {
				reload = append(reload, dv)
			}
		} else {
			next[key] = dv
		}
	}
	s.diffs = next
	for _, dv := range reload {
		s.loadDiff(dv.path, dv.rev, fx)
	}
}

func remapEntries(entry workspace.Entry, from, to string) workspace.Entry {
	entry.Path = remapTreePath(entry.Path, from, to)
	for i := range entry.Children {
		entry.Children[i] = remapEntries(entry.Children[i], from, to)
	}
	return entry
}

func findEntryPath(entry workspace.Entry, path string) *workspace.Entry {
	if entry.Path == path {
		return &entry
	}
	for i := range entry.Children {
		if result := findEntryPath(entry.Children[i], path); result != nil {
			return result
		}
	}
	return nil
}

func (s *State) closeTrashed(op *treeOperation, fx flatte.Effects[State]) {
	affected := func(path string) bool {
		if key, ok := diffOf(path); ok {
			path, _ = splitDiffKey(key)
		}
		return s.operationPathMatches(op, path)
	}
	for {
		closed := false
		for _, tab := range s.tabs {
			if affected(tab.path) {
				s.closeTab(tab.path, fx)
				closed = true
				break
			}
		}
		if closed {
			continue
		}
		for i, pane := range s.panes {
			if i == s.pane {
				continue
			}
			for _, tab := range pane.tabs {
				if affected(tab.path) {
					s.activatePane(i)
					s.closeTab(tab.path, fx)
					closed = true
					break
				}
			}
			if closed {
				break
			}
		}
		if !closed {
			break
		}
	}
	for path := range s.files {
		if s.operationPathMatches(op, path) {
			delete(s.files, path)
		}
	}
	for key := range s.diffs {
		path, _ := splitDiffKey(key)
		if s.operationPathMatches(op, path) {
			delete(s.diffs, key)
		}
	}
	s.recent = slices.DeleteFunc(s.recent, affected)
	for path := range s.jumps {
		if affected(path) {
			delete(s.jumps, path)
		}
	}
	for path := range s.loadFailed {
		if affected(path) {
			delete(s.loadFailed, path)
		}
	}
	for path := range s.restore.views {
		if affected(path) {
			delete(s.restore.views, path)
		}
	}
	for path := range s.emptyDirs {
		if affected(path) {
			delete(s.emptyDirs, path)
		}
	}
	s.restore.last = nil
	if affected(s.find.key.path) {
		s.find = findState{}
	}
}

// treeEditNode is the row a new file's or folder's name is typed in.
func (s *State) treeEditNode(depth int, g, focused bool) layout.Node {
	row := kit.ListRow{ID: idTreeEditName + ".row", Indent: 2 * depth, Disclosure: kit.DisclosureLeaf}
	at := 1 // after the chevron's room
	if g {
		row.Icon = layout.IconFile
		if s.treeEdit.kind == treeCreateDir {
			row.Icon = layout.IconFolder
		}
		at++
	}
	n := row.Layout()
	if l, ok := n.(layout.Row); ok && at < len(l.Children) {
		l.Children[at] = s.treeEdit.name.Layout(idTreeEditName, focused && !s.treeEdit.committing)
		return l
	}
	return n
}
