package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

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
	work     vcs.WorkTree
	loaded   bool
	reading  bool   // a read of the work tree is out (the status tick lets it land)
	noRepo   bool   // the workspace is in no repository
	busy     string // what git is doing for the pane ("": nothing)
	err      string // what the last of it said, when it failed
	rows     []commitRow
	sel      int
	folded   map[vcs.Area]bool
	scroll   glide
	msg      flatui.Textarea
	typing   bool // the message has the keyboard
	amend    bool
	amended  string // the message Amend filled in (unticking takes it out again)
	history  []string
	histOpen bool
	hist     listScroll
	stashes  []vcs.Stash
	// toConflict opens the first conflict's merge view once the work tree
	// is read (a merge, rebase or stash that stopped for conflicts).
	toConflict bool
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
	if c.sel >= 0 && c.sel < len(c.rows) {
		was = c.rows[c.sel]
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
	for i, r := range c.rows {
		if r.area == was.area && r.header == was.header && r.entry.Path == was.entry.Path {
			c.sel = i
			return
		}
	}
	c.sel = min(max(c.sel, 0), max(len(c.rows)-1, 0))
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

// commitShown reports the Commit pane showing.
func (s *State) commitShown() bool { return !s.hideCommit }

// toggleCommit shows the Commit pane with the keyboard in its message, or
// hides it.
func toggleCommit(s *State, fx flatte.Effects[State]) {
	if s.commitShown() && s.focused() == PaneCommit {
		s.hideCommit = true
		s.commit.typing = false
		s.leaveHidden()
		return
	}
	s.openCommit(fx)
}

// openCommit shows the Commit pane, reads the work tree afresh and puts
// the keyboard in the message.
func (s *State) openCommit(fx flatte.Effects[State]) {
	s.hideCommit = false
	s.focus.Select(int(PaneCommit))
	s.commit.typing = true
	s.commit.msg.SetSoftWrap(true)
	s.loadWork(fx)
	s.loadCommitHistory(fx)
}

// loadWork reads the workspace repository's work tree off the loop.
func (s *State) loadWork(fx flatte.Effects[State]) {
	if s.noFolder {
		return
	}
	c := &s.commit
	c.reading = true
	root, dir := s.root, s.project()
	type read struct {
		work    vcs.WorkTree
		stashes []vcs.Stash
		merging string // the merge's prepared message, while one is under way
	}
	flatte.Latest(fx, "commit.work",
		func(ctx context.Context) (read, error) {
			w, err := vcs.Work(ctx, dir)
			if err != nil {
				return read{}, err
			}
			stashes, err := vcs.Stashes(ctx, dir)
			return read{work: w, stashes: stashes, merging: vcs.MergeMessage(ctx, dir)}, err
		},
		func(s *State, r read, err error) {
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
			c.work, c.stashes, c.loaded = r.work, r.stashes, true
			c.buildRows()
			if r.merging != "" && strings.TrimSpace(c.msg.Value()) == "" {
				c.msg.SetValue(r.merging) // a merge commits with the message git prepared
			}
			if c.toConflict {
				c.toConflict = false
				if i := slices.IndexFunc(c.work.Entries, func(e vcs.Entry) bool { return e.Area == vcs.Conflicted }); i >= 0 {
					s.openMerge(s.commitPath(c.work.Entries[i].Path), fx)
				}
			}
		})
}

// resolveConflicts shows the Commit pane's conflicts and the merge view of
// the file in the editor if it has conflicts, else of the first one.
func (s *State) resolveConflicts(fx flatte.Effects[State]) {
	c := &s.commit
	s.hideCommit = false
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

// pollWork follows the git status tick while the pane shows.
func (s *State) pollWork(fx flatte.Effects[State]) {
	if s.commitShown() && !s.commit.reading && s.commit.busy == "" {
		s.loadWork(fx)
	}
}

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
	if c.busy != "" || s.branchWriteActive {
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
			if s.root != root {
				return
			}
			if err != nil {
				c.err = err.Error()
			}
			s.loadWork(fx)
			s.loadGitStatus(fx)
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
			paths = append(paths, e.Path)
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
func (s *State) openCommitRow(i int, fx flatte.Effects[State]) {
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
		s.openDiff(path, stagedRev, true, fx)
	case vcs.Conflicted:
		s.openMerge(path, fx)
	default:
		s.openDiff(path, indexRev, true, fx)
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
// then pushes when push.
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
	case !c.staged() && !c.amend && s.branches.info.Operation != "merging":
		c.err = "Nothing is staged: stage files with their + button or Space, or lines from their diff."
		return
	}
	amend := c.amend
	label := "Committing…"
	if amend {
		label = "Amending…"
	}
	subject, _, _ := strings.Cut(msg, "\n")
	s.commitRun(label, func(ctx context.Context, top string) error { return vcs.Commit(ctx, top, msg, amend) },
		func(s *State, fx flatte.Effects[State]) {
			c := &s.commit
			c.msg.SetValue("")
			c.amend, c.amended = false, ""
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

// toggleAmend ticks Amend, filling an empty message with the last
// commit's; unticked, a message it filled and left as it was goes.
func (s *State) toggleAmend() {
	c := &s.commit
	c.amend = !c.amend
	switch {
	case c.amend && strings.TrimSpace(c.msg.Value()) == "" && len(c.history) > 0:
		c.msg.SetValue(c.history[0])
		c.amended = c.history[0]
	case !c.amend && c.amended != "" && c.msg.Value() == c.amended:
		c.msg.SetValue("")
		c.amended = ""
	}
}

// commitTyping reports the message having the keyboard.
func (s *State) commitTyping() bool {
	return s.commitShown() && s.focused() == PaneCommit && s.commit.typing && s.activeOverlay() == overlayNone
}

// commitKey takes the Commit pane's keys: the message's while it is
// typed in, else the list's.
func (s *State) commitKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	c := &s.commit
	if k.Key == flatte.KeyEnter && (k.Mod.Contains(flatte.ModSuper) || k.Mod.Contains(flatte.ModCtrl)) {
		s.commitNow(false, fx)
		return true
	}
	if c.typing {
		return s.commitMessageKey(k, fx)
	}
	switch k.Key {
	case flatte.KeyUp:
		c.sel = max(c.sel-1, 0)
	case flatte.KeyDown:
		c.sel = min(c.sel+1, max(len(c.rows)-1, 0))
	case flatte.KeyHome:
		c.sel = 0
	case flatte.KeyEnd:
		c.sel = max(len(c.rows)-1, 0)
	case flatte.KeyLeft, flatte.KeyRight:
		if c.sel < len(c.rows) {
			s.foldCommitArea(c.rows[c.sel].area, k.Key == flatte.KeyLeft)
			for i, r := range c.rows {
				if r.header && r.area == c.rows[min(c.sel, len(c.rows)-1)].area {
					c.sel = i
				}
			}
		}
	case flatte.KeyEnter:
		s.openCommitRow(c.sel, fx)
	case flatte.KeyCharacter:
		if k.Rune != ' ' || k.Mod != 0 {
			return false
		}
		s.toggleStage(c.sel, fx)
	case flatte.KeyEscape:
		c.typing = true // back to the message
	default:
		return false
	}
	s.revealCommitRow()
	return true
}

// commitMessageKey edits the message: Enter breaks the line, Esc leaves
// it for the list.
func (s *State) commitMessageKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	c := &s.commit
	shift := k.Mod.Contains(flatte.ModShift)
	switch flatui.EditCommand(k) {
	case flatui.EditPaste:
		s.requestPaste(fx)
		return true
	case flatui.EditCopy, flatui.EditCut:
		areaClipboard(&c.msg, flatui.EditCommand(k) == flatui.EditCut, fx)
		return true
	}
	switch k.Key {
	case flatte.KeyEscape:
		c.typing = false
	case flatte.KeyEnter:
		c.msg.InsertNewline()
	case flatte.KeyUp:
		if shift {
			c.msg.MoveUpSelecting()
		} else {
			c.msg.MoveUp()
		}
	case flatte.KeyDown:
		if shift {
			c.msg.MoveDownSelecting()
		} else {
			c.msg.MoveDown()
		}
	default:
		if !c.msg.Edit(k) {
			return false
		}
	}
	c.err = ""
	return true
}

// areaClipboard copies a text area's selection, and cuts it with cut.
func areaClipboard(a *flatui.Textarea, cut bool, fx flatte.Effects[State]) {
	text := a.SelectedText()
	if text == "" {
		return
	}
	fx.SetClipboard(text)
	if cut {
		a.Backspace()
	}
}

// typingArea is the text area that has the keyboard: the commit message
// or a merge's hand-written result; nil when none has.
func (s *State) typingArea() *flatui.Textarea {
	if s.commitTyping() {
		return &s.commit.msg
	}
	if mv := s.mergeEditing(); mv != nil {
		return &mv.edit
	}
	return nil
}

// revealCommitRow scrolls the list to its selected row.
func (s *State) revealCommitRow() {
	c := &s.commit
	view, content := s.glideLines(idCommitView, idCommitContent)
	c.scroll.at = revealRow(c.scroll.at, c.sel, len(c.rows), view, content, s.line <= 0)
}

// commitMouse handles a press on the Commit pane.
func (s *State) commitMouse(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if !strings.HasPrefix(m.Target, "commit.") || m.Target == idCommitHistoryPanel || strings.HasPrefix(m.Target, commitHistoryPrefix) {
		return false
	}
	c := &s.commit
	if m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown {
		s.glideBy(&c.scroll, m, idCommitView, idCommitContent)
		return true
	}
	if m.Button != flatte.MouseLeft || m.Action != flatte.MousePress {
		return m.Button == flatte.MouseLeft
	}
	s.focus.Select(int(PaneCommit))
	c.typing = false
	switch m.Target {
	case idCommitMessage:
		c.typing = true
		if m.HasCaret {
			c.msg.MoveTo(m.Caret)
		}
	case idCommitAmend:
		s.toggleAmend()
	case idCommitButton:
		s.commitNow(false, fx)
	case idCommitPushButton:
		s.commitNow(true, fx)
	case idCommitHistory:
		c.histOpen, c.hist = len(c.history) > 0, listScroll{}
	case idCommitFetch:
		s.branchWrite("Fetching…", vcs.Fetch, nil, false, fx)
	case idCommitPull:
		s.branchWrite("Pulling…", vcs.Pull, nil, true, fx)
	case idCommitPush:
		s.branchPush(fx)
	case idCommitContinue:
		s.continueRebase(fx)
	case idCommitAbort:
		s.confirmBranchAbort(fx)
	case idCommitStash:
		s.stashChanges(fx)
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
		c.sel = i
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

// commitHistoryPanel lists the recent messages under the history button,
// by their subjects.
func (s *State) commitHistoryPanel(frameW int) layout.Node {
	c := &s.commit
	end := min(c.hist.top+commitHistoryRowsShow, len(c.history))
	var rows []kit.ListRow
	for i := c.hist.top; i < end; i++ {
		subject, body, _ := strings.Cut(c.history[i], "\n")
		rows = append(rows, kit.ListRow{ID: commitHistoryPrefix + strconv.Itoa(i), Title: subject, Selected: i == c.hist.cursor, Active: true, Tooltip: strings.TrimSpace(body)})
	}
	return kit.Popover{ID: idCommitHistoryPanel, Anchor: idCommitHistory, Width: layout.Fixed(min(64, max(frameW-4, 30))), Rows: rows, Empty: "No commits yet"}.Layout()
}

// commitPane draws the Commit tool window.
func (s *State) commitPane(frameW int, g bool) layout.Node {
	c := &s.commit
	focused := s.focused() == PaneCommit
	actions := []layout.Node{
		kit.Action{ID: idCommitFetch, Icon: layout.IconReset, Glyph: "⟳", Tooltip: "Fetch"}.Layout(),
		kit.Action{ID: idCommitPull, Icon: layout.IconArrowDown, Glyph: "↓", Tooltip: s.tip("Pull (merges or rebases as git config says)", mPull)}.Layout(),
		kit.Action{ID: idCommitPush, Icon: layout.IconArrowUp, Glyph: "↑", Tooltip: s.tip("Push", mPush)}.Layout(),
	}
	head := kit.PaneHeader{Title: "Commit", Meta: s.commitBranchMeta(), Actions: actions, Bare: true, Active: focused}.Layout()
	kids := []layout.Node{head}
	if banner := s.operationBanner(g); banner != nil {
		kids = append(kids, banner)
	}
	var body layout.Node
	switch {
	case c.noRepo:
		body = inset(emptyState("Not in a git repository", "The workspace is in no git repository, so there is nothing to commit.", true))
	case !c.loaded:
		body = inset(note("Reading changes…"))
	case len(c.rows) == 0:
		body = inset(emptyState("No changes", "Edits to files in the repository show here, ready to stage and commit.", true))
	default:
		rows := make([]layout.Node, 0, len(c.rows))
		for i, r := range c.rows {
			rows = append(rows, s.commitRowNode(i, r, focused && !c.typing, g))
		}
		content := layout.Col{NodeBase: layout.NodeBase{ID: idCommitContent, W: layout.Grow(1)}, Children: rows}
		body = s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idCommitView, W: layout.Grow(1), H: layout.Grow(1)}, Child: content}, c.scroll)
	}
	kids = append(kids, layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Children: []layout.Node{body}})
	if c.busy != "" || c.err != "" {
		text, style := c.busy, subtle
		if c.busy == "" {
			text, style = c.err, layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorDanger}
		}
		kids = append(kids, inset(layout.Label{NodeBase: layout.NodeBase{PadTop: 1, PadBottom: 1}, Text: text, Style: style, Wrap: true}))
	}
	kids = append(kids, hrule(g), s.commitForm(focused, g))
	return layout.Col{NodeBase: layout.NodeBase{ID: idCommitPane, W: layout.Fixed(s.treeWidth(frameW)), H: layout.Grow(1), Box: s.paneBox()}, Children: kids}
}

