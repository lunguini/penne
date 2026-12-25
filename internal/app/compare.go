package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// Two files, or a file and the clipboard, compared: a diff tab whose left
// side is not a revision of the file on its right. The left one of two files
// is part of the diff's revision (filesOf) and is followed as the right one
// is: its unsaved text, else the disk's. What the clipboard had is kept in
// memory alone, never written: it may be a secret.

// clipRevPrefix starts the revision of a diff against the clipboard:
// "clip:" and which comparison of State.clips.
const clipRevPrefix = "clip:"

// heldClips is how many texts compared are kept with no tab showing them,
// for Go Back.
const heldClips = 8

// heldClip is a file as it would be with the clipboard's text in place of
// the selection, or of all of it.
type heldClip struct {
	id   int
	name string // the file compared, as tabs name it
	text string
	part bool // a selection of was, from-to
	was  buffer.Text
	from buffer.Pos
	to   buffer.Pos
}

// clip reports a diff against the clipboard.
func (dv *diffView) clip() bool { return strings.HasPrefix(dv.rev, clipRevPrefix) }

// clipOf is what a diff against the clipboard compares with.
func (s *State) clipOf(rev string) (heldClip, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(rev, clipRevPrefix))
	i := slices.IndexFunc(s.clips, func(c heldClip) bool { return c.id == n })
	if !strings.HasPrefix(rev, clipRevPrefix) || err != nil || i < 0 {
		return heldClip{}, false
	}
	return s.clips[i], true
}

// base is c as a diff's left side. It runs off the loop.
func (c heldClip) base(rev string) vcs.Base {
	text := strings.ReplaceAll(strings.ReplaceAll(c.text, "\r\n", "\n"), "\r", "\n")
	if !c.part {
		return vcs.Base{Rev: rev, Lines: strings.Split(strings.TrimSuffix(text, "\n"), "\n")}
	}
	// Whole lines selected and copied may differ in their last line's end,
	// which says nothing.
	switch whole := c.to.Col == 0 && c.to.Line > c.from.Line; {
	case whole && !strings.HasSuffix(text, "\n"):
		text += "\n"
	case !whole && c.from.Col == 0 && c.to.Col == len(c.was.Line(c.to.Line)):
		text = strings.TrimSuffix(text, "\n")
	}
	now, _ := c.was.Replace(c.from, c.to, text)
	return textBase(now, rev)
}

// textBase is a text as a diff's left side. It runs off the loop.
func textBase(text buffer.Text, rev string) vcs.Base {
	return vcs.Base{Rev: rev, Lines: text.LinesRange(nil, 0, text.Lines()), Endings: textEndings(text)}
}

// leftFile is the open file with unsaved edits that is rev's left file, and
// its version (nil: the disk has it).
func (s *State) leftFile(rev string) (*openFile, uint64) {
	left, _, ok := filesOf(rev)
	if !ok || left == os.DevNull {
		return nil, 0
	}
	name := filepath.Clean(left)
	if rel, in := within(s.rootAbs(), name); in {
		name = rel
	}
	if f := s.files[name]; f != nil && f.ready() && f.doc.Dirty() {
		return f, f.doc.Version()
	}
	return nil, 0
}

// readLeft is the read, off the loop, of the left one of two files compared.
func (s *State) readLeft(rev string) func() (diffSide, error) {
	left, _, _ := filesOf(rev)
	root := s.root
	if f, _ := s.leftFile(rev); f != nil {
		text := f.doc.Text()
		return func() (diffSide, error) { return diffSide{base: textBase(text, rev)}, nil }
	}
	return func() (diffSide, error) {
		if left == os.DevNull { // git's name for no file
			return diffSide{base: vcs.Base{New: true, Rev: rev}}, nil
		}
		base, ver, err := diskSide(root, left)
		return diffSide{base: base, ver: ver}, err
	}
}

// followLeft reads dv's left file again when what is typed in it, or saved,
// says so.
func (s *State) followLeft(dv *diffView, fx flatte.Effects[State]) {
	if f, ver := s.leftFile(dv.rev); f != dv.leftFrom || ver != dv.leftVer {
		s.reloadBases(func(o *diffView) bool { return o == dv }, fx)
	}
}

