package app

import (
	"cmp"
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/vcs"
)

// The Git Log tool window (IntelliJ's Git ▸ Log): the repository's
// commits, newest first, with their graph, refs, author and date; filters
// over them; the selected commit's message and files, each opening what
// the commit changed in it. Its rows' context menu runs the actions on a
// commit (gitlogactions.go).

// Layout IDs of the log.
const (
	idLogPane         = "log.pane"
	idLogView         = "log.view"
	idLogContent      = "log.content"
	idLogQuery        = "log.query"
	idLogPath         = "log.path"
	idLogBranch       = "log.branch"
	idLogAuthor       = "log.author"
	idLogDate         = "log.date"
	idLogRefresh      = "log.refresh"
	idLogMore         = "log.more"
	idLogDetails      = "log.details"
	idLogDetailsBody  = "log.details.body"
	logRowPrefix      = "log.row:"
	logFilePrefix     = "log.file:"
	logBatch          = 1000                   // commits a batch from git
	logFilterPause    = 300 * time.Millisecond // typing in a filter, before the log is read again
	logReloadPause    = 500 * time.Millisecond // the repository changing, before the open log is read again
	logPage           = 20_000                 // commits listed, and more each Show More
	logLanePoints     = 14                     // a lane's width in a window
	logGraphLanes     = 8                      // the graph's width at most, in lanes: a quarter of a narrow row
	logLineThickness  = 2                      // a line's, in points
	logNodePoints     = 8                      // a commit's dot
	logDetailsRows    = 12                     // the details' height under the list, on a side
	logPanelRows      = 18                     // the bottom area's height with the log in it, until dragged
	leastLogRows      = 9                      // and in a window too low for that, with a few commits in view
	logDetailsColumns = 56                     // their width beside it, at the bottom
	logAuthorPoints   = 120                    // the author column's, at most
)

// gitLog is the log tool window's state.
type gitLog struct {
	open bool
	// The filters: the text (a message, or a hash's start) and path
	// fields, field naming the one with the keyboard ("" none; the tree's
	// find field too); the branch, author and date dropdowns, with what
	// each option stands for.
	query, path            flatui.TextField
	field                  string
	branch, author, date   flatui.Select
	branchRefs, authorList []string
	authorsRead            bool
	// shown is the branches the log is of, as keys of the tree's rows
	// (none: all of them); own leaves out the main branch's commits; both
	// in logbranches.go, as is tree. renamed is a branch renamed here, from
	// and to, until the branches are listed again.
	shown   []string
	own     bool
	tree    logTree
	renamed [2]string
	wait    pause // typing in a field: read again after a pause
	reload  pause // the repository changing: read again once it pauses
	// The listing: what it was asked for, in which repository, as of when
	// (relative dates are from then), streamed in by scope.
	top     string
	asked   vcs.LogFilter
	now     time.Time
	scope   *flatte.Scope
	loading bool
	// stale: the commits listed are the last reading's, shown until the
	// first of this one's arrive; restart: those start from the top.
	stale, restart bool
	err            error
	limit          int  // commits listed at most (0: logPage)
	more           bool // the history goes on past limit
	commits        []vcs.LogCommit
	rows           []vcs.GraphRow
	graph          vcs.Graph
	// seen are the commits listed so far; skewed, one came before a child
	// of its (git's own order follows dates): once all are in, the list
	// and graph are put in order (orderLog).
	seen     map[string]bool
	skewed   bool
	ordering bool // orderLog's work is out
	list     flatui.List
	naming   nameTyping // a commit's name being typed in the list
	keep     string     // the commit to select once a reading lists it again ("" none)
	scroll   glide
	lines    listLines
	detail   logDetail
}

// logDetail is the selected commit's message and files.
type logDetail struct {
	hash    string
	loading bool
	err     error
	message string
	files   []changeRow
	sel     int
	scroll  glide
}

// logDetailPause is how long the selection stays on a commit, moved on from
// one still being read, before it is read: a held arrow key asks for none.
const logDetailPause = 60 * time.Millisecond

