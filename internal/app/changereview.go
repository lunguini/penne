package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/testfile"
	"github.com/lunguini/penne/internal/workspace"
)

// An agent session's list of changes is a review: what needs judgement
// first, then tests, then one row for the files where every change is
// proven mechanical (semdiff.Proof), and how much of it is not accepted
// yet. It counts what the review diff counts: the same base (baseReader of
// reviewRev), the same comparison and the same marks (hunkKey).

const (
	idChangesMechanical = "changes.mechanical" // the row of files with nothing to judge
	idChangesMore       = "changes.more"       // the row of files not changed by the session's tools
)

// fileReview is what a session's list knows of one file's changes.
type fileReview struct {
	row    changeRow       // as it was listed when read
	keys   []string        // each change's mark (hunkKey), in order
	proofs []semdiff.Proof // why each needs no judgement (nil: they all need it)
	parsed bool            // proofs were looked for
	other  bool            // more than lines differ: line endings, permissions
	failed bool            // it cannot be read: there is nothing to accept
	unsure string          // why its changes may not all be the session's (diffView.unsure)
	text   *needleText     // both sides, to find what to look at in (reviewneedles.go; nil: they are not looked at)
	sum    [32]byte        // both sides' text and language (zero: do not reuse)

	// What was compared: the file on disk as it was at stamp, or the open
	// buffer from's unsaved text at ver, over a text on disk whose changes
	// are under (underKeys).
	stamp workspace.FileStamp
	from  *openFile
	ver   uint64
	under []string
}

// behind reports a review that is not of what row i's file has now, on
// disk (as last looked at) or in its open buffer: it is being read again.
func (s *State) behind(cl *changeList, i int, r *fileReview) bool {
	if cl.fixed() {
		return false // commits do not change
	}
	path := cl.rows[i].path
	if now, ok := cl.stamps[path]; ok && now != r.stamp {
		return true
	}
	f := s.files[path]
	unsaved := f != nil && f.ready() && f.doc.Dirty()
	return (unsaved || r.from != nil) && (f == nil || f != r.from || f.doc.Version() != r.ver)
}

// unseenUnder reports a file with unsaved text whose text on disk has a
// change (of under) that session's review has not accepted, and does not
// show either.
func (s *State) unseenUnder(session, path string, under []string) bool {
	f := s.files[path]
	if f == nil || !f.ready() || !f.doc.Dirty() {
		return false
	}
	acc := s.agents.accepted[acceptedKey(session, path)]
	return slices.ContainsFunc(under, func(key string) bool { return !acc[key] })
}

// lookAtReviews looks again, off the loop, at what the open reviews were
// read from: whoever wrote a listed file, the review does not go on saying
// of the old text that it is reviewed.
func (s *State) lookAtReviews(fx flatte.Effects[State]) {
	root := s.root
	for key, cl := range s.changes {
		if !cl.isReview() || cl.fixed() || !cl.loaded || cl.listing || cl.looking {
			continue
		}
		cl.looking = true
		rows := slices.DeleteFunc(slices.Clone(cl.rows), func(r changeRow) bool { return r.more && !cl.moreOpen })
		flatte.Go(fx, "changes.look:"+key,
			func(context.Context) (map[string]workspace.FileStamp, error) { return stampRows(root, rows), nil },
			func(s *State, now map[string]workspace.FileStamp, _ error) {
				cl.looking = false
				if s.root != root || s.changes[key] != cl || cl.listing {
					return
				}
				moved := false
				for path, stamp := range now {
					if was, ok := cl.stamps[path]; ok && was != stamp {
						cl.stamps[path], moved = stamp, true
					}
				}
				if moved || cl.err != nil {
					s.loadChanges(cl, fx)
					return
				}
				only := map[string]bool{}
				for i, r := range cl.rows {
					if review := cl.reviewOf(i); review != nil && s.behind(cl, i, review) {
						only[r.path] = true
					}
				}
				if len(only) > 0 {
					s.loadChangeSymbolsOf(cl, only, fx)
				}
			})
	}
}

