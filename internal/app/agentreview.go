package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// Reviewing an agent's changes: a diff opened from a session's changes
// list picks a whole change with a click (stageClick, the staging diff's
// picks). The strip under the diff's bar accepts the picked changes
// (marked reviewed for the session, a ✓ in the gutter), rejects them (the
// working copy takes them back: an open buffer as one undo step, saved
// when it was clean; else the file on disk), or comments on them
// (commentbox.go), as on lines picked by their numbers. Accept All and
// Reject All act on the file. A finished session's worktree can be
// removed from its list (cleanupWorktree).

// Layout IDs of the review strip and the changes page's cleanup.
const (
	idReviewBar       = "review.bar"
	idReviewClear     = "review.clear"
	idReviewAccept    = "review.accept"
	idReviewReject    = "review.reject"
	idReviewComment   = "review.comment"
	idReviewAcceptAll = "review.acceptAll"
	idReviewRejectAll = "review.rejectAll"
	idReviewLatest    = "review.latest" // a branch's: the file as the branch is now
	idChangesCleanup  = "changes.cleanup"
)

// reviewing reports a diff reviewing an agent session's changes, the
// working copy against where its work began, or a branch's.
func (dv *diffView) reviewing() bool {
	if dv.treeGone {
		return false
	}
	if dv.ofBranch() {
		_, _, ok := branchRevOf(dv.rev)
		return ok
	}
	_, _, pair := revPair(dv.rev)
	return dv.review != "" && !dv.staging() && !pair && dv.rev != diskRev
}

// reviewHunk is one change of a diff: dv.ops[from:to].
type reviewHunk struct{ from, to int }

// hunksOf are the changes of ops, in order.
func hunksOf(ops []diff.Op) []reviewHunk {
	var out []reviewHunk
	for i := 0; i < len(ops); {
		if ops[i].Kind == diff.Equal {
			i++
			continue
		}
		from, to := diff.Hunk(ops, i)
		out = append(out, reviewHunk{from, to})
		i = to
	}
	return out
}

// hunks are dv's changes, in order.
func (dv *diffView) hunks() []reviewHunk { return hunksOf(dv.ops) }

// hunkKey names h, a change of ops between base and work, by where it is
// in the base (which stays as the working copy moves), what it removes and
// what it adds: two changes alike are two keys, and one that changed is
// another. A short hash, as it is kept with the workspace. The diff and the
// list of changes both count with it.
func hunkKey(base, work []string, ops []diff.Op, h reviewHunk) string {
	as, bs := opLines(ops[h.from:h.to])
	sum := sha256.New()
	fmt.Fprintf(sum, "%d\n", ops[h.from].A0)
	for _, i := range as {
		fmt.Fprintf(sum, "-%s\n", base[i])
	}
	for _, j := range bs {
		fmt.Fprintf(sum, "+%s\n", work[j])
	}
	return hex.EncodeToString(sum.Sum(nil)[:16])
}

// hunkKeys are the keys of every change of ops, in order.
func hunkKeys(base, work []string, ops []diff.Op) []string {
	hs := hunksOf(ops)
	keys := make([]string, len(hs))
	for i, h := range hs {
		keys[i] = hunkKey(base, work, ops, h)
	}
	return keys
}

// hunkKeys are the keys of dv's changes: those its comparison made off the
// loop.
func (dv *diffView) hunkKeys() []string {
	if dv.keys == nil {
		return markKeys(dv.rev)(dv.base.Lines, dv.work, dv.ops)
	}
	return dv.keys
}

// hunkPicked reports h picked: a review picks whole changes, so the first
// line of each side tells.
func (dv *diffView) hunkPicked(h reviewHunk) bool {
	return slices.ContainsFunc(dv.ops[h.from:h.to], func(op diff.Op) bool {
		return op.Kind == diff.Delete && dv.pickA[op.A0] || op.Kind == diff.Insert && dv.pickB[op.B0]
	})
}

// acceptedKey names, in State.agents.accepted, the marks of session's
// review of the diff at path.
func acceptedKey(session, path string) string { return session + "\x00" + path }