// commitBranchMeta is the header's branch, with how far it is ahead of
// and behind its upstream.
func (s *State) commitBranchMeta() string {
	info := s.branches.info
	if info.Top == "" {
		return ""
	}
	return info.Branch + aheadBehind(info)
}

// aheadBehind is " ↑a ↓b" for the current branch against its upstream
// ("" when even or untracked).
func aheadBehind(info vcs.BranchState) string {
	for _, b := range info.Local {
		if b.Current {
			out := ""
			if b.Ahead > 0 {
				out += " ↑" + strconv.Itoa(b.Ahead)
			}
			if b.Behind > 0 {
				out += " ↓" + strconv.Itoa(b.Behind)
			}
			return out
		}
	}
	return ""
}

// commitRowNode is a group's header (with its count and Stage All or
// Unstage All) or a file (its status letter, name and folder, and its
// stage or unstage button).
func (s *State) commitRowNode(i int, r commitRow, active, g bool) layout.Node {
	id := commitRowPrefix + strconv.Itoa(i)
	act := func(icon layout.IconName, glyph, tip string) layout.Node {
		return kit.Action{ID: id + commitActSuffix, Icon: icon, Glyph: glyph, Tooltip: tip}.Layout()
	}
	stage := func(what string) layout.Node {
		if r.area == vcs.Staged {
			return act(layout.IconMinus, "−", "Unstage "+what)
		}
		if r.area == vcs.Conflicted {
			return act(layout.IconCheck, "✓", "Mark "+what+" resolved (stage it)")
		}
		return act(layout.IconPlus, "+", "Stage "+what)
	}
	if r.header {
		disc := kit.DisclosureOpen
		if s.commit.folded[r.area] {
			disc = kit.DisclosureClosed
		}
		trailing := []layout.Node{kit.Badge{Text: strconv.Itoa(r.count)}.Layout()}
		if r.area != areaStash && r.area != vcs.Conflicted {
			trailing = append(trailing, stage("all"))
		}
		return kit.ListRow{
			ID: id, Title: areaTitle(r.area), Strong: true, Disclosure: disc, Selected: i == s.commit.sel, Active: active, Plain: true,
			Trailing: trailing,
		}.Layout()
	}
	if r.area == areaStash {
		return kit.ListRow{
			ID: id, Title: stashTitle(r.stash), Meta: r.stash.Ref, Disclosure: kit.DisclosureLeaf, Selected: i == s.commit.sel, Active: active,
			Tooltip:  r.stash.Message + "\n" + r.stash.When.Format("2006-01-02 15:04"),
			Trailing: []layout.Node{act(layout.IconArrowDown, "⤓", "Pop: bring its changes back and drop it")},
		}.Layout()
	}
	name, dir := baseName(r.entry.Path), parentPath(r.entry.Path)
	letter := string(rune(r.entry.Status))
	color := layout.ColorWarning
	switch {
	case r.area == vcs.Conflicted:
		letter, color = "!", layout.ColorDanger
	case r.area == vcs.Untracked:
		letter, color = "U", layout.ColorSuccess
	case r.entry.Status == vcs.Added:
		color = layout.ColorSuccess
	case r.entry.Status == vcs.Deleted:
		color = layout.ColorDanger
	}
	row := kit.ListRow{
		ID: id, Title: name, Meta: dir, KeepEnd: kit.NameEnd(name), Selected: i == s.commit.sel, Active: active,
		Disclosure: kit.DisclosureLeaf, Tooltip: r.entry.Path, TitleColor: color,
		Trailing: []layout.Node{layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(2)}, Text: letter, Style: layout.TextStyle{Role: layout.TextMeta, Color: color}}, stage(name)},
	}
	if g {
		row.Icon = fileIcon(r.entry.Path)
	}
	// The name keeps its room: the folder shows only where all fits, the
	// status letter (its colour says it too) only where the name does.
	noDir := row
	noDir.Meta = ""
	bare := noDir
	bare.Trailing = bare.Trailing[1:]
	return layout.Fit{Preferred: row.Layout(), Measure: row.Natural(), Fallback: layout.Fit{
		Preferred: noDir.Layout(), Measure: noDir.Natural(), Fallback: bare.Layout(),
	}}
}

