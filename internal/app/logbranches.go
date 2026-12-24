package app

import (
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/vcs"
)

// The Git Log's branches: a tree beside the graph (the current branch,
// then local, remote, tags and the other working trees), the agent
// sessions under the branch they work on. What is selected in it is what
// the log shows, and nothing else narrows the branches: gitLog.shown holds
// the rows' keys, which the dropdown of a narrow pane sets too. A key is
// the ref (or, ending in "/", every ref under it), so a restored one or a
// folder's goes on meaning the same as branches come and go. Drawn in
// logbranchesview.go.

const (
	idLogFind        = "log.find"
	idLogTree        = "log.tree"
	idLogTreeView    = "log.tree.view"
	idLogTreeContent = "log.tree.content"
	idLogTreeToggle  = "log.tree.toggle"
	idLogScope       = "log.scope" // back to every branch
	idLogOwn         = "log.own"   // without the main branch's commits
	logRefPrefix     = "log.ref:"  // a row, by its key
	logFoldPrefix    = "log.fold:" // its chevron

	refHead        = "HEAD"
	refsLocal      = "refs/heads/"
	refsRemote     = "refs/remotes/"
	refsTags       = "refs/tags/"
	refsWorktrees  = "worktrees/" // the working trees' section
	worktreeKey    = "worktree:"  // and one of them, by its top
	sessionKey     = "session:"   // an agent session: its ID, keySep, the row it is under
	keySep         = "\x00"
	logStepPause   = 120 * time.Millisecond // stepping through branches with the keyboard, before the log is read
	logTreeColumns = 30                     // the tree's width, until dragged
	minLogTreeW    = 18
	maxLogTreeW    = 60
)

// refNode is a row of the refs' tree: a section, a folder of names, a
// branch, a tag or a working tree.
type refNode struct {
	key  string
	name string // its own part of the name
	full string // all of it, which finding goes by
	// at is where a leaf is in its list (which list its key's beginning
	// says); -1 for a section or folder.
	at   int
	kids []*refNode
}

// refTree is a repository's refs as the log's tree lists them, built with
// the listing they come from, off the loop.
type refTree struct {
	sections []*refNode
	keys     map[string]bool // every node's
	// remotes are the remote branches, in the tree's order: the ones no
	// local branch tracks and the others together.
	remotes []vcs.Branch
}

// buildRefTree arranges info's refs: names in folders by "/", each folder
// where its first name comes in the listing's order, the main branch
// first. The current branch is left out: it has the row above them.
func buildRefTree(info vcs.BranchState) *refTree {
	t := &refTree{keys: map[string]bool{}}
	folders := map[string]*refNode{}
	section := func(key, name string) *refNode {
		n := folders[key]
		if n == nil {
			n = &refNode{key: key, name: name, full: name, at: -1}
			folders[key], t.keys[key] = n, true
			t.sections = append(t.sections, n)
		}
		return n
	}
	add := func(root *refNode, name string, at int) {
		parent, key := root, root.key
		parts := strings.Split(name, "/")
		for _, part := range parts[:len(parts)-1] {
			key += part + "/"
			n := folders[key]
			if n == nil {
				n = &refNode{key: key, name: part, full: strings.TrimPrefix(key, root.key), at: -1}
				folders[key], t.keys[key] = n, true
				parent.kids = append(parent.kids, n)
			}
			parent = n
		}
		leaf := &refNode{key: root.key + name, name: parts[len(parts)-1], full: name, at: at}
		t.keys[leaf.key] = true
		if slices.Contains(info.Trunk, leaf.key) {
			parent.kids = slices.Insert(parent.kids, 0, leaf)
			return
		}
		parent.kids = append(parent.kids, leaf)
	}
	for i, b := range info.Local {
		if !b.Current {
			add(section(refsLocal, "Local"), b.Name, i)
		}
	}
	t.remotes = slices.Concat(info.Followed, info.Remote)
	slices.SortStableFunc(t.remotes, func(a, b vcs.Branch) int { return b.When.Compare(a.When) })
	for _, remote := range info.Remotes { // git's order, not the newest branch's
		if slices.ContainsFunc(t.remotes, func(b vcs.Branch) bool { return remoteOf(b.Name, info.Remotes) == remote }) {
			section(refsRemote+remote+"/", remote)
		}
	}
	for i, b := range t.remotes {
		remote := remoteOf(b.Name, info.Remotes)
		if name := strings.TrimPrefix(b.Name, remote+"/"); name != b.Name {
			add(section(refsRemote+remote+"/", remote), name, i)
		}
	}
	for i, tag := range info.Tags {
		add(section(refsTags, "Tags"), tag.Name, i)
	}
	for i, w := range info.Worktrees {
		n := section(refsWorktrees, "Worktrees")
		n.kids = append(n.kids, &refNode{key: worktreeKey + w.Top, name: filepath.Base(w.Top), full: filepath.Base(w.Top), at: i})
		t.keys[worktreeKey+w.Top] = true
	}
	return t
}