// reviewAccepted is the changes accepted in dv's review, by hunkKey.
func (s *State) reviewAccepted(dv *diffView) map[string]bool {
	return s.agents.accepted[acceptedKey(dv.review, dv.path)]
}

// changeLines are the lines, left and right side, of dv's changes with one of
// marks among rows (those on screen), for the gutter: all of them, or (first)
// each change's first.
func (dv *diffView) changeLines(rows []diff.Row, marks map[string]bool, first bool) [2]map[int]bool {
	var out [2]map[int]bool
	if len(marks) == 0 || !dv.computed || !dv.reviewing() {
		return out
	}
	out[0], out[1] = map[int]bool{}, map[int]bool{}
	hs, keys, last := dv.hunks(), dv.hunkKeys(), -1
	for _, r := range rows {
		if i := dv.hunkAt(hs, r); i >= 0 && r.Kind != diff.FormattingFold && marks[keys[i]] && (!first || i != last) {
			last = i
			if r.Kind != diff.Added {
				out[0][r.A] = true
			}
			if r.Kind != diff.Removed {
				out[1][r.B] = true
			}
		}
	}
	return out
}

// reviewBarAt is the strip under a review diff's bar: what is picked (or
// what a click does, and how much is accepted), then the buttons. nil on
// other diffs.
func (s *State) reviewBarAt(v paneView, dv *diffView, g bool) layout.Node {
	if !dv.reviewing() || dv.loading || dv.err != nil || !dv.computed {
		return nil
	}
	hs, keys, acc := dv.hunks(), dv.hunkKeys(), s.reviewAccepted(dv)
	picked, accepted := 0, 0
	for i, h := range hs {
		if dv.hunkPicked(h) {
			picked++
		}
		if acc[keys[i]] {
			accepted++
		}
	}
	accepts := strconv.Itoa(accepted) + " of " + strconv.Itoa(len(hs)) + " accepted"
	text, tip := "Click a change to pick it · "+accepts, ""
	if n := len(s.newChanges(dv)); n > 0 {
		accepts = newMark + " " + strconv.Itoa(n) + " new " + s.roundSince(dv.review) + " · " + accepts
		text = accepts
	}
	rejectTip, rejectAllTip := "Take the picked changes back out of the file", "Put the file back as it was before the session"
	if dv.committed {
		rejectTip += "; what is committed stays committed"
		rejectAllTip += "; what is committed stays committed"
	}
	if !dv.ofBranch() && s.changedOutside(dv) {
		text, tip = accepts+" · Also changed outside the session's edits", "A formatter, a command or you changed the file too: Reject asks first"
	}
	if cl := s.reviewPageOf(dv.review); dv.ofBranch() && cl != nil && cl.reviewRev() != dv.rev && cl.rowOf(dv.path) >= 0 {
		return pickBar(v, idReviewBar, "The branch has moved on: this is "+branchReviewName(dv.review)+" as it was", "", []pickButton{
			{id: idReviewLatest, label: "Show Latest", tip: "This file in the branch as it is now"},
		}, g)
	}
	if now := s.movedTo(dv); now != "" {
		return pickBar(v, idReviewBar, "Now "+now, "", []pickButton{{id: idReviewLatest, label: "Show It", tip: "The review of the file under the name it has now"}}, g)
	}
	if dv.unsure != "" {
		text, tip = accepts+" · Some changes may not be the session's", dv.unsureWhy()
		rejectTip, rejectAllTip = tip, tip
	}
	var buttons []pickButton
	switch {
	case len(hs) == 0:
		text = "No changes left to review"
	case dv.chosen != nil:
		what := linesName(dv.chosen.span())
		if dv.chosen.old {
			what = "Old " + what
		} else {
			what = strings.ToUpper(what[:1]) + what[1:]
		}
		return pickBar(v, idReviewBar, what+" picked", "", []pickButton{
			{id: idReviewClear, label: "Clear", tip: "Unpick the lines"},
			{id: idReviewComment, label: "Comment…", tip: s.tip("Comment on these lines", mComment)},
		}, g)
	case picked > 0:
		text = strconv.Itoa(picked) + " " + pluralWord(picked, "change", "changes") + " picked"
		buttons = append(buttons,
			pickButton{id: idReviewClear, label: "Clear", tip: "Unpick every change"},
			pickButton{id: idReviewAccept, label: "Accept", tip: "Mark the picked changes reviewed"},
			pickButton{id: idReviewReject, label: "Reject", tip: rejectTip, disabled: dv.unsure != ""},
			pickButton{id: idReviewComment, label: "Comment…", tip: s.tip("Comment on the picked changes", mComment)},
		)
		if f, ok := dv.needlePicked(); ok && picked == 1 { // the pick shows by itself
			return wordsBar(v, idReviewBar, f.says, dv.withoutReject(buttons), g)
		}
		return pickBar(v, idReviewBar, text, tip, dv.withoutReject(buttons), g) // the file's buttons come back with Clear
	}
	buttons = append(buttons,
		pickButton{id: idReviewAcceptAll, label: "Accept All", tip: "Mark every change to this file reviewed", disabled: len(hs) == 0 || accepted == len(hs)},
		pickButton{id: idReviewRejectAll, label: "Reject All…", tip: rejectAllTip, disabled: len(hs) == 0 || dv.unsure != ""},
	)
	if s.renamedFrom(dv.path, dv.rev) != "" { // its text goes back by picking; its name by hand
		buttons = slices.DeleteFunc(buttons, func(b pickButton) bool { return b.id == idReviewRejectAll })
	}
	return pickBar(v, idReviewBar, text, tip, dv.withoutReject(buttons), g)
}

