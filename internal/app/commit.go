package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/vcs"
)

// The Commit tool window (a side pane, as IntelliJ's): the workspace
// repository's changes by where they wait — conflicts, staged, unstaged,
// untracked — each file staged or unstaged with its button or Space, its
// diff a click away (what is staged against HEAD, the rest against what is
// staged, where lines are picked to stage: stagediff.go); then the message,
// Amend, and Commit. Fetch, Pull and Push sit in its header.

// Layout IDs of the Commit pane.
const (
	idCommitPane          = "commit.pane"
	idCommitView          = "commit.view"
	idCommitContent       = "commit.content"
	idCommitRows          = "commit.rows" // the files alone, without a message under them
	idCommitMessage       = "commit.message"
	idCommitAmend         = "commit.amend"
	idCommitButton        = "commit.commit"
	idCommitPushButton    = "commit.commitPush"
	idCommitHistory       = "commit.history"
	idCommitHistoryPanel  = "commit.history.panel"
	idCommitFetch         = "commit.fetch"
	idCommitPull          = "commit.pull"
	idCommitPush          = "commit.push"
	commitRowPrefix       = "commit.row:"
	commitHistoryPrefix   = "commit.history.row:"
	commitActSuffix       = ".act"
	commitMessageLines    = 5
	commitHistoryCount    = 30
	commitSubjectAdvised  = 72 // the subject's length past which git tools cut it
	commitHistoryRowsShow = 10
)

// commitState is the Commit pane.
type commitState struct {
	work    vcs.WorkTree
	loaded  bool
	reading bool   // a read of the work tree is out (the status tick lets it land)
	noRepo  bool   // the workspace is in no repository
	busy    string // what git is doing for the pane ("": nothing)
	err     string // what the last of it said, when it failed
	// failed is what the last commit printed when git did not make it, in
	// the repository at failedTop: it stays until the next one starts.
	failed       []string
	failedTop    string
	rows         []commitRow
	list         flatui.List
	folded       map[vcs.Area]bool
	scroll       glide
	lines        listLines
	msg          flatui.Textarea
	typing       bool          // the message has the keyboard
	messageShown bool          // it was scrolled into view for that (showCommitMessage)
	amend        flatui.Toggle // the Amend checkbox
	amended      string        // the message Amend filled in (unticking takes it out again)
	history      []string
	histOpen     bool
	hist         listScroll
	naming       nameTyping // a row's name being typed in the list
	stashes      []vcs.Stash
	// toConflict opens the first conflict's merge view once the work tree
	// is read (a merge, rebase or stash that stopped for conflicts).
	toConflict bool
	saving     *commitSaves // "Save and Commit": the commit that waits for its saves
}

// commitSaves is a commit in the repository at top that waits for files.
type commitSaves struct {
	top   string
	files []*openFile
	run   func(*State)
}

// commitRow is a group's header or a file in it.
type commitRow struct {
	area   vcs.Area
	header bool
	count  int // a header's files
	entry  vcs.Entry
	stash  vcs.Stash // a stash's row (its Ref is entry.Path)
}

// commitAreas are the groups in the pane's order, with their titles.
var commitAreas = []struct {
	area  vcs.Area
	title string
}{
	{vcs.Conflicted, "Conflicts"},
	{vcs.Staged, "Staged"},
	{vcs.Unstaged, "Changes"},
	{vcs.Untracked, "Untracked"},
}

// areaStash is the Commit pane's group of stashes (no area of git's).
const areaStash vcs.Area = 255

func areaTitle(a vcs.Area) string {
	if a == areaStash {
		return "Stashes"
	}
	for _, g := range commitAreas {
		if g.area == a {
			return g.title
		}
	}
	return ""
}

