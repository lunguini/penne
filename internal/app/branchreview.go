package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// Reviewing a branch: the review of an agent session's changes (review.go),
// of what a branch has since it left another (vcs.CompareBranch). The branch
// need not be checked out: both sides of its diffs are commits then, and
// they do not change (changeList.fixed). The one that is can have what is not
// committed in it too, and its files are followed as a session's are.
//
// The user's marks are kept under the branch's name (branchReviewID) and
// name each change by its text (movedKeys), so a push or a rebase leaves
// reviewed what it did not change, and what the branch had when the user last
// looked (restore.BranchReview.Seen) tells what is new.

// reviewSep parts a branch review's key: the folder, then its ID.
const reviewSep = "\x00review:"

// maxBranchReviews is how many branches' marks are kept, those looked at
// last; one with comments always is.
const maxBranchReviews = 30

// onlyNew narrows a page to the files with changes new since the last look.
const onlyNew = "new"

// branchReview is what a list of changes knows of the branch it reviews.
type branchReview struct {
	id   string // restore.BranchReviewID
	ref  string // the branch, a full ref
	base string // what the user compares it with ("": the main branch)
	work bool   // with what is not committed, when it is checked out

	got      vcs.BranchRange
	inWork   bool              // got's files are the working tree's
	standing *vcs.BaseStanding // against its base (nil: not known yet)

	// only is what the page is narrowed to: "" nothing, onlyNew, or a
	// commit's hash, files being that commit's.
	only  string
	files map[string]bool

	// before is what the branch had when the user last looked, before the
	// commits listed came (nil: never), fresh the changes of each file
	// (by its path from the top, the beginnings of their marks) that it had not, and looked that the user was here since they did.
	before *restore.BranchReview
	fresh  map[string]map[string]bool
	looked bool

	pull  pullState
	asked *askedPull // the pull request it is a review of (pullreview.go; nil: a branch)
	row   float64    // a row of the page and
	head  float64    // a group's divider, in lines (0: not laid out yet)
}

// fixed reports a list of two commits: no file on disk or open buffer has
// anything to do with it.
func (cl *changeList) fixed() bool { return cl.branch != nil && !cl.branch.inWork }

// news is how many changes are new since the last look.
func (br *branchReview) news() int {
	n := 0
	for _, k := range br.fresh {
		n += len(k)
	}
	return n
}

// shows reports row i as one of those the page is narrowed to.
func (cl *changeList) shows(i int) bool {
	br := cl.branch
	switch {
	case br == nil || br.only == "":
		return true
	case br.only == onlyNew:
		return len(br.fresh[cl.rows[i].Path]) > 0
	}
	return br.changed(cl.rows[i].Change)
}

// changed reports c as one of the files of the commit chosen, by either name.
func (br *branchReview) changed(c vcs.Change) bool {
	return br.files[c.Path] || c.From != "" && br.files[c.From]
}

// sides read file c as it is in the two commits. What is not there though
// git lists it (a submodule) is an error: it was not compared.
func (br *branchReview) sides(c vcs.Change) (base func(context.Context) (diffSide, error), right func(context.Context) (vcs.Base, error)) {
	top, fork, tip := br.got.Top, br.got.Fork, br.got.Tip
	show := func(ctx context.Context, name, rev string, gone vcs.Status) (vcs.Base, error) {
		at, err := vcs.ShowAt(ctx, top, name, rev)
		if err == nil && at.New != (c.Status == gone) {
			err = errors.New(c.Path + " is not as git lists it")
		}
		return at, err
	}
	return func(ctx context.Context) (diffSide, error) {
			at, err := show(ctx, cmp.Or(c.From, c.Path), fork, vcs.Added)
			return diffSide{base: at}, err
		}, func(ctx context.Context) (vcs.Base, error) {
			return show(ctx, c.Path, tip, vcs.Deleted)
		}
}

// branchReviewID is the ID of the review of the branch at ref, of the
// repository at dir. A branch and its remote's of the same name are one: what
// was reviewed before it was checked out is reviewed after.
func (s *State) branchReviewID(dir, ref string, remotes []string) string {
	name := shortRef(ref)
	if strings.HasPrefix(ref, refsRemote) {
		if remote, rest, _ := strings.Cut(name, "/"); remote == "origin" || len(remotes) == 1 {
			name = rest
		}
	}
	return s.namedReviewID(dir, name)
}