// withoutReject is a review strip's buttons, but in a branch's review, whose
// changes are not the working tree's to take out of.
func (dv *diffView) withoutReject(buttons []pickButton) []pickButton {
	if !dv.ofBranch() {
		return buttons
	}
	return slices.DeleteFunc(buttons, func(b pickButton) bool { return b.id == idReviewReject || b.id == idReviewRejectAll })
}

// unsureWhy says why an unsure review rejects nothing.
func (dv *diffView) unsureWhy() string { return unsureWhy(dv.unsure) }

func unsureWhy(unsure string) string {
	return unsure + ": some changes may not be the session's, so Reject is off"
}

// reviewBarClick runs a review strip button.
func (s *State) reviewBarClick(target string, fx flatte.Effects[State]) bool {
	dv := s.shownDiff()
	if dv == nil || !dv.reviewing() || !strings.HasPrefix(target, "review.") {
		return false
	}
	s.focus.Select(int(PaneEditor))
	if !dv.computed {
		return true
	}
	switch target {
	case idReviewClear:
		dv.clearPicks()
		dv.chosen = nil
	case idReviewAccept, idReviewAcceptAll:
		s.acceptChanges(dv, target == idReviewAcceptAll)
	case idReviewReject:
		s.confirmReject(dv, fx)
	case idReviewRejectAll:
		s.confirmRejectAll(dv, fx)
	case idReviewComment:
		s.commentHere(fx)
	case idReviewLatest:
		if cl := s.reviewPageOf(dv.review); cl != nil {
			s.openChange(cl, cl.rowOf(dv.path), fx)
		}
	}
	return true
}

// acceptChanges marks the picked changes (all: every change) reviewed.
func (s *State) acceptChanges(dv *diffView, all bool) {
	var marks []string
	keys := dv.hunkKeys()
	for i, h := range dv.hunks() {
		if all || dv.hunkPicked(h) {
			marks = append(marks, keys[i])
		}
	}
	dv.clearPicks()
	cl := s.reviewPageOf(dv.review)
	var was []finding
	if cl != nil {
		was = cl.needles.listed()
	}
	s.markReviewed(acceptedKey(dv.review, dv.path), marks)
	s.needlesChanged(dv.review)
	s.acceptedNeedles(cl, was)
}