// commitForm is the message, its hints, Amend and the commit buttons.
func (s *State) commitForm(focused, g bool) layout.Node {
	c := &s.commit
	in := c.msg.Layout(idCommitMessage, focused && c.typing)
	in.W, in.H = layout.Grow(1), layout.Fixed(commitMessageLines)
	if !g { // a terminal's lines are scarcer than a window's
		in.H = layout.Fixed(commitMessageLines - 2)
	}
	in.Placeholder = "Commit message"
	subject, rest, _ := strings.Cut(c.msg.Value(), "\n")
	var hint layout.Node = &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}}
	if n := utf8.RuneCountInString(subject); n > 0 {
		// The whole hint where it fits, else its short form: the count alone.
		text, short, color, tip := strconv.Itoa(n)+" / "+strconv.Itoa(commitSubjectAdvised), strconv.Itoa(n), layout.ColorMuted, "The subject's length: git tools cut it past "+strconv.Itoa(commitSubjectAdvised)
		if n > commitSubjectAdvised {
			text, color = strconv.Itoa(n)+" / "+strconv.Itoa(commitSubjectAdvised)+": shorten the subject", layout.ColorWarning
		}
		if line2, _, _ := strings.Cut(rest, "\n"); strings.TrimSpace(line2) != "" {
			text, short, color, tip = "Leave a blank line after the subject", "Blank line", layout.ColorWarning, "Git reads the first paragraph as the subject: leave a blank line after it"
		}
		label := func(text string, grow bool) layout.Node {
			l := layout.Label{NodeBase: layout.NodeBase{Tooltip: tip}, Text: text, Style: layout.TextStyle{Role: layout.TextMeta, Color: color}, Truncate: grow}
			if grow {
				l.W = layout.Grow(1)
			}
			return l
		}
		hint = layout.Fit{Preferred: label(text, true), Measure: label(text, false), Fallback: label(short, true)}
	}
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	options := layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: h, Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Toggle{NodeBase: layout.NodeBase{ID: idCommitAmend, Tooltip: "Replace the last commit with this one"}, Kind: layout.ToggleCheckbox, Label: "Amend", Checked: c.amend},
		hint,
		kit.Action{ID: idCommitStash, Icon: layout.IconLibrary, Glyph: "⇣", Tooltip: s.tip("Stash every change, untracked files too, named by the message", mStash)}.Layout(),
		kit.Action{ID: idCommitHistory, Icon: layout.IconClock, Glyph: "⌚", Tooltip: "Recent messages"}.Layout(),
	}}
	label := "Commit"
	switch {
	case s.branches.info.Operation == "rebasing":
		label = "Continue Rebase"
	case s.branches.info.Operation == "merging":
		label = "Commit Merge"
	case c.amend:
		label = "Amend"
	}
	// A commit waits for every conflict to be resolved.
	disabled := c.busy != "" || slices.ContainsFunc(c.work.Entries, func(e vcs.Entry) bool { return e.Area == vcs.Conflicted })
	commit := layout.Button{NodeBase: layout.NodeBase{ID: idCommitButton, PadLeft: 1, PadRight: 1, Tooltip: s.tip(label+" what is staged", mCommit)}, Label: label, Default: true, Disabled: disabled}
	pushTip := label + ", then push"
	row := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: h, Gap: 1}, Align: layout.AlignCenter, Children: kids}
	}
	natural := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{H: h, Gap: 1}, Align: layout.AlignCenter, Children: kids}
	}
	// Both buttons with their words where they fit; else Commit and an
	// icon that pushes after it.
	spacer := &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}}
	push := layout.Button{NodeBase: layout.NodeBase{ID: idCommitPushButton, PadLeft: 1, PadRight: 1, Tooltip: pushTip}, Label: label + " and Push", Disabled: disabled}
	var buttons layout.Node = layout.Fit{
		Measure:   natural(commit, push),
		Preferred: row(commit, push, spacer),
		Fallback:  row(commit, kit.Action{ID: idCommitPushButton, Icon: layout.IconArrowUp, Glyph: "↑", Tooltip: pushTip}.Layout(), spacer),
	}
	if s.branches.info.Operation == "rebasing" { // the rebase's commits keep their messages
		buttons = row(commit, spacer)
	}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PanePadding: true, Gap: 1, PadTop: 1, PadBottom: 1}, Children: []layout.Node{in, options, buttons}}
}