// namedReviewID is the ID of the review of what is called name in the
// repository at dir.
func (s *State) namedReviewID(dir, name string) string {
	if rel, ok := within(s.rootAbs(), dir); ok && rel != "" && rel != "." {
		name = rel + ":" + name
	}
	return restore.BranchReviewID(name)
}

// branchReviewName is the branch a review's ID is of.
func branchReviewName(id string) string { return id[strings.LastIndexByte(id, ':')+1:] }

// branchReviewDir is where the repository of a review's ID is, from the
// project's folder ("": there).
func branchReviewDir(id string) string {
	dir, _ := strings.CutSuffix(strings.TrimPrefix(id, restore.BranchReviewID("")), branchReviewName(id))
	return strings.TrimSuffix(dir, ":")
}

// reviewRef opens the review of the branch at ref, of the project's
// repository.
func (s *State) reviewRef(ref string, fx flatte.Effects[State]) {
	info := &s.branches.info
	if ref == refHead {
		if info.Detached || info.Branch == "" {
			s.notice = "No branch is checked out"
			return
		}
		ref = refsLocal + info.Branch
	}
	s.openTab(changesTab(s.startBranchReview(s.project(), ref, info.Remotes, fx).key()), true, fx)
}

// reviewDir is the repository's folder dir as reviews are kept by it.
func (s *State) reviewDir(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if realPath(dir) == realPath(s.rootAbs()) {
		return s.rootAbs()
	}
	return dir
}

// startBranchReview is the review of the branch at ref, being read.
func (s *State) startBranchReview(dir, ref string, remotes []string, fx flatte.Effects[State]) *changeList {
	dir = s.reviewDir(dir)
	cl, _ := s.branchPage(dir, s.branchReviewID(dir, ref, remotes), ref)
	s.loadChanges(cl, fx)
	return cl
}

// branchPage is the page of review id, of ref in the repository at dir: the
// one there is, or (opened) a new one that knows what was seen before. It is
// the caller's to read.
func (s *State) branchPage(dir, id, ref string) (cl *changeList, opened bool) {
	rec := s.reviewed[id]
	if rec == nil {
		rec = &restore.BranchReview{ID: id, Last: s.deps.now()}
		if s.reviewed == nil {
			s.reviewed = map[string]*restore.BranchReview{}
		}
		s.reviewed[id] = rec
		s.pruneBranchReviews()
	}
	rec.Ref = ref
	cl = &changeList{dir: dir, branch: &branchReview{id: id, ref: ref, base: rec.Base, work: true}}
	if had := s.changes[cl.key()]; had != nil {
		had.branch.ref = ref
		return had, false
	}
	if rec.Seen != nil {
		cl.branch.before = new(*rec)
	}
	s.changes[cl.key()] = cl
	return cl, true
}

// reopenBranchReview is startBranchReview of one reviewed before.
func (s *State) reopenBranchReview(dir, id string, fx flatte.Effects[State]) {
	rec := s.reviewed[id]
	if rec == nil {
		s.notice = "The review of " + branchReviewName(id) + " is not kept any more"
		return
	}
	if p, ok := vcs.ParsePull(rec.Pull); ok {
		s.openTab(changesTab(s.reviewPull(dir, p, fx).key()), true, fx)
		return
	}
	s.openTab(changesTab(s.startBranchReview(dir, rec.Ref, s.branches.info.Remotes, fx).key()), true, fx)
}

// loadBranchReview reads cl's branch off the loop, keeping what was listed on
// screen until it lands.
func (s *State) loadBranchReview(cl *changeList, fx flatte.Effects[State]) {
	br := cl.branch
	root, key, dir, ref, base, work := s.root, cl.key(), cl.dir, br.ref, br.base, br.work
	if base == "" && br.asked != nil {
		base = br.asked.base
	}
	cl.listing = true
	type listing struct {
		got    vcs.BranchRange
		rows   []changeRow
		stamps map[string]workspace.FileStamp
	}
	flatte.Latest(fx, "changes.load:"+key,
		func(ctx context.Context) (listing, error) {
			got, err := vcs.CompareBranch(ctx, dir, ref, base, work)
			if err != nil {
				return listing{got: got}, err
			}
			l := listing{got: got, rows: changeRows(vcs.ChangeSet{Top: got.Top, Files: got.Files}, realPath(root))}
			if work && got.Current {
				l.stamps = stampRows(root, l.rows)
			}
			return l, ctx.Err()
		},
		func(s *State, l listing, err error) {
			if s.root != root || s.changes[key] != cl {
				return // the workspace changed, or the tab closed
			}
			cl.err, cl.listing = err, false
			if err != nil {
				if !cl.loaded {
					cl.brief.at = idBriefBase // the one thing to do about it
				}
				return
			}
			if cl.loaded && br.got.Tip != l.got.Tip && br.looked { // what is new is new to who saw that
				br.before, br.looked = new(*s.reviewed[br.id]), false
			}
			if br.got.Tip != l.got.Tip || br.got.BaseTip != l.got.BaseTip {
				br.standing = nil
			}
			br.got, br.inWork = l.got, work && l.got.Current
			cl.set = vcs.ChangeSet{Top: l.got.Top, Base: l.got.Fork, Branch: br.refName(ref), Files: l.got.Files, Unpaired: l.got.Unpaired}
			was := cl.rows
			cl.rows, cl.stamps, cl.loaded = l.rows, l.stamps, true
			s.setRenames(cl.reviewRev(), s.rowRenames(cl.reviewRev(), cl.rows), fx)
			s.carryNames(cl, was)
			if br.only != "" && br.only != onlyNew && br.commit(br.only) == nil {
				br.only, br.files = "", nil // rebased away
			}
			cl.arrange()
			s.listComments(br.id)
			s.loadChangeSymbols(cl, fx)
			s.loadStanding(cl, fx)
		})
}

