package app

import (
	"context"
	"errors"
	"fmt"
	"math"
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

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// A changes tab lists the files changed in a working tree — the
// workspace's since HEAD, an agent session's worktree since its branch
// began, or a session's files since it began (sessionlist.go) — each opening its diff.
const changesPrefix = "\x00changes:"

// Layout IDs of the changes page.
const (
	idChangesView      = "changes.view"    // the list's scrolled window
	idChangesContent   = "changes.content" // all of the list
	idChangesRefresh   = "changes.refresh"
	changeRowPrefix    = "changes.row:"
	agentChangesPrefix = "agent.changes:" // an Agents row's Review changes
)

// changesKey names a list: its folder and, for an agent session's, the
// session.
func changesKey(dir, session string) string {
	if session == "" {
		return dir
	}
	return dir + "\x00" + session
}

func changesTab(key string) string { return changesPrefix + key }

// againstSep parts a compare list's key: the folder, then the revision
// its working tree is listed against.
const againstSep = "\x00against:"

// compareKey is the key of the list comparing dir's working tree with ref.
func compareKey(dir, ref string) string { return dir + againstSep + ref }

// changesOf is the key of the list a changes tab shows.
func changesOf(tab string) (string, bool) { return strings.CutPrefix(tab, changesPrefix) }

// changeList is one changes tab.
type changeList struct {
	dir string // the folder asked about (its working tree is listed)
	// session is the agent session whose changes these are ("": the
	// workspace's). In a worktree of its own every change is the
	// session's; in a shared one only the files its tools changed are.
	session string
	// against is the revision listed against instead of HEAD ("": the
	// workspace's own changes): a branch compared with the current one.
	against string
	name    string // what against is called ("": as it is written)
	// agent is the session an Agents row opened the list for ("": none),
	// whatever session filters: its diffs review its changes.
	agent string
	repo  string // of set.Top, a linked worktree (vcs.LinkedRepo)
	// branch is the branch it reviews (branchreview.go; nil: none).
	branch *branchReview
	loaded bool // set holds a listing (kept while a refresh runs)
	err    error
	set    vcs.ChangeSet
	rows   []changeRow
	// moreTotal is how many other files changed since the session began
	// (sessionChanges.more; rows has the first of them), and moreOpen that
	// they are listed: until then they are not part of the review.
	moreTotal int
	moreOpen  bool
	work      workState // where a session's changes are (workUnknown: rows are not told apart by session)
	// items are the page's rows a selection moves through, in its order
	// (arrange), and list the selection among them; touched: the user
	// chose it. all is every file but those of the more row, whatever the
	// page is narrowed to.
	items, all []changeItem
	mechanical []changeItem // the files the fold stands for
	noted      []string     // the comments on the review, in its order (comments.go),
	sent       int          // the first of them the ones its session has
	list       flatui.List
	touched    bool
	scroll     glide
	// symbols are the paths each file's change touches, by row path.
	// configSymbols adds values for config files.
	symbols        map[string][]semdiff.Symbol
	configSymbols  map[string][]configChange
	symbolsReading bool // their read is out (a listing meanwhile lets it land)

	// An agent session's review (changereview.go).
	reviews    map[string]*fileReview         // its files' changes, by row path, as last read
	reviewsRev string                         // the revision they were read against (reviewRev)
	stamps     map[string]workspace.FileStamp // the listed files on disk, by row path, when last looked at
	listing    bool                           // a listing is out
	listAgain  bool                           // an agent reported since it began: another follows it
	unasked    bool                           // the last listing was for nobody in particular
	looking    bool                           // a look at the disk is out (lookAtReviews)
	unlisted   int                            // files the session changed that are not listed (sessionList.unlisted)
	readAgain  bool                           // a listing landed while symbolsReading: what was read may be old
	open       bool                           // the files with nothing to judge are listed, not folded into one row
	brief      reviewBrief
	needles    reviewNeedles

	// A review in a later round (reviewround.go).
	round *restore.Round  // the round to begin once it is read (nil: none)
	lead  map[string]bool // the files, by row path, that come first: the round brought them something
	held  bool            // the agent works: rows stay in the order they have,
	rank  map[string]int  // which is this, by row path
	anew  bool            // but the user asked for the page as it is now
}

// changeRow is a changed file and the path its diff opens: relative to
// the workspace inside it, absolute outside (an agent's worktree).
type changeRow struct {
	vcs.Change
	path string
	old  string // the path before it was renamed (Change.From; "": it was not)
	more bool   // not the session's: sessionChanges.more
}

// changeRows pairs each change with its diff's path, given the workspace
// root (absolute, symlinks resolved, as git reports the top).
func changeRows(set vcs.ChangeSet, root string) []changeRow {
	rows := make([]changeRow, len(set.Files))
	name := func(p string) string {
		abs := filepath.Join(set.Top, filepath.FromSlash(p))
		if rel, ok := within(root, abs); ok {
			return rel
		}
		return abs
	}
	for i, c := range set.Files {
		rows[i] = changeRow{Change: c, path: name(c.Path)}
		if c.From != "" {
			rows[i].old = name(c.From)
		}
	}
	return rows
}

// shownChanges is the list the editor shows, or nil.
func (s *State) shownChanges() *changeList {
	return pageOf(s.changes, changesPrefix, s.currentPath())
}

// rootAbs is the workspace root, absolute.
func (s *State) rootAbs() string {
	if abs, err := filepath.Abs(s.root); err == nil {
		return abs
	}
	return s.root
}

// openChanges shows the changes in dir's working tree (session's, when
// given), listing them afresh.
func (s *State) openChanges(dir, session string, fx flatte.Effects[State]) *changeList {
	return s.showChangeList(changeList{dir: s.changesDir(dir), session: session}, fx)
}

// changesDir is dir as a list names it.
func (s *State) changesDir(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if dir == "." || dir == s.root {
		dir = s.rootAbs()
	}
	return dir
}

// showChangeList opens the changes tab of a list like want (its own, if
// open), listing it afresh.
func (s *State) showChangeList(want changeList, fx flatte.Effects[State]) *changeList {
	key := want.key()
	cl, ok := s.changes[key]
	if !ok {
		cl = &want
		s.changes[key] = cl
	}
	cl.anew = true
	s.loadChanges(cl, fx)
	s.openTab(changesTab(key), true, fx)
	return cl
}

// key is cl's key in State.changes (and its tab's).
func (cl *changeList) key() string {
	if cl.branch != nil {
		return cl.dir + reviewSep + cl.branch.id
	}
	if cl.against != "" {
		return compareKey(cl.dir, cl.against)
	}
	return changesKey(cl.dir, cl.session)
}

// openCompare shows how the workspace's working tree differs from ref (a
// branch), in a changes tab of its own; its rows open diffs against ref.
func (s *State) openCompare(ref string, fx flatte.Effects[State]) {
	s.showChangeList(changeList{dir: s.rootAbs(), against: ref}, fx)
}

// loadChanges lists cl's files off the loop, keeping the old listing on
// screen until the new one arrives.
func (s *State) loadChanges(cl *changeList, fx flatte.Effects[State]) { s.listChanges(cl, true, fx) }

// listChanges is loadChanges for the user (asked), or for nobody in
// particular.
func (s *State) listChanges(cl *changeList, asked bool, fx flatte.Effects[State]) {
	if cl.branch != nil {
		s.loadBranchReview(cl, fx)
		return
	}
	root, dir, key, against := s.root, cl.dir, cl.key(), cl.against
	mine := s.sessionList(cl)
	cl.listing, cl.listAgain, cl.unasked = true, false, !asked
	type listing struct {
		set      vcs.ChangeSet
		rows     []changeRow
		work     workState
		more     int
		newest   time.Time // when a changed file was last written
		stamps   map[string]workspace.FileStamp
		unlisted int
		repo     string
	}
	flatte.Latest(fx, "changes.load:"+key,
		func(ctx context.Context) (listing, error) {
			if !asked {
				ctx = vcs.Background(ctx)
			}
			list := vcs.Changes
			if against != "" {
				list = func(ctx context.Context, dir string) (vcs.ChangeSet, error) {
					return vcs.ChangesAgainst(ctx, dir, against)
				}
			}
			set, err := list(ctx, dir)
			if err != nil {
				return listing{}, err
			}
			newest, its := newestChange(set), sessionChanges{set: set}
			if mine != nil && !set.Linked {
				if its, err = mine.changes(ctx, set); err != nil {
					return listing{}, err
				}
				set = its.set
				for _, files := range [][]vcs.Change{set.Files, its.more} { // committed since
					if t := newestChange(vcs.ChangeSet{Top: set.Top, Files: files}); t.After(newest) {
						newest = t
					}
				}
			}
			top, _ := filepath.Abs(root)
			if real, err := filepath.EvalSymlinks(top); err == nil {
				top = real
			}
			rows := changeRows(set, top)
			for _, r := range changeRows(vcs.ChangeSet{Top: set.Top, Files: its.more}, top) {
				r.more = true
				rows = append(rows, r)
			}
			l := listing{set: set, rows: rows, work: its.work, more: its.moreTotal, newest: newest, stamps: stampRows(root, rows), repo: vcs.LinkedRepo(set.Top)}
			if mine != nil {
				l.unlisted = mine.unlisted(set)
			}
			return l, ctx.Err()
		},
		func(s *State, l listing, err error) {
			if s.root != root || s.changes[key] != cl {
				return // the workspace changed, or the tab closed
			}
			cl.err, cl.listing = err, false
			if cl.listAgain {
				defer s.followChangeList(cl, fx)
			}
			if err != nil {
				s.lookAtTrees(fx) // its folder may be gone
				if s.roundRead(cl, fx) {
					return
				}
			}
			if err == nil {
				cl.repo = l.repo
				s.keepPagePlace(cl, func() { // its items are of the rows it had
					was := cl.rows
					cl.set, cl.rows, cl.work, cl.moreTotal, cl.loaded = l.set, l.rows, l.work, l.more, true
					cl.stamps, cl.unlisted = l.stamps, l.unlisted
					s.setRenames(cl.reviewRev(), s.rowRenames(cl.reviewRev(), cl.rows), fx)
					s.carryNames(cl, was)
					s.arrange(cl)
				})
				s.listComments(cl.reviewID())
				if sess := s.briefSession(cl); sess != nil {
					sess.FilesChanged(l.newest)
				}
				s.loadChangeSymbols(cl, fx)
			}
			s.readBriefs()
		})
}

// stampRows are the files of rows as they are on disk now. It runs off the
// loop.
func stampRows(root string, rows []changeRow) map[string]workspace.FileStamp {
	out := make(map[string]workspace.FileStamp, len(rows))
	for _, r := range rows {
		out[r.path] = workspace.StatFile(onDisk(root, r.path))
	}
	return out
}

// realPath resolves p's symlinks, as far as it exists.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	if r, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(r, filepath.Base(p)) // a deleted file
	}
	return p
}

