package app

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/localhist"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// An agent session's list in a checkout it shares: the files its tools
// changed that are not as they were before it, committed since or not. They
// are compared with the commit checked out when it began (vcs.Snapshot.Head),
// and those that already differed from that commit then with their own
// text before the session, as the review diff compares them (sessionBase).

// workState is where a session's changes are.
type workState uint8

const (
	workUnknown     workState = iota
	workNone                  // it changed no file, as far as Penne knows
	workLost                  // nothing uncommitted, and no telling what was committed
	workUndone                // the files it changed are as before it
	workUncommitted           // in the working tree alone
	workCommitted             // all of them in HEAD
	workPartly                // some of them in HEAD
	workAsHead                // a file differs from before the session, yet is as HEAD has always had it
)

func (w workState) suffix() string {
	switch w {
	case workUncommitted:
		return " (uncommitted)"
	case workCommitted:
		return " (committed)"
	case workPartly:
		return " (partly committed)"
	}
	return ""
}

// nothing says why cl lists no file.
func (cl *changeList) nothing() string {
	if cl.branch != nil {
		return cl.branchNothing()
	}
	if cl.work == workLost {
		return "Whether it committed any is not known."
	}
	if cl.unlisted > 0 {
		return "The files it changed are outside this folder, or git ignores them."
	}
	if cl.work == workUndone {
		return "The files it changed are as they were before the session."
	}
	return "Nothing to review."
}

// sessionList is what lists a session's files.
type sessionList struct {
	store     *localhist.Store
	root, id  string
	files     []string // those its tools changed
	firstTool time.Time
	others    []otherSession
}

// otherSession is what another session changed, and when it last reported.
type otherSession struct {
	id    string
	files []string
	last  time.Time
}

// sessionChanges is what a sessionList lists.
type sessionChanges struct {
	set  vcs.ChangeSet // the files its tools changed
	work workState
	// more are the first of moreTotal other files that are not as they were
	// when the session began, which no known session's tools changed: a
	// command, the user or another program did, and nothing says which.
	more      []vcs.Change
	moreTotal int
}

// maxMoreFiles is how many of those a list has.
const maxMoreFiles = 200

// sessionList is cl's, or nil for a list of the whole working tree (not a
// session's, or one whose files are not known).
func (s *State) sessionList(cl *changeList) *sessionList {
	sess := s.agents.sessions[cl.session]
	if cl.session == "" || sess == nil || !sess.Detailed() {
		return nil
	}
	l := &sessionList{store: s.localStore(), root: s.root, id: sess.ID, files: slices.Clone(sess.Files), firstTool: sess.FirstTool}
	for _, o := range s.agents.sessions {
		if o != sess && len(o.Files) > 0 {
			l.others = append(l.others, otherSession{o.ID, slices.Clone(o.Files), o.Last})
		}
	}
	return l
}

// maxPathArgs is the most files git is given by name; past it, it lists
// them all.
const maxPathArgs = 500

// changes narrows now, what the working tree has that HEAD has not, to the
// session's files, and adds what of them was committed since it began, and
// the other files changed since. It runs off the loop.
func (l *sessionList) changes(ctx context.Context, now vcs.ChangeSet) (out sessionChanges, err error) {
	top, mine := realPath(now.Top), map[string]bool{}
	for _, f := range l.files {
		if rel, ok := workspace.Within(top, realPath(f)); ok {
			mine[filepath.ToSlash(rel)] = true
		}
	}
	start, seen, ok := sessionStart(l.store, l.id)
	ok = ok && realPath(start.Top) == top && vcs.HasRevision(ctx, filepath.Join(top, "x"), start.Head)
	if ok {
		if mine, err = withPartners(ctx, top, start.Head, mine, start.Dirty); err != nil {
			return out, err
		}
	}
	if out.set, out.work, err = l.own(ctx, now, top, mine, start, ok); err != nil {
		return out, err
	}
	if ok && seen && start.Done.Before(l.firstTool) {
		out.more, out.moreTotal, err = l.moreFiles(ctx, top, mine, start)
	}
	return out, err
}

