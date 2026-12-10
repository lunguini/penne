package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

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
	logLineThickness  = 2                      // a line's, in points
	logNodePoints     = 8                      // a commit's dot
	logDetailsRows    = 12                     // the details' height under the list, on a side
	logDetailsColumns = 56                     // their width beside it, at the bottom
	logAuthorPoints   = 120                    // the author column's, at most
)

// gitLog is the log tool window's state.
type gitLog struct {
	open bool
	// The filters: the text (a message, or a hash's start) and path
	// fields, field naming the one with the keyboard ("" none); the
	// branch, author and date dropdowns, with what each option stands for.
	query, path            flatui.TextField
	field                  string
	branch, author, date   flatui.Select
	branchRefs, authorList []string
	authorsRead            bool
	wait                   pause // typing in a field: read again after a pause
	reload                 pause // the repository changing: read again once it pauses
	// The listing: what it was asked for, in which repository, as of when
	// (relative dates are from then), streamed in by scope.
	top     string
	asked   vcs.LogFilter
	now     time.Time
	scope   *flatte.Scope
	loading bool
	err     error
	limit   int  // commits listed at most (0: logPage)
	more    bool // the history goes on past limit
	commits []vcs.LogCommit
	rows    []vcs.GraphRow
	graph   vcs.Graph
	// seen are the commits listed so far; skewed, one came before a child
	// of its (git's own order follows dates): once all are in, the list
	// and graph are put in order (orderLog).
	seen     map[string]bool
	skewed   bool
	ordering bool // orderLog's work is out
	sel      int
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

// logLaneHues are the ANSI colors of the theme the graph's lines take in
// turn: the terminal's own palette, which each theme makes legible.
var logLaneHues = []int{4, 2, 5, 6, 3, 1, 12, 10, 13, 14}

func logLaneColor(pal *theme.Palette, i int) layout.TextStyle {
	if pal == nil {
		return layout.TextStyle{Color: layout.ColorAccent}
	}
	return layout.TextStyle{Fg: pal.ANSI[logLaneHues[i%len(logLaneHues)]]}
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
	if s.gitLog.branch.Options() == nil {
		s.syncLogBranches()
		s.gitLog.date.SetOptions(logDateLabels())
		s.syncLogAuthors()
	}
	s.readGitLog(fx)
	s.readLogAuthors(fx)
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
		s.notice = "Not in the project's git repository: " + tildePath(abs)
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

// syncLogBranches makes the branch dropdown's options the repository's
// branches, keeping the one chosen: all of them, the current one, then
// each local and remote branch.
func (s *State) syncLogBranches() {
	l := &s.gitLog
	was := ""
	if i := l.branch.Selected(); i >= 0 && i < len(l.branchRefs) {
		was = l.branchRefs[i]
	}
	labels, refs := []string{"All branches", "Current branch"}, []string{"", "HEAD"}
	for _, b := range s.branches.info.Local {
		labels, refs = append(labels, b.Name), append(refs, "refs/heads/"+b.Name)
	}
	for _, b := range s.branches.info.Remote {
		labels, refs = append(labels, b.Name), append(refs, "refs/remotes/"+b.Name)
	}
	if slices.Equal(refs, l.branchRefs) && slices.Equal(labels, l.branch.Options()) {
		return // an open dropdown keeps its highlight
	}
	at := max(slices.Index(refs, was), 0)
	l.branchRefs = refs
	l.branch.SetOptions(labels)
	l.branch.SetSearchable(true)
	l.branch.Select(at)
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

// readLogAuthors lists the authors once a log is opened.
func (s *State) readLogAuthors(fx flatte.Effects[State]) {
	if s.gitLog.authorsRead || s.noFolder {
		return
	}
	s.gitLog.authorsRead = true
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

// logFilter is the filter the controls ask for, as of now.
func (s *State) logFilter() vcs.LogFilter {
	l := &s.gitLog
	f := vcs.LogFilter{Text: strings.TrimSpace(l.query.Value), Path: strings.Trim(strings.TrimSpace(l.path.Value), "/")}
	if i := l.branch.Selected(); i >= 0 && i < len(l.branchRefs) {
		f.Branch = l.branchRefs[i]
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
	keep := ""
	if l.sel >= 0 && l.sel < len(l.commits) {
		keep = l.commits[l.sel].Hash
	}
	f := s.logFilter()
	dir := s.project()
	lines := f.Lines()
	l.top, l.asked, l.now = dir, f, s.deps.now()
	f.Max = l.listed() + 1 // one past: whether the history goes on
	l.loading, l.err, l.more, l.commits, l.rows, l.graph = true, nil, false, nil, nil, vcs.Graph{}
	l.seen, l.skewed, l.ordering = map[string]bool{}, false, false
	if s.noFolder {
		l.loading = false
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
			s.logArrived(b, lines, keep, fx)
		})
}

// logArrived adds a batch to the log and its graph. Without lines (a
// filter git keeps no parents for) each commit is a dot of its own.
func (s *State) logArrived(b vcs.LogBatch, lines bool, keep string, fx flatte.Effects[State]) {
	l := &s.gitLog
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
		if keep != "" && c.Hash == keep {
			l.sel = len(l.commits) - 1
		}
	}
	if b.Done && l.skewed && b.Err == nil {
		s.orderLog(fx)
	}
	if b.Done {
		l.seen = nil
		l.loading, l.err, l.scope = false, b.Err, nil
		if keep != "" && (len(l.commits) == 0 || l.commits[min(l.sel, len(l.commits)-1)].Hash != keep) {
			l.sel = 0
		}
	}
	l.sel = min(max(l.sel, 0), max(len(l.commits)-1, 0))
	if len(l.commits) > 0 && l.detail.hash != l.commits[l.sel].Hash && (b.Done || keep == "" || l.commits[l.sel].Hash == keep) {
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
			if l.sel >= 0 && l.sel < len(l.commits) {
				hash = l.commits[l.sel].Hash
			}
			l.commits, l.rows, l.graph = o.commits, o.rows, o.graph
			if i := slices.IndexFunc(l.commits, func(c vcs.LogCommit) bool { return c.Hash == hash }); i >= 0 {
				l.sel = i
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

// readOpenGitLog reads the open log again now, its branches too.
func (s *State) readOpenGitLog(fx flatte.Effects[State]) {
	if s.gitLog.open {
		s.syncLogBranches()
		s.readGitLog(fx)
	}
}

// selectedCommit is the commit selected, if any.
func (s *State) selectedCommit() (vcs.LogCommit, bool) {
	l := &s.gitLog
	if l.sel < 0 || l.sel >= len(l.commits) {
		return vcs.LogCommit{}, false
	}
	return l.commits[l.sel], true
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
		})
}

// selectLogRow selects commit i, revealing it, and reads its details.
func (s *State) selectLogRow(i int, fx flatte.Effects[State]) {
	l := &s.gitLog
	if i < 0 || i >= len(l.commits) {
		return
	}
	l.sel = i
	l.scroll.at = l.lines.reveal(l.scroll.at, i, s.line <= 0)
	if l.detail.hash != l.commits[i].Hash {
		s.readLogDetail(fx)
	}
}

// openLogFile shows what the selected commit changed in its file i.
func (s *State) openLogFile(i int, fx flatte.Effects[State]) {
	d := &s.gitLog.detail
	if i < 0 || i >= len(d.files) || d.hash == "" {
		return
	}
	d.sel = i
	s.openDiff(d.files[i].path, commitRev(d.hash), false, fx)
}

// logKey handles a key while the log has the keyboard: a filter's field
// types (Enter or ↓ to the list, Escape out of it); the list moves with
// the arrows and pages, Enter opens the commit's first file, ⌘F or /
// goes to the text filter, ⌥⇧⌘C copies the hash. Other keys go on to the
// commands.
func (s *State) logKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	l := &s.gitLog
	if s.dropdownKey(k, fx) {
		return true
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
	switch {
	case k.Key == flatte.KeyEnter && k.Mod == 0:
		s.openLogFile(0, fx)
	case k.Key == flatte.KeyEscape:
		s.focus.Select(int(PaneEditor))
		s.leaveHidden()
	case isRune(k, '/') || primary(k) && k.Rune == 'f' && !k.Mod.Contains(flatte.ModShift):
		l.field = idLogQuery
	case primary(k) && k.Mod.Contains(flatte.ModAlt) && k.Mod.Contains(flatte.ModShift) && (k.Rune == 'c' || k.Rune == 'C'):
		if c, ok := s.selectedCommit(); ok {
			fx.SetClipboard(c.Hash)
		}
	default:
		sel, ok := listKeyMove(k.Key, l.sel, len(l.commits), l.lines.page())
		if !ok || k.Mod != 0 {
			return false
		}
		s.selectLogRow(sel, fx)
	}
	return true
}

// logClick handles a press in the log: a filter, a commit (right: its
// menu follows), a file of the selected commit, Refresh.
func (s *State) logClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if !s.gitLog.open || m.Action != flatte.MousePress || m.Button != flatte.MouseLeft && m.Button != flatte.MouseRight {
		return false
	}
	l := &s.gitLog
	t := m.Target
	if m.Button == flatte.MouseLeft && s.dropdownClick(t, fx) {
		l.field = ""
		return true
	}
	switch {
	case t == idLogQuery || t == idLogPath:
		s.focus.Select(int(PaneGitLog))
		l.field = t
		s.inputEvent(m, fx)
	case t == idLogRefresh:
		s.focus.Select(int(PaneGitLog))
		if m.Button == flatte.MouseLeft {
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
	if !s.gitLog.open || m.Button != flatte.MouseWheelUp && m.Button != flatte.MouseWheelDown {
		return false
	}
	switch {
	case m.Target == idLogView || m.Target == idLogContent || strings.HasPrefix(m.Target, logRowPrefix):
		s.glideBy(&s.gitLog.scroll, m, idLogView, idLogContent)
	case m.Target == idLogDetails || m.Target == idLogDetailsBody || strings.HasPrefix(m.Target, logFilePrefix):
		s.glideBy(&s.gitLog.detail.scroll, m, idLogDetails, idLogDetailsBody)
	default:
		return false
	}
	return true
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
	}
	return nil
}

// logTyped reads the log again once typing in a filter pauses.
func (s *State) logTyped(fx flatte.Effects[State]) {
	s.gitLog.wait.start(fx, "log.filter", logFilterPause, "", func(s *State) { s.readGitLog(fx) })
}

// logDropdowns are the log's filter dropdowns, choosing reads it again.
func (s *State) logDropdowns() []settingDropdown {
	l := &s.gitLog
	if !l.open {
		return nil
	}
	read := func(_ int, fx flatte.Effects[State]) bool {
		s.readGitLog(fx)
		return false
	}
	return []settingDropdown{
		{idLogBranch, &l.branch, read, PaneGitLog},
		{idLogAuthor, &l.author, read, PaneGitLog},
		{idLogDate, &l.date, read, PaneGitLog},
	}
}

// measureGitLog records the list's height and a row's from the layout.
func (s *State) measureGitLog() {
	if s.gitLog.open {
		s.gitLog.lines = s.measureList(len(s.gitLog.commits), idLogView, idLogContent)
	}
}

// gitLogPane is the log tool window: its header, the filters, then the
// list beside the selected commit's details at the bottom, over them on
// a side.
func (s *State) gitLogPane(frameW int, g bool, pal *theme.Palette) layout.Node {
	l := &s.gitLog
	focused := s.focused() == PaneGitLog
	meta := ""
	switch {
	case l.loading && len(l.commits) > 0:
		meta = strconv.Itoa(len(l.commits)) + "…"
	case l.more:
		meta = strconv.Itoa(len(l.commits)) + "+"
	case len(l.commits) > 0:
		meta = strconv.Itoa(len(l.commits))
	}
	header := kit.PaneHeader{Title: "Git Log", Meta: meta, Active: focused, Bare: true, Actions: []layout.Node{
		kit.Action{ID: idLogRefresh, Icon: layout.IconRepeat, Glyph: "⟳", Tooltip: "Refresh"}.Layout(),
	}}.Layout()
	query := l.query.Layout(idLogQuery, focused && l.field == idLogQuery)
	query.Placeholder, query.W = "Text or hash", layout.Grow(2)
	path := l.path.Layout(idLogPath, focused && l.field == idLogPath)
	path.Placeholder, path.W = "Paths", layout.Grow(1)
	filters := layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), PanePadding: true, PadBottom: 1, Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		query,
		l.branch.Layout(idLogBranch, false),
		l.author.Layout(idLogAuthor, false),
		l.date.Layout(idLogDate, false),
		path,
	}}
	list := s.logList(focused, g, pal)
	details := s.logDetails(focused, pal)
	var body layout.Node
	if s.groupOf("log").bottom() {
		details.W = layout.Fixed(min(logDetailsColumns, frameW/3))
		body = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{list, vrule(g), details}}
	} else {
		details.H = layout.Fixed(logDetailsRows)
		body = layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{list, hrule(g), details}}
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: idLogPane, W: layout.Grow(1), H: layout.Grow(1), Box: s.paneBox()}, Children: []layout.Node{
		header, filters, hrule(g), body,
	}}
}