// areaEditMenu runs an Edit menu command on the text area that has the
// keyboard.
func (s *State) areaEditMenu(a *flatui.Textarea, id string, fx flatte.Effects[State]) {
	switch id {
	case mCut, mCopy:
		areaClipboard(a, id == mCut, fx)
	case mPaste:
		s.requestPaste(fx)
	case mSelectAll:
		a.SelectAll()
	}
}

// gitItems are the Git menu's: committing, the remote, branches.
func (s *State) gitItems() []flatte.MenuItem {
	none := s.branches.info.Top == ""
	item := func(id string) flatte.MenuItem {
		it := s.commandItem(id)
		it.Disabled = none
		return it
	}
	commit := item(mCommit)
	commit.Checked = s.commitShown()
	branches := item(mBranches)
	resolve := item(mResolve)
	resolve.Disabled = none || s.branches.info.Operation == "" && !slices.ContainsFunc(s.commit.work.Entries, func(e vcs.Entry) bool { return e.Area == vcs.Conflicted })
	items := []flatte.MenuItem{commit, item(mStash), resolve, {Separator: true}, item(mPush), item(mPull), item(mFetch), {Separator: true}}
	items = append(items, s.gitFileItems()...)
	return append(items, flatte.MenuItem{Separator: true}, branches)
}