// keptReviews are the accepted marks of sessions and of branches, to keep
// with the workspace.
func (s *State) keptReviews(sessions []agent.Session) map[string][]string {
	var out map[string][]string
	for key, marks := range s.agents.accepted {
		id, _, _ := strings.Cut(key, "\x00")
		if len(marks) == 0 || !s.keepsReview(id, sessions) {
			continue
		}
		if out == nil {
			out = map[string][]string{}
		}
		out[key] = slices.Sorted(maps.Keys(marks))
	}
	return out
}

// restoreReviews adds the accepted marks kept with the workspace.
func (s *State) restoreReviews(kept map[string][]string) {
	for key, marks := range kept {
		acc := s.acceptedOf(key)
		for _, m := range marks {
			acc[m] = true
		}
		id, _, _ := strings.Cut(key, "\x00")
		s.needlesChanged(id)
	}
}

// acceptedOf is the marks under key (a session, NUL, a diff's path), made
// when there are none.
func (s *State) acceptedOf(key string) map[string]bool {
	if s.agents.accepted == nil {
		s.agents.accepted = map[string]map[string]bool{}
	}
	acc := s.agents.accepted[key]
	if acc == nil {
		acc = map[string]bool{}
		s.agents.accepted[key] = acc
	}
	return acc
}

// forgetReviewOf drops the accepted marks of sessions no longer known, and of
// session (its review is over; "": none).
func (s *State) forgetReviewOf(session string) {
	for key := range s.agents.accepted {
		id, _, _ := strings.Cut(key, "\x00")
		if id == session || s.agents.sessions[id] == nil && !restore.IsBranchReview(id) {
			delete(s.agents.accepted, key)
		}
	}
	for key := range s.agents.looks {
		if id, _, _ := strings.Cut(key, "\x00"); id == session || s.agents.sessions[id] == nil {
			delete(s.agents.looks, key)
		}
	}
	for id := range s.agents.rounds {
		if id == session || s.agents.sessions[id] == nil {
			delete(s.agents.rounds, id)
		}
	}
}

// changedOutside reports a review whose text is not the session's edits
// alone, as far as Penne knows: others changed the file on disk, or the
// open buffer has edits it has not looked at on disk yet.
func (s *State) changedOutside(dv *diffView) bool {
	f := dv.from
	return dv.later || f != nil && f.doc.Version() != dv.kept && (f.doc.Dirty() || !f.ver.Same(dv.diskVer))
}

// confirmReject takes the picked changes out, asking first when they may
// not be the session's.
func (s *State) confirmReject(dv *diffView, fx flatte.Effects[State]) {
	n, shown := 0, dv.opsVersion
	for _, h := range dv.hunks() {
		if dv.hunkPicked(h) {
			n++
		}
	}
	if n == 0 || dv.unsure != "" || !s.changedOutside(dv) {
		s.rejectChanges(dv, false, fx)
		return
	}
	msg := "The file also changed outside the session's edits, so this may take out someone else's. Local History keeps the text it has now."
	if dv.committed {
		msg += rejectedCommitted
	}
	flatte.Alert(fx, "review.reject", flatte.AlertDialog{
		Title:   "Reject " + strconv.Itoa(n) + " " + pluralWord(n, "change", "changes") + " to " + baseName(dv.path) + "?",
		Message: msg,
		Buttons: []string{"Reject", "Cancel"},
	}, func(s *State, button int, err error) {
		switch {
		case err != nil || button != 0:
		case s.diffs[diffKey(dv.path, dv.rev)] != dv || !dv.computed || dv.opsVersion != shown:
			s.notice = baseName(dv.path) + " changed meanwhile: choose again"
		default:
			s.rejectChanges(dv, false, fx)
		}
	})
}

// rejectedCommitted ends a question about rejecting committed work.
const rejectedCommitted = " What is committed stays: commit the file again to undo it there too."

