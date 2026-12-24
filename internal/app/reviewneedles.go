package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/anchor"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/needles"
	"github.com/lunguini/penne/internal/restore"
)

// What a review's text itself shows to look at (internal/needles): a test
// that no longer runs, an error dropped, a checker silenced, a leftover. The
// page lists it above the files, the diff marks its lines, and Next
// Unreviewed Change goes to it early. It is found off the loop in the texts
// the page's read has (lookForNeedles), after the page shows. A finding goes from the
// list when its changes are accepted or the user says it is not a problem;
// Undo brings it back. Nothing found is never said: it is not known.

const (
	needlePrefix    = "changes.find:" // a row of the group, by its place among the page's items
	needleDismiss   = ".dismiss"      // and its button
	idNeedleMark    = "diff.find:"    // a mark in the diff, by its place among diffView.needles
	needlesMore     = "\x00more"      // changeItem.needle of the row of those past the first
	needlesReasoned = "\x00reasoned"  // and of the silenced checkers that give a reason

	needlesShown  = needles.DefaultFindings
	needlesListed = 200 // the most the page lists when all of them show
	needleGlyph   = "!"
	needleMoved   = "The text it is about has changed"
	maxUndone     = 50
)

// needleText is a file of a review as it was read, for the analysis: with the
// marks its changes had then.
type needleText struct {
	path string            // as the review's diff has it
	in   needles.InputFile // by its path from the repository's top
	keys []string
	size int // in bytes, both sides

	large bool // its text is not here: a side is too large to look at,
	left  bool // or it was past what is looked at in all
}

func newNeedleText(row changeRow, lang string, base, work []string, ops []diff.Op, keys []string) *needleText {
	t := &needleText{path: row.path, in: needles.InputFile{Path: row.Path, OldPath: row.From, Language: lang, OldLines: base, NewLines: work, Diff: ops}, keys: keys}
	for _, side := range [][]string{base, work} {
		n := len(side)
		for _, l := range side {
			n += len(l)
		}
		if n > needles.DefaultFileBytes {
			return &needleText{path: row.path, large: true}
		}
		t.size += n
	}
	return t
}

// finding is something to look at in a review.
type finding struct {
	needles.Finding
	path string // of its first place, as the review's diff has it
	mark string // names it among its file's accepted marks once dismissed
	at   []findingAt

	// An agent's (opinion.go): not proved.
	by   string // the agent ("": Penne proved it)
	low  bool   // it is not sure
	gone bool   // its line is not there now
	code string // and what that said
}

// findingAt is a place of a finding: its lines, and the changes they are in.
type findingAt struct {
	path  string
	keys  []string
	lines anchor.Place
}

func (f *finding) id() string { return f.path + "\x00" + f.mark }

// words are what a finding says, without a full stop, and says is that in a
// row: with whose words they are, when they are not Penne's.
func (f *finding) words() string { return strings.TrimSuffix(f.Message, ".") }

func (f *finding) says() string {
	switch {
	case f.by == "":
		return f.words()
	case f.low:
		return f.by + ", not sure: " + f.words()
	}
	return f.by + ": " + f.words()
}

// glyph marks a finding: one that is not proved asks.
func (f *finding) glyph() string {
	if f.by != "" {
		return opinionGlyph
	}
	return needleGlyph
}

// reviewNeedles is what a review's page knows of them.
type reviewNeedles struct {
	memory *needles.Memory
	of     map[*needleText]bool // the texts all is of
	out    bool                 // an analysis is running
	again  bool                 // the texts are others since

	all      []finding
	omitted  int
	unread   string    // says which files were not looked at ("": all were)
	open     []finding // of all, what is still to look at, but
	reasoned []finding // the silenced checkers that give their reason

	opinions []finding // what agents said, wherever it is now (opinion.go),
	ver      uint64    // of agentState.opinionsVer
	asked    []finding // and what of it is still to look at

	more, reasons bool // the two folds are open
}

// diffNeedle is a finding where a diff shows it.
type diffNeedle struct {
	id, says string
	words    string // to begin a comment with
	glyph    string
	at       anchor.Span
}

// listed is all there is to look at, in the page's order.
func (f *reviewNeedles) listed() []finding { return slices.Concat(f.open, f.reasoned, f.asked) }

