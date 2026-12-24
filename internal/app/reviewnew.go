package app

import (
	"maps"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/restore"
)

// What is new in a review since the user last looked: its changes the diff
// marks, the strip counts and Next Unreviewed Change goes to first. A
// branch's look is at all of it (branchReview.before, noteLook); a session,
// which goes on writing while its files are read, has one for each file.

// newMark stands before a new change's line numbers, and before their count.
const newMark = "◆"

// fileLook is what the user has seen of a file in a session's review, as the
// beginnings (seenKey) of its changes' marks.
type fileLook struct {
	had map[string]bool // at the look before this one (nil: there was none)
	now map[string]bool // at this one (nil: the user did nothing here yet)
}

func seenSet(keys []string) map[string]bool {
	out := make(map[string]bool, len(keys))
	for _, k := range keys {
		out[k[:seenKey]] = true
	}
	return out
}

// lookAt is the user doing something with dv, a session's review, on show.
func (s *State) lookAt(dv *diffView) {
	if !dv.reviewing() || dv.ofBranch() || !dv.computed || dv.pending != nil {
		return
	}
	key := acceptedKey(dv.review, dv.path)
	l := s.agents.looks[key]
	if l == nil {
		l = &fileLook{}
		if s.agents.looks == nil {
			s.agents.looks = map[string]*fileLook{}
		}
		s.agents.looks[key] = l
	}
	if l.now == nil {
		l.now = seenSet(dv.hunkKeys())
	}
}

// followLook takes dv's changes as just compared: one that the look going on
// has not seen ends it, unless the user is typing it.
func (s *State) followLook(dv *diffView) {
	l := s.agents.looks[acceptedKey(dv.review, dv.path)]
	if l == nil || l.now == nil || !dv.reviewing() {
		return
	}
	keys := seenSet(dv.hunkKeys())
	maps.DeleteFunc(keys, func(k string, _ bool) bool { return l.now[k] })
	switch {
	case len(keys) == 0:
	case dv.from != nil && dv.from.doc.Dirty():
		maps.Copy(l.now, keys)
		if l.had != nil {
			maps.Copy(l.had, keys)
		}
	default:
		l.had, l.now = l.now, nil
	}
}

// endLook ends the look at dv: its tab went.
func (s *State) endLook(dv *diffView) {
	if l := s.agents.looks[acceptedKey(dv.review, dv.path)]; l != nil && l.now != nil {
		l.had, l.now = l.now, nil
	}
}

// newIn tells which changes, by their marks, of the file at path in review
// are new since the last look; nil when none is, or there was no look. cl is
// the review's open page (nil: none).
func (s *State) newIn(cl *changeList, review, path string) func(key string) bool {
	if !restore.IsBranchReview(review) {
		if l := s.agents.looks[acceptedKey(review, path)]; l != nil && l.had != nil {
			return func(key string) bool { return !l.had[key[:seenKey]] }
		}
		return nil
	}
	if cl == nil || cl.branch == nil {
		return nil
	}
	i := cl.rowOf(path)
	if i < 0 {
		return nil
	}
	fresh := cl.branch.fresh[cl.rows[i].Path]
	if len(fresh) == 0 {
		return nil
	}
	return func(key string) bool { return fresh[key[:seenKey]] }
}

// newChanges are dv's changes that are new and not accepted, by their marks.
func (s *State) newChanges(dv *diffView) map[string]bool {
	if !dv.reviewing() || !dv.computed {
		return nil
	}
	cl := s.reviewPageOf(dv.review)
	if dv.ofBranch() && (cl == nil || cl.reviewRev() != dv.rev) {
		return nil
	}
	isNew := s.newIn(cl, dv.review, dv.path)
	if isNew == nil {
		return nil
	}
	acc, out := s.reviewAccepted(dv), map[string]bool{}
	for _, key := range dv.hunkKeys() {
		if isNew(key) && !acc[key] {
			out[key] = true
		}
	}
	return out
}

// keptLooks are the looks at sessions' files, to keep with the workspace.
func (s *State) keptLooks(sessions []agent.Session) map[string]string {
	out := map[string]string{}
	for key, l := range s.agents.looks {
		id, _, _ := strings.Cut(key, "\x00")
		seen := l.now
		if seen == nil {
			seen = l.had
		}
		if seen != nil && s.keepsReview(id, sessions) {
			out[key] = strings.Join(slices.Sorted(maps.Keys(seen)), "")
		}
	}
	return out
}

// restoreLooks adds the looks kept with the workspace, but where the user
// has looked since.
func (s *State) restoreLooks(kept map[string]string) {
	for key, seen := range kept {
		if s.agents.looks[key] != nil {
			continue
		}
		if s.agents.looks == nil {
			s.agents.looks = map[string]*fileLook{}
		}
		l := &fileLook{had: map[string]bool{}}
		for k := range slices.Chunk([]byte(seen), seenKey) {
			l.had[string(k)] = true
		}
		s.agents.looks[key] = l
	}
}