// loadStanding asks, off the loop, how the branch stands against its base:
// trying the merge can take longer than reading the branch.
func (s *State) loadStanding(cl *changeList, fx flatte.Effects[State]) {
	br := cl.branch
	if br.standing != nil {
		return
	}
	top, tip, base := br.got.Top, br.got.Tip, br.got.BaseTip
	flatte.Latest(fx, "review.standing:"+cl.key(),
		func(ctx context.Context) (vcs.BaseStanding, error) { return vcs.StandingOf(ctx, top, tip, base) },
		func(_ *State, st vcs.BaseStanding, err error) {
			if br.got.Tip != tip || br.got.BaseTip != base {
				return
			}
			if err != nil {
				st = vcs.BaseStanding{Behind: -1} // not known
			}
			br.standing = &st
		})
}

// commit is one of the branch's commits, by its hash (nil: not one).
func (br *branchReview) commit(hash string) *vcs.RangeCommit {
	if i := slices.IndexFunc(br.got.Commits, func(c vcs.RangeCommit) bool { return c.Hash == hash }); i >= 0 {
		return &br.got.Commits[i]
	}
	return nil
}

// followBranchReviews lists again the reviews whose branch, or what it is
// compared with, is at another commit than they have: a push fetched, a
// commit, a rebase.
func (s *State) followBranchReviews(fx flatte.Effects[State]) {
	info := &s.branches.info
	var at map[string]string
	for _, cl := range s.changes {
		br := cl.branch
		if br == nil || !cl.loaded || cl.listing || cl.set.Top != info.Top {
			continue
		}
		if at == nil {
			at = map[string]string{}
			for _, b := range info.Local {
				at[refsLocal+b.Name] = b.Commit
			}
			for _, b := range slices.Concat(info.Remote, info.Followed) {
				at[refsRemote+b.Name] = b.Commit
			}
		}
		if br.asked != nil { // it moves when it is fetched; what the user compares it with may too
			at[br.ref], at[br.got.Base] = br.got.Tip, cmp.Or(at[br.got.Base], br.got.BaseTip)
		}
		head := !info.Detached && br.ref == refsLocal+info.Branch
		if at[br.ref] != br.got.Tip || at[br.got.Base] != br.got.BaseTip || head != br.got.Current {
			s.loadChanges(cl, fx)
		}
	}
}

// seenKey is how much of a change's mark BranchReview.Seen keeps.
const seenKey = 8

// seenKeys are the marks of row r's changes as Seen has them: a new name is
// one too.
func seenKeys(r changeRow, review *fileReview) []string {
	if r.From == "" {
		return review.keys
	}
	sum := sha256.Sum256([]byte("renamed " + r.From))
	return append(slices.Clip(review.keys), hex.EncodeToString(sum[:seenKey]))
}

// branchRead counts what is new in a branch review whose files were just
// read.
func (s *State) branchRead(cl *changeList) {
	br := cl.branch
	if br == nil {
		return
	}
	br.fresh = nil
	if br.before == nil {
		return
	}
	br.fresh = map[string]map[string]bool{}
	for _, r := range cl.rows {
		review := cl.reviews[r.path]
		if review == nil {
			continue
		}
		seen := map[string]bool{}
		was := br.before.Seen[r.Path]
		if was == "" { // what was looked at under its old name was looked at
			was = br.before.Seen[r.From]
		}
		for k := range slices.Chunk([]byte(was), seenKey) {
			seen[string(k)] = true
		}
		fresh := seenSet(seenKeys(r, review))
		maps.DeleteFunc(fresh, func(key string, _ bool) bool { return seen[key] })
		if len(fresh) > 0 {
			br.fresh[r.Path] = fresh
		}
	}
	if br.only == onlyNew && len(br.fresh) == 0 {
		br.only = ""
	}
}