// Layout IDs of the status bar's git parts.
const (
	idStatusBranch   = "status.branch"
	idStatusGitClose = "status.git.close"
)

// gitNews is what git is doing for Fetch, Pull and Push in the status bar,
// or what went wrong while the branch popover that also says it is shut.
func (s *State) gitNews() [][]layout.Run {
	b := &s.branches
	switch {
	case b.busy != nil:
		return [][]layout.Run{{{Text: *b.busy, Style: subtle}}}
	case b.err != "" && !b.open:
		return [][]layout.Run{{{Text: "Git: " + firstLine(b.err), Style: layout.TextStyle{Color: layout.ColorDanger}}}}
	}
	return nil
}

// firstLine is text up to its first line break.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

// statusBranch is the status bar's branch, with how far it is ahead of
// and behind its upstream; a press opens the branches. nil outside a
// repository.
func (s *State) statusBranch() layout.Node {
	info := s.branches.info
	if info.Top == "" {
		return nil
	}
	label := info.Branch + aheadBehind(info)
	kids := []layout.Node{
		layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(14)}, Name: layout.IconBranch, Text: "⎇", Style: subtle},
		layout.Label{Text: label, Style: subtle, Truncate: true},
	}
	if s.branches.err != "" && !s.branches.open && s.branches.busy == nil {
		kids = append(kids, kit.Action{ID: idStatusGitClose, Icon: layout.IconClose, Glyph: "×", Tooltip: "Dismiss: " + s.branches.err}.Layout())
	}
	return layout.Row{
		NodeBase: layout.NodeBase{ID: idStatusBranch, H: layout.ControlSize(), PadLeft: 1, PadRight: 1, Gap: 1, Tooltip: s.tip("Branches: switch, merge, pull, push", mBranches),
			Box: layout.Box{Round: true, Interactive: true}},
		Align: layout.AlignCenter, Children: kids,
	}
}