func textSum(lang string, sides ...[]string) (sum [32]byte) {
	h := sha256.New()
	for _, part := range append([][]string{{lang}}, sides...) {
		h.Write([]byte(strconv.Itoa(len(part)) + "\n"))
		for _, line := range part {
			h.Write([]byte(line))
			h.Write([]byte{'\n'})
		}
	}
	h.Sum(sum[:0])
	return sum
}

// proofsOf are the proofs of a comparison's n changes (nil when it does not
// speak of the same ones).
func proofsOf(result semdiff.Result, n int) []semdiff.Proof {
	if !result.OK || len(result.Changes) != n {
		return nil
	}
	out := make([]semdiff.Proof, n)
	for i, c := range result.Changes {
		out[i] = c.Proof
	}
	return out
}

func (r *fileReview) proven(i int) bool {
	return i < len(r.proofs) && r.proofs[i] != semdiff.Unproven
}

// renamed reports a file whose name is all that changed.
func (r *fileReview) renamed() bool {
	return r.row.Same && !r.row.Mode && len(r.keys) == 0 && !r.failed
}

// mechanical reports a file with nothing to judge.
func (r *fileReview) mechanical() bool {
	if r.renamed() {
		return true
	}
	if r.failed || r.other || len(r.keys) == 0 || slices.ContainsFunc(r.under, func(key string) bool { return !slices.Contains(r.keys, key) }) {
		return false
	}
	for i := range r.keys {
		if !r.proven(i) {
			return false
		}
	}
	return true
}

// uncompared reports a file whose difference no diff of lines shows, so
// that accepting its changes is not all there is to review.
func (r *fileReview) uncompared() bool {
	return r.failed || !r.renamed() && len(r.keys) == 0 && (r.other || r.row.Added+r.row.Deleted == 0)
}

// reviewOf is what is known of row i's changes (nil: not read yet, or not a
// review). A file listed otherwise since proves nothing until it is read
// again.
func (cl *changeList) reviewOf(i int) *fileReview {
	if !cl.isReview() || cl.reviewsRev != cl.reviewRev() {
		return nil
	}
	r := cl.reviews[cl.rows[i].path]
	if r != nil && r.row != cl.rows[i] && r.proofs != nil {
		was := *r
		was.proofs = nil
		return &was
	}
	return r
}

// changeItem is a row of the page a selection stops at: a file, or (fold)
// the files with nothing to judge, or (more too) those the session's tools
// did not change.
type changeItem struct {
	row     int    // into changeList.rows
	path    string // that row's path, which it keeps when the list is another
	fold    bool
	more    bool
	group   bool   // it begins a group, after a divider
	comment string // it is this comment, not a file
	head    string // the group's title
	needle  string // it is this finding, or a fold among them (reviewneedles.go)
	title   string // that fold's
	note    string // a line under it that is no item (needleNote)
}