// remoteOf is the remote a remote branch is of: the longest of remotes its
// name starts with (a remote's own name can have a slash), else its first
// part (the remote was removed).
func remoteOf(name string, remotes []string) string {
	best := ""
	for _, r := range remotes {
		if strings.HasPrefix(name, r+"/") && len(r) > len(best) {
			best = r
		}
	}
	if best == "" {
		best, _, _ = strings.Cut(name, "/")
	}
	return best
}

// logTree is the tree's own state. open is the user's choice (nil: shown
// where there is room beside the commits and their details).
type logTree struct {
	open  *bool
	shown bool // it was laid out: a narrow pane has the dropdown instead
	keys  bool // it has the pane's keyboard, not the commits
	find  flatui.TextField
	// folds are the rows opened or shut against how they start (shutAtFirst).
	folds          map[string]bool
	cursor, anchor string // rows' keys: the keyboard's, and where a ⇧ range starts
	list           flatui.List
	scroll         glide
	lines          listLines
	memo           *logTreeMemo
	menu           branchMenu
}

// logTreeMemo is the rows made from one listing, find text and set of
// sessions (folding drops it).
type logTreeMemo struct {
	tree     *refTree
	find     string
	sessions string
	head     string
	rows     []logTreeRow
}

type logRowKind uint8

const (
	logRowAll logRowKind = iota
	logRowHead
	logRowGroup // a section or a folder
	logRowRef   // a branch or tag
	logRowWorktree
	logRowSession
)

type logTreeRow struct {
	key     string
	kind    logRowKind
	title   string
	depth   int
	at      int    // see refNode.at
	open    bool   // a group's
	session string // a session's ID
}

// shutAtFirst reports a section that starts folded: what is on a remote or
// tagged is found by typing, or opened when wanted.
func shutAtFirst(key string) bool {
	rest, remote := strings.CutPrefix(key, refsRemote)
	return key == refsTags || remote && strings.Count(rest, "/") == 1
}

func (t *logTree) isOpen(key string) bool { return shutAtFirst(key) == t.folds[key] }

// fold opens or shuts a group.
func (t *logTree) fold(key string, open bool) {
	if t.isOpen(key) == open {
		return
	}
	if t.folds == nil {
		t.folds = map[string]bool{}
	}
	if t.folds[key] {
		delete(t.folds, key)
	} else {
		t.folds[key] = true
	}
	t.memo = nil
}

// sessionsByTree are the live agent sessions by the working tree they work
// in, and a mark that changes when who is where does.
func (s *State) sessionsByTree() (map[string][]string, string) {
	at := map[string][]string{}
	var mark strings.Builder
	for _, sess := range s.shownSessions() {
		if sess.State == agent.Done {
			continue
		}
		for _, p := range sess.Places {
			at[p.Top] = append(at[p.Top], sess.ID)
			mark.WriteString(sess.ID + keySep + p.Top + keySep)
		}
	}
	return at, mark.String()
}

// syncLogTree makes the rows the view reads, when what they come from
// changed (Handle's: it keeps the memo).
func (s *State) syncLogTree() {
	t := &s.gitLog.tree
	if !s.gitLog.open {
		t.shown, t.menu = false, branchMenu{}
		return
	}
	t.memo = s.logTreeRows()
}

