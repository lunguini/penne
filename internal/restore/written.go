package restore

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/anchor"
)

// What the user wrote in reviews, and what agents they asked said of them, is
// kept in a file of its own: an older
// Penne rewrites the whole workspaces file with only what it knows of, and
// words would go with the rest. It is read, merged and written with the
// workspaces file, under the same lock.

// writtenVersion is the comments file's format.
const writtenVersion = 1

// CommentsFile is the file in dir with every workspace's comments, by its ID.
func CommentsFile(dir string) string { return filepath.Join(dir, "comments.json") }

type writtenStore struct {
	Version    int                `json:"version"`
	Workspaces map[string]written `json:"workspaces"`
}

// written is what the user wrote in one workspace's reviews, with the
// sessions it is on: an older Penne may forget those.
type written struct {
	Comments []Comment       `json:"comments,omitempty"`
	Messages []Message       `json:"messages,omitempty"`
	Opinions []Opinion       `json:"opinions,omitempty"`
	Sessions []agent.Session `json:"sessions,omitempty"`
}

func (w written) empty() bool { return len(w.Comments)+len(w.Messages)+len(w.Opinions) == 0 }

// on reports something written on session.
func (w written) on(session string) bool {
	return slices.ContainsFunc(w.Comments, func(c Comment) bool { return c.Session == session }) ||
		slices.ContainsFunc(w.Messages, func(m Message) bool { return m.Session == session })
}

// takeWritten takes what the user wrote out of w.
func takeWritten(w *Workspace) written {
	out := written{Comments: w.Comments, Messages: w.Messages, Opinions: w.Opinions}
	w.Comments, w.Messages, w.Opinions = nil, nil, nil
	out.keepSessions(w.Sessions)
	return out
}

// putWritten puts it back, with the sessions w does not know.
func putWritten(w *Workspace, mine written) {
	w.Comments, w.Messages, w.Opinions = mine.Comments, mine.Messages, mine.Opinions
	for _, s := range mine.Sessions {
		if !slices.ContainsFunc(w.Sessions, func(k agent.Session) bool { return k.ID == s.ID }) {
			w.Sessions = append(slices.Clip(w.Sessions), s)
		}
	}
}

// keepSessions sets w's sessions to those something is written on, each
// from the first list that has it; one that none has is kept by its ID.
func (w *written) keepSessions(from ...[]agent.Session) {
	w.Sessions = nil
	add := func(s agent.Session) {
		if !IsBranchReview(s.ID) && w.on(s.ID) && !slices.ContainsFunc(w.Sessions, func(k agent.Session) bool { return k.ID == s.ID }) {
			w.Sessions = append(w.Sessions, s)
		}
	}
	for _, sessions := range from {
		for _, s := range sessions {
			add(s)
		}
	}
	for _, c := range w.Comments {
		add(agent.Session{ID: c.Session})
	}
	for _, m := range w.Messages {
		add(agent.Session{ID: m.Session})
	}
}

// merge merges one window's writing (next) into the stored one.
func (base written) merge(stored, next written) written {
	out := written{
		Comments: mergeByID(base.Comments, stored.Comments, next.Comments, Comment.key, Comment.words, Comment.besides),
		Messages: mergeByID(base.Messages, stored.Messages, next.Messages, Message.key, Message.words, Message.besides),
		Opinions: mergeByID(base.Opinions, stored.Opinions, next.Opinions, Opinion.key, Opinion.words, Opinion.besides),
	}
	out.keepSessions(next.Sessions, stored.Sessions)
	return out
}

// mergeByID merges what the user wrote one by one: one window's changes to
// a comment leave another window's to the rest. What the user wrote (words)
// and where it is found are apart, as a window that only looked at the file
// moves the place: neither that nor a deletion undoes what the other window
// wrote. Of one written differently in both, both are kept (besides).
func mergeByID[T any](base, stored, next []T, key func(T) string, words func(T) T, besides func(theirs, ours T) (T, bool)) []T {
	find := func(in []T, id string) (T, bool) {
		if i := slices.IndexFunc(in, func(c T) bool { return key(c) == id }); i >= 0 {
			return in[i], true
		}
		var none T
		return none, false
	}
	rewritten := func(c, was T, had bool) bool { return !had || !sameState(words(c), words(was)) }
	var out []T
	for _, c := range next {
		was, had := find(base, key(c))
		disk, there := find(stored, key(c))
		switch {
		case rewritten(c, was, had):
			out = append(out, c)
			if there && rewritten(disk, was, had) {
				if other, ok := besides(disk, c); ok {
					out = append(out, other)
				}
			}
		case !there: // deleted by another window
		case rewritten(disk, was, had):
			out = append(out, disk)
		default:
			out = append(out, c)
		}
	}
	for _, c := range stored {
		if _, here := find(next, key(c)); !here {
			if was, had := find(base, key(c)); rewritten(c, was, had) {
				out = append(out, c)
			}
		}
	}
	return out
}