// needleLanding is a finding a diff was opened for (comment: to write on it).
type needleLanding struct {
	id      string
	comment bool
}

// lookForNeedles has cl's texts looked at, when they are not those looked at last.
func (s *State) lookForNeedles(cl *changeList, fx flatte.Effects[State]) {
	if !cl.isReview() {
		return
	}
	f := &cl.needles
	var texts []*needleText
	of, size, large, left := map[*needleText]bool{}, 0, 0, 0
	add := func(i int) {
		r := cl.reviewOf(i)
		if r == nil || r.text == nil {
			return
		}
		text := r.text
		if size += text.size; size > needles.DefaultBytes && !text.large && !text.left { // not looked at, so not held either
			held := *cl.reviews[cl.rows[i].path]
			text = &needleText{path: text.path, left: true}
			held.text = text
			cl.reviews[cl.rows[i].path] = &held
		}
		of[text] = true
		switch {
		case text.large:
			large++
		case text.left:
			left++
		default:
			texts = append(texts, text)
		}
	}
	for _, it := range cl.all {
		add(it.row)
	}
	for i, r := range cl.rows {
		if r.more && cl.moreOpen {
			add(i)
		}
	}
	switch {
	case f.out:
		f.again = true
		return
	case maps.Equal(of, f.of) && f.ver == s.agents.opinionsVer:
		return
	}
	if f.memory == nil {
		f.memory = &needles.Memory{}
	}
	f.out, f.again = true, false
	root, key, memory, find := s.root, cl.key(), f.memory, s.deps.findNeedles
	opinions, ver := s.opinionsOf(cl.reviewID()), s.agents.opinionsVer
	type result struct {
		found   []finding
		said    []finding
		omitted int
		unread  int
	}
	flatte.Latest(fx, needleJob(key),
		func(ctx context.Context) (result, error) {
			files := make([]needles.InputFile, len(texts))
			for i, t := range texts {
				files[i] = t.in
			}
			report := find(ctx, memory, files, needles.Budget{MaxFindings: needlesListed})
			return result{findingsIn(texts, report.Findings), placeOpinions(texts, opinions), report.Omitted, report.Unread}, ctx.Err()
		},
		func(s *State, r result, err error) {
			if s.root != root || s.changes[key] != cl {
				return // the workspace changed, or the tab closed
			}
			f.out = false
			if err == nil {
				f.of, f.all, f.omitted = of, r.found, r.omitted
				f.opinions, f.ver = r.said, ver
				f.unread = unreadFiles(large, left+r.unread)
				if r.unread > 0 {
					f.of = nil // it goes on, from what memory has, when the files are next read
				}
				s.keepPagePlace(cl, func() { s.needlesChanged(cl.reviewID()) })
			}
			if f.again {
				s.lookForNeedles(cl, fx)
			}
		})
}

// unreadFiles says that files were not looked at: large ones, and others.
func unreadFiles(large, others int) string {
	n, what := large+others, " large "
	switch {
	case n == 0:
		return ""
	case others > 0:
		what = " "
	}
	return strconv.Itoa(n) + what + pluralWord(n, "file", "files") + " not looked at"
}

// analyzeNeedles is deps.findNeedles.
func analyzeNeedles(ctx context.Context, m *needles.Memory, files []needles.InputFile, limits needles.Budget) needles.Report {
	return m.Analyze(ctx, files, limits)
}

func needleJob(key string) string { return "review.find:" + key }

// findingsIn are found, in texts, as the app keeps them. It runs off the
// loop.
func findingsIn(texts []*needleText, found []needles.Finding) []finding {
	named, byPath, read := map[string]*needleText{}, map[string]*needleText{}, map[*needleText]*anchor.Text{}
	for _, t := range texts {
		named[t.in.Path], byPath[t.path] = t, t
	}
	out := make([]finding, 0, len(found))
	names := map[string]int{} // how many have a name
	for _, n := range found {
		f := finding{Finding: n}
		places, end := n.Places, 0
		if len(places) == 0 {
			places, end = []needles.Place{{Path: n.Path, Line: n.StartLine}}, n.EndLine
		}
		for _, p := range places {
			t := named[p.Path]
			if t == nil {
				continue
			}
			if read[t] == nil {
				read[t] = anchor.Read(t.in.NewLines)
			}
			from, to := p.Line-1, max(end, p.Line)
			f.at = append(f.at, findingAt{path: t.path, keys: changesOn(t.in.Diff, t.keys, from, to), lines: read[t].At(from, to-from)})
		}
		if len(f.at) == 0 {
			continue
		}
		f.path = f.at[0].path
		f.mark = needleMark(&f, byPath, false)
		names[f.id()]++
		out = append(out, f)
	}
	for i := range out {
		if names[out[i].id()] > 1 { // alike in one file: the line above tells them apart
			out[i].mark = needleMark(&out[i], byPath, true)
		}
	}
	return out
}