// statusGitClick handles a press on the status bar's branch.
func (s *State) statusGitClick(target string, fx flatte.Effects[State]) bool {
	switch target {
	case idStatusGitClose:
		s.branches.err = ""
	case idStatusBranch:
		s.openBranches(fx)
	default:
		return false
	}
	return true
}

// Context menu actions on a Commit pane row; the argument is the row's
// group (its number) and path, so it names the file however the list
// moves while the menu is open.
const (
	actCommitToggle  = "commit.toggle"
	actCommitDiff    = "commit.diff"
	actCommitOpen    = "commit.open"
	actCommitDiscard = "commit.discard"
	actCommitPop     = "commit.pop"
	actCommitApply   = "commit.apply"
	actCommitDrop    = "commit.drop"
)

// commitRowMenu is a file row's menu (by its row number as text).
func (s *State) commitRowMenu(n string) []flatte.MenuItem {
	i, err := strconv.Atoi(n)
	c := &s.commit
	if err != nil || i < 0 || i >= len(c.rows) || c.rows[i].header {
		return nil
	}
	r := c.rows[i]
	arg := strconv.Itoa(int(r.area)) + ":" + r.entry.Path
	if r.area == areaStash {
		return []flatte.MenuItem{action(actCommitPop, arg, "Pop"), action(actCommitApply, arg, "Apply"), menuSep, action(actCommitDrop, arg, "Drop…")}
	}
	toggle := "Stage"
	switch r.area {
	case vcs.Staged:
		toggle = "Unstage"
	case vcs.Conflicted:
		toggle = "Mark Resolved"
	}
	items := []flatte.MenuItem{action(actCommitToggle, arg, toggle), menuSep}
	if r.area != vcs.Conflicted {
		items = append(items, action(actCommitDiff, arg, "Show Diff"))
	}
	if r.entry.Status != vcs.Deleted {
		items = append(items, action(actCommitOpen, arg, "Open File"))
	}
	switch r.area {
	case vcs.Unstaged:
		items = append(items, menuSep, action(actCommitDiscard, arg, "Discard Changes…"))
	case vcs.Untracked:
		items = append(items, menuSep, action(actCommitDiscard, arg, "Delete File…"))
	}
	return items
}