// logList is the commits, only those in view drawn.
func (s *State) logList(focused, g bool, pal *theme.Palette) layout.Node {
	l := &s.gitLog
	var kids []layout.Node
	switch {
	case errors.Is(l.err, vcs.ErrNoRepo):
		kids = []layout.Node{inset(emptyState("Not in a git repository", "The project is in no git repository, so it has no log.", true))}
	case l.err != nil:
		kids = []layout.Node{inset(emptyState("Could not read the log", l.err.Error(), true))}
	case len(l.commits) == 0 && l.loading:
		kids = []layout.Node{inset(note("Reading the log…"))}
	case len(l.commits) == 0 && l.asked != (vcs.LogFilter{}):
		kids = []layout.Node{inset(note("No commits match the filters."))}
	case len(l.commits) == 0:
		kids = []layout.Node{inset(emptyState("No commits", "Commits show here once the repository has some.", true))}
	}
	first, end, per := l.lines.window(len(l.commits), l.scroll.at)
	if len(kids) == 0 {
		lanes, authors, dates := 1, []layout.Run(nil), []layout.Run(nil)
		for i := first; i < end; i++ {
			lanes = max(lanes, len(l.rows[i].Cells))
			authors = append(authors, layout.Run{Text: l.commits[i].Author})
			dates = append(dates, layout.Run{Text: s.logDate(l.commits[i].When)})
		}
		kids = append(kids, s.listSpacer(first, per))
		for i := first; i < end; i++ {
			kids = append(kids, s.logRow(i, lanes, authors, dates, focused, g, pal))
		}
		kids = append(kids, s.listSpacer(len(l.commits)-end, per))
		if l.more && !l.loading {
			n := strconv.Itoa(l.listed())
			kids = append(kids, inset(linkRow(idLogMore, "Show More", "Only the newest "+n+" commits are listed: list "+strconv.Itoa(logPage)+" more")))
		}
	}
	content := layout.Col{NodeBase: layout.NodeBase{ID: idLogContent, W: layout.Grow(1)}, Children: kids}
	return s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idLogView, W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Child: content}, l.scroll)
}

