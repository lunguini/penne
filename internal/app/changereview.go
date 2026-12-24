package app

import (
	"crypto/sha256"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/semdiff"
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
	sum    [32]byte        // both sides' text and language (zero: do not reuse)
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

// mechanical reports a file with nothing to judge.
func (r *fileReview) mechanical() bool {
	if r.failed || r.other || len(r.keys) == 0 {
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
	return r.failed || len(r.keys) == 0 && (r.other || r.row.Added+r.row.Deleted == 0)
}

// reviewOf is what is known of row i's changes (nil: not read yet, or not a
// review). A file listed otherwise since proves nothing until it is read
// again.
func (cl *changeList) reviewOf(i int) *fileReview {
	if cl.agent == "" || cl.reviewsRev != cl.reviewRev() {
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
}

// arrange puts cl's rows in the page's order. A selection the user made
// stays on its file, or on the fold that took it in.
func (cl *changeList) arrange() {
	at, had := cl.selected()
	path := "" // stays "" on a fold and a comment
	if had && !at.fold {
		path = at.path
	}
	var judge, tests, mechanical, more []changeItem
	grouped := cl.agent != "" && cl.reviews != nil && cl.reviewsRev == cl.reviewRev()
	for i, r := range cl.rows {
		it := changeItem{row: i, path: r.path}
		switch review := cl.reviewOf(i); {
		case r.more:
			it.more = true
			more = append(more, it)
		case grouped && review != nil && review.mechanical():
			mechanical = append(mechanical, it)
		case grouped && isTestFile(r.Path):
			tests = append(tests, it)
		default:
			judge = append(judge, it)
		}
	}
	if len(tests) > 0 {
		tests[0].group, tests[0].head = true, "Tests"
	}
	cl.mechanical = mechanical
	cl.items = slices.Concat(judge, tests)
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
	for i, id := range cl.noted {
		it := changeItem{row: -1, comment: id, group: i == 0}
		if i == 0 {
			it.head = "Comments"
		}
		cl.items = append(cl.items, it)
	}
	cl.list.SetCount(len(cl.items))
	switch {
	case !cl.touched:
		cl.list.Select(0) // nobody chose yet: what to judge first
	case path != "":
		cl.selectPath(path)
	case had && at.comment != "":
		cl.selectComment(at.comment)
	case had:
		cl.selectFold(at.more)
	}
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
	if i := slices.IndexFunc(cl.items, func(it changeItem) bool { return !it.fold && it.comment == "" && it.path == path }); i >= 0 {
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
	cl.arrange()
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
	seen := map[semdiff.Proof]bool{}
	for _, it := range cl.mechanical {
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
	acc := s.agents.accepted[acceptedKey(cl.agent, cl.rows[i].path)]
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

// reviewLeft is how much of a session's changes is left to review ("" while
// that is not known, and on other lists).
func (s *State) reviewLeft(cl *changeList) string {
	var sum tally
	uncompared, unread := 0, 0
	for i := range cl.rows {
		if cl.rows[i].more && !cl.moreOpen {
			continue
		}
		t, ok := s.leftIn(cl, i)
		sum.judge, sum.mechanical = sum.judge+t.judge, sum.mechanical+t.mechanical
		if r := cl.reviewOf(i); r == nil {
			if cl.rows[i].Added >= 0 {
				unread++
			} else {
				uncompared++
			}
		} else if !ok {
			uncompared++
		}
	}
	changes := func(n int) string { return pluralWord(n, " change", " changes") }
	switch {
	case cl.agent == "" || cl.own() == 0 && !cl.moreOpen || cl.reviews == nil || unread > 0 && sum.left() == 0:
		return ""
	case sum.judge > 0 && sum.mechanical > 0:
		return strconv.Itoa(sum.judge) + changes(sum.judge) + " left + " + strconv.Itoa(sum.mechanical) + " mechanical"
	case sum.judge > 0:
		return strconv.Itoa(sum.judge) + changes(sum.judge) + " left"
	case sum.mechanical > 0:
		return strconv.Itoa(sum.mechanical) + " mechanical" + changes(sum.mechanical) + " left"
	case uncompared > 0:
		return strconv.Itoa(uncompared) + " " + pluralWord(uncompared, "file", "files") + " not compared"
	}
	switch listed := len(cl.rows) - cl.own(); {
	case cl.moreTotal > 0 && !cl.moreOpen:
		return "All its edits reviewed"
	case cl.moreTotal > listed:
		return "All listed files reviewed"
	}
	return "All reviewed"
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
	case t.judge == 0:
		l.Text, l.Tooltip = strconv.Itoa(t.mechanical)+" mechanical", mechanicalTip
	default:
		l.Text, l.Tooltip = strconv.Itoa(t.judge)+" left + "+strconv.Itoa(t.mechanical)+" mechanical", mechanicalTip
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
	if t, ok := s.leftIn(cl, i); ok {
		state = append(state, leftLabel(t, !cl.reviewOf(i).mechanical()))
	}
	return state
}

// mechanicalRow stands for the files with nothing to judge.
func (s *State) mechanicalRow(id string, cl *changeList, selected, focused bool) layout.Node {
	var sum tally
	for _, it := range cl.mechanical {
		t, _ := s.leftIn(cl, it.row)
		sum.mechanical += t.left()
	}
	disclosure := kit.DisclosureClosed
	if cl.open {
		disclosure = kit.DisclosureOpen
	}
	return kit.ListRow{ID: id, Title: cl.mechanicalTitle(), Disclosure: disclosure, Selected: selected, Active: focused, Trailing: []layout.Node{leftLabel(sum, false)}}.Layout()
}

// noteReview brings what the lists know of dv's file up to what dv just
// read: it follows the file and the open buffer as they change. It can
// take a proof away, never give one: that is the list's own read.
func (s *State) noteReview(dv *diffView) {
	if !dv.reviewing() || !dv.computed || dv.err != nil {
		return
	}
	for _, cl := range s.changes {
		if cl.agent != dv.review || cl.reviewsRev != dv.rev || cl.reviewRev() != dv.rev {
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
		cl.arrange()
	}
}
