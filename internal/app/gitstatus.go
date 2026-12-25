package app

import (
	"context"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/penne/internal/vcs"
)

// gitStatusEvery is how often the tree's git colors are read again: a
// change made outside Penne shows within it.
const gitStatusEvery = 3 * time.Second

// watchGitStatus colors the tree by git status now and every few seconds.
func (s *State) watchGitStatus(fx flatte.Effects[State]) {
	s.readGitStatus(false, nil, fx)
	s.lookEvery(gitStatusEvery, (*State).pollGitStatus, fx)
}

// pollGitStatus is the periodic read: one lands before the next starts, so
// a status that takes longer than the interval is not cancelled by its
// own next tick and never lands. loadGitStatus is a user's refresh, which
// supersedes a read that is out.
func (s *State) pollGitStatus(fx flatte.Effects[State]) {
	if s.statusReading {
		return
	}
	s.readGitStatus(false, nil, fx)
}

// followGitStatus reads the status after an agent's report from dirs: one that is out
// lands first and is followed by another, so reports that come fast neither
// restart it nor pile up.
func (s *State) followGitStatus(dirs []string, fx flatte.Effects[State]) {
	if s.statusReading {
		s.statusAgain = append(s.statusAgain, dirs...)
		return
	}
	s.readGitStatus(false, dirs, fx)
}

// statusDirs are the folders whose working trees the tree shows, each once:
// the workspace, each added folder and each repository inside them.
func (s *State) statusDirs() []string {
	root := s.rootAbs()
	dirs := []string{root}
	for _, f := range s.folders {
		dirs = append(dirs, f.path)
	}
	open := len(dirs)
	for id := range s.repos {
		if filepath.IsAbs(id) {
			dirs = append(dirs, id)
		} else {
			dirs = append(dirs, filepath.Join(root, filepath.FromSlash(id)))
		}
	}
	return slices.Concat(dirs[:open], slices.DeleteFunc(dirs[open:], func(d string) bool { return slices.Contains(dirs[:open], d) }))
}

// loadGitStatus reads the status for the user, who did something: at once,
// in place of a read that is out. With dirs, it was in the working trees that
// hold them (files or folders): the others keep what the last look found.
func (s *State) loadGitStatus(fx flatte.Effects[State], dirs ...string) {
	s.readGitStatus(true, dirs, fx)
}

