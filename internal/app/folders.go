package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
	path    string // real, absolute
	name    string
	entries workspace.Entry // with absolute paths
	scanned bool
	err     error
	reveal  string // a file to show once the folder is listed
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

// rootNodes is the tree: the workspace's files or, with others added, a
// section for each folder.
func (s *State) rootNodes() []flatui.TreeNode {
	own := s.treeNodes(s.entries.Children)
	if len(s.folders) == 0 {
		return own
	}
	s.dirs[rootID] = true
	nodes := []flatui.TreeNode{{ID: rootID, Label: baseName(s.rootAbs()), Children: own}}
	for _, f := range s.folders {
		n := flatui.TreeNode{ID: f.path, Label: f.name}
		s.dirs[f.path] = true
		switch {
		case f.err != nil:
			n.Children = []flatui.TreeNode{{ID: f.path + placeholderSuffix, Label: "Cannot read this folder"}}
		case !f.scanned:
			n.Children = []flatui.TreeNode{{ID: f.path + placeholderSuffix, Label: "Loading…"}}
		default:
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

// addFolderDialog is File ▸ Add Folder to Files….
func (s *State) addFolderDialog(fx flatte.Effects[State]) {
	flatte.OpenFile(fx, "open.addFolder", flatte.OpenDialog{Title: "Add Folder to Files", Directory: filepath.Dir(s.rootAbs()), Folders: true},
		func(s *State, paths []string, err error) {
			switch {
			case err != nil:
				s.notice = "Could not show the open dialog: " + err.Error()
			case len(paths) > 0:
				s.hideTree = false
				s.addFolder(paths[0], "", fx)
			}
		})
}

// addFolder adds the folder at path, then shows the file reveal in it. One
// already in the tree, as part of a folder there, is shown instead: a file
// is in the tree once.
func (s *State) addFolder(path, reveal string, fx flatte.Effects[State]) {
	path = realPath(path)
	root := realPath(s.rootAbs())
	if path == root || strings.HasPrefix(path, root+"/") {
		if rel, ok := within(root, path); ok {
			s.reveal(filepath.ToSlash(rel))
		}
		s.notice = filepath.Base(path) + " is already in Files"
		return
	}
	if f := s.folderOf(path); f != nil {
		s.reveal(path)
		s.notice = filepath.Base(path) + " is already in Files"
		return
	}
	if strings.HasPrefix(root, path+"/") {
		s.notice = filepath.Base(path) + " holds the open folder: use Open Folder to open it"
		return
	}
	first := len(s.folders) == 0
	s.folders = slices.DeleteFunc(s.folders, func(f *folder) bool { return strings.HasPrefix(f.path, path+"/") })
	f := &folder{path: path, name: filepath.Base(path), reveal: reveal}
	s.folders = append(s.folders, f)
	s.nameFolders()
	s.rebuildTree()
	if first {
		s.expand(rootID)
	}
	s.expand(path)
	s.selectTreeID(path)
	s.scanFolder(f, fx)
}

// nameFolders tells apart folders of the same name by their parent's.
func (s *State) nameFolders() {
	n := map[string]int{baseName(s.rootAbs()): 1}
	for _, f := range s.folders {
		n[filepath.Base(f.path)]++
	}
	for _, f := range s.folders {
		if base := filepath.Base(f.path); n[base] > 1 && !strings.Contains(f.name, "⎇") {
			f.name = base + " · " + filepath.Base(filepath.Dir(f.path))
		}
	}
}

func (s *State) scanFolder(f *folder, fx flatte.Effects[State]) {
	type listing struct {
		tree   workspace.Tree
		origin vcs.Origin
	}
	flatte.Latest(fx, "folder.scan:"+f.path,
		func(ctx context.Context) (listing, error) {
			t, err := workspace.Scan(f.path, 0)
			if err != nil {
				return listing{}, err
			}
			prefixPaths(t.Root.Children, f.path)
			t.Root.Path = f.path
			l := listing{tree: t}
			l.origin, _ = vcs.OriginOf(ctx, f.path) // none outside a repository
			return l, nil
		},
		func(s *State, l listing, err error) {
			if !slices.Contains(s.folders, f) {
				return // removed meanwhile
			}
			f.scanned, f.err, f.entries = true, err, l.tree.Root
			if l.origin.Linked && l.origin.Top == f.path {
				f.name = l.origin.Repo + " ⎇ " + l.origin.Branch
			}
			if l.tree.Truncated {
				s.notice = f.name + " has too many files: not all are listed"
			}
			s.rebuildTree()
			if f.reveal != "" {
				s.reveal(f.reveal)
				f.reveal = ""
			}
		})
}

// removeFolder takes an added folder out of the tree; its open tabs stay.
func (s *State) removeFolder(path string) {
	s.folders = slices.DeleteFunc(s.folders, func(f *folder) bool { return f.path == path })
	s.rebuildTree()
}

// refreshFolder lists section id again.
func (s *State) refreshFolder(id string, fx flatte.Effects[State]) {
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
	s.hideTree = false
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
		s.notice = tildePath(top) + " is gone"
		return
	}
	s.addFolder(top, path, fx)
}