// needleMark names f by what it is about: its kind, its words and its lines'
// text (above: the line before them too), never where they are.
func needleMark(f *finding, texts map[string]*needleText, above bool) string {
	parts := []string{string(f.Kind), f.Message}
	for _, at := range f.at {
		lines := texts[at.path].in.NewLines
		from, to := at.lines.Line, at.lines.Line+at.lines.N
		if above && from > 0 {
			from--
		}
		parts = append(parts, lines[from:to]...)
	}
	sum := textSum("finding", parts)
	return hex.EncodeToString(sum[:sha256.Size/2])
}

// changesOn are the keys of ops' changes that new lines from up to (not
// including) to are in: the nearest when they are beside one.
func changesOn(ops []diff.Op, keys []string, from, to int) []string {
	hs := hunksOf(ops)
	if len(hs) != len(keys) {
		return nil
	}
	var on []string
	nearest, least := -1, 0
	for i, h := range hs {
		b0, b1 := ops[h.from].B0, ops[h.to-1].B1
		if b0 < to && from < b1 {
			on = append(on, keys[i])
		}
		if d := max(b0-to, from-b1, 0); nearest < 0 || d < least {
			nearest, least = i, d
		}
	}
	if len(on) == 0 && nearest >= 0 {
		on = append(on, keys[nearest])
	}
	return on
}

// toLookAt reports f as neither dismissed nor accepted with all its changes.
func (s *State) toLookAt(review string, f *finding) bool {
	if s.agents.accepted[acceptedKey(review, f.path)][f.mark] {
		return false
	}
	known := false
	for _, at := range f.at {
		acc := s.agents.accepted[acceptedKey(review, at.path)]
		for _, key := range at.keys {
			if known = true; !acc[key] {
				return true
			}
		}
	}
	return !known
}

// needlesChanged has review's page and diffs follow what is to look at.
func (s *State) needlesChanged(review string) {
	for _, cl := range s.changes {
		if cl.reviewID() != review {
			continue
		}
		f := &cl.needles
		if len(f.all)+len(f.opinions) == 0 && len(f.listed()) == 0 {
			continue
		}
		f.open, f.reasoned, f.asked = nil, nil, nil
		for i := range f.all {
			switch at := &f.all[i]; {
			case !s.toLookAt(review, at):
			case at.Explained:
				f.reasoned = append(f.reasoned, *at)
			default:
				f.open = append(f.open, *at)
			}
		}
		for i := range f.opinions {
			if at := &f.opinions[i]; s.toLookAt(review, at) {
				f.asked = append(f.asked, *at)
			}
		}
		s.arrange(cl)
	}
	for _, dv := range s.diffs {
		if dv.review == review {
			s.placeNeedles(dv)
		}
	}
}

// placeNeedles finds in dv what there is to look at in its file.
func (s *State) placeNeedles(dv *diffView) {
	dv.needles = nil
	cl := s.reviewPageOf(dv.review)
	if !dv.reviewing() || !dv.computed || cl == nil {
		return
	}
	for _, f := range cl.needles.listed() {
		if f.gone {
			continue
		}
		for _, at := range f.at {
			if at.path != dv.path {
				continue
			}
			if span, _ := dv.side(false).Find(at.lines); span.State == anchor.Here && span.N > 0 {
				dv.needles = append(dv.needles, diffNeedle{f.id(), f.says(), f.words(), f.glyph(), span})
			}
		}
	}
}