// logDates are the date filter's choices: within the last so long.
var logDates = []struct {
	label  string
	within time.Duration
}{
	{"Any time", 0},
	{"Last 24 hours", 24 * time.Hour},
	{"Last 7 days", 7 * 24 * time.Hour},
	{"Last 30 days", 30 * 24 * time.Hour},
	{"Last year", 365 * 24 * time.Hour},
}

// toggleGitLog shows the log with the keyboard in it, reading it, or
// hides it.
func toggleGitLog(s *State, fx flatte.Effects[State]) {
	if s.gitLog.open {
		s.gitLog.open = false
		s.leaveHidden()
		return
	}
	s.openGitLog(fx)
}

// openGitLog shows the log, read afresh.
func (s *State) openGitLog(fx flatte.Effects[State]) {
	s.gitLog.open = true
	s.focus.Select(int(PaneGitLog))
	s.normalizeShown()
	s.syncLogBranches()
	if s.gitLog.date.Options() == nil {
		s.gitLog.date.SetOptions(logDateLabels())
		s.syncLogAuthors()
	}
	s.readGitLog(fx)
}

// showFolderHistory opens the log of the commits that changed a folder
// (abs; as git's top names it, a path from there).
func (s *State) showFolderHistory(abs string, fx flatte.Effects[State]) {
	top := s.branches.info.Top
	rel, ok := within(top, abs)
	if top == "" || !ok {
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			rel, ok = within(top, real)
		}
	}
	if top == "" || !ok {
		s.notice = "Not in the project's git repository: " + s.tildePath(abs)
		return
	}
	s.cancelFieldPaste(&s.gitLog.path)
	s.gitLog.path = flatui.TextField{}
	if rel != "." {
		s.gitLog.path.InsertText(rel)
	}
	s.openGitLog(fx)
}

func logDateLabels() []string {
	labels := make([]string, len(logDates))
	for i, d := range logDates {
		labels[i] = d.label
	}
	return labels
}

// syncLogBranches makes the branch dropdown (a narrow pane's tree) say what
// the log shows: every branch, the current one, then each local and remote
// branch, and what the tree chose when it is none of those.
func (s *State) syncLogBranches() {
	l := &s.gitLog
	labels, refs := []string{"All branches"}, []string{""}
	if s.branches.info.Top != "" {
		labels, refs = append(labels, s.headTitle()+" (current)"), append(refs, refHead)
	}
	for _, b := range s.branches.info.Local {
		if !b.Current {
			labels, refs = append(labels, b.Name), append(refs, refsLocal+b.Name)
		}
	}
	for _, b := range s.branches.info.Remote {
		labels, refs = append(labels, b.Name), append(refs, refsRemote+b.Name)
	}
	at := 0
	if len(l.shown) == 1 {
		at = slices.Index(refs, l.shown[0])
	}
	if at < 0 || len(l.shown) > 1 {
		at = len(refs)
		labels, refs = append(labels, s.scopeName()), append(refs, keySep)
	}
	if !slices.Equal(refs, l.branchRefs) || !slices.Equal(labels, l.branch.Options()) { // else an open dropdown keeps its highlight
		l.branchRefs = refs
		l.branch.SetOptions(labels)
		l.branch.SetSearchable(true)
	}
	if !l.branch.IsOpen() || l.branch.Selected() >= len(refs) {
		l.branch.Select(at)
	}
}

// syncLogAuthors does the same for the authors: anyone, then each
// author, the busiest first.
func (s *State) syncLogAuthors() {
	l := &s.gitLog
	was := ""
	if i := l.author.Selected(); i > 0 && i <= len(l.authorList) {
		was = l.authorList[i-1]
	}
	labels := append([]string{"Any author"}, l.authorList...)
	l.author.SetOptions(labels)
	l.author.SetSearchable(true)
	l.author.Select(max(slices.Index(labels, was), 0))
}