// buildRows lays the work tree out by group, keeping the selection on the
// row it was on (by group and path) when that is still there.
func (c *commitState) buildRows() {
	var was commitRow
	if c.list.Cursor() < len(c.rows) {
		was = c.rows[c.list.Cursor()]
	}
	c.rows = c.rows[:0]
	for _, g := range commitAreas {
		var files []vcs.Entry
		for _, e := range c.work.Entries {
			if e.Area == g.area {
				files = append(files, e)
			}
		}
		if len(files) == 0 {
			continue
		}
		c.rows = append(c.rows, commitRow{area: g.area, header: true, count: len(files)})
		if c.folded[g.area] {
			continue
		}
		for _, e := range files {
			c.rows = append(c.rows, commitRow{area: g.area, entry: e})
		}
	}
	if len(c.stashes) > 0 {
		c.rows = append(c.rows, commitRow{area: areaStash, header: true, count: len(c.stashes)})
		if !c.folded[areaStash] {
			for _, st := range c.stashes {
				c.rows = append(c.rows, commitRow{area: areaStash, entry: vcs.Entry{Path: st.Ref}, stash: st})
			}
		}
	}
	c.list.SetCount(len(c.rows))
	for i, r := range c.rows {
		if r.area == was.area && r.header == was.header && r.entry.Path == was.entry.Path {
			c.list.Select(i)
			return
		}
	}
}

// rowLabel is the visible name of a row, for type-to-select.
func (c *commitState) rowLabel(i int) string {
	r := c.rows[i]
	switch {
	case r.header:
		return areaTitle(r.area)
	case r.area == areaStash:
		return stashTitle(r.stash)
	default:
		return baseName(r.entry.Path)
	}
}

// staged reports anything staged to commit.
func (c *commitState) staged() bool {
	for _, e := range c.work.Entries {
		if e.Area == vcs.Staged {
			return true
		}
	}
	return false
}

// toggleCommit shows the Commit pane with the keyboard in its message, or
// hides it.
func toggleCommit(s *State, fx flatte.Effects[State]) {
	if s.toolOn(toolCommit) && s.focused() == PaneCommit {
		s.setTool(toolCommit, false)
		s.commit.typing = false
		s.leaveHidden()
		return
	}
	s.openCommit(fx)
}

// openCommit shows the Commit pane, reads the work tree afresh and puts
// the keyboard in the message.
func (s *State) openCommit(fx flatte.Effects[State]) {
	s.setTool(toolCommit, true)
	s.focus.Select(int(PaneCommit))
	s.commit.typing = true
	s.commit.msg.SetSoftWrap(true)
	s.loadWork(fx)
	s.loadCommitHistory(fx)
}

// workRead is what the Commit pane lists.
type workRead struct {
	work    vcs.WorkTree
	stashes []vcs.Stash
	merging string // the merge's prepared message, while one is under way
}

// readWork reads the work tree that holds dir. It runs off the loop.
func readWork(ctx context.Context, dir string) (workRead, error) {
	w, err := vcs.Work(ctx, dir)
	if err != nil {
		return workRead{}, err
	}
	stashes, err := vcs.Stashes(ctx, dir)
	return workRead{work: w, stashes: stashes, merging: vcs.MergeMessage(ctx, dir)}, err
}

// loadWork reads the workspace repository's work tree off the loop.
func (s *State) loadWork(fx flatte.Effects[State]) {
	if s.noFolder {
		return
	}
	s.commit.reading = true
	root, dir := s.root, s.project()
	flatte.Latest(fx, "commit.work",
		func(ctx context.Context) (workRead, error) { return readWork(ctx, dir) },
		func(s *State, r workRead, err error) {
			c := &s.commit
			c.reading = false
			if s.root != root {
				return
			}
			c.noRepo = errors.Is(err, vcs.ErrNoRepo)
			if err != nil && !c.noRepo {
				c.err = err.Error()
				return
			}
			s.keepWork(r, fx)
		})
}

// keepWork lists what was read.
func (s *State) keepWork(r workRead, fx flatte.Effects[State]) {
	c := &s.commit
	c.work, c.stashes, c.loaded = r.work, r.stashes, true
	c.buildRows()
	s.setRenames(stagedRev, s.entryRenames(vcs.Staged), fx)
	s.setRenames(indexRev, s.entryRenames(vcs.Unstaged), fx)
	if r.merging != "" && strings.TrimSpace(c.msg.Value()) == "" {
		c.msg.SetValue(r.merging) // a merge commits with the message git prepared
	}
	if c.toConflict {
		c.toConflict = false
		if i := slices.IndexFunc(c.work.Entries, func(e vcs.Entry) bool { return e.Area == vcs.Conflicted }); i >= 0 {
			s.openMerge(s.commitPath(c.work.Entries[i].Path), fx)
		}
	}
}