// noteLook keeps what the review on show has as looked at: the user did
// something there, with all of a branch read, or a file of a session's.
func (s *State) noteLook() {
	if dv := s.shownDiff(); dv != nil {
		s.lookAt(dv)
	}
	id := s.reviewSession()
	if !restore.IsBranchReview(id) {
		return
	}
	cl := s.reviewPageOf(id)
	if cl == nil || cl.branch.looked || cl.err != nil || cl.listing || cl.reviews == nil || cl.reviewsRev != cl.reviewRev() || s.notReviewed(cl, false).unread > 0 {
		return
	}
	cl.branch.looked = true
	rec := s.reviewed[id]
	if rec == nil {
		return
	}
	rec.Tip, rec.Last, rec.Seen = cl.branch.got.Tip, s.deps.now(), map[string]string{}
	for _, r := range cl.rows {
		var keys strings.Builder
		if review := cl.reviews[r.path]; review != nil {
			for _, key := range seenKeys(r, review) {
				keys.WriteString(key[:seenKey])
			}
		}
		if keys.Len() > 0 {
			rec.Seen[r.Path] = keys.String()
		}
	}
}

// narrowReview shows only what's files, or all of them when it does already.
func (s *State) narrowReview(cl *changeList, what string) {
	br := cl.branch
	if br.only == what {
		what = ""
	}
	br.only, br.files = what, nil
	if c := br.commit(what); c != nil {
		br.files = make(map[string]bool, len(c.Files))
		for _, f := range c.Files {
			br.files[f] = true
		}
	}
	cl.touched = false // the first of them is selected
	cl.arrange()
}

// setReviewBase compares cl's branch with another ("": the main branch).
func (s *State) setReviewBase(cl *changeList, base string, fx flatte.Effects[State]) {
	br := cl.branch
	if br.asked != nil && base == br.asked.base {
		base = "" // its own
	}
	br.base = base
	if rec := s.reviewed[br.id]; rec != nil {
		rec.Base = base
	}
	br.before, br.fresh, br.looked = nil, nil, false // it is another comparison
	if br.only == onlyNew {
		br.only = ""
	}
	s.loadChanges(cl, fx)
}

// keptBranches are the branches reviewed, to keep with the workspace.
func (s *State) keptBranches() []restore.BranchReview {
	var out []restore.BranchReview
	for _, id := range slices.Sorted(maps.Keys(s.reviewed)) {
		out = append(out, *s.reviewed[id])
	}
	return out
}

// restoreBranches adds the branches kept with the workspace. A review opened
// before they were read goes on from what is known of it.
func (s *State) restoreBranches(kept []restore.BranchReview, fx flatte.Effects[State]) {
	if s.reviewed == nil {
		s.reviewed = map[string]*restore.BranchReview{}
	}
	for _, rec := range kept {
		if had := s.reviewed[rec.ID]; had != nil {
			rec.Ref = had.Ref
		}
		s.reviewed[rec.ID] = &rec
		for _, cl := range s.changes {
			if cl.reviewID() == rec.ID && !cl.branch.looked {
				if cl.branch.base = rec.Base; rec.Seen != nil {
					cl.branch.before = new(rec)
				}
				if cl.branch.asked == nil || !cl.branch.asked.fetching { // else it is, once it is here
					s.loadChanges(cl, fx)
				}
			}
		}
	}
	s.dropOldPulls(fx)
}

// pruneBranchReviews forgets the marks of the branches not looked at for
// longest, when there are many.
func (s *State) pruneBranchReviews() {
	recs := slices.SortedFunc(maps.Values(s.reviewed), func(a, b *restore.BranchReview) int {
		return cmp.Or(b.Last.Compare(a.Last), strings.Compare(a.ID, b.ID))
	})
	for _, rec := range recs[min(maxBranchReviews, len(recs)):] {
		if all, _ := s.commentCount(rec.ID); all == 0 && s.messageOf(rec.ID) == nil && s.reviewPageOf(rec.ID) == nil {
			delete(s.reviewed, rec.ID)
			s.dropMarks(rec.ID)
		}
	}
}

