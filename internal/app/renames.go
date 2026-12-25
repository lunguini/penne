package app

import (
	"cmp"
	"context"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/localhist"
	"github.com/lunguini/penne/internal/vcs"
)

// A file renamed or moved is one file: a row "old → new" in every list of
// changes, and one diff of the two. Which file is which is git's word alone
// (vcs: Change.From, Entry.From), as each listing has it; State.renames keeps
// it by the revision listed against, for whoever reads a base (baseReader).
// What the user did under the old name goes on under the new one
// (carryNames).

// has reports row r as the file at path, by its name now or before.
func (r changeRow) has(path string) bool { return r.path == path || r.old != "" && r.old == path }

// rowOf is the row of the file at path, by its name now, else before (-1:
// none).
func (cl *changeList) rowOf(path string) int {
	if i := slices.IndexFunc(cl.rows, func(r changeRow) bool { return r.path == path }); i >= 0 {
		return i
	}
	return slices.IndexFunc(cl.rows, func(r changeRow) bool { return r.has(path) })
}

// renamedPath is a renamed file's row: both names, the folder said once when
// it is the same.
func renamedPath(from, to string) string {
	if from == "" {
		return to
	}
	if path.Dir(from) == path.Dir(to) {
		return from + " → " + path.Base(to)
	}
	return from + " → " + to
}

// namedRevPrefix starts a revision at which the file was called otherwise:
// "named:<left name>\x00<right name>\x00<revision>", the names as tabs have
// them ("": the tab's own). They are in the revision for a tab opened again to
// be read by them.
const namedRevPrefix = "named:"

func namedRev(left, right, rev string) string {
	if left == "" && right == "" {
		return rev
	}
	return namedRevPrefix + left + "\x00" + right + "\x00" + rev
}

// namesOf is a revision's names, and the revision as git has it.
func namesOf(rev string) (left, right, plain string) {
	if rest, ok := strings.CutPrefix(rev, namedRevPrefix); ok {
		if f := strings.SplitN(rest, "\x00", 3); len(f) == 3 {
			return f[0], f[1], f[2]
		}
	}
	return "", "", rev
}

// fileHistory is vcs.History with the names as tabs have them. It runs off
// the loop.
func fileHistory(ctx context.Context, root, file string, from, to, limit int) ([]vcs.CommitInfo, error) {
	commits, err := vcs.History(ctx, file, from, to, limit)
	for i := range commits {
		for k, name := range commits[i].Names {
			if name != "" {
				commits[i].Names[k] = nameIn(root, name)
			}
		}
	}
	return commits, err
}

// commitChange is the revision of what c, of a file's history, did to the
// file; commitVersion of the file as c has it, against the working copy.
func commitChange(c vcs.CommitInfo) string {
	return namedRev(c.Names[0], c.Names[1], commitRev(c.Hash))
}

func commitVersion(c vcs.CommitInfo) string { return namedRev(c.Names[1], "", c.Hash) }

// diffNames are dv's file's names on its two sides, when they are two
// (old "": one name).
func (s *State) diffNames(dv *diffView) (old, now string) {
	if left, right, _ := namesOf(dv.rev); left != "" || right != "" {
		left, right = cmp.Or(left, dv.path), cmp.Or(right, dv.path)
		if left == right {
			left = ""
		}
		return left, right
	}
	return s.renamedFrom(dv.path, dv.rev), dv.path
}

// setRenames keeps the renamed files of a listing against rev, by what they
// are called now, and reads again the diffs open on a file that is paired
// another way than they were read.
func (s *State) setRenames(rev string, now map[string]string, fx flatte.Effects[State]) {
	was := s.renames[rev]
	if maps.Equal(was, now) {
		return
	}
	if s.renames == nil {
		s.renames = map[string]map[string]string{}
	}
	if s.renames[rev] = now; len(now) == 0 {
		delete(s.renames, rev)
	}
	for _, dv := range s.diffs {
		if dv.rev == rev && was[dv.path] != now[dv.path] {
			s.rereadDiff(dv, fx)
		}
	}
}

// rowRenames are the renamed files against rev, as setRenames takes them, now
// that a list has rows: another list may have others of the same revision.
func (s *State) rowRenames(rev string, rows []changeRow) map[string]string {
	out, listed := map[string]string{}, map[string]bool{}
	maps.Copy(out, s.renames[rev])
	for _, r := range rows {
		if listed[r.path] = true; r.old != "" {
			out[r.path] = r.old
		} else {
			delete(out, r.path)
		}
	}
	maps.DeleteFunc(out, func(_, old string) bool { return listed[old] })
	return out
}

// renamedFrom is what the file at path was called at rev, when a listing
// against it says so ("": the same).
func (s *State) renamedFrom(path, rev string) string { return s.renames[rev][path] }

// rereadDiff reads dv afresh, keeping its place.
func (s *State) rereadDiff(dv *diffView, fx flatte.Effects[State]) {
	s.loadDiff(dv.path, dv.rev, fx)
	if fresh := s.diffs[diffKey(dv.path, dv.rev)]; fresh != nil {
		fresh.part, fresh.pos, fresh.at, fresh.atKey, fresh.stepped, fresh.next, fresh.land, fresh.needle = dv.part, dv.pos, dv.at, dv.atKey, dv.stepped, dv.next, dv.land, dv.needle
	}
}

