package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// Folders of other projects can be added to the file tree, beside the
// workspace's: each a section, its files named by absolute path. Tabs,
// terminals and agents are the window's, whichever folder they are about.

// rootID is the workspace's own section, there once a folder was added.
const rootID = "."

// folder is an added one.
type folder struct {
	path     string // real, absolute
	name     string
	entries  workspace.Entry // with absolute paths
	scanned  bool
	scanning bool
	err      error
	reveal   string // a file to show once the folder is listed
	origin   vcs.Origin
}

// folderOf is the added folder that is, or holds, path; or nil.
func (s *State) folderOf(path string) *folder {
	for _, f := range s.folders {
		if path == f.path || strings.HasPrefix(path, f.path+"/") {
			return f
		}
	}
	return nil
}

// isSection reports a tree row that is a whole folder.
func (s *State) isSection(id string) bool {
	if id == rootID {
		return len(s.folders) > 0
	}
	f := s.folderOf(id)
	return f != nil && f.path == id
}

// projectCollapsed reports whether section id is collapsed (and not about
// to expand once listed).
func (s *State) projectCollapsed(id string) bool {
	return !s.expanded(id) && !s.treeWatch.pendingExpanded[id]
}

func (s *State) mouseTreeArea(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	treeTarget := overTreeBody(m.Target) || m.Target == idTreePane ||
		strings.HasPrefix(m.Target, treeRowPrefix) || strings.HasPrefix(m.Target, treePinPrefix) ||
		strings.HasPrefix(m.Target, treeChevronPrefix)
	if !treeTarget {
		return false
	}
	switch m.Button {
	case flatte.MouseWheelUp, flatte.MouseWheelDown:
		s.scrollTree(m)
	case flatte.MouseLeft:
		s.focus.Select(int(PaneTree))
		if id, ok := strings.CutPrefix(m.Target, treeChevronPrefix); ok {
			s.toggle(id, fx) // independent of which row is selected
		} else if id, ok := strings.CutPrefix(m.Target, treeRowPrefix); ok && (m.Mod.Contains(flatte.ModSuper) || m.Mod.Contains(flatte.ModCtrl)) {
			s.pickPair(id)
		} else if ok {
			// A project click selects it; a double-click opens or closes it.
			// Another folder folds at the first click, and a second one so soon
			// after does not undo it.
			project, again := s.isProject(id), m.Clicks >= 2 && s.dirs[id]
			s.selectTreeID(id)
			file := !s.dirs[id]
			if m.Action == flatte.MousePress {
				s.holdTreeRow(id, file, !file && !project && !again, m)
			}
			if file && s.holdsTreeRow(id) {
				return true // dropTreeRow opens it
			}
			if project && m.Clicks >= 2 || !project && !again {
				s.openTreeRow(id, m.Clicks >= 2, fx)
			}
		} else if id, ok := strings.CutPrefix(m.Target, treePinPrefix); ok {
			s.selectTreeID(id)
		}
	}
	return true
}

// rootNodes is the tree: the workspace's files or, with others added, a
// section for each folder.
func (s *State) rootNodes() []flatui.TreeNode {
	own := s.treeNodes(s.entries.Children)
	if len(s.folders) == 0 {
		return own
	}
	s.dirs[rootID] = true
	s.expandable[rootID] = len(own) > 0
	s.repos[rootID] = s.entries.Repo
	nodes := []flatui.TreeNode{{ID: rootID, Label: baseName(s.rootAbs()), Children: own}}
	for _, f := range s.folders {
		n := flatui.TreeNode{ID: f.path, Label: f.name}
		s.dirs[f.path] = true
		s.repos[f.path] = f.entries.Repo
		switch {
		case f.err != nil:
			s.expandable[f.path] = true
			n.Children = []flatui.TreeNode{{ID: f.path + placeholderSuffix, Label: "Cannot read this folder"}}
		case !f.scanned:
			s.expandable[f.path] = true
			n.Children = []flatui.TreeNode{{ID: f.path + placeholderSuffix, Label: "Loading…"}}
		default:
			s.expandable[f.path] = len(f.entries.Children) > 0
			n.Children = s.treeNodes(f.entries.Children)
		}
		nodes = append(nodes, n)
	}
	return nodes
}