// readLogAuthors lists the authors once their dropdown opens: it takes a walk
// of the whole history. Until it lands they are those of the commits listed.
func (s *State) readLogAuthors(fx flatte.Effects[State]) {
	if s.gitLog.authorsRead || s.noFolder {
		return
	}
	s.gitLog.authorsRead = true
	if s.gitLog.authorList == nil {
		s.gitLog.authorList = authorsOf(s.gitLog.commits)
		s.syncLogAuthors()
	}
	dir := s.project()
	flatte.Go(fx, "log.authors",
		func(ctx context.Context) ([]string, error) { return vcs.Authors(ctx, dir) },
		func(s *State, names []string, err error) {
			if err == nil && s.project() == dir {
				s.gitLog.authorList = names
				s.syncLogAuthors()
			}
		})
}

// authorsOf are the authors of commits, the busiest first.
func authorsOf(commits []vcs.LogCommit) []string {
	made := map[string]int{}
	for _, c := range commits {
		made[c.Author]++
	}
	return slices.SortedFunc(maps.Keys(made), func(a, b string) int {
		return cmp.Or(made[b]-made[a], strings.Compare(a, b))
	})
}

// logFilter is the filter the controls ask for, as of now.
func (s *State) logFilter() vcs.LogFilter {
	l := &s.gitLog
	f := vcs.LogFilter{Text: strings.TrimSpace(l.query.Value), Path: strings.Trim(strings.TrimSpace(l.path.Value), "/")}
	f.Refs = s.shownRefs()
	if l.own {
		f.Without = s.trunkBesides(f.Refs)
	}
	if i := l.author.Selected(); i > 0 && i <= len(l.authorList) {
		f.Author = l.authorList[i-1]
	}
	if i := l.date.Selected(); i > 0 && i < len(logDates) {
		f.Since = s.deps.now().Add(-logDates[i].within)
	}
	return f
}

// readGitLog lists the log as the filters ask, afresh: the listing under
// way stops, and the commits stream in a batch at a time, each laid out
// in the graph as it comes. The selection stays on its commit when it is
// listed again.
func (s *State) readGitLog(fx flatte.Effects[State]) {
	l := &s.gitLog
	if l.scope != nil {
		l.scope.Cancel()
	}
	l.wait.stop()
	l.reload.stop()
	if l.restart {
		l.keep, l.scroll = "", glide{}
	} else if c, ok := s.selectedCommit(); ok && l.keep == "" { // else a reading cut short had yet to list it
		l.keep = c.Hash
	}
	if l.top != s.project() { // another repository's commits are not shown meanwhile
		l.commits, l.rows = nil, nil
		l.list.SetCount(0)
	}
	f := s.logFilter()
	dir := s.project()
	lines := f.Lines()
	l.top, l.asked, l.now = dir, f, s.deps.now()
	f.Max = l.listed() + 1 // one past: whether the history goes on
	l.loading, l.err, l.more, l.graph, l.stale = true, nil, false, vcs.Graph{}, true
	l.seen, l.skewed, l.ordering = map[string]bool{}, false, false
	if s.noFolder {
		l.loading, l.stale, l.keep, l.commits, l.rows = false, false, "", nil, nil
		l.list.SetCount(0)
		return
	}
	scope := flatte.NewScope(fx, "log")
	l.scope = scope
	flatte.ScopeStream(scope, fx,
		func(ctx context.Context, emit func(vcs.LogBatch)) { vcs.Log(ctx, dir, f, logBatch, emit) },
		func(s *State, b vcs.LogBatch) {
			if s.gitLog.scope != scope {
				return
			}
			s.logArrived(b, lines, fx)
		})
}