// logDate is when a commit was made, as the list shows it: how long ago
// in the last week, else the day.
func (s *State) logDate(when time.Time) string {
	d := s.gitLog.now.Sub(when)
	switch {
	case d < time.Minute:
		return "now"
	case d < 7*24*time.Hour:
		return ago(d) + " ago"
	}
	return when.Format(time.DateOnly)
}

// logRow is commit i's row: its graph (lanes wide), its refs as badges
// and subject, then its author and date in columns as wide as the rows'
// in view.
func (s *State) logRow(i, lanes int, authors, dates []layout.Run, focused, g bool, pal *theme.Palette) layout.Node {
	l := &s.gitLog
	c := l.commits[i]
	var leading []layout.Node
	for _, ref := range c.Refs {
		leading = append(leading, kit.Badge{Text: ref.Name, Tone: refTone(ref)}.Layout())
	}
	row := kit.ListRow{
		ID: logRowPrefix + strconv.Itoa(i), Title: c.Summary, Selected: i == l.sel, Active: focused, Plain: true,
		Leading: append([]layout.Node{s.graphCell(l.rows[i], lanes, g, pal)}, leading...),
		Tooltip: c.Hash + "\n" + c.Author + " <" + c.Email + ">\n" + c.When.Format(dayTimeLayout),
		Trailing: []layout.Node{
			layout.Label{NodeBase: layout.NodeBase{W: layout.Auto().AtMost(logAuthorPoints)}, Text: c.Author, Style: subtle, Reserve: authors, Truncate: true},
			layout.Label{Text: s.logDate(c.When), Style: subtle, Reserve: dates},
		},
	}
	return row.Layout()
}