func (s *State) dropMarks(id string) {
	s.dropOpinions(id)
	maps.DeleteFunc(s.agents.accepted, func(key string, _ map[string]bool) bool {
		of, _, _ := strings.Cut(key, "\x00")
		return of == id
	})
}

// dropBranchReviews forgets this workspace's branch reviews, as another is
// opened: a branch there may have the same name.
func (s *State) dropBranchReviews() {
	for id := range s.reviewed {
		s.dropMarks(id)
	}
	s.reviewed = nil
	for _, cl := range s.changes {
		if cl.branch != nil && cl.branch.asked != nil { // its refs go when this workspace is opened again
			s.shared().pulls.hold(pullHeldKey(cl.dir, cl.branch.asked.Number), -1)
		}
	}
	s.agents.comments = slices.DeleteFunc(s.agents.comments, func(c restore.Comment) bool { return restore.IsBranchReview(c.Session) })
	s.agents.messages = slices.DeleteFunc(s.agents.messages, func(m restore.Message) bool { return restore.IsBranchReview(m.Session) })
	s.agents.opinions = slices.DeleteFunc(s.agents.opinions, func(o restore.Opinion) bool { return restore.IsBranchReview(o.Review) })
}

// measureBranchReview keeps how tall the shown branch review's rows are, and
// where its brief's controls are.
func (s *State) measureBranchReview(points map[string]layout.PointRect) {
	cl := s.shownChanges()
	if cl == nil || cl.branch == nil {
		return
	}
	br := cl.branch
	if s.line <= 0 {
		br.row, br.head = 1, 1
		return
	}
	for id := range s.pointRects {
		if strings.HasPrefix(id, idBrief+".") {
			delete(s.pointRects, id) // a control gone since
		}
	}
	for id, r := range points {
		if strings.HasPrefix(id, idBrief+".") {
			s.pointRects[id] = r
		}
	}
	for _, it := range cl.items {
		id := changeRowPrefix + strconv.Itoa(it.row)
		if r, ok := points[id]; ok && it.isFile() {
			br.row = r.H / s.line
			break
		}
	}
	if r, ok := points[idReviewGroup]; ok {
		br.head = r.H / s.line
	}
}

// windowedItems is how many items a branch review lists whole: past it only
// the rows near the view are laid out.
const windowedItems = 60

// windowMargin is how many lines past the view are laid out each way.
const windowMargin = 6

// pageWindow leaves out the rows of a long branch review that are far from
// the view, holding their room.
type pageWindow struct {
	s        *State
	br       *branchReview // nil: every row is laid out
	y        float64       // the next item's top, in lines
	from, to float64       // what is laid out
	left     float64       // the lines left out since the last row
}

// windowAt is the window over n rows of cl's page that begin at line y.
func (s *State) windowAt(cl *changeList, n int, y float64) *pageWindow {
	w := &pageWindow{s: s}
	view, _ := s.glideLines(idChangesView, idChangesContent)
	if cl.branch == nil || n <= windowedItems || view <= 0 || cl.branch.row <= 0 {
		return w
	}
	w.br, w.y = cl.branch, y
	w.from, w.to = cl.scroll.at-windowMargin, cl.scroll.at+view+windowMargin
	return w
}

func (s *State) reviewWindow(cl *changeList) *pageWindow {
	_, y, _ := s.briefSpan(idBrief)
	return s.windowAt(cl, len(cl.items), y)
}

// passes goes past a row h lines tall, and reports whether to leave it out.
func (w *pageWindow) passes(h float64) bool {
	top := w.y
	w.y += h
	if w.br == nil || w.y > w.from && top < w.to {
		return false
	}
	w.left += h
	return true
}

// skips reports item k of cl as one to leave out.
func (w *pageWindow) skips(cl *changeList, k int) bool {
	if w.br == nil {
		return false
	}
	it, h := cl.items[k], w.br.row
	if it.group && k > 0 {
		h += cmp.Or(w.br.head, w.br.row)
	} else if it.group {
		h += w.br.row
	}
	if it.note != "" {
		h += w.br.row
	}
	if it.isFile() {
		h += w.br.row * float64(min(len(cl.symbols[it.path]), overviewMax))
	}
	return w.passes(h)
}

// gap holds the room of what was left out since it was last asked.
func (w *pageWindow) gap() []layout.Node {
	if w.left == 0 {
		return nil
	}
	n := w.s.spacerLines(w.left)
	w.left = 0
	return []layout.Node{n}
}