// logArrived adds a batch to the log and its graph. Without lines (a
// filter git keeps no parents for) each commit is a dot of its own.
func (s *State) logArrived(b vcs.LogBatch, lines bool, fx flatte.Effects[State]) {
	l := &s.gitLog
	if l.stale {
		if c, ok := s.selectedCommit(); ok && l.keep == "" && !l.restart {
			l.keep = c.Hash // picked in the last reading's rows meanwhile
		}
		l.stale, l.restart, l.commits, l.rows = false, false, nil, nil
		l.list.SetCount(0)
	}
	selected := -1
	for _, c := range b.Commits {
		if len(l.commits) >= l.listed() {
			l.more = true
			break
		}
		parents := c.Parents
		if !lines {
			parents = nil
		}
		for _, p := range parents {
			l.skewed = l.skewed || l.seen[p]
		}
		l.seen[c.Hash] = true
		l.commits = append(l.commits, c)
		l.rows = append(l.rows, l.graph.Add(c.Hash, parents))
		if c.Hash == l.keep {
			selected = len(l.commits) - 1
		}
	}
	l.list.SetCount(len(l.commits))
	if selected >= 0 {
		l.list.Select(selected)
		l.keep = ""
	}
	if b.Done && l.skewed && b.Err == nil {
		s.orderLog(fx)
	}
	if b.Done {
		l.seen = nil
		l.loading, l.err, l.scope = false, b.Err, nil
		if l.keep != "" { // no longer listed
			l.list.Select(0)
			l.keep = ""
		}
	}
	if len(l.commits) > 0 && l.detail.hash != l.commits[l.list.Cursor()].Hash && l.keep == "" {
		s.readLogDetail(fx)
	}
}

// orderLog puts a log git listed out of order (a commit before one of its
// children) in order and lays its graph out again, off the loop; the
// selection stays on its commit and the scroll where it is. Until then
// the rows show as git gave them.
func (s *State) orderLog(fx flatte.Effects[State]) {
	l := &s.gitLog
	commits := l.commits
	l.ordering = true
	type ordered struct {
		commits []vcs.LogCommit
		rows    []vcs.GraphRow
		graph   vcs.Graph
	}
	flatte.Go(fx, "log.order",
		func(context.Context) (ordered, error) {
			sorted, _ := vcs.TopoOrder(commits)
			var g vcs.Graph
			rows := make([]vcs.GraphRow, len(sorted))
			for i, c := range sorted {
				rows[i] = g.Add(c.Hash, c.Parents)
			}
			return ordered{sorted, rows, g}, nil
		},
		func(s *State, o ordered, _ error) {
			l := &s.gitLog
			if !l.ordering || len(l.commits) != len(commits) || len(commits) == 0 || &l.commits[0] != &commits[0] {
				return // read again meanwhile
			}
			l.ordering = false
			hash := ""
			if l.list.Cursor() < len(l.commits) {
				hash = l.commits[l.list.Cursor()].Hash
			}
			l.commits, l.rows, l.graph = o.commits, o.rows, o.graph
			if i := slices.IndexFunc(l.commits, func(c vcs.LogCommit) bool { return c.Hash == hash }); i >= 0 {
				l.list.Select(i)
			}
		})
}

// listed is how many commits the log lists at most.
func (l *gitLog) listed() int {
	if l.limit > 0 {
		return l.limit
	}
	return logPage
}

// reloadGitLog reads the open log again once the repository's changes
// pause: a rebase or a fetch changes it many times.
func (s *State) reloadGitLog(fx flatte.Effects[State]) {
	if s.gitLog.open {
		s.gitLog.reload.start(fx, "log.reload", logReloadPause, "repo", func(s *State) { s.readOpenGitLog(fx) })
	}
}

// readOpenGitLog reads the open log again now.
func (s *State) readOpenGitLog(fx flatte.Effects[State]) {
	if s.gitLog.open {
		s.readGitLog(fx)
	}
}

// selectedCommit is the commit selected, if any.
func (s *State) selectedCommit() (vcs.LogCommit, bool) {
	l := &s.gitLog
	if l.list.Cursor() >= len(l.commits) {
		return vcs.LogCommit{}, false
	}
	return l.commits[l.list.Cursor()], true
}

// logCommit is the listed commit hash names.
func (s *State) logCommit(hash string) (vcs.LogCommit, bool) {
	i := slices.IndexFunc(s.gitLog.commits, func(c vcs.LogCommit) bool { return c.Hash == hash })
	if i < 0 {
		return vcs.LogCommit{}, false
	}
	return s.gitLog.commits[i], true
}