// needleOf is what there is to look at called id (nil: nothing any more).
func (cl *changeList) needleOf(id string) *finding {
	for _, fs := range [][]finding{cl.needles.open, cl.needles.reasoned, cl.needles.asked} {
		if i := slices.IndexFunc(fs, func(f finding) bool { return f.id() == id }); i >= 0 {
			return &fs[i]
		}
	}
	return nil
}

// needleItems are the page's rows of what to look at in the files it lists.
func (cl *changeList) needleItems() []changeItem {
	f := &cl.needles
	if len(f.open)+len(f.reasoned)+len(f.asked) == 0 {
		return nil
	}
	listed := map[string]bool{}
	for i, r := range cl.rows {
		listed[r.path] = cl.shows(i) && (!r.more || cl.moreOpen)
	}
	items := func(fs []finding) (out []changeItem, places int) {
		for i := range fs {
			if slices.ContainsFunc(fs[i].at, func(at findingAt) bool { return listed[at.path] || fs[i].gone && cl.rowOf(at.path) < 0 }) {
				out = append(out, changeItem{row: -1, needle: fs[i].id()})
				places += len(fs[i].at)
			}
		}
		return out, places
	}
	out, _ := items(f.open)
	if rest := len(out) - needlesShown; rest > 0 {
		title := "and " + strconv.Itoa(rest+f.omitted) + " more"
		if f.omitted > 0 {
			title += ", first " + strconv.Itoa(rest) + " listed"
		}
		tail := out[needlesShown:]
		out = append(slices.Clone(out[:needlesShown]), changeItem{row: -1, needle: needlesMore, title: title})
		if f.more {
			out = append(out, tail...)
		}
	}
	if reasoned, n := items(f.reasoned); len(reasoned) > 0 {
		out = append(out, changeItem{row: -1, needle: needlesReasoned, title: strconv.Itoa(n) + " " + pluralWord(n, "silenced checker", "silenced checkers") + " with a reason"})
		if f.reasons {
			out = append(out, reasoned...)
		}
	}
	if len(out) > 0 {
		out[len(out)-1].note = f.unread
	}
	asked, _ := items(f.asked) // after what is proved, and never folded away
	if out = append(out, asked...); len(out) > 0 {
		out[0].group, out[0].head = true, "Look at"
	}
	return out
}

// foldsNeedles reports an item that shows or hides more of them.
func (it changeItem) foldsNeedles() bool {
	return it.needle == needlesMore || it.needle == needlesReasoned
}

// isFile reports an item that is a file's row.
func (it changeItem) isFile() bool { return !it.fold && it.comment == "" && it.needle == "" }

func (cl *changeList) selectNeedle(id string) {
	if i := slices.IndexFunc(cl.items, func(it changeItem) bool { return it.needle == id }); i >= 0 {
		cl.list.Select(i)
		cl.touched = true
	}
}

// needleFold is the state of a fold among them.
func (cl *changeList) needleFold(which string) *bool {
	if which == needlesMore {
		return &cl.needles.more
	}
	return &cl.needles.reasons
}

// pressNeedle does what a press on, or Enter at, item it is for.
func (s *State) pressNeedle(cl *changeList, it changeItem, fx flatte.Effects[State]) {
	cl.brief.at = ""
	if it.foldsNeedles() {
		open := cl.needleFold(it.needle)
		*open = !*open
		cl.selectNeedle(it.needle)
		cl.arrange()
		return
	}
	s.openNeedle(cl, it.needle, false, fx)
}

// needleClick handles a press on a row of the group.
func (s *State) needleClick(cl *changeList, target string, fx flatte.Effects[State]) bool {
	row, dismiss := strings.CutSuffix(target, needleDismiss)
	k, ok := listRowOf(row, needlePrefix)
	if !ok {
		return false
	}
	s.focus.Select(int(PaneEditor))
	switch {
	case k >= len(cl.items) || cl.items[k].needle == "":
	case dismiss:
		s.dismissNeedle(cl.reviewID(), cl.items[k].needle)
	default:
		s.pressNeedle(cl, cl.items[k], fx)
	}
	return true
}