// logTreeRows is the memo when it still holds, else the rows made anew.
func (s *State) logTreeRows() *logTreeMemo {
	t, info := &s.gitLog.tree, &s.branches.info
	at, mark := s.sessionsByTree()
	head := info.Branch + keySep + info.Rebasing + keySep + info.Top
	if m := t.memo; m != nil && m.tree == s.branches.tree && m.find == t.find.Value && m.sessions == mark && m.head == head {
		return m
	}
	m := &logTreeMemo{tree: s.branches.tree, find: t.find.Value, sessions: mark, head: head}
	if info.Top == "" {
		return m
	}
	terms := findTerms(t.find.Value)
	add := func(r logTreeRow, tree string) {
		m.rows = append(m.rows, r)
		if len(terms) > 0 || tree == "" {
			return
		}
		for _, id := range at[tree] {
			m.rows = append(m.rows, logTreeRow{key: sessionKey + id + keySep + r.key, kind: logRowSession, session: id, depth: r.depth + 1})
		}
	}
	if len(terms) == 0 {
		add(logTreeRow{kind: logRowAll, title: "All Branches"}, "")
	}
	if title := s.headTitle(); matches(terms, title) {
		add(logTreeRow{key: refHead, kind: logRowHead, title: title}, info.Top)
	}
	if m.tree == nil {
		return m
	}
	var walk func(n *refNode, depth int)
	walk = func(n *refNode, depth int) {
		if n.at < 0 {
			open := t.isOpen(n.key)
			add(logTreeRow{key: n.key, kind: logRowGroup, title: n.name, depth: depth, open: open}, "")
			if open {
				for _, k := range n.kids {
					walk(k, depth+1)
				}
			}
			return
		}
		add(s.leafRow(n, n.name, depth))
	}
	for _, sec := range m.tree.sections {
		if len(terms) == 0 {
			walk(sec, 0)
			continue
		}
		// Found names are listed whole, without their folders.
		found := len(m.rows)
		var look func(n *refNode)
		look = func(n *refNode) {
			if n.at >= 0 && matches(terms, n.full) {
				if len(m.rows) == found {
					add(logTreeRow{key: sec.key, kind: logRowGroup, title: sec.name, open: true}, "")
				}
				add(s.leafRow(n, n.full, 1))
			}
			for _, k := range n.kids {
				look(k)
			}
		}
		look(sec)
	}
	return m
}

// leafRow is a branch's, tag's or working tree's row and the working tree
// whose sessions go under it: a branch's, wherever it is checked out; a
// detached one's go under the tree itself.
func (s *State) leafRow(n *refNode, title string, depth int) (logTreeRow, string) {
	r := logTreeRow{key: n.key, kind: logRowRef, title: title, depth: depth, at: n.at}
	switch {
	case strings.HasPrefix(n.key, refsLocal):
		return r, s.branches.info.Local[n.at].Worktree
	case strings.HasPrefix(n.key, worktreeKey):
		r.kind = logRowWorktree
		if w := s.branches.info.Worktrees[n.at]; w.Branch == "" {
			return r, w.Top
		}
	}
	return r, ""
}

// headTitle is what is checked out here, as its row says it.
func (s *State) headTitle() string {
	info := &s.branches.info
	switch {
	case info.Rebasing != "":
		return "Rebasing " + info.Rebasing
	case info.Detached:
		return "Detached at " + info.Head
	}
	return info.Branch
}

func findTerms(text string) []nameMatcher {
	var terms []nameMatcher
	for _, word := range strings.Fields(text) {
		terms = append(terms, newNameMatcher(word))
	}
	return terms
}

// matches reports a name with every one of terms in it.
func matches(terms []nameMatcher, name string) bool {
	for _, m := range terms {
		if _, _, ok := m.find(name); !ok {
			return false
		}
	}
	return true
}

// logChoice is the branch a row's key is, for its actions: the current
// one's for HEAD, the one it is under for a session, the one checked out
// there for a working tree.
func (s *State) logChoice(key string) (branchChoice, bool) {
	info := &s.branches.info
	if rest, ok := strings.CutPrefix(key, sessionKey); ok {
		_, key, _ = strings.Cut(rest, keySep)
	}
	if top, ok := strings.CutPrefix(key, worktreeKey); ok {
		i := slices.IndexFunc(info.Worktrees, func(w vcs.Worktree) bool { return w.Top == top })
		if i < 0 || info.Worktrees[i].Branch == "" {
			return branchChoice{}, false
		}
		key = refsLocal + info.Worktrees[i].Branch
	}
	name, local := strings.CutPrefix(key, refsLocal)
	if key == refHead {
		name, local = info.Branch, !info.Detached
	}
	if local {
		if i := slices.IndexFunc(info.Local, func(b vcs.Branch) bool { return b.Name == name }); i >= 0 {
			return branchChoice{branch: info.Local[i]}, true
		}
		return branchChoice{}, false
	}
	if name, remote := strings.CutPrefix(key, refsRemote); remote && s.branches.tree != nil {
		if i := slices.IndexFunc(s.branches.tree.remotes, func(b vcs.Branch) bool { return b.Name == name }); i >= 0 {
			return branchChoice{branch: s.branches.tree.remotes[i], remote: true}, true
		}
	}
	return branchChoice{}, false
}