// arrange puts cl's rows in the page's order. A selection the user made
// stays on its file, or on the fold that took it in.
func (cl *changeList) arrange() {
	at, had := cl.selected()
	path := "" // stays "" on a fold and a comment
	if had && at.isFile() {
		path = at.path
	}
	var lead, judge, prose, tests, mechanical, more []changeItem
	grouped := cl.isReview() && cl.reviews != nil && cl.reviewsRev == cl.reviewRev()
	for i, r := range cl.rows {
		it := changeItem{row: i, path: r.path}
		switch review := cl.reviewOf(i); {
		case r.more:
			it.more = true
			more = append(more, it)
		case grouped && review != nil && review.mechanical():
			mechanical = append(mechanical, it)
		case grouped && testfile.IsTestFile(r.Path):
			tests = append(tests, it)
		case grouped && isProse(r.Path):
			prose = append(prose, it)
		default:
			judge = append(judge, it)
		}
	}
	if cl.held { // each where it was, and what came since after it
		for _, group := range [][]changeItem{judge, prose, tests, mechanical, more} {
			slices.SortStableFunc(group, func(a, b changeItem) int { return cmp.Compare(cl.rankOf(a.path), cl.rankOf(b.path)) })
		}
	}
	for _, group := range []*[]changeItem{&judge, &prose, &tests, &mechanical} {
		var rest []changeItem
		for _, it := range *group {
			if cl.lead[it.path] {
				lead = append(lead, it)
			} else {
				rest = append(rest, it)
			}
		}
		*group = rest
	}
	if cl.held {
		slices.SortStableFunc(lead, func(a, b changeItem) int { return cmp.Compare(cl.rankOf(a.path), cl.rankOf(b.path)) })
	}
	cl.all = slices.Concat(lead, judge, prose, tests, mechanical)
	cl.rank = make(map[string]int, len(cl.rows))
	for i, it := range slices.Concat(cl.all, more) {
		cl.rank[it.path] = i
	}
	hidden := func(it changeItem) bool { return !cl.shows(it.row) }
	judge, prose = slices.DeleteFunc(judge, hidden), slices.DeleteFunc(prose, hidden)
	tests, mechanical = slices.DeleteFunc(tests, hidden), slices.DeleteFunc(mechanical, hidden)
	var yours []changeItem // the comments the session has: what it answers to
	for _, id := range cl.noted[:cl.sent] {
		yours = append(yours, changeItem{row: -1, comment: id})
	}
	if len(yours) > 0 {
		yours[0].group, yours[0].head = true, "Your comments"
	}
	finds := slices.Concat(yours, cl.needleItems())
	if len(lead) > 0 {
		lead[0].group, lead[0].head = true, "New"
	}
	if len(finds)+len(lead) > 0 && len(judge) > 0 {
		judge[0].group = true
		if len(lead) > 0 {
			judge[0].head = "Before"
		}
	}
	if len(prose) > 0 && len(finds)+len(lead)+len(judge) > 0 {
		prose[0].group, prose[0].head = true, "Docs"
	}
	if len(tests) > 0 {
		tests[0].group, tests[0].head = true, "Tests"
	}
	cl.mechanical = mechanical
	cl.items = slices.Concat(finds, lead, judge, prose, tests)
	if len(mechanical) > 0 {
		cl.items = append(cl.items, changeItem{fold: true, group: len(cl.items) > 0})
		if cl.open {
			cl.items = append(cl.items, mechanical...)
		}
	}
	if len(more) > 0 {
		cl.items = append(cl.items, changeItem{fold: true, more: true, group: len(cl.items) > 0})
		if cl.moreOpen {
			cl.items = append(cl.items, more...)
		}
	}
	for i, id := range cl.noted[cl.sent:] {
		it := changeItem{row: -1, comment: id, group: i == 0}
		if i == 0 {
			it.head = "Comments"
		}
		cl.items = append(cl.items, it)
	}
	cl.list.SetCount(len(cl.items))
	switch {
	case !cl.touched:
		cl.list.Select(min(len(finds), max(len(cl.items)-1, 0))) // nobody chose yet: what to judge first
	case path != "":
		cl.selectPath(path)
	case had && at.needle != "":
		cl.selectNeedle(at.needle) // or what took its place
	case had && at.comment != "":
		cl.selectComment(at.comment)
	case had:
		cl.selectFold(at.more)
	}
}

// rankOf is where the file at path stands on the page: a new one after all.
func (cl *changeList) rankOf(path string) int {
	if at, ok := cl.rank[path]; ok {
		return at
	}
	return math.MaxInt
}

// selected is the item the selection is on.
func (cl *changeList) selected() (changeItem, bool) {
	if i := cl.list.Cursor(); i >= 0 && i < len(cl.items) {
		return cl.items[i], true
	}
	return changeItem{}, false
}

