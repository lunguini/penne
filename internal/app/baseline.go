package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/localhist"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// A session's baseline tells its changes from what was there before it, in
// a checkout it shares with the user. Two things are kept in the local
// history (localhist's KeepBaseline), and a third says what came after:
//
//   - when Penne sees the session begin, a vcs.Snapshot of its working tree:
//     which files already differed from the commit, and their hashes;
//   - each file as it was right before the session's first tool call that
//     changes it, which the hook receiver read before answering;
//   - each file right before and after every later edit of the session's,
//     and as Penne itself wrote it since (penneWrites).
//
// The second is what a review compares against, and Reject goes back to,
// but only where the two agree. Where they do not, something else changed
// the file while the session ran (the user, a shell command of its own),
// and without the first nothing says what the session did before Penne saw
// it: the review then shows every change since the commit checked out when
// the session began (or was first seen), says why, and rejects nothing
// (diffView.unsure).
//
// The third tells the session's commits from others'. A commit is the
// session's work when the file in it is a text the session's edits left,
// each made on a text already known: who committed it, and whether it was
// amended or rebased since, does not matter. Text that came through git and
// is no such text (a pull, another branch, a commit that took in the
// user's edits or a formatter's) may be anyone's: the review still compares
// with the file before the session, so marks stay, but rejects nothing.

// startName is the snapshot's name among a session's baselines (no file's:
// they are paths).
const startName = ":start"

// seenName is the snapshot of a session whose beginning Penne did not see,
// taken at its first report: it says since which commit to show changes,
// never whose they are.
const seenName = ":seen"

// beforeName and afterName are the texts of the file name around each edit
// of a session.
func beforeName(name string) string { return ":before:" + name }
func afterName(name string) string  { return ":after:" + name }

// penneName is no session's: the texts kept for it are those Penne wrote for
// the user (a save, a refactoring, a replace), beside the sessions' own
// (afterName). One written while an agent's call waits to be allowed is in
// the file before the call's edit, and so in the text the edit leaves.
const penneName = ":penne"

// sessionRevPrefix starts a diff's revision that is a file before an agent
// session: "session:<id>\x00<revision when that is not known>".
const sessionRevPrefix = "session:"

func sessionRev(id, fallback string) string { return sessionRevPrefix + id + "\x00" + fallback }

// sessionOf is a sessionRev's session and fallback revision.
func sessionOf(rev string) (id, fallback string, ok bool) {
	rest, ok := strings.CutPrefix(rev, sessionRevPrefix)
	if !ok {
		return "", "", false
	}
	id, fallback, ok = strings.Cut(rest, "\x00")
	return id, fallback, ok
}

// gitRev is the git revision rev stands on: itself, unless a sessionRev or
// a branchRev.
func gitRev(rev string) string {
	if _, revs, ok := branchRevOf(rev); ok {
		return revs
	}
	if _, fallback, ok := sessionOf(rev); ok {
		return fallback
	}
	return rev
}

// keepSessionStart keeps the working tree a session begins in (its
// SessionStart; resumed, it began earlier), off the loop. For a session
// that began unseen, its first report (first: of this run) keeps it as
// seenName.
func (s *State) keepSessionStart(e agent.Event, sess *agent.Session, first bool, fx flatte.Effects[State]) {
	source, _ := e.Payload["source"].(string)
	sub, _ := e.Payload["agent_id"].(string)
	store := s.localStore()
	name := startName
	if e.Name != "SessionStart" || source == "resume" || source == "compact" || sub != "" || !sess.FirstTool.IsZero() {
		name = seenName
	}
	if store == nil || sess.Cwd == "" || name == seenName && !first {
		return
	}
	id, dir := sess.ID, sess.Cwd
	flatte.Go(fx, "agents.baseline",
		func(ctx context.Context) (struct{}, error) {
			if name == seenName {
				if _, _, ok := sessionStart(store, id); ok {
					return struct{}{}, nil // known from an earlier run
				}
			}
			sn, err := vcs.TakeSnapshot(ctx, dir)
			if err != nil {
				return struct{}{}, err
			}
			data, err := json.Marshal(sn)
			if err != nil {
				return struct{}{}, err
			}
			return struct{}{}, store.KeepBaseline(sn.Done, id, name, data, false)
		},
		func(*State, struct{}, error) {}) // without it the review says what it cannot tell
}