// unlisted counts the session's files that set does not list although they
// are not known to be as before it: git ignores them, they are in another
// working tree, or they were changed before Penne saw the session. One that
// is gone and has no text kept is not counted (a temporary file, say).
func (l *sessionList) unlisted(set vcs.ChangeSet) int {
	listed, seen, n := map[string]bool{}, map[string]bool{}, 0
	for _, c := range set.Files {
		listed[filepath.Join(realPath(set.Top), filepath.FromSlash(c.Path))] = true
		listed[filepath.Join(realPath(set.Top), filepath.FromSlash(c.From))] = true
	}
	for _, f := range l.files {
		file := realPath(f)
		if listed[file] || seen[file] {
			continue
		}
		seen[file] = true
		data, err := readKept(file)
		gone := errors.Is(err, fs.ErrNotExist)
		var was localhist.Entry
		known := false
		if l.store != nil {
			was, known, _ = l.store.Baseline(l.id, nameIn(l.root, f))
		}
		if !known && !gone || known && (err != nil && !gone || textKey(data, gone) != entryKey(was)) {
			n++
		}
	}
	return n
}

// moreFiles lists sessionChanges.more: what differs from the commit the
// session began on, but for its own files (mine), what already differed
// then and is still the same, and the files of other sessions.
func (l *sessionList) moreFiles(ctx context.Context, top string, mine map[string]bool, start vcs.Snapshot) ([]vcs.Change, int, error) {
	names, err := vcs.FilesFrom(ctx, top, start.Head)
	if err != nil {
		return nil, 0, err
	}
	for p := range start.Files { // one that is as the commit again
		if !strings.HasSuffix(p, "/") {
			names = append(names, p)
		}
	}
	slices.Sort(names)
	names = slices.DeleteFunc(slices.Compact(names), func(p string) bool {
		_, dirty := start.Files[p]
		return mine[p] || ctx.Err() == nil && dirty && !start.Moved(p)
	})
	if len(names) > 0 {
		theirs := l.othersFiles(top, start.Done)
		names = slices.DeleteFunc(names, func(p string) bool { return theirs[p] })
	}
	total := len(names)
	if total == 0 || ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	names = names[:min(total, maxMoreFiles)]
	set, err := vcs.ChangesAgainst(ctx, top, start.Head, names...)
	if err != nil {
		return nil, 0, err
	}
	set.Unpair(ctx, func(c vcs.Change) bool { return start.Dirty(c.Path) || start.Dirty(c.From) })
	known, moved := map[string]vcs.Change{}, map[string]bool{}
	for _, c := range set.Files {
		known[c.Path] = c
		moved[c.From] = true
	}
	out := make([]vcs.Change, 0, len(names))
	for _, p := range names {
		switch c, ok := known[p]; {
		case ok:
			out = append(out, c)
		case moved[p]:
			total-- // it is in the row of what it is called now
		default:
			out = append(out, vcs.Change{Path: p, Status: vcs.Modified}) // what it was is not in the commit
		}
	}
	return out, total, nil
}

// othersFiles are the files, from top, that other sessions' tools changed
// since a time. One whose edits were not kept counts when its session was
// still at work then.
func (l *sessionList) othersFiles(top string, since time.Time) map[string]bool {
	out := map[string]bool{}
	for _, o := range l.others {
		if o.last.Before(since) {
			continue
		}
		for _, f := range o.files {
			rel, ok := workspace.Within(top, realPath(f))
			if !ok || out[filepath.ToSlash(rel)] {
				continue
			}
			edits, err := l.store.Baselines(afterName(nameIn(l.root, f)))
			edits = slices.DeleteFunc(edits, func(e localhist.Entry) bool { return e.Baseline != o.id })
			if err != nil || len(edits) == 0 || !edits[len(edits)-1].Time.Before(since) {
				out[filepath.ToSlash(rel)] = true
			}
		}
	}
	return out
}