// selectPath selects path's file, or the fold it is in; a file no longer
// listed leaves the selection where it was.
func (cl *changeList) selectPath(path string) {
	if i := slices.IndexFunc(cl.items, func(it changeItem) bool { return it.isFile() && it.path == path }); i >= 0 {
		cl.list.Select(i)
	} else if slices.ContainsFunc(cl.mechanical, func(it changeItem) bool { return it.path == path }) {
		cl.selectFold(false)
	} else if slices.ContainsFunc(cl.rows, func(r changeRow) bool { return r.more && r.path == path }) {
		cl.selectFold(true)
	}
}

// selectComment selects a comment's row; one that is gone leaves the
// selection where it was, if that is a row still.
func (cl *changeList) selectComment(id string) {
	if i := slices.IndexFunc(cl.items, func(it changeItem) bool { return it.comment == id }); i >= 0 {
		cl.list.Select(i)
		cl.touched = true
	}
}

func (cl *changeList) selectFold(more bool) {
	if i := slices.IndexFunc(cl.items, func(it changeItem) bool { return it.fold && it.more == more }); i >= 0 {
		cl.list.Select(i)
	}
}

func (cl *changeList) selectRow(i int) { cl.selectPath(cl.rows[i].path) }

// toggleMechanical lists the files with nothing to judge, or folds them.
func (cl *changeList) toggleMechanical() {
	cl.open, cl.touched = !cl.open, true
	cl.selectFold(false)
	cl.arrange()
}

// own is how many of cl's files are the session's (or all of them, on
// another list).
func (cl *changeList) own() int {
	n := 0
	for _, r := range cl.rows {
		if !r.more {
			n++
		}
	}
	return n
}

// toggleMore lists the files changed since the session began that its tools
// did not change, which makes them part of the review, or folds them.
func (s *State) toggleMore(cl *changeList, fx flatte.Effects[State]) {
	cl.moreOpen, cl.touched = !cl.moreOpen, true
	cl.selectFold(true)
	s.arrange(cl)
	if cl.moreOpen {
		s.loadChangeSymbols(cl, fx)
	}
}

// moreTitle says how many there are, and no more than is known of them.
func (cl *changeList) moreTitle() string {
	word := " more "
	if cl.own() == 0 {
		word = " "
	}
	title := strconv.Itoa(cl.moreTotal) + word + pluralWord(cl.moreTotal, "file", "files") + " changed since the session began"
	if listed := len(cl.rows) - cl.own(); listed < cl.moreTotal {
		title += ", first " + strconv.Itoa(listed) + " listed"
	}
	return title
}

// moreRow stands for those files; how many of their changes are left shows
// once they are listed.
func (s *State) moreRow(id string, cl *changeList, selected, focused bool) layout.Node {
	row := kit.ListRow{ID: id, Title: cl.moreTitle(), Disclosure: kit.DisclosureClosed, Selected: selected, Active: focused,
		Tooltip: "Not by this session's file tools: a command, you or another program changed them"}
	if cl.moreOpen {
		row.Disclosure = kit.DisclosureOpen
	}
	return row.Layout()
}

// itemName is what typing selects it by.
func (cl *changeList) itemName(it changeItem) string {
	if it.foldsNeedles() {
		return it.title
	}
	if it.needle != "" {
		if f := cl.needleOf(it.needle); f != nil {
			return f.says()
		}
		return ""
	}
	if it.fold && it.more {
		return cl.moreTitle()
	}
	if it.fold {
		return cl.mechanicalTitle()
	}
	return cl.rows[it.row].Path
}