// refreshChanges lists afresh the open lists of the working tree that
// holds dir, where the user changed something.
func (s *State) refreshChanges(dir string, fx flatte.Effects[State]) {
	s.loadGitStatus(fx, dir)
	for _, cl := range s.changesIn(dir) {
		s.loadChanges(cl, fx)
	}
}

// followReport is refreshChanges for the working trees that hold dirs, where
// an agent reported working or git moved: work nobody waits for.
func (s *State) followReport(fx flatte.Effects[State], dirs ...string) {
	s.followGitStatus(dirs, fx)
	listed := map[*changeList]bool{}
	for _, dir := range dirs {
		for _, cl := range s.changesIn(dir) {
			if !listed[cl] {
				listed[cl] = true
				s.followChangeList(cl, fx)
			}
		}
	}
}

// followChangeList lists cl again, once a listing that is out has landed.
func (s *State) followChangeList(cl *changeList, fx flatte.Effects[State]) {
	if cl.listing {
		cl.listAgain = true
		return
	}
	s.listChanges(cl, false, fx)
}

// changesIn are the open lists of the working tree that holds dir.
func (s *State) changesIn(dir string) (lists []*changeList) {
	for _, cl := range s.changes {
		if cl.fixed() { // what its branch does is followBranchReviews' to see
			continue
		}
		top := cl.set.Top
		if top == "" {
			top = cl.dir
		}
		if inTree(dir, top) || inTree(dir, cl.dir) {
			lists = append(lists, cl)
		}
	}
	return lists
}