// keepFirst keeps the files of a PreToolUse as the session's baseline:
// those none of its tools changed yet. It runs off the loop.
func keepFirst(store *localhist.Store, root, session string, e agent.Event, changed []string) {
	touched := map[string]bool{}
	for _, f := range changed {
		touched[f] = true
	}
	for path, data := range e.Prior {
		if !touched[path] {
			_ = store.KeepBaseline(e.At, session, nameIn(root, path), data, false)
		}
	}
	for _, path := range e.Absent {
		if !touched[path] {
			_ = store.KeepBaseline(e.At, session, nameIn(root, path), nil, true)
		}
	}
}

// sessionStart is the working tree session id began in; seen is false when
// it is only the one it was first seen in.
func sessionStart(store *localhist.Store, id string) (sn vcs.Snapshot, seen, ok bool) {
	if store == nil {
		return sn, false, false
	}
	for _, name := range []string{startName, seenName} {
		e, ok, err := store.Baseline(id, name)
		if err != nil || !ok {
			continue
		}
		if data, err := store.Content(e); err == nil && json.Unmarshal(data, &sn) == nil {
			return sn, name == startName, true
		}
	}
	return vcs.Snapshot{}, false, false
}

// keepEdit keeps the text at path around an edit of the session's, at a
// time: before it, or (after) what it left.
func keepEdit(store *localhist.Store, at time.Time, id, name string, after bool, data []byte, gone bool) {
	key := beforeName(name)
	if after {
		key = afterName(name)
	}
	_ = store.KeepBaseline(at, id, key, data, gone) // not kept: the text is not known to be the session's
}

// penneWrites is save (deps.savePath, say), which also keeps what it wrote as
// the user's, in the history of each window that follows sessions. Every
// write Penne makes for the user goes through it, penneNew or penneChange;
// Reject's own does not (writeReviewed keeps it as the session's). It runs
// off the loop.
func (s *State) penneWrites(save savePathFunc) savePathFunc {
	keep, now := s.keepPennes(), s.deps.now
	return func(disk, content string, was workspace.Version, target workspace.FileTarget) (workspace.Saved, error) {
		saved, err := save(disk, content, was, target)
		if err == nil {
			keep([]localhist.Text{{Path: disk, Content: []byte(content), At: now()}})
		}
		return saved, err
	}
}

// penneNew is workspace.WriteNew for a file the user has Penne make, kept as
// the user's. It runs off the loop.
func (s *State) penneNew() func(disk string, data []byte) error {
	keep, now := s.keepPennes(), s.deps.now
	return func(disk string, data []byte) error {
		err := workspace.WriteNew(disk, data, 0o644, 0o755)
		if err == nil {
			keep([]localhist.Text{{Path: disk, Content: data, At: now()}})
		}
		return err
	}
}

// penneChange is how a change across files is written: its writer hears of
// each file as it ends up, once, with keep, whatever was put back between.
func (s *State) penneChange() (w diskWriter, keep func([]localhist.Text)) {
	return diskWriter{save: s.deps.savePath, inPlace: workspace.SaveInPlace, place: s.deps.placePrepared, now: s.deps.now}, s.keepPennes()
}

// keepPennes keeps texts, by the files' absolute paths, as Penne wrote them
// for the user. It is made on the loop and runs off it.
func (s *State) keepPennes() func(texts []localhist.Text) {
	type kept struct {
		store *localhist.Store
		root  string
	}
	var in []kept
	for _, w := range s.shared().each() {
		if store := w.s.localStore(); store != nil && len(w.s.agents.sessions) > 0 &&
			!slices.ContainsFunc(in, func(k kept) bool { return k.store == store }) {
			in = append(in, kept{store, w.s.root})
		}
	}
	return func(texts []localhist.Text) {
		for _, k := range in {
			named := slices.Clone(texts)
			for i := range named {
				named[i].Path = afterName(nameIn(k.root, named[i].Path))
			}
			_ = k.store.KeepBaselines(named, penneName) // not kept: a review may take the text for the session's
		}
	}
}