// prefixPaths makes es's paths absolute under top.
func prefixPaths(es []workspace.Entry, top string) {
	for i := range es {
		es[i].Path = top + "/" + es[i].Path
		prefixPaths(es[i].Children, top)
	}
}

// addFolderDialog is File ▸ Add Folder to Workspace…: one or more folders,
// chosen from beside the selected project.
func (s *State) addFolderDialog(fx flatte.Effects[State]) {
	s.chooseOpen(fx, "open.addFolder", flatte.OpenDialog{Title: "Add Folder to Workspace", Directory: besideProject(s.project()), Folders: true, Multiple: true},
		func(s *State, paths []string, err error) {
			switch {
			case err != nil:
				s.notice = "Could not show the open dialog: " + err.Error()
			case len(paths) > 0:
				s.setTool(toolFiles, true)
				for _, p := range paths {
					s.addFolder(p, "", fx)
				}
			}
		})
}

// besideProject is where the folder picker starts: the folder holding the
// project at dir, or dir itself at the file system's root.
func besideProject(dir string) string {
	if parent := filepath.Dir(dir); parent != dir {
		return parent
	}
	return dir
}

// filesTitle is the tree's name: Projects once it holds more than one,
// Files while it shows one.
func (s *State) filesTitle() string {
	if len(s.folders) > 0 {
		return "Projects"
	}
	return "Files"
}

// includesFolder reports whether path is root or a folder within it.
func includesFolder(root, path string) bool {
	_, in := within(root, path)
	return in || filepath.Clean(root) == filepath.Clean(path)
}

// addFolder adds the folder at path, then shows the file reveal in it. One
// already in the tree, as part of a folder there, is shown instead: a file
// is in the tree once.
func (s *State) addFolder(path, reveal string, fx flatte.Effects[State]) {
	path = realPath(path)
	root := realPath(s.rootAbs())
	if includesFolder(root, path) {
		if rel, ok := within(root, path); ok {
			s.reveal(filepath.ToSlash(rel))
		}
		s.notice = filepath.Base(path) + " is already in " + s.filesTitle()
		return
	}
	if f := s.folderOf(path); f != nil {
		s.reveal(path)
		s.notice = filepath.Base(path) + " is already in " + s.filesTitle()
		return
	}
	if includesFolder(path, root) {
		s.notice = filepath.Base(path) + " holds the open folder: use Open Folder to open it"
		return
	}
	first := len(s.folders) == 0
	s.folders = slices.DeleteFunc(s.folders, func(f *folder) bool { return strings.HasPrefix(f.path, path+"/") })
	f := &folder{path: path, name: filepath.Base(path), reveal: reveal}
	s.folders = append(s.folders, f)
	s.nameFolders()
	s.rebuildTree()
	if first && !s.restore.rootCollapsed {
		s.expand(rootID)
		if !s.expandable[rootID] {
			// The workspace scan may still be in flight.
			s.treeWatch.pendingExpanded[rootID] = true
		}
	}
	s.expand(path)
	s.selectTreeID(path)
	s.scanFolder(f, fx)
}

// nameFolders names each added folder: a linked worktree by its
// repository and branch, unless another project has that repository's name
// (a worktree beside its repository), then by its own folder; folders of
// the same name by their parent's.
func (s *State) nameFolders() {
	root := baseName(s.rootAbs())
	linked := func(f *folder) bool { return f.origin.Linked && f.origin.Top == f.path }
	repos, bases := map[string]int{root: 1}, map[string]int{root: 1}
	for _, f := range s.folders {
		base := filepath.Base(f.path)
		bases[base]++
		if linked(f) {
			repos[f.origin.Repo]++
		} else {
			repos[base]++
		}
	}
	for _, f := range s.folders {
		base := filepath.Base(f.path)
		switch {
		case linked(f) && repos[f.origin.Repo] > 1:
			f.name = base + " ⎇ " + f.origin.Branch
		case linked(f):
			f.name = f.origin.Repo + " ⎇ " + f.origin.Branch
		case bases[base] > 1:
			f.name = base + " · " + filepath.Base(filepath.Dir(f.path))
		default:
			f.name = base
		}
	}
}