// refTone is a ref's badge: the branch checked out in the accent, other
// branches neutral, remotes as information, tags as a warning's tint.
func refTone(r vcs.Ref) kit.Tone {
	switch {
	case r.Current || r.Kind == vcs.RefHead:
		return kit.ToneAccent
	case r.Kind == vcs.RefRemote:
		return kit.ToneInfo
	case r.Kind == vcs.RefTag:
		return kit.ToneWarning
	}
	return kit.ToneNeutral
}

// graphCell draws a row of the graph lanes wide: in a window, lines and a
// dot in points, so the lines meet the rows above and below; in a
// terminal, box-drawing characters.
func (s *State) graphCell(r vcs.GraphRow, lanes int, g bool, pal *theme.Palette) layout.Node {
	if !g {
		var runs []layout.Run
		text := []rune(r.Text())
		for i, ch := range text {
			lane := min(i/2, len(r.Cells)-1)
			color := r.Cells[lane].Color
			if i%2 == 1 || !r.Cells[lane].Up && !r.Cells[lane].Down {
				color = r.Cells[lane].Across
			}
			if i == 2*r.Node {
				color = r.Color
			}
			runs = append(runs, layout.Run{Text: string(ch), Style: logLaneColor(pal, color)})
		}
		return layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(2*lanes - 1)}, Runs: runs}
	}
	cells := make([]layout.Node, lanes)
	for i := range lanes {
		var c vcs.LaneCell
		if i < len(r.Cells) {
			c = r.Cells[i]
		}
		cells[i] = laneNode(c, i == r.Node, r.Color, pal)
	}
	return layout.Row{NodeBase: layout.NodeBase{H: layout.Grow(1), NoPadding: true}, Children: cells}
}