// readGitStatus reads, off the loop, each working tree's changed files and
// keeps their states by tree ID, folders taking the strongest inside; for the
// user (asked) or for nobody in particular; of those holding within (files or
// folders) alone, when given. A tree whose read fails keeps what the last one
// found, and one that is gone keeps nothing. The Commit pane's listing, when
// it shows, comes from the same git process.
func (s *State) readGitStatus(asked bool, within []string, fx flatte.Effects[State]) {
	if s.noFolder {
		return
	}
	if s.statusReading && len(within) > 0 { // it takes that one's place
		if len(s.statusWithin) == 0 {
			within = nil
		} else {
			within = slices.Concat(within, s.statusWithin, s.statusAgain)
		}
	}
	s.statusReading, s.statusWithin, s.statusAgain = true, within, nil
	last := s.statusFiles
	workDir := ""
	if s.followsWork() {
		workDir = s.project()
	}
	root, dirs, sections := s.root, s.statusDirs(), s.sectionDirs()
	readStatuses, readHead, open := s.deps.readStatuses, s.deps.readHead, 1+len(s.folders) // the first of dirs
	type status struct {
		files    map[string]vcs.FileState
		trees    map[string]map[string]vcs.FileState // files, by working tree
		branches map[string]string                   // by section ID: the branch of a section that is a repository
		covers   bool                                // git speaks for the workspace and every added folder
		work     *workRead                           // workDir's
	}
	flatte.Latest(fx, "git.status",
		func(ctx context.Context) (status, error) {
			if !asked {
				ctx = vcs.Background(ctx)
			}
			out := status{files: map[string]vcs.FileState{}, trees: map[string]map[string]vcs.FileState{}, branches: map[string]string{}, covers: true}
			maps.Copy(out.trees, last)
			seen, here := map[string]bool{}, map[string]bool{} // read already; still among the folders
			workTop := ""
			if workDir != "" {
				workTop, _ = vcs.Top(ctx, workDir) // none: loadWork says so
			}
			again := map[string]bool{}
			for _, path := range within {
				in := []string{path}
				if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
					in = []string{filepath.Dir(path), filepath.Dir(realPath(path))} // a link may lead to another tree
				}
				for _, dir := range in {
					if at, err := vcs.Top(ctx, dir); err == nil {
						again[at] = true
					}
				}
			}
			keep := func(top string, files map[string]vcs.FileState) {
				seen[top], here[top], out.trees[top] = true, true, files
			}
			for i, dir := range dirs {
				at, _ := vcs.Top(ctx, dir) // none: no repository, which the read says
				if seen[at] {
					continue
				}
				here[at] = at != "" // a read that fails keeps what the last one found
				if files, known := last[at]; known && len(within) > 0 && !again[at] {
					keep(at, files)
					continue
				}
				if at != "" && at == workTop {
					if r, err := readWork(ctx, workDir); err == nil {
						out.work = &r
						keep(at, r.work.States)
						continue
					}
				}
				top, files, err := readStatuses(ctx, dir)
				if err != nil && i < open {
					out.covers = false
				}
				if err != nil || seen[top] {
					continue // not in a repository, read already, or failed: the last read stands
				}
				if top == "" {
					top = at // a read that names no tree is its folder's
				}
				keep(top, files)
			}
			for top := range out.trees {
				if !here[top] {
					delete(out.trees, top) // gone: a folder taken out, a repository removed
				}
			}
			for _, files := range out.trees {
				maps.Copy(out.files, files)
			}
			for id, dir := range sections {
				if head, err := readHead(ctx, dir); err == nil && realPath(head.Top) == realPath(dir) {
					out.branches[id] = head.Branch // one per repository: a folder inside one names none
				}
			}
			return out, ctx.Err()
		},
		func(s *State, st status, err error) {
			s.statusReading = false
			if again := s.statusAgain; len(again) > 0 {
				defer func() {
					if !s.statusReading { // else what follows reads it
						s.readGitStatus(false, again, fx)
					}
				}()
			}
			if err != nil || s.root != root {
				return
			}
			s.statusFiles = st.trees
			was := s.gitStates
			if s.gitStates = s.treeStates(st.files); was != nil && !maps.Equal(was, s.gitStates) {
				s.relistReviews(fx)
				s.treeWatch.whole = true
				defer s.treeWatchTick(fx) // now: the language servers wait to hear of it
			}
			s.treeWatch.covered = st.covers
			s.sections = s.sectionInfos(st.files, st.branches)
			switch {
			case !s.followsWork() || s.commit.reading: // the pane's own read lands
			case st.work != nil && workDir == s.project():
				s.keepWork(*st.work, fx)
			default: // shown since, or not read with it
				s.loadWork(fx)
			}
		})
}

// sectionInfo is what a Files section's header says of it: its branch,
// and how many of its files changed.
type sectionInfo struct {
	branch  string
	changed int
}

// sectionDirs is each section's folder by its tree ID: the workspace's and
// each added one (none while the workspace is alone).
func (s *State) sectionDirs() map[string]string {
	if len(s.folders) == 0 {
		return nil
	}
	out := map[string]string{rootID: s.rootAbs()}
	for _, f := range s.folders {
		out[f.path] = f.path
	}
	return out
}

// sectionInfos counts each section's changed files.
func (s *State) sectionInfos(files map[string]vcs.FileState, branches map[string]string) map[string]sectionInfo {
	if len(s.folders) == 0 {
		return nil
	}
	out := map[string]sectionInfo{}
	for id, b := range branches {
		out[id] = sectionInfo{branch: b}
	}
	for abs := range files {
		id := nameIn(s.root, abs)
		section := rootID
		if filepath.IsAbs(id) {
			f := s.folderOf(id)
			if f == nil {
				continue
			}
			section = f.path
		}
		info := out[section]
		info.changed++
		out[section] = info
	}
	return out
}