// relistReviews lists afresh the open reviews, when git's word on some file
// is another now: one may have changed that they do not list.
func (s *State) relistReviews(fx flatte.Effects[State]) {
	for _, cl := range s.changes {
		if cl.isReview() && !cl.fixed() && cl.loaded && !cl.listing {
			s.listChanges(cl, false, fx)
		}
	}
}

// inTree reports whether path is dir or inside it, symlinks resolved.
func inTree(path, dir string) bool {
	if path == "" || dir == "" {
		return false
	}
	for _, p := range []*string{&path, &dir} {
		if real, err := filepath.EvalSymlinks(*p); err == nil {
			*p = real
		}
	}
	return filepath.Clean(path) == filepath.Clean(dir) || pathWithin(dir, path)
}

// dropChanges forgets a list once no pane has its tab.
func (s *State) dropChanges(tab string, fx flatte.Effects[State]) {
	if dir, ok := s.closedPage(changesPrefix, tab); ok {
		s.closePull(s.changes[dir], fx)
		flatte.Cancel(fx, needleJob(dir))
		delete(s.changes, dir)
	}
}

// openChange shows row i's diff, read afresh.
func (s *State) openChange(cl *changeList, i int, fx flatte.Effects[State]) {
	s.openChangeTab(cl, i, true, fx)
}