// mechanicalTitle says how many files need no judgement, and why.
func (cl *changeList) mechanicalTitle() string {
	seen, renamed := map[semdiff.Proof]bool{}, false
	for _, it := range cl.mechanical {
		renamed = renamed || cl.rows[it.row].From != ""
		for _, p := range cl.reviews[it.path].proofs {
			seen[p] = true
		}
	}
	var kinds []string
	for _, k := range []struct {
		proof semdiff.Proof
		name  string
	}{{semdiff.Formatted, "formatting"}, {semdiff.Relocated, "moves"}, {semdiff.Renaming, "renames"}} {
		if seen[k.proof] {
			kinds = append(kinds, k.name)
		}
	}
	if renamed {
		kinds = append(kinds, "new file names")
	}
	what := strings.Join(kinds, ", ")
	if n := len(kinds); n > 1 {
		what = strings.Join(kinds[:n-1], ", ") + " and " + kinds[n-1]
	}
	n := len(cl.mechanical)
	return strconv.Itoa(n) + " " + pluralWord(n, "file", "files") + " with only " + what
}

// tally is how many changes are not accepted: to judge, and mechanical.
type tally struct{ judge, mechanical int }

func (t tally) left() int { return t.judge + t.mechanical }

// leftIn counts row i's changes that are not accepted; ok is false when its
// changes are not known, or cannot be accepted.
func (s *State) leftIn(cl *changeList, i int) (t tally, ok bool) {
	r := cl.reviewOf(i)
	if r == nil || r.uncompared() {
		return t, false
	}
	acc := s.agents.accepted[acceptedKey(cl.reviewID(), cl.rows[i].path)]
	for k, key := range r.keys {
		switch {
		case acc[key]:
		case r.proven(k):
			t.mechanical++
		default:
			t.judge++
		}
	}
	return t, true
}

// notReviewed is what of a review no accepted change speaks for, by files:
// not read yet or changed since, not comparable, or with a change on disk
// under unsaved text.
type notReviewed struct{ unread, uncompared, under int }

// notReviewed counts them among cl's files (moreToo: those not its tools'
// as well).
func (s *State) notReviewed(cl *changeList, moreToo bool) (n notReviewed) {
	for i, row := range cl.rows {
		if row.more && !moreToo {
			continue
		}
		r := cl.reviewOf(i)
		switch {
		case row.Added < 0:
			n.uncompared++
		case r == nil || s.behind(cl, i, r):
			n.unread++
		case r.uncompared() || row.Mode: // no diff shows its permissions
			n.uncompared++
		case s.unseenUnder(cl.reviewID(), row.path, r.under):
			n.under++
		}
	}
	return n
}

// leftTip explains what reviewLeft says, where it needs it.
func (cl *changeList) leftTip(left string) string {
	switch {
	case left == notRefreshed:
		return cl.err.Error()
	case cl.unlisted > 0:
		return strconv.Itoa(cl.unlisted) + " more " + pluralWord(cl.unlisted, "file", "files") + " it changed: outside this folder, ignored by git, or committed before Penne saw it"
	}
	return ""
}

// notRefreshed is a list whose last listing failed: it shows an old one.
const notRefreshed = "Could not refresh"

// reviewLeft is how much of a session's changes is left to review ("" while
// that is not known, and on other lists).
func (s *State) reviewLeft(cl *changeList) string {
	text, _ := s.reviewHeading(cl)
	return text
}