// commitAction runs a row menu's item on the file it names, if still
// listed there.
func (s *State) commitAction(act, arg string, fx flatte.Effects[State]) {
	a, path, _ := strings.Cut(arg, ":")
	n, err := strconv.Atoi(a)
	if err != nil {
		return
	}
	area := vcs.Area(n)
	i := slices.IndexFunc(s.commit.rows, func(r commitRow) bool { return !r.header && r.area == area && r.entry.Path == path })
	if i < 0 {
		return
	}
	s.commit.sel = i
	switch act {
	case actCommitToggle:
		s.toggleStage(i, fx)
	case actCommitDiff:
		s.openCommitRow(i, fx)
	case actCommitOpen:
		s.openTab(s.commitPath(path), true, fx)
	case actCommitDiscard:
		s.confirmDiscard(area, path, fx)
	case actCommitPop, actCommitApply:
		s.unstash(path, act == actCommitPop, fx)
	case actCommitDrop:
		s.confirmDropStash(s.commit.rows[i].stash, fx)
	}
}

// confirmDiscard asks before throwing away a file's unstaged changes, or
// deleting an untracked file.
func (s *State) confirmDiscard(area vcs.Area, path string, fx flatte.Effects[State]) {
	untracked := area == vcs.Untracked
	dialog := flatte.AlertDialog{
		Title:   "Discard the changes to " + baseName(path) + "?",
		Message: "Its unstaged changes are lost; what is staged stays.",
		Buttons: []string{"Discard", "Cancel"},
	}
	if untracked {
		dialog.Title, dialog.Message, dialog.Buttons = "Delete "+baseName(path)+"?", "Git does not track it, so it cannot be brought back.", []string{"Delete", "Cancel"}
	}
	flatte.Alert(fx, "commit.discard", dialog, func(s *State, button int, err error) {
		if err != nil || button != 0 {
			return
		}
		s.commitRun("Discarding…", func(ctx context.Context, top string) error { return vcs.Discard(ctx, top, untracked, path) },
			func(s *State, fx flatte.Effects[State]) {
				if f := s.files[s.commitPath(path)]; f != nil {
					s.checkDisk([]*openFile{f}, fx) // a clean tab takes the file back now
				}
			}, fx)
	})
}

// stashTitle is a stash's message without git's "On branch:" or "WIP on
// branch:" start.
func stashTitle(st vcs.Stash) string {
	msg := st.Message
	for _, lead := range []string{"WIP on ", "On "} {
		if rest, ok := strings.CutPrefix(msg, lead); ok {
			if _, after, ok := strings.Cut(rest, ": "); ok {
				return after
			}
		}
	}
	return msg
}

// commitTop is the repository the Commit pane works in: its listing's, or
// the branch popover's before the pane has read one.
func (s *State) commitTop() string {
	if s.commit.work.Top != "" {
		return s.commit.work.Top
	}
	return s.branches.info.Top
}

