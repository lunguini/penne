// Package agent tracks coding-agent sessions from what the agents report
// about themselves: Claude Code's hooks today (ACP later). State comes from
// those reports, never from guessing at terminal output.
package agent

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// State is where a session is.
type State int

const (
	Starting        State = iota
	Working               // running a turn: thinking or using a tool
	NeedsPermission       // waiting for a tool permission
	NeedsInput            // waiting for the user to answer or type
	Idle                  // the turn is done: its result is ready to read
	Done                  // the session ended
	Errored               // the turn failed (an API error)
)

func (s State) String() string {
	return [...]string{"Starting", "Working", "Needs permission", "Needs input", "Ready", "Ended", "Error"}[s]
}

// Attention reports states that wait on a person.
func (s State) Attention() bool {
	return s == NeedsPermission || s == NeedsInput || s == Idle || s == Errored
}

// Session is one agent session as its reports describe it.
type Session struct {
	ID       string
	Cwd      string
	Terminal string // the Penne terminal it runs in ("" unknown)
	State    State
	Title    string   // the last prompt, first line
	Tool     string   // the tool in use or asked about
	Files    []string // files its tools changed, in order first touched
	Resumed  bool     // it continues an earlier conversation
	Error    string
	Started  time.Time
	Changed  time.Time // when State last changed
	Last     time.Time // the last report
}

// Event is one hook report: the event's name and payload, and the terminal
// it came from.
type Event struct {
	Name     string
	Terminal string
	Payload  map[string]any
	At       time.Time
}

// ParseEvent reads a hook's JSON body; terminal is the Penne terminal that
// sent it (a header), "" for none.
func ParseEvent(body []byte, terminal string, at time.Time) (Event, error) {
	var p map[string]any
	if err := json.Unmarshal(body, &p); err != nil {
		return Event{}, err
	}
	name, _ := p["hook_event_name"].(string)
	return Event{Name: name, Terminal: terminal, Payload: p, At: at}, nil
}

func (e Event) str(key string) string {
	v, _ := e.Payload[key].(string)
	return v
}

func (e Event) toolInput(key string) string {
	in, _ := e.Payload["tool_input"].(map[string]any)
	v, _ := in[key].(string)
	return v
}

// fileTools change the file named by their tool_input.file_path.
var fileTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true}

// Sessions is every session seen, by ID.
type Sessions map[string]*Session

// Apply folds one report into the sessions: the session it names is
// created on first sight and moved to the state the event means. Unknown
// events only mark activity. It reports whether anything changed.
func (ss Sessions) Apply(e Event) bool {
	id := e.str("session_id")
	if id == "" {
		return false
	}
	s, ok := ss[id]
	if !ok {
		s = &Session{ID: id, State: Starting, Started: e.At, Changed: e.At}
		ss[id] = s
	}
	if cwd := e.str("cwd"); cwd != "" {
		s.Cwd = cwd
	}
	if e.Terminal != "" {
		s.Terminal = e.Terminal
	}
	s.Last = e.At
	set := func(st State) {
		if s.State != st {
			s.State, s.Changed = st, e.At
		}
	}
	switch e.Name {
	case "SessionStart":
		if e.str("source") == "resume" {
			s.Resumed = true
		}
		set(NeedsInput)
	case "UserPromptSubmit":
		s.Title, s.Tool, s.Error = firstLine(e.str("prompt")), "", ""
		set(Working)
	case "PreToolUse":
		s.Tool = e.str("tool_name")
		set(Working)
	case "PostToolUse", "PostToolUseFailure":
		if fileTools[e.str("tool_name")] {
			s.touch(e.toolInput("file_path"))
		}
		s.Tool = ""
		set(Working)
	case "PermissionRequest":
		s.Tool = e.str("tool_name")
		set(NeedsPermission)
	case "Notification":
		switch e.str("notification_type") {
		case "permission_prompt":
			set(NeedsPermission)
		case "idle_prompt", "elicitation_dialog":
			if s.State != Idle {
				set(NeedsInput)
			}
		}
	case "Stop":
		s.Tool = ""
		set(Idle)
	case "StopFailure":
		s.Tool, s.Error = "", firstLine(e.str("error"))
		set(Errored)
	case "SessionEnd":
		if s.Empty() {
			delete(ss, id) // claude opened and closed (or resumed another): nothing to show
			return true
		}
		s.Tool = ""
		set(Done)
	}
	return true
}

// Empty reports a session with nothing to show yet: no prompt, no changed
// file, and no earlier conversation it resumed.
func (s *Session) Empty() bool {
	return s.Title == "" && s.Error == "" && len(s.Files) == 0 && !s.Resumed
}

func (s *Session) touch(path string) {
	if path == "" {
		return
	}
	for _, f := range s.Files {
		if f == path {
			return
		}
	}
	s.Files = append(s.Files, path)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > 120 {
		s = string(r[:119]) + "…"
	}
	return s
}

// Ordered is the sessions to show (not empty ones): those waiting on a
// person first, longest waiting first; then working ones, most recent
// first; ended ones last.
func (ss Sessions) Ordered() []*Session {
	out := make([]*Session, 0, len(ss))
	for _, s := range ss {
		if !s.Empty() {
			out = append(out, s)
		}
	}
	rank := func(s *Session) int {
		switch {
		case s.State.Attention():
			return 0
		case s.State == Done:
			return 2
		}
		return 1
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		if rank(a) == 0 && !a.Changed.Equal(b.Changed) {
			return a.Changed.Before(b.Changed) // waiting longest first
		}
		if !a.Last.Equal(b.Last) {
			return a.Last.After(b.Last)
		}
		return a.ID < b.ID
	})
	return out
}