// readLogDetail reads the selected commit's message and files.
func (s *State) readLogDetail(fx flatte.Effects[State]) {
	c, ok := s.selectedCommit()
	if !ok {
		s.gitLog.detail = logDetail{}
		return
	}
	hurried := s.gitLog.detail.loading // one commit after another: only the one stayed on is read
	s.gitLog.detail = logDetail{hash: c.Hash, loading: true}
	dir, root := s.gitLog.top, s.rootAbs()
	parent := ""
	if len(c.Parents) > 0 {
		parent = c.Parents[0]
	}
	type detail struct {
		message string
		files   []changeRow
	}
	flatte.Latest(fx, "log.detail",
		func(ctx context.Context) (detail, error) {
			if hurried {
				select {
				case <-ctx.Done():
					return detail{}, ctx.Err()
				case <-time.After(logDetailPause):
				}
			}
			msg, err := vcs.Message(ctx, dir, c.Hash)
			if err != nil {
				return detail{}, err
			}
			set, err := vcs.CommitChanges(ctx, dir, c.Hash, parent)
			if err != nil {
				return detail{}, err
			}
			if real, err := filepath.EvalSymlinks(root); err == nil {
				root = real
			}
			return detail{msg, changeRows(set, root)}, nil
		},
		func(s *State, d detail, err error) {
			if s.gitLog.detail.hash != c.Hash {
				return
			}
			s.gitLog.detail = logDetail{hash: c.Hash, err: err, message: d.message, files: d.files}
			s.setRenames(commitRev(c.Hash), s.rowRenames(commitRev(c.Hash), d.files), fx)
		})
}

// selectLogRow selects commit i, revealing it, and reads its details.
func (s *State) selectLogRow(i int, fx flatte.Effects[State]) {
	l := &s.gitLog
	if i < 0 || i >= len(l.commits) {
		return
	}
	l.list.Select(i)
	l.keep = "" // chosen while reading: it wins over the one before
	l.scroll.at = l.lines.reveal(l.scroll.at, i, s.line <= 0)
	if l.detail.hash != l.commits[i].Hash {
		s.readLogDetail(fx)
	}
}

// openLogFile shows what the selected commit changed in its file i.
func (s *State) openLogFile(i int, fx flatte.Effects[State]) { s.openLogTab(i, true, fx) }

// openLogTab is openLogFile in a tab that stays (keep) or a preview's.
func (s *State) openLogTab(i int, keep bool, fx flatte.Effects[State]) {
	d := &s.gitLog.detail
	if i < 0 || i >= len(d.files) || d.hash == "" {
		return
	}
	d.sel = i
	s.openDiffTab(d.files[i].path, commitRev(d.hash), false, keep, fx)
}

// logKey handles a key while the log has the keyboard: a filter's field
// types (Enter or ↓ to the list, Escape out of it); the list moves with
// the arrows and pages, Enter opens the commit's first file, ⌘F or /
// goes to the text filter, ⌥⇧⌘C copies the hash, ← goes to the branches.
// Other keys go on to the commands.
func (s *State) logKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	l := &s.gitLog
	if s.dropdownEvent(k, fx) {
		return true
	}
	if l.field == idLogFind {
		return s.logFindKey(k, fx)
	}
	if l.field != "" {
		switch {
		case k.Key == flatte.KeyEscape, k.Key == flatte.KeyDown && k.Mod == 0:
			l.field = ""
		case k.Key == flatte.KeyEnter && k.Mod == 0:
			l.field = ""
			s.readGitLog(fx)
		case k.Key == flatte.KeyTab:
			l.field = map[string]string{idLogQuery: idLogPath, idLogPath: idLogQuery}[l.field]
		default:
			return s.inputEvent(k, fx)
		}
		return true
	}
	if l.tree.keys && l.tree.shown {
		return s.logTreeKey(k, fx)
	}
	naming := l.naming.takes(k, '/', s.deps.now())
	if s.listStepKey(k, fx) {
		return true
	}
	switch {
	case k.Key == flatte.KeyEnter && k.Mod == 0:
		s.openLogFile(0, fx)
	case k.Key == flatte.KeyLeft && k.Mod == 0 && l.tree.shown:
		s.focusLogTree()
	case k.Key == flatte.KeyEscape:
		s.focusEditor()
	case isRune(k, '/') && !naming || primary(k) && k.Rune == 'f' && !k.Mod.Contains(flatte.ModShift):
		l.field = idLogQuery
	case isCopyHash(k):
		if c, ok := s.selectedCommit(); ok {
			fx.SetClipboard(c.Hash)
		}
	default:
		if s.shortcut(k, fx) {
			return true
		}
		l.list.SetHeight(l.lines.page())
		l.list.Label = func(i int) string { return l.commits[i].Summary }
		if !l.list.Handle(idLogView, k) {
			return false
		}
		s.selectLogRow(l.list.Cursor(), fx)
	}
	return true
}