// resolveConflicts shows the Commit pane's conflicts and the merge view of
// the file in the editor if it has conflicts, else of the first one.
func (s *State) resolveConflicts(fx flatte.Effects[State]) {
	if s.branches.open { // the merge view is what there is to see now
		s.closeBranches()
	}
	c := &s.commit
	s.setTool(toolCommit, true)
	c.typing = false
	if f := s.currentFile(); f.ready() && slices.ContainsFunc(c.work.Entries, func(e vcs.Entry) bool {
		return e.Area == vcs.Conflicted && s.commitPath(e.Path) == f.path
	}) {
		s.openMerge(f.path, fx)
		return
	}
	c.toConflict = true
	s.loadWork(fx)
}

// followsWork reports the pane's listing one for the git status to bring up
// to date: it shows, and no write of its own is under way.
func (s *State) followsWork() bool { return s.toolOn(toolCommit) && s.commit.busy == "" }

// loadCommitHistory reads the last commit messages, for the message's
// history and Amend.
func (s *State) loadCommitHistory(fx flatte.Effects[State]) {
	if s.noFolder {
		return
	}
	root, dir := s.root, s.project()
	flatte.Latest(fx, "commit.history",
		func(ctx context.Context) ([]string, error) { return vcs.Messages(ctx, dir, commitHistoryCount) },
		func(s *State, msgs []string, err error) {
			if s.root == root && err == nil {
				s.commit.history = msgs
			}
		})
}

// commitRun runs a git write for the pane off the loop, one at a time and
// never beside a branch operation; then reads the work tree, the tree's
// colors and the staging diffs again, and on success runs done.
func (s *State) commitRun(label string, work func(ctx context.Context, top string) error, done func(s *State, fx flatte.Effects[State]), fx flatte.Effects[State]) {
	s.commitRunAt(s.commit.work.Top, label, work, done, fx)
}

// commitRunAt is commitRun in the repository at top. A conflict it meets
// (a stash brought back over changes) goes to the Conflicts.
func (s *State) commitRunAt(top, label string, work func(ctx context.Context, top string) error, done func(s *State, fx flatte.Effects[State]), fx flatte.Effects[State]) {
	c := &s.commit
	if s.gitBusy() {
		c.err = "Wait for the git operation under way to finish."
		s.notice = c.err
		return
	}
	if top == "" {
		return
	}
	c.busy, c.err = label, ""
	root := s.root
	flatte.Go(fx, "commit.run",
		func(ctx context.Context) (struct{}, error) { return struct{}{}, work(ctx, top) },
		func(s *State, _ struct{}, err error) {
			c := &s.commit
			c.busy = ""
			defer s.writeEnded(err, fx) // after what follows it, which may start another
			if s.root != root {
				return
			}
			var failed *vcs.CommitError
			switch {
			case errors.As(err, &failed):
				s.commitFailed(top, failed.Output)
			case err != nil:
				c.err = err.Error()
			default:
				s.branches.err = "" // an older failure, answered by this
			}
			s.loadWork(fx)
			s.loadGitStatus(fx, top)
			s.loadBranches(fx)
			s.reloadStagingDiffs(top, fx)
			if conflict := (*vcs.ConflictError)(nil); errors.As(err, &conflict) {
				s.resolveConflicts(fx)
			}
			if err == nil && done != nil {
				done(s, fx)
			}
		})
}

// toggleStage stages row i's file or group, or unstages it when staged;
// a conflict's file staged is resolved.
func (s *State) toggleStage(i int, fx flatte.Effects[State]) {
	c := &s.commit
	if i < 0 || i >= len(c.rows) {
		return
	}
	r := c.rows[i]
	if r.area == areaStash {
		if !r.header {
			s.unstash(r.stash.Ref, true, fx)
		}
		return
	}
	var paths []string
	for _, e := range c.work.Entries {
		if e.Area == r.area && (r.header || e.Path == r.entry.Path) {
			paths = append(paths, e.Paths()...)
		}
	}
	if len(paths) == 0 {
		return
	}
	switch r.area {
	case vcs.Staged:
		s.commitRun("Unstaging…", func(ctx context.Context, top string) error { return vcs.Unstage(ctx, top, paths...) }, nil, fx)
	default:
		s.commitRun("Staging…", func(ctx context.Context, top string) error { return vcs.Stage(ctx, top, paths...) }, nil, fx)
	}
}

// openCommitRow shows row i's diff: what is staged against HEAD, else the
// working copy against what is staged; a conflict opens the file.
func (s *State) openCommitRow(i int, fx flatte.Effects[State]) { s.openCommitTab(i, true, fx) }

