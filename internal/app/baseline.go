package app

import (
	"context"
	"encoding/json"
	"path/filepath"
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
// history (localhist's KeepBaseline):
//
//   - when Penne sees the session begin, a vcs.Snapshot of its working tree:
//     which files already differed from the commit, and their hashes;
//   - each file as it was right before the session's first tool call that
//     changes it, which the hook receiver read before answering.
//
// The second is what a review compares against, and Reject goes back to,
// but only where the two agree. Where they do not, something else changed
// the file while the session ran (the user, a shell command of its own),
// and without the first nothing says what the session did before Penne saw
// it: the review then shows every change since the commit, says why, and
// rejects nothing (diffView.unsure).

// startName is the snapshot's name among a session's baselines (no file's:
// they are paths).
const startName = ":start"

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

// gitRev is the git revision rev stands on: itself, unless a sessionRev.
func gitRev(rev string) string {
	if _, fallback, ok := sessionOf(rev); ok {
		return fallback
	}
	return rev
}

// keepSessionStart keeps the working tree a session begins in (its
// SessionStart; resumed, it began earlier), off the loop.
func (s *State) keepSessionStart(e agent.Event, sess *agent.Session, fx flatte.Effects[State]) {
	source, _ := e.Payload["source"].(string)
	sub, _ := e.Payload["agent_id"].(string)
	store := s.localStore()
	if e.Name != "SessionStart" || source == "resume" || source == "compact" || sub != "" || store == nil || sess.Cwd == "" || !sess.FirstTool.IsZero() {
		return
	}
	id, dir := sess.ID, sess.Cwd
	flatte.Go(fx, "agents.baseline",
		func(ctx context.Context) (struct{}, error) {
			sn, err := vcs.TakeSnapshot(ctx, dir)
			if err != nil {
				return struct{}{}, err
			}
			data, err := json.Marshal(sn)
			if err != nil {
				return struct{}{}, err
			}
			return struct{}{}, store.KeepBaseline(sn.Done, id, startName, data, false)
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

// Why a review cannot tell a session's changes from the user's.
const (
	unsureStart = "Penne did not see this session begin"
	unsureFile  = "The file also changed outside the session's edits"
)

// sessionBase is path as it was before the session (id, whose first tool
// call was at firstTool) changed it. unsure says why that is not known: the
// base is then the file at fallback. It runs off the loop.
func sessionBase(ctx context.Context, store *localhist.Store, root, path, id, fallback string, firstTool time.Time) (base vcs.Base, unsure string, err error) {
	file, err := filepath.Abs(onDisk(root, path))
	if err != nil {
		return vcs.Base{}, "", err
	}
	base, unsure = keptBase(ctx, store, root, file, id, firstTool)
	if unsure != "" {
		base, err = vcs.Show(ctx, file, fallback)
	}
	return base, unsure, err
}

func keptBase(ctx context.Context, store *localhist.Store, root, file, id string, firstTool time.Time) (vcs.Base, string) {
	if store == nil {
		return vcs.Base{}, unsureStart
	}
	var start vcs.Snapshot
	e, ok, err := store.Baseline(id, startName)
	if err != nil || !ok {
		return vcs.Base{}, unsureStart
	}
	data, err := store.Content(e)
	if err != nil || json.Unmarshal(data, &start) != nil || !start.Done.Before(firstTool) {
		return vcs.Base{}, unsureStart // read too late: a tool may have run already
	}
	e, ok, err = store.Baseline(id, nameIn(root, file))
	if err != nil || !ok {
		return vcs.Base{}, unsureFile
	}
	if data, err = store.Content(e); err != nil {
		return vcs.Base{}, unsureFile
	}
	if had, err := start.Had(ctx, file, data, e.Gone); err != nil || !had {
		return vcs.Base{}, unsureFile
	}
	if e.Gone {
		return vcs.Base{New: true}, ""
	}
	f, err := workspace.Parse(file, data)
	if err != nil {
		return vcs.Base{}, unsureFile
	}
	return vcs.Base{Lines: f.Lines, Endings: f.Endings}, ""
}

// reviewRev is the revision a review of cl's files compares with: in a
// worktree Penne made for a session, where its branch began; anywhere
// else, the file before the session.
func (cl *changeList) reviewRev() string {
	if cl.agent == "" || cl.set.Linked && vcs.SessionBranch(cl.set.Branch) {
		return cl.set.Base
	}
	return sessionRev(cl.agent, cl.set.Base)
}