// needleKey is the keyboard on a row of the group.
func (s *State) needleKey(cl *changeList, it changeItem, k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	switch {
	case it.needle == "":
		return false
	case k.Key == flatte.KeyEnter:
		s.pressNeedle(cl, it, fx)
	case k.Mod != 0:
		return false
	case it.foldsNeedles():
		open := *cl.needleFold(it.needle)
		if k.Key != flatte.KeyRight && k.Key != flatte.KeyLeft || open == (k.Key == flatte.KeyRight) {
			return false
		}
		s.pressNeedle(cl, it, fx)
	case k.Key == flatte.KeyDelete || k.Key == flatte.KeyBackspace:
		s.dismissNeedle(cl.reviewID(), it.needle)
	default:
		return false
	}
	return true
}

// openNeedle shows the finding id of cl in its diff, its change picked
// (comment: and begins a comment on it).
func (s *State) openNeedle(cl *changeList, id string, comment bool, fx flatte.Effects[State]) {
	f := cl.needleOf(id)
	if f == nil {
		return
	}
	at := f.at[0].path
	i := cl.rowOf(at)
	if f.gone && comment {
		s.commentOnGone(cl, f)
		return
	}
	if i < 0 {
		if f.gone {
			s.notice = needleMoved
		}
		return
	}
	s.openChange(cl, i, fx)
	cl.selectNeedle(id) // where the user comes back to
	if dv := s.diffs[diffKey(cl.rows[i].path, cl.reviewRev())]; dv != nil {
		dv.needle = &needleLanding{id, comment}
		s.landNeedle(dv)
	}
}

// landNeedle shows the finding dv was opened for, once it is compared.
func (s *State) landNeedle(dv *diffView) {
	to := dv.needle
	if to == nil || dv.loading || !dv.computed {
		return
	}
	dv.needle = nil
	i := slices.IndexFunc(dv.needles, func(f diffNeedle) bool { return f.id == to.id })
	if i < 0 {
		s.notice = needleMoved
		return
	}
	f := dv.needles[i]
	if on := dv.changeWith(f.at); on >= 0 {
		s.showReviewHunk(dv, on)
	}
	for _, r := range s.diffRows(dv) {
		if r.Kind == diff.Fold && r.B <= f.at.Line && f.at.Line < r.B+r.N {
			s.openFold(dv, r)
			break
		}
	}
	s.jumpToDiffLine(dv, f.at.Line, true)
	if to.comment {
		s.commentOnNeedle(dv, f)
	}
}

// changeWith is the first of dv's changes with lines at (-1: none).
func (dv *diffView) changeWith(at anchor.Span) int {
	return slices.IndexFunc(dv.hunks(), func(h reviewHunk) bool {
		return dv.ops[h.from].B0 < at.Line+at.N && at.Line < dv.ops[h.to-1].B1
	})
}

// commentOnNeedle begins a comment on f's lines with its words.
func (s *State) commentOnNeedle(dv *diffView, f diffNeedle) {
	c := newCommentOn(dv, chosenLines{from: f.at.Line, to: f.at.Line + f.at.N - 1})
	s.commentOn(c, chosenLines{from: f.at.Line, to: f.at.Line + f.at.N - 1})
	s.beginComment(f.words)
}

// beginComment has the comment just opened, if it is new, start with words.
func (s *State) beginComment(words string) {
	if b := &s.commentBox; s.comment(b.c.ID) == nil { // not a draft there already
		b.start = words + ". "
		b.text.SetValue(b.start)
		b.text.MoveTo(len(b.start))
	}
}

// needleHere is the finding a command is about: the one selected on the page,
// or in a change picked in the diff.
func (s *State) needleHere() (review, id string, ok bool) {
	if dv := s.shownDiff(); dv != nil {
		f, ok := dv.needlePicked()
		return dv.review, f.id, ok
	}
	if cl := s.shownChanges(); cl != nil && cl.brief.at == "" {
		if it, ok := cl.selected(); ok && it.needle != "" && !it.foldsNeedles() {
			return cl.reviewID(), it.needle, true
		}
	}
	return "", "", false
}

// needlePicked is the first finding in the changes picked in dv.
func (dv *diffView) needlePicked() (f diffNeedle, ok bool) {
	if len(dv.needles) == 0 || dv.pickCount() == 0 {
		return f, false
	}
	hs := dv.hunks()
	for _, f := range dv.needles {
		if i := dv.changeWith(f.at); i >= 0 && dv.hunkPicked(hs[i]) {
			return f, true
		}
	}
	return f, false
}