// openCommitTab is openCommitRow in a tab that stays (keep) or a preview's.
func (s *State) openCommitTab(i int, keep bool, fx flatte.Effects[State]) {
	c := &s.commit
	if i < 0 || i >= len(c.rows) {
		return
	}
	r := c.rows[i]
	if r.header {
		s.foldCommitArea(r.area, !c.folded[r.area])
		return
	}
	if r.area == areaStash {
		return
	}
	path := s.commitPath(r.entry.Path)
	switch r.area {
	case vcs.Staged:
		s.openDiffTab(path, stagedRev, true, keep, fx)
	case vcs.Conflicted:
		s.openMerge(path, fx)
	default:
		s.openDiffTab(path, indexRev, true, keep, fx)
	}
}

// commitPath is an entry's path (relative to its top) as tabs name it:
// relative to the workspace inside it, absolute outside.
func (s *State) commitPath(rel string) string {
	abs := filepath.Join(s.commit.work.Top, filepath.FromSlash(rel))
	if p, ok := within(realPath(s.rootAbs()), realPath(abs)); ok {
		return p
	}
	return abs
}

func (s *State) foldCommitArea(a vcs.Area, fold bool) {
	c := &s.commit
	if c.folded == nil {
		c.folded = map[vcs.Area]bool{}
	}
	c.folded[a] = fold
	c.buildRows()
}