// logClick handles a press in the log: a filter, a commit (right: its
// menu follows), a file of the selected commit, Refresh.
func (s *State) logClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if !s.gitLog.open || m.Action != flatte.MousePress || m.Button != flatte.MouseLeft && m.Button != flatte.MouseRight {
		return false
	}
	if s.logTreeClick(m, fx) {
		return true
	}
	l := &s.gitLog
	t := m.Target
	if t == idLogView || t == idLogContent || t == idLogDetails || t == idLogDetailsBody || strings.HasPrefix(t, logRowPrefix) || strings.HasPrefix(t, logFilePrefix) {
		l.tree.keys = false
	}
	switch {
	case t == idLogQuery || t == idLogPath:
		s.focus.Select(int(PaneGitLog))
		l.field = t
		s.inputEvent(m, fx)
	case t == idLogRefresh:
		s.focus.Select(int(PaneGitLog))
		if m.Button == flatte.MouseLeft {
			s.loadBranches(fx)
			s.readOpenGitLog(fx)
		}
	case t == idLogMore:
		s.focus.Select(int(PaneGitLog))
		if m.Button == flatte.MouseLeft {
			l.limit = l.listed() + logPage
			s.readGitLog(fx)
		}
	case strings.HasPrefix(t, logRowPrefix):
		s.focus.Select(int(PaneGitLog))
		l.field = ""
		if i, ok := listRowOf(t, logRowPrefix); ok {
			s.selectLogRow(i, fx)
		}
	case strings.HasPrefix(t, logFilePrefix):
		s.focus.Select(int(PaneGitLog))
		l.field = ""
		if i, ok := listRowOf(t, logFilePrefix); ok {
			if m.Button == flatte.MouseLeft {
				s.openLogFile(i, fx)
			} else {
				l.detail.sel = i
			}
		}
	case t == idLogPane || t == idLogView || t == idLogContent || t == idLogDetails || t == idLogDetailsBody:
		s.focus.Select(int(PaneGitLog))
		l.field = ""
	default:
		return false
	}
	return true
}

// logWheel scrolls the list or the details under the wheel.
func (s *State) logWheel(m flatte.MouseEvent) bool {
	return s.gitLog.open && (s.glideList(&s.gitLog.scroll, m, idLogView, idLogContent, logRowPrefix) ||
		s.glideList(&s.gitLog.tree.scroll, m, idLogTreeView, idLogTreeContent, logRefPrefix, idLogTree) ||
		s.glideList(&s.gitLog.detail.scroll, m, idLogDetails, idLogDetailsBody, logFilePrefix))
}

// logField is the log's field id, while the log shows.
func (s *State) logField(id string) *flatui.TextField {
	if !s.gitLog.open {
		return nil
	}
	switch id {
	case idLogQuery:
		return &s.gitLog.query
	case idLogPath:
		return &s.gitLog.path
	case idLogFind:
		if s.gitLog.tree.shown {
			return &s.gitLog.tree.find
		}
	}
	return nil
}

// logTyped reads the log again once typing in a filter pauses.
func (s *State) logTyped(fx flatte.Effects[State]) {
	s.gitLog.wait.start(fx, "log.filter", logFilterPause, "", func(s *State) { s.readGitLog(fx) })
}