// maxBranchRunes is how much of a branch's name a section header shows:
// the folder's own name goes first.
const maxBranchRunes = 14

// shortBranch is branch cut to maxBranchRunes, its end kept (where names
// differ: feature/…-fill).
func shortBranch(branch string) string {
	r := []rune(branch)
	if len(r) <= maxBranchRunes {
		return branch
	}
	return "…" + string(r[len(r)-maxBranchRunes+1:])
}

// sectionTrailing is a section header's branch and count of changed files,
// in the row's quiet text: the names' colors already say how they changed.
func (s *State) sectionTrailing(id string) []layout.Node {
	info, ok := s.sections[id]
	if !ok || !s.isSection(id) {
		return nil
	}
	var out []layout.Node
	if info.branch != "" {
		out = append(out, layout.Label{NodeBase: layout.NodeBase{Tooltip: "On branch " + info.branch}, Text: shortBranch(info.branch), Style: subtle})
	}
	if info.changed > 0 {
		tip := strconv.Itoa(info.changed) + " " + pluralWord(info.changed, "changed file", "changed files")
		out = append(out, layout.Label{NodeBase: layout.NodeBase{Tooltip: tip}, Text: strconv.Itoa(info.changed), Style: subtle})
	}
	return out
}

// treeStates names files' states by tree ID and gives each folder above a
// changed file the strongest state in it.
func (s *State) treeStates(files map[string]vcs.FileState) map[string]vcs.FileState {
	out := map[string]vcs.FileState{}
	mark := func(id string, st vcs.FileState) {
		if st > out[id] {
			out[id] = st
		}
	}
	for abs, st := range files {
		id := nameIn(s.root, abs)
		mark(id, st)
		for p := parentID(id); p != ""; p = parentID(p) {
			if st == vcs.FileDeleted {
				mark(p, vcs.FileModified) // a folder that lost a file has changed
			} else {
				mark(p, st)
			}
			if f := s.folderOf(p); f != nil && f.path == p {
				break // an added folder's own row is its top
			}
		}
	}
	return out
}

// parentID is the tree ID of the folder holding id, "" above the top.
func parentID(id string) string {
	if filepath.IsAbs(id) {
		d := filepath.Dir(id)
		if d == id {
			return ""
		}
		return d
	}
	if id == rootID || !strings.Contains(id, "/") {
		if id == rootID {
			return ""
		}
		return rootID
	}
	return path.Dir(id)
}

// gitColor is the color of a tree row in its git state; ok is false for an
// unchanged one.
func gitColor(st vcs.FileState) (layout.TextColor, bool) {
	switch st {
	case vcs.FileConflicted, vcs.FileDeleted:
		return layout.ColorDanger, true
	case vcs.FileModified:
		return layout.ColorWarning, true
	case vcs.FileAdded, vcs.FileUntracked:
		return layout.ColorSuccess, true
	}
	return layout.ColorDefault, false
}

// gitWord is how a file changed, or what a folder holds, in words.
func gitWord(st vcs.FileState, folder bool) string {
	switch {
	case st == vcs.FileClean:
		return ""
	case folder && st == vcs.FileConflicted:
		return "has conflicts"
	case folder:
		return "has changes"
	case st == vcs.FileConflicted:
		return "in conflict"
	case st == vcs.FileModified:
		return "modified"
	case st == vcs.FileDeleted:
		return "deleted"
	}
	return "new"
}

// gitLetter is a changed file's letter after its name, as other editors
// show it.
func gitLetter(st vcs.FileState) string {
	switch st {
	case vcs.FileConflicted:
		return "!"
	case vcs.FileModified:
		return "M"
	case vcs.FileAdded:
		return "A"
	case vcs.FileUntracked:
		return "U"
	case vcs.FileDeleted:
		return "D"
	}
	return ""
}