// commitMessage is the message as it will be written: trailing spaces
// and blank lines off.
func (c *commitState) commitMessage() string {
	lines := strings.Split(c.msg.Value(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// commitNow commits what is staged (amends the last commit with Amend),
// then pushes when push. The commit has what is on disk or staged, so files
// it takes that have unsaved edits are named first.
func (s *State) commitNow(push bool, fx flatte.Effects[State]) {
	c := &s.commit
	msg := c.commitMessage()
	switch {
	case c.busy != "":
		return
	case msg == "":
		c.err = "Write a commit message first."
		c.typing = true
		s.focus.Select(int(PaneCommit))
		return
	case s.branches.info.Operation == "rebasing":
		s.continueRebase(fx)
		return
	case !c.staged() && !c.amend.Checked && s.branches.info.Operation != "merging":
		paths, untracked := commitAllPaths(c.work.Entries)
		unsaved, rels := s.unsavedInCommit(false)
		all := slices.Compact(slices.Sorted(slices.Values(slices.Concat(paths, rels)))) // saved, those are changes too
		if len(all) == 0 {
			c.err = "No tracked changes to commit."
			return
		}
		message := ""
		if len(unsaved) > 0 {
			message = sentenceList(fileNames(unsaved), 3) + pluralWord(len(unsaved), " has", " have") + " unsaved changes. "
		}
		if untracked > 0 {
			message += strconv.Itoa(untracked) + " untracked " + pluralWord(untracked, "file stays out.", "files stay out.")
		}
		alert := flatte.AlertDialog{
			Title:   "Nothing is staged. Commit all " + strconv.Itoa(len(all)) + " changed " + pluralWord(len(all), "file?", "files?"),
			Message: strings.TrimSpace(message), Buttons: []string{"Commit All", "Cancel"},
		}
		if len(unsaved) > 0 {
			alert.Buttons = []string{saveAndCommit, commitUnsaved, "Cancel"}
			if len(paths) == 0 { // the edits are all there is
				alert.Buttons = []string{saveAndCommit, "Cancel"}
			}
		}
		s.askCommit("commit.allTracked", alert, unsaved, func(s *State, saved bool) {
			if saved {
				s.commitTracked(all, true, msg, push, fx)
				return
			}
			s.commitTracked(paths, false, msg, push, fx)
		}, fx)
		return
	}
	if unsaved, _ := s.unsavedInCommit(true); len(unsaved) > 0 {
		s.askCommit("commit.unsaved", flatte.AlertDialog{
			Title:   unsavedTitle(unsaved, "committing"),
			Message: "The commit has what is staged, without these changes.",
			Buttons: []string{saveAndCommit, commitUnsaved, "Cancel"},
		}, unsaved, func(s *State, _ bool) { s.commitTracked(nil, false, msg, push, fx) }, fx)
		return
	}
	s.commitTracked(nil, false, msg, push, fx)
}

// The buttons of a commit's question about files with unsaved edits.
const (
	saveAndCommit = "Save and Commit"
	commitUnsaved = "Commit Without Saving"
)

// askCommit asks before a commit; commit hears whether the files were saved
// for it.
func (s *State) askCommit(name string, alert flatte.AlertDialog, unsaved []*openFile, commit func(s *State, saved bool), fx flatte.Effects[State]) {
	top := s.commit.work.Top
	s.alert(fx, name, alert, func(s *State, button int, err error) {
		if err != nil || button < 0 || s.commit.work.Top != top || s.commit.busy != "" {
			return
		}
		switch alert.Buttons[button] {
		case "Cancel":
		case saveAndCommit:
			s.commit.busy = "Saving…"
			s.commit.saving = &commitSaves{top: top, files: unsaved, run: func(s *State) { commit(s, true) }}
			for _, f := range unsaved {
				s.saveFile(f, fx)
			}
			s.continueCommit()
		default:
			commit(s, false)
		}
	})
}

// continueCommit goes on with the commit that waits for saves, once they
// landed; one that failed gives it up.
func (s *State) continueCommit() {
	c := &s.commit
	w := c.saving
	if w == nil || slices.ContainsFunc(w.files, func(f *openFile) bool { return f.saveOut() }) {
		return
	}
	c.saving, c.busy = nil, ""
	if c.work.Top != w.top {
		return
	}
	for _, f := range w.files {
		if f.saveErr != nil && f.doc.Dirty() {
			c.err = "Not committed. Could not save " + baseName(f.path) + ": " + f.saveErr.Error()
			return
		}
	}
	w.run(s)
}

// unsavedInCommit is the open files with unsaved edits that a commit takes,
// with their paths in the repository: those staged, or else every tracked
// one, as saving makes it a change.
func (s *State) unsavedInCommit(staged bool) (files []*openFile, rels []string) {
	w := s.commit.work
	areas := map[string][]vcs.Area{}
	for _, e := range w.Entries {
		areas[e.Path] = append(areas[e.Path], e.Area)
	}
	for _, f := range s.dirtyFiles() {
		rel, ok := within(realPath(w.Top), realPath(onDisk(s.rootAbs(), f.path)))
		if !ok {
			continue
		}
		in := areas[rel]
		if staged && !slices.Contains(in, vcs.Staged) {
			continue
		}
		if slices.Contains(in, vcs.Untracked) || slices.Contains(in, vcs.Conflicted) || s.ignored[f.path] || !f.ver.Known() || f.ver.Gone {
			continue
		}
		files, rels = append(files, f), append(rels, rel)
	}
	return files, rels
}

// fileNames are the names of files, those with one name told apart by their
// folder (distinctName).
func fileNames(files []*openFile) []string {
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.path
	}
	return distinctNames(paths)
}

// commitAllPaths returns each changed tracked path once and the number of
// untracked files that a Commit All confirmation will leave out.
func commitAllPaths(entries []vcs.Entry) ([]string, int) {
	seen := make(map[string]bool)
	var paths []string
	untracked := 0
	for _, entry := range entries {
		if entry.Area == vcs.Untracked {
			untracked++
			continue
		}
		if entry.Area == vcs.Conflicted || seen[entry.Path] {
			continue
		}
		seen[entry.Path] = true
		paths = append(paths, entry.Paths()...)
	}
	return paths, untracked
}

// commitTracked stages the requested tracked paths (when present) and
// commits the resulting index with the message the user confirmed. saved:
// some were saved just now, so which of them are changes is read again.
func (s *State) commitTracked(paths []string, saved bool, msg string, push bool, fx flatte.Effects[State]) {
	c := &s.commit
	amend := c.amend.Checked
	label := "Committing…"
	if amend {
		label = "Amending…"
	}
	subject, _, _ := strings.Cut(msg, "\n")
	if !s.gitBusy() {
		c.failed = nil // the next commit starts
	}
	s.commitRun(label, func(ctx context.Context, top string) error {
		if saved {
			work, err := vcs.Work(ctx, top)
			if err != nil {
				return err
			}
			changed, _ := commitAllPaths(work.Entries)
			paths = slices.DeleteFunc(changed, func(p string) bool { return !slices.Contains(paths, p) })
		}
		if len(paths) > 0 {
			if err := vcs.Stage(ctx, top, paths...); err != nil {
				return err
			}
		}
		return vcs.Commit(ctx, top, msg, amend)
	},
		func(s *State, fx flatte.Effects[State]) {
			c := &s.commit
			c.msg.SetValue("")
			c.amend.Checked, c.amended = false, ""
			s.notice = "Committed: " + subject
			s.loadCommitHistory(fx)
			s.loadBranches(fx)
			s.reloadDiffBases(c.work.Top, fx)
			s.reblame(c.work.Top, fx)
			s.refreshChanges(c.work.Top, fx)
			if push {
				s.branchPush(fx)
			}
		}, fx)
}

// amendChanged follows Amend ticked: an empty message takes the last
// commit's; unticked, a message it filled and left as it was goes.
func (s *State) amendChanged() {
	c := &s.commit
	switch {
	case c.amend.Checked && strings.TrimSpace(c.msg.Value()) == "" && len(c.history) > 0:
		c.msg.SetValue(c.history[0])
		c.amended = c.history[0]
	case !c.amend.Checked && c.amended != "" && c.msg.Value() == c.amended:
		c.msg.SetValue("")
		c.amended = ""
	}
}

// commitTyping reports the message having the keyboard.
func (s *State) commitTyping() bool {
	return s.toolOn(toolCommit) && s.focused() == PaneCommit && s.commit.typing && s.activeOverlay() == overlayNone
}

// commitKey takes the Commit pane's keys: the message's while it is
// typed in, else the list's.
func (s *State) commitKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	c := &s.commit
	if s.applies(k) {
		s.commitNow(false, fx)
		return true
	}
	if c.typing {
		return s.commitMessageKey(k, fx)
	}
	naming := c.naming.takes(k, ' ', s.deps.now())
	if k.Mod != 0 && (k.Key == flatte.KeyLeft || k.Key == flatte.KeyRight) && s.shortcut(k, fx) {
		return true // ⌥⌘← and ⌥⌘→ go back and forward; the plain arrows fold
	}
	if s.listStepKey(k, fx) {
		return true
	}
	switch k.Key {
	case flatte.KeyLeft, flatte.KeyRight:
		if c.list.Cursor() < len(c.rows) {
			area := c.rows[c.list.Cursor()].area
			s.foldCommitArea(area, k.Key == flatte.KeyLeft)
			for i, r := range c.rows {
				if r.header && r.area == area {
					c.list.Select(i)
				}
			}
		}
	case flatte.KeyEnter:
		s.openCommitRow(c.list.Cursor(), fx)
	case flatte.KeyEscape:
		if s.inWindow() { // as from every other tool
			s.focusEditor()
			return true
		}
		c.typing = true // back to the message
	default:
		if isRune(k, ' ') && !naming {
			if i := c.list.Cursor(); i < len(c.rows) && c.rows[i].area != areaStash { // a stash is popped by its button or menu only
				s.toggleStage(i, fx)
			}
			break
		}
		if s.shortcut(k, fx) {
			return true
		}
		c.list.SetHeight(c.lines.page())
		c.list.Label = c.rowLabel
		if !c.list.Handle(idCommitView, k) {
			return false
		}
	}
	s.revealCommitRow()
	return true
}

// commitMessageKey edits the message (Textarea.Handle: ↩ breaks the line,
// ↑/↓ move by rows); Esc leaves it for the list.
func (s *State) commitMessageKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	c := &s.commit
	if k.Key == flatte.KeyEscape {
		c.typing = false
		return true
	}
	if !s.areaEvent(idCommitMessage, &c.msg, k, fx) {
		return false
	}
	c.err = ""
	return true
}