// confirmRejectAll asks before putting the whole file back.
func (s *State) confirmRejectAll(dv *diffView, fx flatte.Effects[State]) {
	if dv.unsure != "" {
		s.notice = dv.unsureWhy()
		return
	}
	msg := "It goes back to how it was before the session changed it; edits you made to it since go too. Local History keeps the text it has now."
	if dv.base.New {
		msg = "The session made it: the file is deleted. Local History keeps its text."
	}
	if dv.base.New && s.changedOutside(dv) {
		msg = "The session made it, and it also changed outside the session's edits: the file is deleted. Local History keeps its text."
	}
	if dv.committed {
		msg += rejectedCommitted
	}
	flatte.Alert(fx, "review.rejectAll", flatte.AlertDialog{
		Title:   "Reject every change to " + baseName(dv.path) + "?",
		Message: msg,
		Buttons: []string{"Reject All", "Cancel"},
	}, func(s *State, button int, err error) {
		if err == nil && button == 0 && s.diffs[diffKey(dv.path, dv.rev)] == dv && dv.computed {
			s.rejectChanges(dv, true, fx)
		}
	})
}

// rejectChanges takes the picked changes (all: every one) back out of
// the working copy.
func (s *State) rejectChanges(dv *diffView, all bool, fx flatte.Effects[State]) {
	if !all && dv.pickCount() == 0 {
		return
	}
	if dv.ofBranch() || all && s.renamedFrom(dv.path, dv.rev) != "" {
		return
	}
	if dv.unsure != "" { // never take out what may be the user's
		s.notice = dv.unsureWhy()
		return
	}
	s.agents.marked = nil // Undo is never of something older than what was just done
	lines := dv.base.Lines
	if !all {
		lines = dv.unpicked()
	}
	dv.clearPicks()
	if dv.committed && !all { // Reject All said so when it asked
		s.notice = "Rejected in " + baseName(dv.path) + "; what is committed stays committed"
	}
	s.writeReviewed(dv, lines, all && dv.base.New, fx)
}

// errChangedSinceDiff is a file changed on disk after its diff was read.
var errChangedSinceDiff = errors.New("it changed on disk since the diff was read: look again")

