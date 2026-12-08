package app

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/zmx"
)

// A zmx session outlives the client showing it: Ctrl+\ detaches that
// client and the session runs on, for this terminal or any other to
// attach to again. A terminal therefore asks, when its client exits,
// whether the session still runs before it ends.
const (
	// sessionListTimeout bounds that question: a zmx that cannot answer
	// is treated as one whose session ended.
	sessionListTimeout = 5 * time.Second
	// reattachWindow is how long a terminal remembers its reattach
	// attempts, and reattachTries how many it makes in that time. A client
	// that keeps letting go (a crashing one, or a key held down) ends the
	// terminal instead of looping.
	reattachWindow = 10 * time.Second
	reattachTries  = 3
)

// termExit is how a terminal's process ended: its status, and whether the
// zmx session it showed runs on (its client let go).
type termExit struct {
	code int
	live bool
}

// clientExited ends what tm's process ended. A zmx client that let go
// leaves its session running: the terminal attaches a new client to it and
// goes on as itself (screen, scrollback, tab and agent sessions kept).
// Anything else ends the terminal with the process, as before.
func (s *State) clientExited(tm *terminal, e termExit, fx flatte.Effects[State]) {
	if !e.live || !s.reattachTerminal(tm, fx) {
		tm.exited, tm.code = true, e.code
		s.endSessions(tm.id)
		s.returnTerminal(strconv.Itoa(tm.id)) // a hidden one says it ended
	}
}

// reattachTerminal starts a new client for tm's session, which still runs.
// It reports false when the terminal is over instead: after too many
// attempts in a short while, or with no zmx to attach with.
func (s *State) reattachTerminal(tm *terminal, fx flatte.Effects[State]) bool {
	if s.zmxProgram() == "" {
		return false
	}
	now := time.Now()
	tm.reattached = slices.DeleteFunc(tm.reattached, func(at time.Time) bool { return now.Sub(at) > reattachWindow })
	if len(tm.reattached) >= reattachTries {
		s.notice = tm.name() + " closed: its zmx client kept exiting, though the session still runs"
		return false
	}
	tm.reattached = append(tm.reattached, now)
	s.startTermProcess(tm, fx)
	return !tm.exited
}

// sessionRuns reports whether zmx still lists session, off the loop.
func sessionRuns(ctx context.Context, zmxPath, session string, list func(context.Context, string) (map[string]zmx.Session, error)) bool {
	if zmxPath == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, sessionListTimeout)
	defer cancel()
	sessions, err := list(ctx, zmxPath)
	if err != nil {
		return false // zmx gone or stuck: the terminal ends as it used to
	}
	_, ok := sessions[session]
	return ok
}