// typingArea is the text area that has the keyboard, by its node's ID: the
// open overlay's, the commit message or a merge's hand-written result; nil
// when none has.
func (s *State) typingArea() (string, *flatui.Textarea) {
	if o := s.shownOverlay(); o != nil {
		if o.area != nil {
			return o.area(s)
		}
		return "", nil
	}
	if s.commitTyping() {
		return idCommitMessage, &s.commit.msg
	}
	if mv := s.mergeEditing(); mv != nil {
		return idMergeEditText, &mv.edit
	}
	return "", nil
}

// revealCommitRow scrolls the list to its selected row.
func (s *State) revealCommitRow() {
	c := &s.commit
	c.scroll.at = c.lines.reveal(c.scroll.at, c.list.Cursor(), s.line <= 0)
}

// showCommitMessage scrolls the message into view when it takes the keyboard
// in a pane too low for it, where it is under the list.
func (s *State) showCommitMessage() {
	c := &s.commit
	if !c.typing {
		c.messageShown = false
		return
	}
	if _, low := s.commitRoom(); !low || c.messageShown {
		return
	}
	view, content := s.glideLines(idCommitView, idCommitContent)
	if _, files := s.glideLines(idCommitView, idCommitRows); view > 0 { // from its first line
		c.scroll.at, c.messageShown = max(min(files, content-view), 0), true
	}
}