func (c Comment) key() string { return c.ID }
func (m Message) key() string { return m.ID }
func (o Opinion) key() string { return o.Review + "\x00" + string(o.Agent) }

func (o Opinion) words() Opinion { return o }

// besides: of an agent asked in two windows the last to be kept stands.
func (o Opinion) besides(Opinion) (Opinion, bool) { return o, false }

// words is c without where it is found.
func (c Comment) words() Comment {
	c.At, c.Now, c.Fate = anchor.Place{}, anchor.Span{}, 0
	return c
}

func (m Message) words() Message { return m }

// besides is m, as another window left it, as a message of its own.
func (m Message) besides(ours Message) (Message, bool) {
	m.ID = NewID()
	return m, !strings.Contains(ours.Text, m.Text)
}

// besides is c, as another window left it, without what ours says too, as a
// comment of its own. False: that is all of it.
func (c Comment) besides(ours Comment) (Comment, bool) {
	said := func(text string) bool {
		return strings.Contains(ours.Body, text) || strings.Contains(ours.Draft, text)
	}
	if said(c.Body) {
		c.Body, c.Sent, c.SentGone = "", false, false
	}
	if said(c.Draft) {
		c.Draft = ""
	}
	c.ID = NewID()
	return c, c.Body+c.Draft != ""
}

func readWritten(dir string) (writtenStore, error) {
	none := writtenStore{Version: writtenVersion, Workspaces: map[string]written{}}
	path := CommentsFile(dir)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return none, nil
	}
	if err != nil {
		return none, err
	}
	var saved writtenStore
	if err := json.Unmarshal(data, &saved); err != nil {
		return none, &damagedFile{path, err}
	}
	if saved.Version != writtenVersion || saved.Workspaces == nil {
		return none, &damagedFile{path, errors.New("invalid comments format")}
	}
	return saved, nil
}

func (ws writtenStore) write(dir string) error {
	for id, w := range ws.Workspaces {
		if w.empty() {
			delete(ws.Workspaces, id)
		}
	}
	return writeJSON(CommentsFile(dir), ws)
}

// moveWritten moves the comments that development builds before the
// comments file kept in the workspaces file into ws. It reports whether
// there were any.
func moveWritten(st *store, ws writtenStore) bool {
	moved := false
	for id, e := range st.Workspaces {
		if len(e.State.Comments) == 0 {
			continue
		}
		old := takeWritten(&e.State)
		st.Workspaces[id] = e
		ws.Workspaces[id] = written{}.merge(ws.Workspaces[id], old)
		moved = true
	}
	return moved
}

// moveOver does so on disk, the comments file first.
func moveOver(dir string) error {
	return withLock(dir, func() error {
		st, err := readStore(dir)
		if err != nil {
			return err
		}
		ws, err := readWritten(dir)
		if err != nil || !moveWritten(&st, ws) {
			return err
		}
		if err := ws.write(dir); err != nil {
			return err
		}
		return writeJSON(StoreFile(dir), st)
	})
}

// saveWritten merges mine into workspace id's writing, under the lock.
func (c *Checkpoint) saveWritten(dir, id string, st *store, mine written) error {
	ws, err := readWritten(dir)
	if err != nil {
		return err
	}
	moved, had := moveWritten(st, ws), ws.Workspaces[id]
	next := mine
	if c != nil {
		next = c.written.merge(had, mine)
	}
	if moved || !sameState(had, next) {
		ws.Workspaces[id] = next
		if err := ws.write(dir); err != nil {
			return err
		}
	}
	if c != nil {
		c.written = mine
	}
	return nil
}

// reopens reports a workspace that opening its folder or its file opens
// again after it was removed from the list.
func reopens(id string) bool { return filepath.IsAbs(id) }

// Unsent is how many comments not sent to an agent go when workspace id is
// removed: none of one that can be opened again, which keeps them.
func Unsent(dir, id string) int {
	ws, err := readWritten(dir)
	if err != nil || reopens(id) {
		return 0
	}
	return CountUnsent(ws.Workspaces[id].Comments, ws.Workspaces[id].Messages)
}

// CountUnsent is how many of comments have words no agent was given. A
// message is of comments; alone it counts as one.
func CountUnsent(comments []Comment, messages []Message) int {
	n := 0
	for _, c := range comments {
		if !c.Sent || c.Draft != "" {
			n++
		}
	}
	return max(n, min(len(messages), 1))
}

// changeWritten rewrites the comments file with edit, under the lock the
// caller holds; edit reports whether it changed anything.
func changeWritten(dir string, edit func(map[string]written) bool) error {
	ws, err := readWritten(dir)
	if err != nil || !edit(ws.Workspaces) {
		return err
	}
	return ws.write(dir)
}