// reviewHeading is reviewLeft, and in fewer words what the round brought
// when the round is what it says ("" else): the page's heading has both
// from one count of the rows.
func (s *State) reviewHeading(cl *changeList) (text, short string) {
	var sum tally
	for i := range cl.rows {
		if cl.rows[i].more && !cl.moreOpen {
			continue
		}
		t, _ := s.leftIn(cl, i)
		sum.judge, sum.mechanical = sum.judge+t.judge, sum.mechanical+t.mechanical
	}
	not := s.notReviewed(cl, cl.moreOpen)
	changes := func(n int) string { return pluralWord(n, " change", " changes") }
	round, few := s.roundLeft(cl)
	switch {
	case !cl.isReview():
		return "", ""
	case cl.loaded && cl.err != nil:
		return notRefreshed, ""
	case cl.own() == 0 && !cl.moreOpen || cl.reviews == nil || not.unread > 0 && sum.left() == 0:
		return "", ""
	case round != "":
		return round, few
	case sum.judge > 0 && sum.mechanical > 0:
		return strconv.Itoa(sum.judge) + changes(sum.judge) + " left + " + strconv.Itoa(sum.mechanical) + " mechanical", ""
	case sum.judge > 0:
		return strconv.Itoa(sum.judge) + changes(sum.judge) + " left", ""
	case sum.mechanical > 0:
		return strconv.Itoa(sum.mechanical) + " mechanical" + changes(sum.mechanical) + " left", ""
	case not.under > 0:
		return strconv.Itoa(not.under) + " " + pluralWord(not.under, "file differs", "files differ") + " on disk", ""
	case not.uncompared > 0:
		return strconv.Itoa(not.uncompared) + " " + pluralWord(not.uncompared, "file", "files") + " not compared", ""
	}
	switch listed := len(cl.rows) - cl.own(); {
	case cl.moreTotal > 0 && !cl.moreOpen:
		return "All its edits reviewed", ""
	case cl.moreTotal > listed || cl.unlisted > 0:
		return "All listed files reviewed", ""
	}
	return "All reviewed", ""
}

// mechanicalTip says what the word means.
const mechanicalTip = "Mechanical: only formatting, moves or renames"

// leftLabel is a row's review state: what is left, or a check.
func leftLabel(t tally, mixed bool) layout.Node {
	l := layout.Label{Style: subtle}
	switch {
	case t.left() == 0:
		l.Text, l.Style, l.Access = "✓", layout.TextStyle{Color: layout.ColorSuccess}, layout.Access{Label: "Reviewed"}
	case !mixed || t.mechanical == 0:
		l.Text = strconv.Itoa(t.left()) + " left"
		l.Access.Label = strconv.Itoa(t.left()) + pluralWord(t.left(), " change", " changes") + " left to review"
	case t.judge == 0:
		l.Text, l.Tooltip = strconv.Itoa(t.mechanical)+" mechanical", mechanicalTip
		l.Access.Label = strconv.Itoa(t.mechanical) + pluralWord(t.mechanical, " mechanical change", " mechanical changes") + " left to review"
	default:
		l.Text, l.Tooltip = strconv.Itoa(t.judge)+" left + "+strconv.Itoa(t.mechanical)+" mechanical", mechanicalTip
		l.Access.Label = strconv.Itoa(t.judge) + pluralWord(t.judge, " change", " changes") + " left to review, " + strconv.Itoa(t.mechanical) + " mechanical"
	}
	return l
}

// unseen reports a review of a session Penne did not see begin.
func (cl *changeList) unseen() bool {
	for i := range cl.rows {
		if r := cl.reviewOf(i); r != nil && r.unsure == unsureStart {
			return true
		}
	}
	return false
}

// reviewState is how row i's review stands, for its row (none when that is
// not known).
func (s *State) reviewState(cl *changeList, i int) []layout.Node {
	var state []layout.Node
	if r := cl.reviewOf(i); r != nil && r.unsure != "" && r.unsure != unsureStart && !cl.rows[i].more { // that is every file's: unseen says it once
		state = append(state, layout.Label{NodeBase: layout.NodeBase{Tooltip: unsureWhy(r.unsure), Access: layout.Access{Label: "Some changes may not be the session's"}}, Text: "unsure whose", Style: subtle})
	}
	t, ok := s.leftIn(cl, i)
	if cl.rows[i].Mode && t.left() == 0 {
		return append(state, layout.Label{NodeBase: layout.NodeBase{Tooltip: "Its permissions, or what it is, changed: the diff does not show that"}, Text: "mode changed", Style: subtle})
	}
	if !ok || cl.reviewOf(i).renamed() {
		return state // or there is nothing in it to review
	}
	switch r := cl.reviewOf(i); {
	case t.left() > 0:
	case s.behind(cl, i, r):
		return state // read again in a moment
	case s.unseenUnder(cl.reviewID(), cl.rows[i].path, r.under):
		return append(state, layout.Label{NodeBase: layout.NodeBase{Tooltip: "The diff shows your unsaved text. The file on disk has changes that are not in it."}, Text: "differs on disk", Style: subtle})
	}
	if fresh := s.freshIn(cl, i); fresh.left() > 0 {
		n := strconv.Itoa(fresh.left())
		state = append(state, layout.Label{NodeBase: layout.NodeBase{Access: layout.Access{Label: n + " new to review"}}, Text: newMark + " " + n + " new", Style: layout.TextStyle{Color: layout.ColorInfo}})
		if t.judge, t.mechanical = t.judge-fresh.judge, t.mechanical-fresh.mechanical; t.left() == 0 {
			return state
		}
	}
	return append(state, leftLabel(t, !cl.reviewOf(i).mechanical()))
}