// commitMouse handles a press on the Commit pane.
func (s *State) commitMouse(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if !strings.HasPrefix(m.Target, "commit.") || m.Target == idCommitHistoryPanel || strings.HasPrefix(m.Target, commitHistoryPrefix) {
		return false
	}
	c := &s.commit
	if isWheel(m.Button) {
		s.glideBy(&c.scroll, m, idCommitView, idCommitContent)
		return true
	}
	if m.Button != flatte.MouseLeft || m.Action != flatte.MousePress {
		return m.Button == flatte.MouseLeft
	}
	s.focus.Select(int(PaneCommit))
	c.typing, c.naming = false, nameTyping{}
	if c.amend.Handle(idCommitAmend, m) {
		s.amendChanged()
		return true
	}
	switch m.Target {
	case idCommitMessage:
		c.typing = true
		s.areaEvent(idCommitMessage, &c.msg, m, fx)
	case idCommitButton:
		s.commitNow(false, fx)
	case idCommitPushButton:
		s.commitNow(true, fx)
	case idCommitHistory:
		c.histOpen, c.hist = len(c.history) > 0, listScroll{}
	case idCommitFetch:
		s.gitFetch(fx)
	case idCommitPull:
		s.gitPull(fx)
	case idCommitPush:
		s.branchPush(fx)
	case idCommitContinue:
		s.continueRebase(fx)
	case idCommitAbort:
		s.confirmBranchAbort(fx)
	case idCommitStash:
		s.stashChanges(fx)
	case idCommitOutput:
		s.openOutput(fx)
	default:
		n, ok := strings.CutPrefix(m.Target, commitRowPrefix)
		if !ok {
			return true
		}
		n, act := strings.CutSuffix(n, commitActSuffix)
		i, err := strconv.Atoi(n)
		if err != nil || i < 0 || i >= len(c.rows) {
			return true
		}
		c.list.Select(i)
		if act {
			s.toggleStage(i, fx)
		} else {
			s.openCommitRow(i, fx)
		}
	}
	return true
}

// commitHistoryKey moves through the recent messages; Enter takes one.
func (s *State) commitHistoryKey(k flatte.KeyEvent) {
	c := &s.commit
	switch k.Key {
	case flatte.KeyUp:
		c.hist.move(-1, len(c.history))
	case flatte.KeyDown:
		c.hist.move(1, len(c.history))
	case flatte.KeyEnter:
		s.pickCommitMessage(c.hist.cursor)
	case flatte.KeyEscape:
		c.histOpen = false
	}
	c.hist.reveal(c.hist.cursor, commitHistoryRowsShow)
}

// commitHistoryMouse takes a press on the history: a row's message
// replaces the one typed; a press elsewhere closes it.
func (s *State) commitHistoryMouse(m flatte.MouseEvent) {
	c := &s.commit
	if c.hist.wheel(m, len(c.history), commitHistoryRowsShow) || m.Action != flatte.MousePress {
		return
	}
	if n, ok := strings.CutPrefix(m.Target, commitHistoryPrefix); ok {
		if i, err := strconv.Atoi(n); err == nil {
			s.pickCommitMessage(i)
		}
		return
	}
	if m.Target != idCommitHistoryPanel {
		c.histOpen = false
	}
}

func (s *State) pickCommitMessage(i int) {
	c := &s.commit
	c.histOpen = false
	if i < 0 || i >= len(c.history) {
		return
	}
	c.msg.SetValue(c.history[i])
	c.typing = true
	s.focus.Select(int(PaneCommit))
}

// Layout IDs of the status bar's git parts.
const (
	idStatusGitClose = "status.git.close"
)

// Layout IDs of the operation banner.
const (
	idCommitContinue = "commit.continue"
	idCommitAbort    = "commit.abort"
	idCommitStash    = "commit.stash"
)