// --- What the log shows ---

// keyRefs is what a row's key stands for, as the log's filter takes it.
func (s *State) keyRefs(key string) []string {
	info := &s.branches.info
	if rest, ok := strings.CutPrefix(key, sessionKey); ok {
		_, parent, _ := strings.Cut(rest, keySep)
		return s.keyRefs(parent)
	}
	if key == refsWorktrees || strings.HasPrefix(key, worktreeKey) {
		var refs []string
		for _, w := range info.Worktrees {
			switch {
			case key != refsWorktrees && key != worktreeKey+w.Top:
			case w.Branch != "":
				refs = append(refs, refsLocal+w.Branch)
			case w.Commit != "":
				refs = append(refs, w.Commit)
			}
		}
		return refs
	}
	return []string{key}
}

// shownRefs is where the log shown starts (none: everywhere).
func (s *State) shownRefs() []string {
	var refs []string
	for _, key := range s.gitLog.shown {
		for _, ref := range s.keyRefs(key) {
			if !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

// trunkBesides is the main branch's refs that a log of refs can leave out:
// not those it is a log of (a log of main itself leaves out only the
// remote's, so it is what is not pushed).
func (s *State) trunkBesides(refs []string) []string {
	info := &s.branches.info
	return slices.DeleteFunc(slices.Clone(info.Trunk), func(ref string) bool {
		return slices.Contains(refs, ref) || slices.Contains(refs, refHead) && !info.Detached && ref == refsLocal+info.Branch
	})
}

// ownTrunk is the main branch as the "Not in main" control names it, for
// what the log shows (the current branch when that is everything); ""
// when there is none to leave out.
func (s *State) ownTrunk() string {
	refs := s.shownRefs()
	if len(refs) == 0 {
		refs = []string{refHead}
	}
	if without := s.trunkBesides(refs); len(without) > 0 && s.branches.info.Commit != "" {
		return shortRef(without[0])
	}
	return ""
}

// shortRef is a ref without where its kind is kept.
func shortRef(ref string) string {
	for _, prefix := range []string{refsLocal, refsRemote, refsTags} {
		if name, ok := strings.CutPrefix(ref, prefix); ok {
			return name
		}
	}
	return ref
}

// scopeName is what the log shows, in a few words ("" everything).
func (s *State) scopeName() string {
	l := &s.gitLog
	switch len(l.shown) {
	case 0:
		return ""
	case 1:
		return s.keyName(l.shown[0])
	}
	return strconv.Itoa(len(l.shown)) + " selected"
}

// keyName is a row's key as text.
func (s *State) keyName(key string) string {
	if rest, ok := strings.CutPrefix(key, sessionKey); ok {
		_, key, _ = strings.Cut(rest, keySep)
	}
	if top, ok := strings.CutPrefix(key, worktreeKey); ok {
		return filepath.Base(top)
	}
	switch key {
	case refHead:
		return s.headTitle()
	case refsLocal:
		return "Local"
	case refsTags:
		return "Tags"
	case refsWorktrees:
		return "Worktrees"
	}
	name := shortRef(key)
	if strings.HasPrefix(key, refsRemote) && strings.Count(name, "/") == 1 {
		return strings.TrimSuffix(name, "/")
	}
	return name
}

// showRefs makes the log show the rows keys together (none: everything),
// from its newest commit. Stepping with the keyboard (soon) reads the log
// once the steps pause.
func (s *State) showRefs(keys []string, soon bool, fx flatte.Effects[State]) {
	l := &s.gitLog
	if slices.Contains(keys, "") {
		keys = nil
	}
	l.shown = keys
	if len(keys) == 0 {
		l.own = false
	}
	s.syncLogBranches()
	if s.logAsksSame() {
		l.wait.stop()
		return
	}
	l.restart = true
	if soon {
		l.wait.start(fx, "log.filter", logStepPause, "", func(s *State) { s.readGitLog(fx) })
		return
	}
	s.readGitLog(fx)
}

// logAsksSame reports that the log listed (or being read) is of the refs
// now wanted.
func (s *State) logAsksSame() bool {
	f, was := s.logFilter(), s.gitLog.asked
	return s.gitLog.top == s.project() && slices.Equal(f.Refs, was.Refs) && slices.Equal(f.Without, was.Without)
}

// toggleOwn leaves out the main branch's commits, or lists them again; a
// log of everything narrows to the current branch.
func (s *State) toggleOwn(fx flatte.Effects[State]) {
	l := &s.gitLog
	if l.own = !l.own; l.own && len(l.shown) == 0 {
		l.shown = []string{refHead}
		l.tree.cursor = refHead
	}
	s.showRefs(l.shown, false, fx)
}

// showOwnCommits opens the log on what the branch key has that the main
// one does not.
func (s *State) showOwnCommits(key string, fx flatte.Effects[State]) {
	l := &s.gitLog
	l.shown, l.own, l.restart = []string{key}, true, true
	l.tree.cursor = key
	s.normalizeShown()
	if s.ownTrunk() == "" {
		s.notice = "No main branch to compare " + s.keyName(key) + " with"
		l.own = false
	}
	s.openGitLog(fx)
}

// normalizeShown keeps the shown keys to what there is: a branch checked
// out is the current one's row, one that is gone is dropped (or followed
// to its new name), a session that ended leaves the branch it was on.
func (s *State) normalizeShown() {
	l, info, tree := &s.gitLog, &s.branches.info, s.branches.tree
	if tree == nil {
		return // not read yet: nothing is known to be gone
	}
	live := map[string]bool{}
	if slices.ContainsFunc(l.shown, func(k string) bool { return strings.HasPrefix(k, sessionKey) }) {
		for _, r := range s.logTreeRows().rows {
			live[r.key] = r.kind == logRowSession
		}
	}
	var keys []string
	for _, key := range l.shown {
		if rest, ok := strings.CutPrefix(key, sessionKey); ok && !live[key] {
			_, key, _ = strings.Cut(rest, keySep)
		}
		if l.renamed[0] != "" && key == refsLocal+l.renamed[0] && !tree.keys[key] {
			key = refsLocal + l.renamed[1]
		}
		if !info.Detached && key == refsLocal+info.Branch {
			key = refHead
		}
		if (key == refHead || live[key] || tree.keys[key]) && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	l.shown, l.renamed = keys, [2]string{}
	if len(keys) == 0 {
		l.own = false
	}
}

// followRefs brings the open log up to date with a new listing of the
// refs: what it shows may be gone or be named otherwise, and with moved
// (they changed outside Penne) its commits too.
func (s *State) followRefs(moved bool, fx flatte.Effects[State]) {
	if !s.gitLog.open {
		return
	}
	s.normalizeShown()
	s.syncLogBranches()
	switch {
	case !s.logAsksSame():
		s.readGitLog(fx)
	case moved:
		s.reloadGitLog(fx)
	}
}

// --- Keys and pointer ---

// logTreeIndex is where the row key is (-1: not listed now).
func logTreeIndex(rows []logTreeRow, key string) int {
	return slices.IndexFunc(rows, func(r logTreeRow) bool { return r.key == key })
}

// revealLogRef scrolls the tree to row i.
func (s *State) revealLogRef(i int) {
	t := &s.gitLog.tree
	t.scroll.at = t.lines.reveal(t.scroll.at, i, s.line <= 0)
}

// focusLogTree gives the tree the pane's keyboard, on the row shown.
func (s *State) focusLogTree() {
	l := &s.gitLog
	l.tree.keys, l.field = true, ""
	rows := s.logTreeRows().rows
	i := logTreeIndex(rows, l.tree.cursor)
	if i < 0 || !slices.Contains(l.shown, l.tree.cursor) && len(l.shown) > 0 {
		i = max(slices.IndexFunc(rows, func(r logTreeRow) bool { return slices.Contains(l.shown, r.key) }), 0)
	}
	if i < len(rows) {
		l.tree.cursor = rows[i].key
		s.revealLogRef(i)
	}
}

// pickLogRef moves the tree's keyboard to rows[i] and shows it: alone, in
// a range from the anchor (extend), or added to or taken from the others
// (toggle).
func (s *State) pickLogRef(rows []logTreeRow, i int, extend, toggle, soon bool, fx flatte.Effects[State]) {
	l := &s.gitLog
	if i < 0 || i >= len(rows) {
		return
	}
	key := rows[i].key
	l.tree.cursor = key
	s.revealLogRef(i)
	from := logTreeIndex(rows, l.tree.anchor)
	switch {
	case extend && from >= 0:
		var keys []string
		for _, r := range rows[min(from, i) : max(from, i)+1] {
			if r.kind == logRowHead || r.kind == logRowRef || r.kind == logRowWorktree { // a group would add all it holds
				keys = append(keys, r.key)
			}
		}
		if len(keys) > 0 {
			s.showRefs(keys, soon, fx)
		}
		return
	case toggle && key != "":
		l.tree.anchor = key
		keys := slices.Clone(l.shown)
		if at := slices.Index(keys, key); at >= 0 {
			keys = slices.Delete(keys, at, at+1)
		} else {
			keys = append(keys, key)
		}
		s.showRefs(keys, soon, fx)
		return
	}
	l.tree.anchor = key
	s.showRefs([]string{key}, soon, fx)
}

// logTreeKey handles a key while the tree has the pane's keyboard: arrows
// move and show (⇧ a range), ← and → fold (→ on a branch goes to its
// commits), Enter opens the row's actions or its session, typing finds a
// branch, and Escape goes back to every branch, then to the commits.
func (s *State) logTreeKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	l, t := &s.gitLog, &s.gitLog.tree
	memo := s.logTreeRows()
	rows := memo.rows
	i := logTreeIndex(rows, t.cursor)
	row := logTreeRow{}
	if i >= 0 {
		row = rows[i]
	}
	group := i >= 0 && row.kind == logRowGroup && len(findTerms(t.find.Value)) == 0
	switch {
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		switch {
		case t.find.Value != "":
			s.clearLogFind()
		case len(l.shown) > 0:
			t.cursor = ""
			s.revealLogRef(0)
			s.showRefs(nil, false, fx)
		default:
			t.keys = false
		}
	case k.Key == flatte.KeyEnter && k.Mod == 0 && i >= 0:
		s.openLogRef(row, fx)
	case k.Key == flatte.KeyRight && k.Mod == 0:
		switch {
		case group && !row.open:
			t.fold(row.key, true)
		case group:
			s.pickLogRef(rows, i+1, false, false, true, fx)
		default:
			t.keys = false
		}
	case k.Key == flatte.KeyLeft && k.Mod == 0:
		if group && row.open {
			t.fold(row.key, false)
			break
		}
		for j := i - 1; j >= 0; j-- {
			if rows[j].depth < row.depth {
				s.pickLogRef(rows, j, false, false, true, fx)
				break
			}
		}
	case printableTreeQuery(k), primary(k) && k.Rune == 'f' && !k.Mod.Contains(flatte.ModShift):
		l.field = idLogFind
		if printableTreeQuery(k) && k.Rune != '/' {
			return s.inputEvent(k, fx)
		}
	default:
		if s.shortcut(k, fx) {
			return true
		}
		extend := k.Mod == flatte.ModShift
		if extend {
			k.Mod = 0
		}
		t.list.SetCount(len(rows))
		t.list.Select(max(i, 0))
		t.list.SetHeight(t.lines.page())
		if !t.list.Handle(idLogTreeView, k) {
			return false
		}
		s.pickLogRef(rows, t.list.Cursor(), extend, false, true, fx)
	}
	return true
}

// openLogRef is Enter on a row: a group folds, a session's terminal shows,
// a branch's actions open beside it.
func (s *State) openLogRef(row logTreeRow, fx flatte.Effects[State]) {
	switch row.kind {
	case logRowAll:
		s.gitLog.tree.keys = false
	case logRowGroup:
		s.gitLog.tree.fold(row.key, !row.open)
	case logRowSession:
		s.openLogSession(row.session, fx)
	default:
		s.gitLog.tree.menu.show(logRefPrefix+row.key, s.logRefItems(row.key))
	}
}

func (s *State) openLogSession(id string, fx flatte.Effects[State]) {
	if sess := s.agents.sessions[id]; sess != nil {
		s.selectAgent(id) // Files follows it, as from the Agents pane
		s.showSession(sess, fx)
	}
}

// logFindKey handles a key in the tree's find field: Enter and ↓ go to the
// first branch found, Escape clears it.
func (s *State) logFindKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	l := &s.gitLog
	switch {
	case k.Key == flatte.KeyEscape:
		s.clearLogFind()
		s.focusLogTree()
	case (k.Key == flatte.KeyEnter || k.Key == flatte.KeyDown) && k.Mod == 0:
		l.field, l.tree.keys = "", true
		if l.tree.find.Value == "" {
			s.focusLogTree()
			break
		}
		rows := s.logTreeRows().rows
		s.pickLogRef(rows, slices.IndexFunc(rows, func(r logTreeRow) bool { return r.kind != logRowGroup }), false, false, false, fx)
	case k.Key == flatte.KeyTab:
		l.field = ""
		s.focusLogTree()
	default:
		return s.inputEvent(k, fx)
	}
	return true
}

func (s *State) clearLogFind() {
	t := &s.gitLog.tree
	s.cancelFieldPaste(&t.find)
	t.find = flatui.TextField{}
	t.scroll = glide{}
	if i := logTreeIndex(s.logTreeRows().rows, t.cursor); i >= 0 {
		s.revealLogRef(i)
	}
}

// logTreeClick handles a press in the tree or on what says and clears
// what the log shows.
func (s *State) logTreeClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	l, t := &s.gitLog, &s.gitLog.tree
	left := m.Button == flatte.MouseLeft
	key, onRow := strings.CutPrefix(m.Target, logRefPrefix)
	fold, onFold := strings.CutPrefix(m.Target, logFoldPrefix)
	switch {
	case m.Target == idLogFind:
		s.focus.Select(int(PaneGitLog))
		l.field = idLogFind
		s.inputEvent(m, fx)
		return true
	case m.Target == idLogScope || m.Target == idLogOwn || m.Target == idLogTreeToggle:
		if !left {
			return true
		}
		switch m.Target {
		case idLogScope:
			t.cursor = ""
			s.showRefs(nil, false, fx)
		case idLogOwn:
			s.toggleOwn(fx)
		default:
			t.open = new(!t.shown)
			t.keys = false
			if t.shown && l.field == idLogFind {
				l.field = ""
			}
			s.writeState(fx)
		}
	case onFold:
		if left {
			t.fold(fold, !t.isOpen(fold))
		}
	case onRow:
		t.keys, l.field = true, ""
		if !left {
			break // its menu is about the row; what the log shows stays
		}
		rows := s.logTreeRows().rows
		i := logTreeIndex(rows, key)
		if i < 0 {
			break
		}
		if m.Clicks == 2 && rows[i].kind == logRowGroup && t.find.Value == "" {
			t.fold(key, !rows[i].open)
			break
		}
		toggle := m.Mod.Contains(flatte.ModSuper) || m.Mod.Contains(flatte.ModCtrl)
		extend := m.Mod.Contains(flatte.ModShift)
		s.pickLogRef(rows, i, extend, toggle, false, fx)
		if rows[i].kind == logRowSession && !toggle && !extend {
			s.focus.Select(int(PaneGitLog))
			s.openLogSession(rows[i].session, fx) // the keyboard goes to its terminal
			return true
		}
	case m.Target == idLogTree || m.Target == idLogTreeView || m.Target == idLogTreeContent:
		t.keys, l.field = true, ""
	default:
		return false
	}
	s.focus.Select(int(PaneGitLog))
	return true
}

// logRefItems is what a row offers: a branch what the branch popover does,
// a tag what its commit does, a working tree to be opened.
func (s *State) logRefItems(key string) []branchMenuItem {
	if top, ok := strings.CutPrefix(key, worktreeKey); ok {
		i := slices.IndexFunc(s.branches.info.Worktrees, func(w vcs.Worktree) bool { return w.Top == top })
		return []branchMenuItem{{kind: actWorktreeOpen, arg: top, label: "Open Worktree", disabled: i < 0 || s.branches.info.Worktrees[i].Gone}}
	}
	if name, ok := strings.CutPrefix(key, refsTags); ok {
		i := slices.IndexFunc(s.branches.info.Tags, func(t vcs.Tag) bool { return t.Name == name })
		if i < 0 {
			return nil
		}
		hash, busy := s.branches.info.Tags[i].Commit, !s.branchAvailable()
		return []branchMenuItem{
			{kind: actLogCheckout, arg: hash, label: "Checkout Revision", disabled: busy},
			{kind: actLogBranch, arg: hash, label: "New Branch from Here…", disabled: busy},
			{kind: actLogCompare, arg: hash, label: "Compare with Local", sepBefore: true},
		}
	}
	choice, ok := s.logChoice(key)
	if !ok {
		return nil
	}
	return s.branchActions(choice)
}

// logRefMenu is a row's context menu.
func (s *State) logRefMenu(key string) []flatte.MenuItem {
	if rest, ok := strings.CutPrefix(key, sessionKey); ok {
		id, _, _ := strings.Cut(rest, keySep)
		return s.agentMenu(id)
	}
	return contextItems(s.logRefItems(key))
}

// --- A row's actions, from the keyboard ---

const (
	idLogMenu     = "log.menu"
	logMenuPrefix = "log.menu.act:"
)

// branchMenu is the actions open beside a tree's row (anchor "": none).
type branchMenu struct {
	anchor string
	items  []branchMenuItem
	cursor int
}

func (m *branchMenu) show(anchor string, items []branchMenuItem) {
	if len(items) > 0 {
		*m = branchMenu{anchor: anchor, items: items, cursor: stepBranchItem(items, 0, 0)}
	}
}

func (s *State) logMenuKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	m := &s.gitLog.tree.menu
	switch k.Key {
	case flatte.KeyUp:
		m.cursor = stepBranchItem(m.items, m.cursor, -1)
	case flatte.KeyDown:
		m.cursor = stepBranchItem(m.items, m.cursor, 1)
	case flatte.KeyEnter:
		s.runLogMenu(m.cursor, fx)
	case flatte.KeyLeft, flatte.KeyEscape:
		*m = branchMenu{}
	}
}