// mechanicalRow stands for the files with nothing to judge.
func (s *State) mechanicalRow(id string, cl *changeList, selected, focused bool) layout.Node {
	var sum tally
	behind := !slices.ContainsFunc(cl.mechanical, func(it changeItem) bool { return !cl.reviewOf(it.row).renamed() }) // then there is nothing to accept
	for _, it := range cl.mechanical {
		t, _ := s.leftIn(cl, it.row)
		sum.mechanical += t.left()
		behind = behind || s.behind(cl, it.row, cl.reviewOf(it.row))
	}
	var state []layout.Node
	if sum.left() > 0 || !behind { // else read again in a moment
		state = append(state, leftLabel(sum, false))
	}
	disclosure := kit.DisclosureClosed
	if cl.open {
		disclosure = kit.DisclosureOpen
	}
	return kit.ListRow{ID: id, Title: cl.mechanicalTitle(), Disclosure: disclosure, Selected: selected, Active: focused, Trailing: state}.Layout()
}

// noteReview brings what the lists know of dv's file up to what dv just
// read: it follows the file and the open buffer as they change. It can
// take a proof away, never give one: that is the list's own read.
func (s *State) noteReview(dv *diffView) {
	if !dv.reviewing() || !dv.computed || dv.err != nil {
		return
	}
	for _, cl := range s.changes {
		if cl.reviewID() != dv.review || cl.reviewsRev != dv.rev || cl.reviewRev() != dv.rev {
			continue
		}
		was := cl.reviews[dv.path]
		if cl.symbolsReading && (was == nil || !slices.Equal(was.keys, dv.hunkKeys())) {
			cl.readAgain = true // that read may have seen the file before dv did
		}
		if was == nil {
			continue // not listed, or not read yet
		}
		now := *was
		now.failed, now.unsure, now.keys, now.proofs = false, dv.unsure, dv.hunkKeys(), slices.Clone(was.proofs)
		now.from, now.ver, now.under = nil, 0, dv.under
		if dv.from != nil && dv.from.doc.Dirty() {
			now.from, now.ver = dv.from, dv.ver
		}
		if !slices.Equal(was.keys, now.keys) {
			known := map[string]semdiff.Proof{}
			for i, key := range was.keys {
				if was.proven(i) {
					known[key] = was.proofs[i]
				}
			}
			now.proofs = make([]semdiff.Proof, len(now.keys))
			for i, key := range now.keys {
				now.proofs[i] = known[key]
			}
			now.sum = [32]byte{}
		}
		if dv.semantic != nil && now.proofs != nil {
			fresh := proofsOf(*dv.semantic, len(now.keys))
			for i := range now.proofs {
				if now.proofs[i] != semdiff.Unproven && (fresh == nil || fresh[i] == semdiff.Unproven) {
					now.proofs[i], now.sum = semdiff.Unproven, [32]byte{}
				}
			}
		}
		cl.reviews[dv.path] = &now
		s.arrange(cl)
	}
}