// openChangeTab is openChange in a tab that stays (keep) or a preview's.
func (s *State) openChangeTab(cl *changeList, i int, keep bool, fx flatte.Effects[State]) {
	if i < 0 || i >= len(cl.rows) {
		return
	}
	cl.selectRow(i)
	cl.touched = true
	cl.brief.at = ""
	rev := cl.reviewRev()
	s.openDiffTab(cl.rows[i].path, rev, true, keep, fx)
	if dv := s.diffs[diffKey(cl.rows[i].path, rev)]; dv != nil && cl.isReview() {
		dv.review = cl.reviewID()
	}
}

// changesClick handles a press on the page: Refresh, or a file.
func (s *State) changesClick(target string, fx flatte.Effects[State]) bool {
	cl := s.shownChanges()
	if cl == nil {
		return false
	}
	if target == idChangesRefresh {
		if cl.branch != nil && cl.branch.asked != nil {
			s.fetchPull(cl, fx)
		} else {
			cl.anew = true
			s.loadChanges(cl, fx)
		}
		s.focus.Select(int(PaneEditor))
		return true
	}
	if target == idChangesCleanup {
		if s.cleanupOffer(cl) {
			s.confirmCleanup(cl, fx)
		}
		return true
	}
	if target == idChangesSend {
		s.focus.Select(int(PaneEditor))
		if s.hasToSend(cl.reviewID()) {
			s.openSend(fx)
		} else if len(cl.noted) > 0 {
			cl.brief.at = ""
			cl.selectComment(cl.noted[0])
			s.revealChange(cl)
		}
		return true
	}
	if row, done := strings.CutSuffix(target, commentDone); done {
		if i, ok := rowOf(row, changeCommentPrefix); ok {
			if s.focus.Select(int(PaneEditor)); i < cl.sent {
				s.removeComment(cl.noted[i])
			}
			return true
		}
	}
	if i, ok := listRowOf(target, changeCommentPrefix); ok {
		if s.focus.Select(int(PaneEditor)); i >= 0 && i < len(cl.noted) {
			cl.brief.at = ""
			cl.selectComment(cl.noted[i])
			s.showComment(cl.noted[i], true, fx)
		}
		return true
	}
	if s.needleClick(cl, target, fx) || s.briefClick(cl, target, fx) {
		return true
	}
	if target == idChangesMechanical {
		cl.brief.at = ""
		cl.toggleMechanical()
		s.focus.Select(int(PaneEditor))
		return true
	}
	if target == idChangesMore {
		cl.brief.at = ""
		s.toggleMore(cl, fx)
		s.focus.Select(int(PaneEditor))
		return true
	}
	if s.changeSymbolMoreClick(cl, target, fx) {
		s.focus.Select(int(PaneEditor))
		return true
	}
	if s.changeSymbolClick(cl, target, fx) {
		s.focus.Select(int(PaneEditor))
		return true
	}
	if n, ok := strings.CutPrefix(target, changeRowPrefix); ok {
		if i, err := strconv.Atoi(n); err == nil {
			s.openChange(cl, i, fx)
		}
		return true
	}
	return false
}