// needleUnder is the finding whose line a press on dv's body is on, or, with
// no press there, the one in what is picked.
func (s *State) needleUnder(v paneView, dv *diffView, press flatte.MouseEvent) (f diffNeedle, ok bool) {
	if len(dv.needles) == 0 {
		return f, false
	}
	if press.Target == "" {
		return dv.needlePicked()
	}
	_, y := press.Point()
	rows, i := s.diffRowsAt(dv, s.sideBySideAt(v.body.W)), int(dv.pos+y-float64(press.TargetRect.Y))
	if i < 0 || i >= len(rows) || rows[i].Kind == diff.Remark || rows[i].Kind == diff.Note || rows[i].Kind == diff.Fold {
		return f, false
	}
	at := slices.IndexFunc(dv.needles, func(f diffNeedle) bool { return rows[i].B >= f.at.Line && rows[i].B < f.at.Line+f.at.N })
	if at < 0 {
		return f, false
	}
	return dv.needles[at], true
}

// needleMenu is what can be done with a finding, besides going to it.
func needleMenu(review, id string) []flatte.MenuItem {
	return []flatte.MenuItem{action(actNeedleComment, review+"\x00"+id, "Comment…"), action(actNeedleDismiss, review+"\x00"+id, "Not a Problem")}
}

// needleRowMenu is the menu over row k of the page.
func (s *State) needleRowMenu(cl *changeList, k int) []flatte.MenuItem {
	if cl == nil || k < 0 || k >= len(cl.items) || cl.items[k].needle == "" || cl.items[k].foldsNeedles() {
		return nil
	}
	return needleMenu(cl.reviewID(), cl.items[k].needle)
}

// needleAction runs an item of needleMenu.
func (s *State) needleAction(act, arg string, fx flatte.Effects[State]) {
	review, id, _ := strings.Cut(arg, "\x00")
	if act == actNeedleDismiss {
		s.dismissNeedle(review, id)
		return
	}
	if dv := s.shownDiff(); dv != nil && dv.review == review {
		if i := slices.IndexFunc(dv.needles, func(f diffNeedle) bool { return f.id == id }); i >= 0 {
			s.commentOnNeedle(dv, dv.needles[i])
		}
		return
	}
	if cl := s.reviewPageOf(review); cl != nil {
		s.openNeedle(cl, id, true, fx)
	}
}

// dismissNeedle takes a finding off the list as not a problem, until its text
// is another.
func (s *State) dismissNeedle(review, id string) {
	path, mark, ok := strings.Cut(id, "\x00")
	if !ok || review == "" {
		return
	}
	s.markReviewed(acceptedKey(review, path), []string{mark})
	s.needlesChanged(review)
	s.notice = "Not a problem" + s.undoHint()
}

// undoHint ends a notice of something Undo takes back.
func (s *State) undoHint() string {
	if c := s.chord(mUndo); c != "" {
		return " · " + c + " to undo"
	}
	return ""
}

// dismissHere is the command.
func (s *State) dismissHere() {
	if review, id, ok := s.needleHere(); ok {
		s.dismissNeedle(review, id)
		return
	}
	s.notice = "Select something under Look at first"
}

// reviewMark is what Undo takes back in a review: marks set at once, under
// an acceptedKey.
type reviewMark struct {
	key     string
	marks   []string
	comment *restore.Comment // or a comment the user was done with (nil: not one)
}

// markReviewed sets marks under key (acceptedKey), for Undo to take back.
func (s *State) markReviewed(key string, marks []string) {
	acc := s.acceptedOf(key)
	var set []string
	for _, m := range marks {
		if !acc[m] {
			acc[m] = true
			set = append(set, m)
		}
	}
	if len(set) == 0 {
		return
	}
	s.canUndo(reviewMark{key: key, marks: set})
}

// canUndo has Undo take m back.
func (s *State) canUndo(m reviewMark) {
	s.agents.marked = append(s.agents.marked, m)
	s.agents.marked = s.agents.marked[max(len(s.agents.marked)-maxUndone, 0):]
}