// own lists the files the session's tools changed (mine). start is known
// when ok.
func (l *sessionList) own(ctx context.Context, now vcs.ChangeSet, top string, mine map[string]bool, start vcs.Snapshot, ok bool) (vcs.ChangeSet, workState, error) {
	set := now
	set.Files = nil
	paths, loose := slices.Sorted(maps.Keys(mine)), map[string]bool{} // from the top
	if ok {
		set.Base = start.Head
	}
	if len(paths) == 0 {
		return set, workNone, nil
	}
	for _, c := range now.Files {
		if mine[c.Path] || mine[c.From] {
			loose[c.Path], loose[c.From] = true, true
			set.Files = append(set.Files, c)
		}
	}
	if !ok {
		if len(set.Files) == 0 {
			return set, workLost, nil
		}
		return set, workUncommitted, nil
	}
	asked := paths
	if len(asked) > maxPathArgs {
		asked = nil
	}
	set, err := vcs.ChangesAgainst(ctx, top, start.Head, asked...)
	if err != nil {
		return set, workUnknown, err
	}
	set.Top = now.Top
	set.Unpair(ctx, func(c vcs.Change) bool { return start.Dirty(c.Path) || start.Dirty(c.From) })
	set.Files = slices.DeleteFunc(set.Files, func(c vcs.Change) bool { return !mine[c.Path] })
	committed := map[string]bool{}
	if now.Base == "HEAD" { // else there is no commit yet
		if committed, err = vcs.DifferBetween(ctx, top, start.Head, "HEAD", asked...); err != nil {
			return set, workUnknown, err
		}
	}
	known := true // that a file not listed is as before the session
	for _, p := range paths {
		if _, dirty := start.Files[p]; dirty {
			sure, err := l.fromBefore(ctx, &set, start.Head, p, committed)
			if err != nil {
				return set, workUnknown, err
			}
			known = known && sure
		}
	}
	slices.SortFunc(set.Files, func(a, b vcs.Change) int { return strings.Compare(a.Path, b.Path) })
	return set, stateOfWork(set.Files, committed, loose, known), nil
}

func stateOfWork(files []vcs.Change, committed, loose map[string]bool, known bool) workState {
	in, out, neither := 0, 0, 0
	for _, c := range files {
		if committed[c.Path] {
			in++
		}
		if loose[c.Path] {
			out++
		} else if !committed[c.Path] {
			neither++ // an edit of the user's from before the session is gone
		}
	}
	switch {
	case len(files) == 0 && known:
		return workUndone
	case len(files) == 0:
		return workNone
	case neither > 0:
		return workAsHead
	case in == 0:
		return workUncommitted
	case out == 0:
		return workCommitted
	}
	return workPartly
}

// fromBefore replaces in set the file p, which differed from the commit
// start when the session began, by what changed since. sure is false when
// what it was then is not known; set then keeps what git says.
func (l *sessionList) fromBefore(ctx context.Context, set *vcs.ChangeSet, start, p string, committed map[string]bool) (sure bool, err error) {
	path := nameIn(l.root, filepath.Join(set.Top, filepath.FromSlash(p)))
	was, err := sessionBase(ctx, l.store, l.root, path, l.id, start, l.firstTool)
	base := was.base
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil || !baseKnown(was.unsure) {
		return false, nil //nolint:nilerr // git's word stands
	}
	disk, err := readIn(l.root, path)
	gone := errors.Is(err, fs.ErrNotExist)
	if err != nil && !gone {
		return false, nil // as above: binary now, say
	}
	if committed[p] {
		if head, err := vcs.Show(ctx, onDisk(l.root, path), "HEAD"); err == nil && sameText(head, base) {
			delete(committed, p) // the user's own part of it
		}
	}
	at := slices.IndexFunc(set.Files, func(c vcs.Change) bool { return c.Path == p })
	c := vcs.Change{Path: p, Status: vcs.Modified}
	if at >= 0 {
		c.Mode = set.Files[at].Mode
		set.Files = slices.Delete(set.Files, at, at+1)
	}
	switch {
	case base.New && gone:
		return true, nil
	case base.New:
		c.Status = vcs.Added
	case gone:
		c.Status = vcs.Deleted
	case !c.Mode && slices.Equal(base.Lines, disk.Lines) && sameEndings(base.Endings, disk.Endings):
		return true, nil
	}
	c.Deleted, c.Added = diffStats(diff.LinesContext(ctx, base.Lines, disk.Lines))
	set.Files = append(set.Files, c)
	return true, ctx.Err()
}