// agentChangesClick opens the changes of the session whose Review changes
// was pressed.
func (s *State) agentChangesClick(target string, fx flatte.Effects[State]) bool {
	id, ok := strings.CutPrefix(target, agentChangesPrefix)
	if !ok {
		return false
	}
	id, top, _ := strings.Cut(id, "\x00")
	s.openSessionChanges(id, top, fx)
	return true
}

// openSessionChanges opens the review of session id's changes in the
// working tree at top.
func (s *State) openSessionChanges(id, top string, fx flatte.Effects[State]) {
	if sess, ok := s.agents.sessions[id]; ok && top != "" {
		page := s.sessionPage(sess, top)
		s.openChanges(page.dir, page.session, fx).agent = id
	}
}

// sessionPage is the list of sess's changes in the working tree at top.
func (s *State) sessionPage(sess *agent.Session, top string) changeList {
	filter := sess.ID
	if !sess.Detailed() {
		filter = "" // all of the folder's
	}
	return changeList{dir: s.changesDir(top), session: filter, agent: sess.ID}
}

// changesKey moves through the list and opens a file (Enter).
func (s *State) changesKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	cl := s.shownChanges()
	if cl == nil {
		return false
	}
	if top := s.removedTop(cl); top != "" {
		return s.removedKey(top, k, fx)
	}
	if s.briefKey(cl, k, fx) {
		return true
	}
	it, ok := cl.selected()
	switch {
	case ok && s.needleKey(cl, it, k, fx):
		return true
	case ok && it.fold && it.more && (k.Key == flatte.KeyEnter || k.Mod == 0 && (k.Key == flatte.KeyRight && !cl.moreOpen || k.Key == flatte.KeyLeft && cl.moreOpen)):
		s.toggleMore(cl, fx)
		return true
	case ok && it.fold && !it.more && (k.Key == flatte.KeyEnter || k.Mod == 0 && (k.Key == flatte.KeyRight && !cl.open || k.Key == flatte.KeyLeft && cl.open)):
		cl.toggleMechanical()
		return true
	case ok && slices.Contains(cl.noted[:cl.sent], it.comment) && k.Mod == 0 && (k.Key == flatte.KeyDelete || k.Key == flatte.KeyBackspace):
		s.removeComment(it.comment)
		return true
	case ok && it.comment != "" && k.Key == flatte.KeyEnter:
		s.showComment(it.comment, true, fx)
		return true
	case k.Key == flatte.KeyEnter:
		if ok {
			s.openChange(cl, it.row, fx)
		}
		return true
	}
	cl.list.SetHeight(max(s.rects[idChangesView].H-1, 1))
	cl.list.Label = func(i int) string {
		if c := s.comment(cl.items[i].comment); c != nil {
			return baseName(c.Path)
		}
		return cl.itemName(cl.items[i])
	}
	if !cl.list.Handle(idChangesView, k) {
		return false
	}
	cl.touched = true
	s.revealChange(cl)
	return true
}