// lookAtLefts looks again at the left files on disk.
func (s *State) lookAtLefts(fx flatte.Effects[State]) {
	root := s.root
	for key, dv := range s.diffs {
		left, _, ok := filesOf(dv.rev)
		if !ok || dv.loading || dv.leftLook || !dv.leftDisk.Known() {
			continue
		}
		dv.leftLook = true
		was := dv.leftDisk
		flatte.Go(fx, "diff.left:"+key,
			func(context.Context) (workspace.Version, error) { return workspace.Current(left, was) },
			func(s *State, now workspace.Version, err error) {
				dv.leftLook = false
				if err != nil || s.root != root || s.diffs[key] != dv || dv.leftDisk != was || now.Same(was) {
					return
				}
				s.reloadBases(func(o *diffView) bool { return o == dv }, fx)
			})
	}
}

// moveRev is a diff's revision after a rename: the left file's new name.
func moveRev(rev string, remap func(string) string) string {
	left, gone, ok := filesOf(rev)
	switch {
	case !ok || left == os.DevNull:
		return rev
	case gone:
		return goneRevPrefix + remap(left)
	}
	return fileRevPrefix + remap(left)
}

// filePair are the two files selected in Files: the first, then the one the
// cursor went to with ⌘ held. Moving the cursor ends it.
type filePair struct{ first, second string }

// treePair is the pair selected in Files, while there is one.
func (s *State) treePair() (filePair, bool) {
	p := s.pair
	return p, p.second != "" && s.isTreeFile(p.first) && s.isTreeFile(p.second) && s.filesTree().CursorID() == p.second
}

// isTreeFile reports a row of Files that is a file.
func (s *State) isTreeFile(id string) bool {
	return id != "" && !s.dirs[id] && !strings.HasSuffix(id, placeholderSuffix)
}

// pickPair is a ⌘-click on the row id: it joins the selected file, or
// leaves it.
func (s *State) pickPair(id string) {
	was := s.filesTree().CursorID()
	p, paired := s.treePair()
	s.pair = filePair{}
	switch {
	case paired && id == p.second:
		s.selectTreeID(p.first)
	case paired && id == p.first:
	case id != was && s.isTreeFile(id) && s.isTreeFile(was):
		s.selectTreeID(id)
		s.pair = filePair{was, id}
	default:
		s.selectTreeID(id)
	}
}

// compareTarget is the file a Compare command is about, as tabs name it: the
// one selected in Files with the keyboard there, else the shown one, or the
// shown diff's.
func (s *State) compareTarget() string {
	path := s.currentFile().path
	if s.focused() == PaneTree {
		if path = s.filesTree().CursorID(); !s.isTreeFile(path) {
			return ""
		}
		path = s.tabNamed(path)
	}
	if key, ok := diffOf(path); ok {
		path, _ = splitDiffKey(key)
	}
	if isPage(path) {
		return ""
	}
	return path
}

// compareWith compares the two files selected in Files, or asks what to
// compare the one with.
func (s *State) compareWith(fx flatte.Effects[State]) {
	if p, ok := s.treePair(); ok && s.focused() == PaneTree {
		s.comparePair(p, fx)
		return
	}
	if hl := s.shownHistory(); hl != nil && !hl.local && s.focused() == PaneEditor {
		s.compareChosen(hl, fx)
		return
	}
	if path := s.compareTarget(); path != "" {
		s.pickCompared(path, fx)
		return
	}
	s.notice = "Choose a file to compare"
}

func (s *State) comparePair(p filePair, fx flatte.Effects[State]) {
	s.compareFiles(p.first, s.tabNamed(p.second), fx)
}

// compareFiles shows path, which stays the file edited, against left.
func (s *State) compareFiles(left, path string, fx flatte.Effects[State]) {
	s.openDiff(path, fileRevPrefix+onDisk(s.rootAbs(), left), false, fx)
}

// comparedCommits is how many of a file's last commits it can be compared
// with by name; its history has them all.
const comparedCommits = 20

