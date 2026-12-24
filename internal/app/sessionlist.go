package app

import (
	"context"
	"errors"
	"io/fs"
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
}

// sessionList is cl's, or nil for a list of the whole working tree (not a
// session's, or one whose files are not known).
func (s *State) sessionList(cl *changeList) *sessionList {
	sess := s.agents.sessions[cl.session]
	if cl.session == "" || sess == nil || !sess.Detailed() {
		return nil
	}
	return &sessionList{store: s.localStore(), root: s.root, id: sess.ID, files: slices.Clone(sess.Files), firstTool: sess.FirstTool}
}

// maxPathArgs is the most files git is given by name; past it, it lists
// them all.
const maxPathArgs = 500

// changes narrows now, what the working tree has that HEAD has not, to the
// session's files, and adds what of them was committed since it began. It
// runs off the loop.
func (l *sessionList) changes(ctx context.Context, now vcs.ChangeSet) (vcs.ChangeSet, workState, error) {
	set, top := now, realPath(now.Top)
	set.Files = nil
	var paths []string // from the top
	mine, loose := map[string]bool{}, map[string]bool{}
	for _, f := range l.files {
		if rel, ok := workspace.Within(top, realPath(f)); ok && !mine[filepath.ToSlash(rel)] {
			paths = append(paths, filepath.ToSlash(rel))
			mine[filepath.ToSlash(rel)] = true
		}
	}
	if len(paths) == 0 {
		return set, workNone, nil
	}
	for _, c := range now.Files {
		if mine[c.Path] {
			loose[c.Path] = true
			set.Files = append(set.Files, c)
		}
	}
	start, _, ok := sessionStart(l.store, l.id)
	if !ok || realPath(start.Top) != top || !vcs.HasRevision(ctx, filepath.Join(top, "x"), start.Head) {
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
	base, unsure, err := sessionBase(ctx, l.store, l.root, path, l.id, start, l.firstTool)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil || !baseKnown(unsure) {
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