// writeReviewed makes dv's working copy lines: an open buffer as one
// undo step (saved when it had no unsaved edits), else the file on disk
// (remove: moved to the Trash; gone: written anew, as git has its
// permissions). What it replaces is kept in the local history, and a file
// that changed since the diff was read stays. What is left is still the
// session's work alone, and kept as that (keepEdit). The diff follows by
// itself.
func (s *State) writeReviewed(dv *diffView, lines []string, remove bool, fx flatte.Effects[State]) {
	if f, outside := dv.from, s.changedOutside(dv); !remove {
		clean, changed, before := f != nil && !f.doc.Dirty(), false, ""
		if s.setWorkBuffer(dv, lines, func(f *openFile, was buffer.Text) {
			changed = true
			s.keepText(f.path, was, f.newFinal, keptReject, fx)
			before = fileContent(was, f.newFinal)
		}, fx) {
			if changed && !outside {
				dv.kept = f.doc.Version() // what is left is the session's alone too
			}
			if changed {
				s.keepRejected(dv, before, fileContent(f.doc.Text(), f.newFinal), fx)
			}
			if changed && clean {
				s.saveFile(f, fx)
			}
			return
		}
	}
	disk, work, key := s.diskPath(dv.path), dv.work, diffKey(dv.path, dv.rev)
	store, root, now, id := s.localStore(), s.root, s.deps.now, dv.review
	// around keeps the file's text on both sides as the session's.
	around := func(was, left []byte, wasGone, leftGone bool) {
		if store == nil || id == "" {
			return
		}
		name, at := nameIn(root, disk), now()
		keepEdit(store, at, id, name, false, was, wasGone)
		keepEdit(store, at, id, name, true, left, leftGone)
	}
	written := func(s *State) {
		if f := s.files[dv.path]; f != nil {
			s.checkDisk([]*openFile{f}, fx) // a clean tab takes the file back now
		}
		if s.diffs[key] == dv {
			pos := dv.pos
			s.loadDiff(dv.path, dv.rev, fx)
			if fresh := s.diffs[key]; fresh != nil {
				fresh.pos = pos
			}
		}
	}
	if !remove && !dv.gone {
		edit := setWorkDisk(disk, work, lines)
		edit.keep = func(d diskWritten) { around([]byte(d.before.FileString()), []byte(d.text.FileString()), false, false) }
		s.changeFile("Reject", edit, fx, func(s *State, _ *diskWritten, err error) {
			if err != nil {
				s.notice = "Reject was not done: " + err.Error()
				return
			}
			written(s)
		})
		return
	}
	endings, moveToTrash, rev := dv.base.Endings, s.deps.moveToTrash, gitRev(dv.rev)
	write := func(ctx context.Context) (struct{}, error) {
		if remove {
			return withFileSystemLock(func() (struct{}, error) {
				f, err := workspace.ReadPath(disk)
				if err == nil && !slices.Equal(f.Lines, work) {
					err = errChangedSinceDiff
				}
				if err != nil {
					return struct{}{}, err
				}
				was, err := readKept(disk)
				if err := trashKept(store, root, disk, moveToTrash); err != nil {
					return struct{}{}, err
				}
				if err == nil {
					around(was, nil, false, true)
				}
				return struct{}{}, nil
			})
		}
		mode, err := vcs.ModeAt(ctx, disk, rev)
		if err != nil {
			return struct{}{}, err
		}
		text := buffer.NewFile(lines, endings.CRLF, endings.FinalNewline, nil)
		if slices.Equal(lines, dv.base.Lines) {
			text = buffer.NewFile(lines, endings.CRLF, endings.FinalNewline, endings.AlternateEndings)
		}
		return withFileSystemLock(func() (struct{}, error) {
			err := workspace.WriteNew(disk, []byte(text.FileString()), mode, 0o755)
			if errors.Is(err, fs.ErrExist) {
				err = errors.New("a file is there again: look again")
			}
			if err == nil {
				around(nil, []byte(text.FileString()), true, false)
			}
			return struct{}{}, err
		})
	}
	flatte.Go(fx, "review.write:"+key, write, func(s *State, _ struct{}, err error) {
		if err != nil {
			s.notice = "Could not reject in " + baseName(dv.path) + ": " + err.Error()
			return
		}
		kind := lsp.FileCreated
		if remove {
			kind = lsp.FileDeleted
		}
		s.shared().wrote(disk, kind)
		written(s)
	})
}

// keepRejected keeps dv's file around a rejection in its open buffer.
func (s *State) keepRejected(dv *diffView, was, left string, fx flatte.Effects[State]) {
	store, id, name, now := s.localStore(), dv.review, nameIn(s.root, onDisk(s.root, dv.path)), s.deps.now
	if store == nil || id == "" {
		return
	}
	at := now() // both at once, before the save that may follow (penneWrites)
	flatte.Go(fx, "review.keep",
		func(context.Context) (struct{}, error) {
			keepEdit(store, at, id, name, false, []byte(was), false)
			keepEdit(store, at, id, name, true, []byte(left), false)
			return struct{}{}, nil
		},
		func(*State, struct{}, error) {})
}

// diffRef is what is picked in a review, for Send to Agent: its lines as
// the file has them, or the old ones with the line they were at.
func (s *State) diffRef(dv *diffView) (agentRef, bool) {
	about, ok := dv.aboutLines()
	if !ok || !dv.computed {
		s.notice = "Nothing to send: pick a change or lines first"
		return agentRef{}, false
	}
	line, n := about.span()
	lang, _ := s.languageFor(dv.path)
	ref := agentRef{path: onDisk(s.rootAbs(), dv.path), from: line + 1, to: line + n, lang: lang,
		snippet: slices.Clone(dv.side(about.old).Lines(line, line+n))}
	if about.old {
		at := min(opHolding(dv.ops, line, false).B0, max(len(dv.work)-1, 0)) + 1
		ref.from, ref.to, ref.quote = at, at, true
	}
	return ref, true
}