// carryNames has the marks, looks and comments of cl's review follow its
// files, was being the rows listed before: from a renamed file's old name to
// its new one, and back when it has the old one again. What a change's mark
// names is in the base, which has one name.
func (s *State) carryNames(cl *changeList, was []changeRow) {
	id := cl.reviewID()
	if id == "" {
		return
	}
	for _, r := range cl.rows {
		if r.old != "" {
			s.carryName(id, r.old, r.path)
			cl.carryRow(r.old, r.path)
		}
	}
	for _, r := range was {
		if r.old != "" && slices.ContainsFunc(cl.rows, func(now changeRow) bool { return now.path == r.old && now.old == "" }) {
			s.carryName(id, r.path, r.old)
			cl.carryRow(r.path, r.old)
		}
	}
}

// carryRow keeps a renamed file's place in the page's order.
func (cl *changeList) carryRow(from, to string) {
	if at, ok := cl.rank[from]; ok {
		cl.rank[to] = at
	}
	if cl.lead[from] {
		cl.lead[to] = true
	}
}

func (s *State) carryName(id, from, to string) {
	if marks := s.agents.accepted[acceptedKey(id, from)]; len(marks) > 0 {
		maps.Copy(s.acceptedOf(acceptedKey(id, to)), marks)
	}
	if l := s.agents.looks[acceptedKey(id, from)]; l != nil && s.agents.looks[acceptedKey(id, to)] == nil {
		s.agents.looks[acceptedKey(id, to)] = &fileLook{had: maps.Clone(l.had), now: maps.Clone(l.now)}
	}
	for i := range s.agents.marked {
		if m := &s.agents.marked[i]; m.key == acceptedKey(id, from) {
			m.key = acceptedKey(id, to)
		}
	}
	s.moveOpinions(func(review, path string) string {
		if review == id && path == from {
			return to
		}
		return path
	})
	for i := range s.agents.comments {
		if c := &s.agents.comments[i]; c.Session == id && c.Path == from {
			c.Path = to
		}
	}
	if c := &s.commentBox.c; s.commentBox.open && c.Session == id && c.Path == from {
		c.Path = to
	}
}

// renamedBase is the left side of path's review in session id, a file called
// old before: old's text when the session began, as the commit at fallback
// has it (a file changed already then is never paired: withPartners). Whose
// the text since is, the session's own record says, when its tools changed
// the file under either name: what they first met under the new name, or
// what is there when that is all they did, is theirs of the old name. It
// runs off the loop.
func renamedBase(ctx context.Context, store *localhist.Store, root, path, old, id, fallback string, firstTool time.Time, tools bool) (side diffSide, err error) {
	if side.base, err = vcs.Show(ctx, onDisk(root, old), fallback); err != nil {
		return side, err
	}
	start, seen, ok := sessionStart(store, id)
	if !ok || !seen || !start.Done.Before(firstTool) {
		side.unsure = unsureStart
		return side, nil
	}
	if side.unsure = unsureMore; !tools {
		return side, nil
	}
	was, had, err := vcs.Blob(ctx, onDisk(root, old), fallback)
	if err != nil {
		return side, err
	}
	own, others := map[string]bool{textKey(was, !had): true}, false
	oldName, name := nameIn(root, onDisk(root, old)), nameIn(root, onDisk(root, path))
	if first, ok, err := store.Baseline(id, oldName); err == nil && ok && own[entryKey(first)] {
		own, _, others = sessionTexts(store, oldName, id, first)
	}
	first, met, err := store.Baseline(id, name)
	data, readErr := readKept(onDisk(root, path))
	switch {
	case err == nil && met && (first.Gone || own[entryKey(first)]):
		side.unsure, side.later = othersText(ctx, store, name, onDisk(root, path), id, start.Head, first)
	case others:
		side.unsure = unsureOther
	case err == nil && !met && readErr == nil && own[textKey(data, false)]:
		side.unsure = ""
	default:
		side.unsure = unsureFile
	}
	return side, nil
}

// withPartners is mine, a session's own files from the repository's top, with
// the other names of those renamed since the commit it began on. A file that
// had uncommitted changes then (dirty) is not paired: what it was is not in
// the commit.
func withPartners(ctx context.Context, top, base string, mine map[string]bool, dirty func(string) bool) (map[string]bool, error) {
	moved, err := vcs.RenamedSince(ctx, top, base)
	if err != nil {
		return nil, err
	}
	out := maps.Clone(mine)
	for _, c := range moved {
		if (mine[c.Path] || mine[c.From]) && !dirty(c.Path) && !dirty(c.From) {
			out[c.Path], out[c.From] = true, true
		}
	}
	return out, nil
}

// movedTo is what the file dv shows is called now, when its review lists it
// under another name ("": it does not).
func (s *State) movedTo(dv *diffView) string {
	if dv.review == "" {
		return ""
	}
	cl := s.reviewPageOf(dv.review)
	if cl == nil {
		return ""
	}
	if i := cl.rowOf(dv.path); i >= 0 && cl.rows[i].path != dv.path {
		return cl.rows[i].Path
	}
	return ""
}

// entryRenames are the renamed files of the Commit pane's area, as setRenames
// takes them.
func (s *State) entryRenames(area vcs.Area) map[string]string {
	out := map[string]string{}
	for _, e := range s.commit.work.Entries {
		if e.Area == area && e.From != "" {
			out[s.commitPath(e.Path)] = s.commitPath(e.From)
		}
	}
	return out
}