// lastMarked is the last thing Undo can take back in review (-1: nothing).
func (s *State) lastMarked(review string) int {
	for i, m := range slices.Backward(s.agents.marked) {
		if of, _, _ := strings.Cut(m.key, "\x00"); review != "" && of == review && (m.comment != nil || slices.ContainsFunc(m.marks, func(mark string) bool { return s.agents.accepted[m.key][mark] })) {
			return i
		}
	}
	return -1
}

// undoReviewed takes back the last accepting, or dismissing, in the review
// shown, and shows the change it was about.
func (s *State) undoReviewed(fx flatte.Effects[State]) {
	review := s.reviewSession()
	i := s.lastMarked(review)
	if i < 0 {
		return
	}
	m := s.agents.marked[i]
	s.agents.marked = slices.Delete(s.agents.marked, i, i+1)
	if m.comment != nil {
		_, m.comment.Path, _ = strings.Cut(m.key, "\x00") // as it is called now
		s.agents.comments = append(s.agents.comments, *m.comment)
		s.commentsChanged(review)
		s.notice = "The comment is back"
		return
	}
	for _, mark := range m.marks {
		delete(s.agents.accepted[m.key], mark)
	}
	s.needlesChanged(review)
	_, path, _ := strings.Cut(m.key, "\x00")
	s.notice = "To review again: " + baseName(path)
	dv, cl := s.shownDiff(), s.reviewPageOf(review)
	switch {
	case dv == nil:
	case dv.path == path && dv.computed:
		if k := slices.IndexFunc(dv.hunkKeys(), func(key string) bool { return slices.Contains(m.marks, key) }); k >= 0 {
			s.showReviewHunk(dv, k)
		}
	case cl != nil && cl.rowOf(path) >= 0:
		s.showStop(cl, reviewStop{row: cl.rowOf(path), key: m.marks[0]}, true, fx)
	}
}

// keepPagePlace runs fn, which changes the rows of cl's page, and scrolls so
// that the file at the top of the view, when the user has scrolled to the
// files, stays where it is.
func (s *State) keepPagePlace(cl *changeList, fn func()) {
	first := slices.IndexFunc(cl.items, changeItem.isFile)
	_, above, _ := s.briefSpan(idBrief)
	if s.shownChanges() != cl || first < 0 || cl.scroll.at <= above+float64(cl.lineOf(first)) {
		fn()
		return
	}
	_, content := s.glideLines(idChangesView, idChangesContent)
	per := max((content-above)/float64(max(cl.lineOf(len(cl.items)), 1)), 1)
	if s.line <= 0 {
		per = 1 // a terminal's rows are its lines
	}
	at := first + sort.Search(len(cl.items)-first, func(i int) bool { return above+float64(cl.lineOf(first+i))*per >= cl.scroll.at })
	for at = min(at, len(cl.items)-1); !cl.items[at].isFile(); at-- { // the first file is one
	}
	path, was, wasFirst := cl.items[at].path, cl.lineOf(at), cl.lineOf(first)
	fn()
	now := slices.IndexFunc(cl.items, func(it changeItem) bool { return it.isFile() && it.path == path })
	if now < 0 { // it went: the files as a whole stay
		was, now = wasFirst, slices.IndexFunc(cl.items, changeItem.isFile)
	}
	if now >= 0 {
		cl.scroll.at = max(cl.scroll.at+float64(cl.lineOf(now)-was)*per, 0)
	}
}