func (s *State) scanFolder(f *folder, fx flatte.Effects[State]) {
	s.cancelTreeWatch()
	f.scanning = true
	if s.treeWatch.folders != nil {
		base := s.treeWatch.folders[f]
		base.set, base.snapshot = false, workspace.DirSnapshot{}
		base.dirs = []string{f.path}
		s.treeWatch.folders[f] = base
	}
	type listing struct {
		tree   workspace.Tree
		base   treeWatchBase
		origin vcs.Origin
	}
	budget := s.deps.scanBudget
	flatte.Latest(fx, "folder.scan:"+f.path,
		func(ctx context.Context) (listing, error) {
			started := time.Now()
			t, err := workspace.ScanContext(ctx, f.path, budget)
			if err != nil {
				return listing{}, err
			}
			prefixPaths(t.Root.Children, f.path)
			t.Root.Path = f.path
			l := listing{tree: t}
			if l.base, err = watchedSince(ctx, f.path, t.Root, started); err != nil {
				return listing{}, err
			}
			l.origin, _ = vcs.OriginOf(vcs.Background(ctx), f.path) // none outside a repository
			return l, nil
		},
		func(s *State, l listing, err error) {
			if !slices.Contains(s.folders, f) {
				return // removed meanwhile
			}
			f.scanning = false
			f.scanned, f.err, f.entries = true, err, l.tree.Root
			if s.treeWatch.folders == nil {
				s.treeWatch.folders = map[*folder]treeWatchBase{}
			}
			base := treeWatchBase{dirs: []string{f.path}, ready: s.treeWatch.folders[f].ready}
			if err == nil {
				base = l.base
			}
			s.treeWatch.folders[f] = base
			f.origin = l.origin
			s.nameFolders()
			s.rebuildTree()
			if f.reveal != "" {
				s.reveal(f.reveal)
				f.reveal = ""
			}
			s.refreshQuickTree(fx)
			s.syncProjectSymbolIndex(nil, fx)
			s.syncFileIndex(fx)
			s.loadWanted(fx)
		})
}

// removeFolder takes an added folder out of the tree; its open tabs stay.
func (s *State) removeFolder(path string, fx flatte.Effects[State]) {
	if s.fileOp != nil {
		s.notice = "A file operation is in progress"
		return
	}
	if len(s.folders) == 1 && s.folders[0].path == path {
		s.restore.rootCollapsed = s.projectCollapsed(rootID) // the section goes
	}
	s.folders = slices.DeleteFunc(s.folders, func(f *folder) bool { return f.path == path })
	s.nameFolders()
	for id := range s.emptyDirs {
		if id == path || strings.HasPrefix(id, path+"/") {
			delete(s.emptyDirs, id)
		}
	}
	s.rebuildTree()
	s.refreshQuickTree(fx)
	s.syncProjectSymbolIndex(nil, fx)
}

// refreshFolder lists section id again.
func (s *State) refreshFolder(id string, fx flatte.Effects[State]) {
	if s.fileOp != nil {
		s.notice = "A file operation is in progress"
		return
	}
	if id == rootID {
		s.scan(fx)
		return
	}
	if f := s.folderOf(id); f != nil {
		s.scanFolder(f, fx)
	}
}

// showInFiles shows path in the tree, adding its repository (else its
// folder) when it is not there.
func (s *State) showInFiles(path string, fx flatte.Effects[State]) {
	s.setTool(toolFiles, true)
	s.focus.Select(int(PaneTree))
	if !filepath.IsAbs(path) || s.folderOf(path) != nil {
		s.reveal(path)
		return
	}
	top := filepath.Dir(path)
	if f, ok := s.files[path]; ok && f.origin.Top != "" {
		top = f.origin.Top
	}
	if _, err := os.Stat(top); err != nil {
		s.notice = s.tildePath(top) + " is gone"
		return
	}
	s.addFolder(top, path, fx)
}