// penneWrote reports the file name as holding, or having held, a text Penne
// wrote for the user that no session's edit left: in a worktree of a
// session's own, all else is the session's. It runs off the loop.
func penneWrote(store *localhist.Store, name string) bool {
	if store == nil {
		return false
	}
	after, err := store.Baselines(afterName(name))
	if err != nil {
		return false
	}
	theirs := map[string]bool{}
	for _, e := range after {
		if e.Baseline != penneName {
			theirs[entryKey(e)] = true
		}
	}
	return slices.ContainsFunc(after, func(e localhist.Entry) bool { return e.Baseline == penneName && !theirs[entryKey(e)] })
}

// Why a review cannot tell a session's changes from the user's.
const (
	unsureStart  = "Penne did not see this session begin"
	unsureFile   = "The file also changed outside the session's edits"
	unsureCommit = "Git brought in text that this session's edits did not write"
	unsureOther  = "Another session changed the file too"
	// Of a file no file tool of the session changed (sessionChanges.more).
	unsureMore  = "The file changed since the session began, but not by its file tools"
	unsureDirty = "The file had uncommitted changes when the session began, and changed since, but not by its file tools"
)

// baseKnown reports a review whose base is the file before the session,
// whatever else is not known.
func baseKnown(unsure string) bool {
	return !slices.Contains([]string{unsureStart, unsureFile, unsureMore, unsureDirty}, unsure)
}

// diffSide is a diff's left side as read, and what is known of the changes
// since in an agent review.
type diffSide struct {
	base   vcs.Base
	unsure string            // diffView.unsure
	later  bool              // diffView.later
	ver    workspace.Version // of two files compared, the left one's on disk
}

// sessionBase is path as it was before the session (id, whose first tool
// call was at firstTool) changed it. unsure says why the changes since may
// not be the session's; when that is because the base is not known, it is
// the file at fallback (baseKnown). It runs off the loop.
func sessionBase(ctx context.Context, store *localhist.Store, root, path, id, fallback string, firstTool time.Time) (side diffSide, err error) {
	file, err := filepath.Abs(onDisk(root, path))
	if err != nil {
		return diffSide{}, err
	}
	side = keptBase(ctx, store, root, file, id, firstTool)
	if !baseKnown(side.unsure) {
		side.base, err = vcs.Show(ctx, file, fallback)
	}
	return side, err
}

// moreBase is the base of path, a file no file tool of session id changed:
// the one at fallback. It runs off the loop.
func moreBase(ctx context.Context, store *localhist.Store, root, path, id, fallback string, firstTool time.Time) (side diffSide, err error) {
	start, seen, ok := sessionStart(store, id)
	switch rel, in := start.Rel(onDisk(root, path)); {
	case !ok || !seen || !start.Done.Before(firstTool):
		side.unsure = unsureStart
	case in && start.Dirty(rel):
		side.unsure = unsureDirty
	default:
		side.unsure = unsureMore
	}
	side.base, err = vcs.Show(ctx, onDisk(root, path), fallback)
	return side, err
}

// toolChanged reports the file named path among files, those a session's
// tools changed. It runs off the loop.
func toolChanged(root, path string, files []string) bool {
	file := onDisk(root, path)
	return slices.Contains(files, file) || slices.ContainsFunc(files, func(f string) bool { return nameIn(root, f) == path })
}

func keptBase(ctx context.Context, store *localhist.Store, root, file, id string, firstTool time.Time) diffSide {
	if store == nil {
		return diffSide{unsure: unsureStart}
	}
	start, seen, ok := sessionStart(store, id)
	if !ok || !seen || !start.Done.Before(firstTool) {
		return diffSide{unsure: unsureStart} // read too late: a tool may have run already
	}
	e, ok, err := store.Baseline(id, nameIn(root, file))
	if err != nil || !ok {
		return diffSide{unsure: unsureFile}
	}
	data, err := store.Content(e)
	if err != nil {
		return diffSide{unsure: unsureFile}
	}
	if had, err := start.Had(ctx, file, data, e.Gone); err != nil || !had {
		return diffSide{unsure: unsureFile}
	}
	side := diffSide{base: vcs.Base{New: true}}
	if !e.Gone {
		f, err := workspace.Parse(file, data)
		if err != nil {
			return diffSide{unsure: unsureFile}
		}
		side.base = vcs.Base{Lines: f.Lines, Endings: f.Endings}
	}
	side.unsure, side.later = othersText(ctx, store, nameIn(root, file), file, id, start.Head, e)
	return side
}