// revealRow is the scroll offset (in lines) that shows row i of n equal
// rows: rows are a line each in a terminal, but taller than a line of the
// font in a window, so a row's lines come from the content's height. In
// whole lines (a terminal) a row's top rounds down and its bottom up.
func revealRow(scroll float64, i, n int, viewH, contentH float64, whole bool) float64 {
	if viewH <= 0 || n <= 0 {
		return scroll
	}
	per := 1.0
	if contentH > float64(n) {
		per = contentH / float64(n)
	}
	return revealSpan(scroll, float64(i)*per, float64(i+1)*per, viewH, whole)
}

// revealSpan is the scroll offset that shows lines top to bottom in a
// view viewH tall, moving as little as it can (its bottom, when it is
// taller than the view). In whole lines the top rounds down and the bottom
// up.
func revealSpan(scroll, top, bottom, viewH float64, whole bool) float64 {
	if whole {
		top, bottom = math.Floor(top), math.Ceil(bottom)
	}
	scroll = min(scroll, top)
	return max(scroll, bottom-viewH)
}

// overChanges reports a target on the list, for the wheel.
func overChanges(target string) bool {
	return target == idChangesView || target == idChangesContent || target == idChangesMechanical || target == idChangesMore || strings.HasPrefix(target, changeRowPrefix) || strings.HasPrefix(target, changeSymbolPrefix) || strings.HasPrefix(target, changeCommentPrefix) || strings.HasPrefix(target, needlePrefix) || strings.HasPrefix(target, idBrief)
}

func (s *State) scrollChanges(cl *changeList, m flatte.MouseEvent) {
	s.glideBy(&cl.scroll, m, idChangesView, idChangesContent)
}

func (s *State) mouseChangesScroll(m flatte.MouseEvent) bool {
	if !isWheel(m.Button) || !overChanges(m.Target) {
		return false
	}
	cl := s.shownChanges()
	if cl == nil {
		return false
	}
	s.scrollChanges(cl, m)
	return true
}

// shortRev is a commit's short name.
func shortRev(rev string) string {
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}

const bySession = " by this session"

// changesSummary is the page's heading: how many files, where, since when.
func changesSummary(cl *changeList) string {
	if cl.set.Unpaired {
		return listSummary(cl) + ", too many to find every rename"
	}
	return listSummary(cl)
}

func listSummary(cl *changeList) string {
	if cl.branch != nil {
		return cl.branchSummary()
	}
	n := cl.own()
	what := strconv.Itoa(n) + " " + pluralWord(n, "file changed", "files changed")
	if n == 0 {
		what = "No changes"
		switch {
		case cl.moreTotal > 0:
			return "No changes by this session's edits"
		case cl.work == workLost:
			what = "No uncommitted changes"
		case cl.unlisted > 0:
			what = "No listed changes"
		}
	}
	if cl.work != workUnknown {
		return what + bySession + cl.work.suffix()
	}
	if cl.against != "" {
		return what + " against " + cl.against
	}
	if cl.set.Base == "HEAD" {
		return what + " since HEAD"
	}
	if cl.set.Branch != "" {
		return what + " on " + cl.set.Branch + " since its branch began (" + shortRev(cl.set.Base) + ")"
	}
	return what + " since " + shortRev(cl.set.Base)
}