func (s *State) logMenuMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	if m.Action != flatte.MousePress || isWheel(m.Button) || m.Target == idLogMenu {
		return
	}
	if i, ok := rowOf(m.Target, logMenuPrefix); ok {
		s.runLogMenu(i, fx)
		return
	}
	s.gitLog.tree.menu = branchMenu{}
}

// runLogMenu runs the open actions' item i (a disabled one does nothing)
// and closes them.
func (s *State) runLogMenu(i int, fx flatte.Effects[State]) {
	m := s.gitLog.tree.menu
	if i < 0 || i >= len(m.items) || m.items[i].disabled {
		return
	}
	s.gitLog.tree.menu = branchMenu{}
	s.act(m.items[i].kind+actSep+m.items[i].arg, fx)
}

// --- Kept between launches ---

// logOut is the branches as saved: nil as they start. A session is kept as
// the branch it is on: it is another one next time.
func (s *State) logOut() *restore.Log {
	l, t := &s.gitLog, &s.gitLog.tree
	out := restore.Log{Tree: t.open, Folds: slices.Sorted(maps.Keys(t.folds)), Find: t.find.Value, Own: l.own}
	for _, key := range l.shown {
		if rest, ok := strings.CutPrefix(key, sessionKey); ok {
			_, key, _ = strings.Cut(rest, keySep)
		}
		if !slices.Contains(out.Shown, key) {
			out.Shown = append(out.Shown, key)
		}
	}
	if out.Tree == nil && len(out.Folds) == 0 && out.Find == "" && len(out.Shown) == 0 {
		return nil
	}
	return &out
}

// logIn puts saved branches back; what is gone since is dropped once the
// branches are listed (normalizeShown).
func (s *State) logIn(saved *restore.Log) {
	l, t := &s.gitLog, &s.gitLog.tree
	l.shown, l.own = nil, false
	*t = logTree{}
	if saved == nil {
		return
	}
	t.open = saved.Tree
	for _, key := range saved.Folds {
		if t.folds == nil {
			t.folds = map[string]bool{}
		}
		t.folds[key] = true
	}
	t.find.InsertText(saved.Find)
	l.shown = slices.DeleteFunc(slices.Clone(saved.Shown), func(key string) bool { return key == "" })
	l.own = saved.Own && len(l.shown) > 0
	if len(l.shown) > 0 {
		t.cursor = l.shown[0]
	}
}