// stashChanges stashes every change, untracked files too, named by the
// message when one is typed.
func (s *State) stashChanges(fx flatte.Effects[State]) {
	msg := s.commit.commitMessage()
	s.commitRunAt(s.commitTop(), "Stashing…", func(ctx context.Context, top string) error { return vcs.StashSave(ctx, top, msg, true) },
		func(s *State, fx flatte.Effects[State]) {
			s.commit.msg.SetValue("")
			s.notice = "Stashed the changes"
			s.refreshAfterStash(fx)
		}, fx)
}

// unstash brings a stash's changes back (and drops it with pop).
func (s *State) unstash(ref string, pop bool, fx flatte.Effects[State]) {
	label := "Applying " + ref + "…"
	if pop {
		label = "Popping " + ref + "…"
	}
	s.commitRunAt(s.commitTop(), label, func(ctx context.Context, top string) error { return vcs.StashApply(ctx, top, ref, pop) },
		func(s *State, fx flatte.Effects[State]) { s.refreshAfterStash(fx) }, fx)
}

// confirmDropStash asks before deleting a stash.
func (s *State) confirmDropStash(st vcs.Stash, fx flatte.Effects[State]) {
	flatte.Alert(fx, "commit.dropStash", flatte.AlertDialog{
		Title: "Drop " + st.Ref + "?", Message: stashTitle(st) + "\n\nIts changes are lost.", Buttons: []string{"Drop", "Cancel"},
	}, func(s *State, button int, err error) {
		if err == nil && button == 0 {
			s.commitRunAt(s.commitTop(), "Dropping "+st.Ref+"…", func(ctx context.Context, top string) error { return vcs.StashDrop(ctx, top, st.Ref) }, nil, fx)
		}
	})
}

// refreshAfterStash reads the files a stash changed: the tree, clean
// tabs, diffs.
func (s *State) refreshAfterStash(fx flatte.Effects[State]) {
	var files []*openFile
	for _, f := range s.files {
		files = append(files, f)
	}
	s.checkDiskAfterBranch(files, fx)
	s.refreshChanges(s.commitTop(), fx)
}

// continueRebase goes on with a rebase whose conflicts are resolved.
func (s *State) continueRebase(fx flatte.Effects[State]) {
	if slices.ContainsFunc(s.commit.work.Entries, func(e vcs.Entry) bool { return e.Area == vcs.Conflicted }) {
		s.commit.err = "Resolve and stage every conflict first."
		return
	}
	s.commitRunAt(s.commitTop(), "Continuing the rebase…", vcs.ContinueRebase, func(s *State, fx flatte.Effects[State]) {
		s.notice = "Rebased"
		s.refreshAfterBranchChange(fx)
	}, fx)
}

// Layout IDs of the operation banner.
const (
	idCommitContinue = "commit.continue"
	idCommitAbort    = "commit.abort"
	idCommitStash    = "commit.stash"
)

// operationBanner says a merge or rebase is under way and what is left
// to do, with Continue (a rebase) and Abort; nil when none is.
func (s *State) operationBanner(g bool) layout.Node {
	op := s.branches.info.Operation
	if op == "" {
		return nil
	}
	conflicts := slices.ContainsFunc(s.commit.work.Entries, func(e vcs.Entry) bool { return e.Area == vcs.Conflicted })
	text, abort := "Merging: resolve the conflicts, then commit the merge.", "Abort Merge"
	if op == "rebasing" {
		text, abort = "Rebasing: resolve and stage the conflicts, then continue.", "Abort Rebase"
	}
	if !conflicts {
		text = "Merging: every conflict is resolved; commit to finish."
		if op == "rebasing" {
			text = "Rebasing: every conflict is resolved; continue."
		}
	}
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	buttons := []layout.Node{&layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}}}
	if op == "rebasing" {
		buttons = append(buttons, layout.Button{NodeBase: layout.NodeBase{ID: idCommitContinue, PadLeft: 1, PadRight: 1}, Label: "Continue", Default: !conflicts, Disabled: conflicts || s.commit.busy != ""})
	}
	buttons = append(buttons, layout.Button{NodeBase: layout.NodeBase{ID: idCommitAbort, PadLeft: 1, PadRight: 1, Tooltip: abortWarning}, Label: abort})
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PanePadding: true, Gap: 1, PadBottom: 1, Box: layout.Box{Fill: layout.FillChrome, Round: true}}, Children: []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{PadTop: 1}, Text: text, Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorWarning}, Wrap: true},
		layout.Row{NodeBase: layout.NodeBase{H: h, Gap: 1}, Align: layout.AlignCenter, Children: buttons},
	}}
}