// textKey names a file's content ("": there is no file).
func textKey(data []byte, gone bool) string {
	if gone {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func entryKey(e localhist.Entry) string {
	if e.Gone {
		return ""
	}
	return e.Hash
}

// sessionTexts are the texts (textKey) of the file name that hold nothing
// but what was there before session id (first) and its own edits, each made
// on such a text; edits: some of its edits were kept; others: another
// session edited the file since.
func sessionTexts(store *localhist.Store, name, id string, first localhist.Entry) (own map[string]bool, edits, others bool) {
	own = map[string]bool{entryKey(first): true}
	before, err := store.Baselines(beforeName(name))
	after, err2 := store.Baselines(afterName(name))
	if err != nil || err2 != nil {
		return own, false, false
	}
	known := false // the edit under way began on a text of own
	begun := false // there is one under way
	for len(before)+len(after) > 0 {
		var e localhist.Entry
		left := len(before) == 0 || len(after) > 0 && after[0].Time.Before(before[0].Time)
		if left {
			e, after = after[0], after[1:]
		} else {
			e, before = before[0], before[1:]
		}
		switch {
		case e.Time.Before(first.Time):
		case e.Baseline == penneName: // the user's, unless it is a text known already
			known = begun && own[entryKey(e)]
		case e.Baseline != id:
			others = others || left
			known = false
		case !left:
			begun, known = true, own[entryKey(e)]
		default:
			edits = true
			if known {
				own[entryKey(e)] = true
			}
			begun, known = false, false
		}
	}
	return own, edits, others
}

// othersText says why the file may hold text that is not session id's
// ("": nothing says so): the file on disk is none of the session's texts,
// and another session edited it, or git put it there, or HEAD has a text
// since the commit at start that is none of them. later is a text that is
// none of the session's although git did not bring it: a formatter, a
// command or the user changed the file outside the session's edits, which
// no commit has yet, so Reject asks first.
func othersText(ctx context.Context, store *localhist.Store, name, file, id, start string, first localhist.Entry) (unsure string, later bool) {
	own, edits, others := sessionTexts(store, name, id, first)
	data, err := readKept(file)
	gone := errors.Is(err, fs.ErrNotExist)
	disk := textKey(data, gone)
	read := err == nil || gone
	switch {
	case read && own[disk]:
		return "", false
	case others:
		return unsureOther, false
	}
	key := func(rev string) (string, bool) {
		blob, ok, err := vcs.Blob(ctx, file, rev)
		return textKey(blob, !ok), err == nil
	}
	head, ok := key("HEAD")
	if !ok || read && head == disk {
		return unsureCommit, false
	}
	if own[head] {
		return "", edits
	}
	if was, ok := key(start); !ok || was != head {
		return unsureCommit, false
	}
	return "", edits
}

// sessionCommitted reports a review (at rev) of a file whose commit holds
// changes since base, the file before the session. It runs off the loop.
func sessionCommitted(ctx context.Context, root, path, rev string, base vcs.Base) bool {
	_, start, ok := sessionOf(rev)
	if !ok {
		return false
	}
	file := onDisk(root, path)
	head, err := vcs.Show(ctx, file, "HEAD")
	if err != nil || sameText(head, base) {
		return false
	}
	was, err := vcs.Show(ctx, file, start)
	return err == nil && !sameText(head, was)
}

func sameText(a, b vcs.Base) bool { return a.New == b.New && slices.Equal(a.Lines, b.Lines) }

// reviewRev is the revision a review of cl's files compares with: a branch's
// where it left its base, with the commit it is at or the working copy; in a
// worktree Penne made for a session, where its branch began; anywhere
// else, the file before the session, or as the commit cl lists against has
// it (sessionList).
func (cl *changeList) reviewRev() string {
	if br := cl.branch; br != nil && br.inWork {
		return branchRev(br.id, br.got.Fork, "")
	} else if br != nil {
		return branchRev(br.id, br.got.Fork, br.got.Tip)
	}
	if cl.agent == "" || cl.set.Linked && vcs.SessionBranch(cl.set.Branch) {
		return cl.set.Base
	}
	return sessionRev(cl.agent, cl.set.Base)
}