// laneNode is one lane of a row in a window: its line from the top and to
// the bottom, the line across its middle, and the commit's dot on its
// own lane.
func laneNode(c vcs.LaneCell, node bool, nodeColor int, pal *theme.Palette) layout.Node {
	fill := func(on bool, color int) layout.Box {
		if !on {
			return layout.Box{}
		}
		return layout.Box{Background: logLaneColor(pal, color).Fg}
	}
	bar := func(on bool) layout.Node { // half a lane's line, top or bottom
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{
			layout.NewSpacer(),
			layout.Col{NodeBase: layout.NodeBase{W: layout.Points(logLineThickness), H: layout.Grow(1), Box: fill(on, c.Color)}},
			layout.NewSpacer(),
		}}
	}
	across := func(on bool) layout.Node { // half the line across
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(logNodePoints)}, Children: []layout.Node{
			layout.NewSpacer(),
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(logLineThickness), Box: fill(on, c.Across)}},
			layout.NewSpacer(),
		}}
	}
	var mid layout.Node
	if node {
		dot := fill(true, nodeColor)
		dot.Round = true
		mid = layout.Col{NodeBase: layout.NodeBase{W: layout.Points(logNodePoints), H: layout.Points(logNodePoints), Box: dot}}
	} else {
		// The line's middle: the lane's color where it runs on, else the
		// line across's.
		color, on := c.Color, c.Up || c.Down
		if !on {
			color, on = c.Across, c.Left || c.Right
		}
		mid = layout.Col{NodeBase: layout.NodeBase{W: layout.Points(logLineThickness), H: layout.Points(logNodePoints)}, Children: []layout.Node{
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), Box: fill(c.Up, c.Color)}},
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(logLineThickness), Box: fill(on, color)}},
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), Box: fill(c.Down, c.Color)}},
		}}
	}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Points(logLanePoints), H: layout.Grow(1)}, Children: []layout.Node{
		bar(c.Up),
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(logNodePoints)}, Children: []layout.Node{across(c.Left), mid, across(c.Right)}},
		bar(c.Down),
	}}
}

// logDetails is the selected commit: its subject and message, who made it
// and when, its parents and refs, then its files.
func (s *State) logDetails(focused bool, pal *theme.Palette) layout.Col {
	l := &s.gitLog
	d := &l.detail
	c, ok := s.selectedCommit()
	var kids []layout.Node
	switch {
	case !ok:
		kids = []layout.Node{inset(note("Select a commit to see what it changed."))}
	case d.err != nil:
		kids = []layout.Node{inset(emptyState("Could not read the commit", d.err.Error(), true))}
	default:
		message := d.message
		if message == "" {
			message = c.Summary
		}
		var parents []string
		for _, p := range c.Parents {
			parents = append(parents, (vcs.CommitInfo{Hash: p}).Short())
		}
		facts := c.Short() + " · " + c.Author + " <" + c.Email + "> · " + c.When.Format(dayTimeLayout)
		if len(parents) > 0 {
			facts += " · " + pluralWord(len(parents), "parent", "parents") + " " + strings.Join(parents, ", ")
		}
		kids = append(kids,
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1}, Text: message, Wrap: true, Selectable: true},
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1, PadTop: 1, PadBottom: 1}, Text: facts, Style: subtle, Wrap: true, Selectable: true},
		)
		switch {
		case d.loading:
			kids = append(kids, inset(note("Reading the files…")))
		case len(d.files) == 0:
			kids = append(kids, inset(note("No files changed.")))
		}
		dc := diffColorsOf(pal)
		for i, f := range d.files {
			kids = append(kids, changeFileRow(logFilePrefix+strconv.Itoa(i), f.Change, i == d.sel, focused, dc))
		}
	}
	content := layout.Col{NodeBase: layout.NodeBase{ID: idLogDetailsBody, W: layout.Grow(1)}, Children: kids}
	view := s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idLogDetails, W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Child: content}, d.scroll)
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{view}}
}