// changesPage is the list: a heading with Refresh, then a row per file.
func (s *State) changesPageAt(v paneView, cl *changeList, g bool, p *theme.Palette) layout.Node {
	if top := s.removedTop(cl); top != "" {
		return s.removedPage(v, top, g)
	}
	switch {
	case !cl.loaded && cl.err == nil && cl.branch != nil && cl.branch.asked != nil:
		return note("Fetching " + branchReviewName(cl.branch.id) + "…")
	case !cl.loaded && cl.err == nil:
		return note("Listing changes…")
	case errors.Is(cl.err, vcs.ErrNoRepo):
		return emptyState("Not in a git repository", s.tildePath(cl.dir)+" is not in a git repository, so there is nothing to compare.", false)
	case cl.err != nil && !cl.loaded && cl.branch != nil:
		return s.branchFailed(v, cl)
	case cl.err != nil && !cl.loaded:
		return emptyState("Could not list changes", cl.err.Error(), false)
	}
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	refresh := layout.Button{
		NodeBase: layout.NodeBase{ID: v.id(idChangesRefresh), H: layout.Fixed(1), PadLeft: 1, PadRight: 1, Box: layout.Box{Round: true, Interactive: true}},
		Label:    "Refresh", Style: subtle, Plain: true,
	}
	if g {
		refresh.H = layout.ControlSize()
	}
	summary := layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: changesSummary(cl), Style: subtle, Truncate: true}
	headKids := []layout.Node{summary}
	if cl.work != workUnknown { // whether it is committed stays, whose it is goes first
		short := summary
		short.Text = strings.Replace(summary.Text, bySession, "", 1)
		headKids[0] = layout.Fit{Preferred: summary, Measure: layout.Label{Text: summary.Text}, Fallback: short}
	}
	if left, short := s.reviewHeading(cl); left != "" {
		label := layout.Label{NodeBase: layout.NodeBase{Tooltip: cl.leftTip(left)}, Text: left, Truncate: true}
		if short != "" {
			few := label
			few.Text, few.Tooltip = short, left
			headKids = append(headKids, layout.Fit{Preferred: label, Fallback: few})
		} else {
			headKids = append(headKids, label)
		}
	}
	if send := s.sendButton(v, cl, refresh); send != nil {
		headKids = append(headKids, send)
	}
	if s.cleanupOffer(cl) {
		cleanup := refresh
		cleanup.ID, cleanup.Label, cleanup.Tooltip = v.id(idChangesCleanup), "Clean Up Worktree…", "The session has finished: remove its worktree (its branch stays)"
		headKids = append(headKids, cleanup)
	}
	head := barLines(g, layout.NodeBase{H: h, PadLeft: 2, PadRight: 1, Gap: 1}, headKids[0], leastText(summary.Text, subtle), append(headKids[1:], refresh)...)
	dc := diffColorsOf(p)
	focused := v.focused()
	var rows []layout.Node
	comments := 0
	win := s.reviewWindow(cl)
	for k, it := range cl.items {
		if win.skips(cl, k) {
			if it.comment != "" {
				comments++
			}
			continue
		}
		rows = append(rows, win.gap()...)
		if it.group {
			div := kit.Divider{Title: it.head, First: k == 0}
			if k > 0 && cl.branch != nil {
				div.ID = v.id(idReviewGroup)
			}
			rows = append(rows, div.Layout())
		}
		if it.needle != "" {
			if row := s.needleRow(v, cl, k, k == cl.list.Cursor() && cl.brief.at == "", focused); row != nil {
				rows = append(rows, row)
			}
			if it.note != "" {
				rows = append(rows, needleNote(it.note))
			}
			continue
		}
		if it.comment != "" {
			if c := s.comment(it.comment); c != nil {
				rows = append(rows, s.commentRow(v.id(changeCommentPrefix)+strconv.Itoa(comments), cl, c, k == cl.list.Cursor() && cl.brief.at == "", focused))
			}
			comments++
			continue
		}
		if it.fold && it.more {
			rows = append(rows, s.moreRow(v.id(idChangesMore), cl, k == cl.list.Cursor() && cl.brief.at == "", focused))
			continue
		}
		if it.fold {
			rows = append(rows, s.mechanicalRow(v.id(idChangesMechanical), cl, k == cl.list.Cursor() && cl.brief.at == "", focused))
			continue
		}
		rows = append(rows, changeFileRow(v.id(changeRowPrefix)+strconv.Itoa(it.row), cl.rows[it.row].Change, k == cl.list.Cursor() && cl.brief.at == "", focused, dc, s.reviewState(cl, it.row)...))
		rows = append(rows, s.changeSymbolRowsAt(v, cl, it.row, dc)...)
	}
	rows = append(rows, win.gap()...)
	if len(rows) == 0 {
		rows = append(rows, layout.Label{NodeBase: layout.NodeBase{PadLeft: 1}, Text: cl.nothing(), Style: subtle, Wrap: true})
	}
	if brief := s.briefNode(v, cl, g); brief != nil {
		rows = append([]layout.Node{brief}, rows...)
	}
	foot := s.changesFooter(cl, g, dc)
	if g && foot != nil && s.frameH < 28 { // a low window's list needs its room: it ends the list
		rows, foot = append(rows, foot), nil
	}
	kids := []layout.Node{
		head, hrule(g),
		s.scrolled(layout.Scroll{
			NodeBase: layout.NodeBase{ID: v.id(idChangesView), W: layout.Grow(1), H: layout.Grow(1)},
			Child:    layout.Col{NodeBase: layout.NodeBase{ID: v.id(idChangesContent), W: layout.Grow(1), PanePadding: true}, Children: rows}, // inset like the file tree
		}, cl.scroll),
	}
	if foot != nil {
		kids = append(kids, hrule(g), foot)
	}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: kids}
}