// pickCompared asks, in the launcher, what to compare path with: a file, the
// open ones first, or itself on a branch or in a commit that changed it.
func (s *State) pickCompared(path string, fx flatte.Effects[State]) {
	s.openQuick()
	q := &s.quick
	q.compared = path
	candidates := slices.DeleteFunc(slices.Clone(q.candidates()), func(c quickCandidate) bool { return onDisk(s.root, c.path) == onDisk(s.root, path) })
	slices.SortStableFunc(candidates, func(a, b quickCandidate) int {
		switch {
		case a.open == b.open:
			return 0
		case a.open:
			return -1
		}
		return 1
	})
	q.catalog = quickCatalog{actions: s.comparedBranches(path)}
	q.candidates = func() []quickCandidate { return candidates }
	q.ranked(rankQuickEntries(candidates, q.catalog, "", true), "")
	root, file, generation := s.root, onDisk(s.root, path), q.generation
	flatte.Latest(fx, "compare.commits",
		func(ctx context.Context) ([]vcs.CommitInfo, error) {
			return fileHistory(ctx, root, file, 0, 0, comparedCommits)
		},
		func(s *State, commits []vcs.CommitInfo, _ error) { // no repository, no commits
			q := &s.quick
			if !q.open || q.compared != path || q.generation < generation || len(commits) == 0 {
				return
			}
			actions := slices.Clone(q.catalog.actions)
			for _, c := range commits {
				detail := c.Short() + " · " + c.Author + " · " + c.When.Format(time.DateOnly)
				actions = append(actions, quickAction{
					kind: quickEntryRevision, group: "Commits", id: commitVersion(c), label: c.Summary, detail: detail,
					text: quickDisplayText(c.Summary, detail, ""), icon: layout.IconClock,
				})
			}
			q.catalog.actions = actions
			s.rerankKept(fx)
		})
}

// comparedBranches are the branches path can be compared with: those of the
// repository it is in.
func (s *State) comparedBranches(path string) []quickAction {
	info := &s.branches.info
	if info.Top == "" || !inTree(onDisk(s.root, path), info.Top) {
		return nil
	}
	var out []quickAction
	add := func(prefix string, list []vcs.Branch) {
		for _, b := range list {
			detail := ""
			if b.Current {
				detail = "Current branch"
			}
			out = append(out, quickAction{
				kind: quickEntryRevision, group: "Branches", id: prefix + b.Name, label: b.Name, detail: detail,
				text: quickDisplayText(b.Name, detail, ""), icon: layout.IconBranch,
			})
		}
	}
	add(refsLocal, info.Local)
	add(refsRemote, info.Followed)
	add(refsRemote, info.Remote)
	return out
}

// compareClipboard asks for the clipboard's text to compare path with, or
// (selection) what is selected in it.
func (s *State) compareClipboard(path string, selection bool, fx flatte.Effects[State]) {
	if path == "" {
		s.notice = "Choose a file to compare"
		return
	}
	c := heldClip{name: path}
	if f := s.currentFile(); selection && f.ready() && f.path == path {
		if from, to, ok := f.doc.Selection(); ok {
			c.part, c.was, c.from, c.to = true, f.doc.Text(), from, to
		}
	}
	s.clipboardPaste = &pasteTarget{compare: &c}
	fx.ReadClipboard()
}

// compareClip shows c's file against c, once the clipboard's text is there.
func (s *State) compareClip(c heldClip, text string, fx flatte.Effects[State]) {
	if text == "" {
		s.notice = "The clipboard has no text"
		return
	}
	c.text = text
	at := slices.IndexFunc(s.clips, func(o heldClip) bool { return !c.part && !o.part && o.name == c.name && o.text == text })
	if at >= 0 {
		c = s.clips[at]
	} else {
		s.clipsMade++
		c.id = s.clipsMade
		s.dropClips()
		s.clips = append(s.clips, c)
	}
	s.openDiff(c.name, clipRevPrefix+strconv.Itoa(c.id), false, fx)
}

// dropClips forgets the oldest texts compared that no tab shows, to have
// room for one more.
func (s *State) dropClips() {
	for i := 0; i < len(s.clips) && len(s.clips) >= heldClips; {
		c := s.clips[i]
		if s.diffs[diffKey(c.name, clipRevPrefix+strconv.Itoa(c.id))] != nil {
			i++
			continue
		}
		s.clips = slices.Delete(s.clips, i, i+1)
	}
}

// compareItems are the Compare items of a file's context menu.
func compareItems(path string) []flatte.MenuItem {
	return []flatte.MenuItem{
		action(actCompareWith, path, commandOf(mCompareWith).label),
		action(actCompareClipboard, path, commandOf(mCompareClipboard).label),
	}
}

// tabNamed is a row of Files as tabs name it.
func (s *State) tabNamed(id string) string {
	if filepath.IsAbs(id) {
		return nameIn(s.root, id)
	}
	return id
}