// cleanupOffer reports a list whose session ran in a worktree of its own
// and has finished: its worktree may go.
func (s *State) cleanupOffer(cl *changeList) bool {
	if cl.agent == "" || !cl.loaded || !cl.set.Linked || cl.set.Top == "" {
		return false
	}
	sess := s.agents.sessions[cl.agent]
	return sess == nil || sess.State == agent.Done
}

// confirmCleanup asks before removing a finished session's worktree,
// naming what would be lost with it (vcs.WorktreeLosses, read off the
// loop); git refuses while it has uncommitted changes, and the branch
// stays.
func (s *State) confirmCleanup(cl *changeList, fx flatte.Effects[State]) {
	top := cl.set.Top
	flatte.Latest(fx, "changes.losses",
		func(ctx context.Context) (vcs.Losses, error) { return vcs.WorktreeLosses(ctx, top) },
		func(s *State, l vcs.Losses, err error) {
			if s.changes[cl.key()] != cl {
				return // its list closed meanwhile
			}
			if err != nil {
				s.cleanupFailed(top, err)
				return
			}
			unsent, drop := s.writtenIn(cl.agent, top)
			message := cleanupMessage(cl.set.Branch, l)
			if unsent > 0 {
				message += "\n\n" + unsentGo(unsent)
			}
			flatte.Alert(fx, "changes.cleanup", flatte.AlertDialog{
				Title:   "Remove the worktree " + s.tildePath(top) + "?",
				Message: message,
				Buttons: []string{"Remove Worktree", "Cancel"},
			}, func(s *State, button int, err error) {
				if err == nil && button == 0 {
					s.cleanupWorktree(cl, l, drop, fx)
				}
			})
		})
}

// maxNamed is how many files or commits an alert names.
const maxNamed = 8

// cleanupMessage says what goes and what stays with a worktree on branch
// ("": a detached HEAD).
func cleanupMessage(branch string, l vcs.Losses) string {
	msg := "The folder is deleted."
	if branch != "" {
		msg += " Its branch " + branch + " and the commits on it stay."
	}
	named := func(what string, names []string) {
		if len(names) == 0 {
			return
		}
		more := ""
		if n := len(names) - maxNamed; n > 0 {
			names, more = names[:maxNamed], "\nand "+strconv.Itoa(n)+" more"
		}
		msg += "\n\n" + what + ":\n" + strings.Join(names, "\n") + more
	}
	named("Lost for good, as git ignores them", l.Ignored)
	named("Lost for good, as no branch has them", l.Commits)
	return msg
}

// cleanupFailed says why the worktree at top stays.
func (s *State) cleanupFailed(top string, err error) {
	switch {
	case errors.Is(err, vcs.ErrUncommitted):
		s.notice = s.tildePath(top) + " has uncommitted changes: commit or discard them first (nothing was removed)"
	case errors.Is(err, vcs.ErrLosses):
		s.notice = s.tildePath(top) + " changed meanwhile: look again (nothing was removed)"
	default:
		s.notice = "Could not remove the worktree: " + err.Error()
	}
}

// cleanupWorktree removes cl's worktree off the loop, losing no more than
// the user was told (known, and the comments drop deletes), then closes its
// list.
func (s *State) cleanupWorktree(cl *changeList, known vcs.Losses, drop func(*State), fx flatte.Effects[State]) {
	top, branch, tab := cl.set.Top, cl.set.Branch, changesTab(cl.key())
	flatte.Go(fx, "changes.cleanup",
		func(ctx context.Context) (struct{}, error) {
			return struct{}{}, vcs.RemoveWorktree(ctx, top, known)
		},
		func(s *State, _ struct{}, err error) {
			if err != nil {
				s.cleanupFailed(top, err)
				return
			}
			s.notice = "Removed the worktree " + s.tildePath(top)
			s.forgetReviewOf(cl.agent)
			drop(s)
			if branch != "" {
				s.notice += "; branch " + branch + " kept"
			}
			if i := s.tabIndex(tab); i >= 0 {
				s.requestCloseTab(i, fx)
			}
		})
}