// needleRow is item k of the page, one of the group's.
func (s *State) needleRow(v paneView, cl *changeList, k int, selected, focused bool) layout.Node {
	it, id := cl.items[k], v.id(needlePrefix)+strconv.Itoa(k)
	if it.foldsNeedles() {
		row := kit.ListRow{ID: id, Title: it.title, Disclosure: kit.DisclosureClosed, Selected: selected, Active: focused}
		if *cl.needleFold(it.needle) {
			row.Disclosure = kit.DisclosureOpen
		}
		return row.Layout()
	}
	f := cl.needleOf(it.needle)
	if f == nil {
		return nil
	}
	name := f.path
	if i := cl.rowOf(f.path); i >= 0 {
		name = cl.rows[i].Path // as the files below it are named
	}
	line := ":" + strconv.Itoa(f.StartLine)
	if f.gone {
		line = ", about an earlier version"
	}
	mark := layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(1), Access: layout.Access{Role: layout.AccessHidden}}, Text: f.glyph(), Style: needleStyle}
	if f.by != "" { // it is wider than a cell where the text is large
		mark.W, mark.Style.Color = layout.Size{}, layout.ColorSecondary
	}
	row := kit.ListRow{
		ID: id, Title: f.says(), Detail: name + line, Selected: selected, Active: focused, Tooltip: f.Evidence,
		Leading:  []layout.Node{mark},
		Trailing: []layout.Node{kit.Action{ID: id + needleDismiss, Icon: layout.IconClose, Tooltip: "Not a Problem"}.Layout()},
	}
	short := row
	short.Detail = path.Base(name) + line
	bare := row // the words come first: with no room for the file's name the tooltip has it
	bare.Detail, bare.Tooltip = "", name+line+"\n"+f.Evidence
	return layout.Fit{Preferred: row.Layout(), Measure: row.Natural(), Fallback: layout.Fit{Preferred: short.Layout(), Measure: short.Natural(), Fallback: bare.Layout()}}
}

// needleNote is the quiet line that ends the group.
func needleNote(text string) layout.Node {
	return layout.Row{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: text, Style: layout.TextStyle{Role: layout.TextMeta}, Truncate: true},
	}}
}

var needleStyle = layout.TextStyle{Bold: true, Color: layout.ColorWarning}

// needleNodes are the places of the marks in view, which say what they mark.
func (v paneView) needleNodes(dv *diffView, g bool) []layout.Node {
	if len(dv.needles) == 0 || dv.loading || dv.err != nil || !dv.computed {
		return nil
	}
	width := max(v.body.W, 20)
	x := 2*dv.numberWidth() + 2
	if v.state.sideBySideAt(v.body.W) {
		x = (width-1)/2 + dv.numberWidth() + 2
	}
	first := map[int]int{} // line → the first finding there
	for i, f := range slices.Backward(dv.needles) {
		first[f.at.Line] = i
	}
	var out []layout.Node
	rows, top := v.state.viewDiffRows(dv), int(dv.pos)
	for k := top; k < min(top+max(v.rows, 1)+1, len(rows)); k++ {
		if r := rows[k]; r.Kind == diff.Same || r.Kind == diff.Changed || r.Kind == diff.Added {
			if i, ok := first[r.B]; ok {
				y := float64(k) - dv.pos
				if n := v.markNode(idNeedleMark+strconv.Itoa(i), x, y, y+1, dv.needles[i].says, layout.AccessImage, g); n != nil {
					out = append(out, n)
				}
			}
		}
	}
	return out
}

// needleMouse has a press or the wheel over a mark be the diff's beneath it.
func (s *State) needleMouse(m *flatte.MouseEvent) bool {
	if _, ok := rowOf(m.Target, idNeedleMark); ok {
		m.Target, m.TargetRect = idEditorBody, s.editorBody
	}
	return false
}

// needleLines are the lines of dv with something to look at, and their marks.
func (dv *diffView) needleLines() map[int]string {
	if len(dv.needles) == 0 {
		return nil
	}
	out := make(map[int]string, len(dv.needles))
	for _, f := range slices.Backward(dv.needles) { // the first there is
		out[f.at.Line] = f.glyph
	}
	return out
}

// needleStops are the changes of cl with something to look at, by their file's
// path and their mark.
func (cl *changeList) needleStops() map[string]bool {
	out := map[string]bool{}
	for _, f := range slices.Concat(cl.needles.open, cl.needles.asked) {
		for _, at := range f.at {
			for _, key := range at.keys {
				out[at.path+"\x00"+key] = true
			}
		}
	}
	return out
}

// acceptedNeedles says, after changes were accepted with something to look at
// in them (was: what was open before), that it went with them.
func (s *State) acceptedNeedles(cl *changeList, was []finding) {
	if cl == nil {
		return
	}
	var gone []finding
	for _, f := range was {
		if cl.needleOf(f.id()) == nil {
			gone = append(gone, f)
		}
	}
	if n := len(gone); n > 0 {
		what := gone[0].says()
		if n > 1 {
			what = strconv.Itoa(n) + " things to look at"
		}
		s.notice = "Accepted with: " + what + s.undoHint()
	}
}