// countWords is a file's line counts as a screen reader says them.
func countWords(r vcs.Change) string {
	var words []string
	if r.Added > 0 {
		words = append(words, strconv.Itoa(r.Added)+pluralWord(r.Added, " line added", " lines added"))
	}
	if r.Deleted > 0 {
		words = append(words, strconv.Itoa(r.Deleted)+pluralWord(r.Deleted, " line removed", " lines removed"))
	}
	return strings.Join(words, ", ") // "": the label's own text
}

// changeFileRow is a changed file's row (kit.ListRow): its status letter
// where a row's icon goes (fixed width: M is wider than A), the path, the
// line counts trailing, after state (how its review stands).
func changeFileRow(id string, r vcs.Change, selected, focused bool, dc diffColors, state ...layout.Node) layout.Node {
	mark := layout.TextStyle{Bold: true, Color: layout.ColorWarning}
	switch r.Status {
	case vcs.Added:
		mark.Fg = dc.addSign.GetForeground()
	case vcs.Deleted:
		mark.Fg = dc.delSign.GetForeground()
	}
	var counts []layout.Run
	switch {
	case r.Added < 0:
		counts = []layout.Run{{Text: "binary", Style: subtle}}
	default:
		if r.Added > 0 {
			counts = append(counts, layout.Run{Text: fmt.Sprintf("+%d", r.Added), Style: layout.TextStyle{Fg: dc.addSign.GetForeground()}})
		}
		if r.Deleted > 0 {
			if len(counts) > 0 {
				counts = append(counts, layout.Run{Text: " "})
			}
			counts = append(counts, layout.Run{Text: fmt.Sprintf("−%d", r.Deleted), Style: layout.TextStyle{Fg: dc.delSign.GetForeground()}})
		}
	}
	row := func(title, tip string) layout.Row {
		row := kit.ListRow{
			ID: id, Title: title, KeepEnd: kit.NameEnd(r.Path), Selected: selected, Active: focused, Tooltip: tip,
			Trailing: append(slices.Clone(state), layout.Label{NodeBase: layout.NodeBase{Access: layout.Access{Label: countWords(r)}}, Runs: counts}),
		}.Layout().(layout.Row)
		row.Children = append([]layout.Node{statusLetter(string(rune(r.Status)), mark)}, row.Children...)
		return row
	}
	if r.From == "" {
		return row(r.Path, "")
	}
	// Both names where they fit, else the one it has now: its letter says
	// that it had another.
	both := renamedPath(r.From, r.Path)
	natural := []layout.Node{&layout.Spacer{NodeBase: layout.NodeBase{W: layout.Fixed(4)}}, layout.Label{Text: both}, layout.Label{Runs: counts}}
	return layout.Fit{Preferred: row(both, ""), Measure: layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Children: append(natural, state...)}, Fallback: row(r.Path, both)}
}
