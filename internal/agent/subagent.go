package agent

import (
	"slices"
	"time"
)

// Subagent is an agent a session has running.
type Subagent struct {
	ID          string
	Type        string // "Explore", a custom agent's name, …
	Description string // what it was asked to do ("" unknown)
	Tool        string // the tool in use or asked about
	Asking      bool   // waiting for a tool permission
	Started     time.Time
}

// launch is an agent a tool call is starting, until its start is reported:
// the start does not say what it was asked.
type launch struct{ call, kind, description string }

// agentTools start subagents.
var agentTools = map[string]bool{"Agent": true, "Task": true}

// plainAgent is the type of a subagent started without one.
const plainAgent = "general-purpose"

func (s *Session) subagent(id string) *Subagent {
	for i := range s.Subagents {
		if s.Subagents[i].ID == id {
			return &s.Subagents[i]
		}
	}
	return nil
}

// startSubagent adds subagent id, described by the oldest launch of its
// type. Two of a type started together may swap descriptions until a
// report names the agent it describes (described).
func (s *Session) startSubagent(id, kind string, at time.Time) *Subagent {
	if a := s.subagent(id); a != nil {
		return a
	}
	a := Subagent{ID: id, Type: kind, Started: at}
	if i := slices.IndexFunc(s.launches, func(l launch) bool { return l.kind == kind }); i >= 0 {
		a.Description = s.launches[i].description
		s.launches = slices.Delete(s.launches, i, i+1)
	}
	s.Subagents = append(s.Subagents, a)
	return &s.Subagents[len(s.Subagents)-1]
}

// dropSubagent forgets subagent id. With the session's own turn over and
// no other running, the session is ready.
func (s *Session) dropSubagent(id string, set func(State)) {
	n := len(s.Subagents)
	s.Subagents = slices.DeleteFunc(s.Subagents, func(a Subagent) bool { return a.ID == id })
	if len(s.Subagents) == n {
		return // not one of ours: Claude Code's own helpers report stopping too
	}
	s.settle(set)
}

// asking reports a subagent waiting for a permission.
func (s *Session) asking() bool {
	return slices.ContainsFunc(s.Subagents, func(a Subagent) bool { return a.Asking })
}

// settle is the state after its subagents changed: a permission no
// subagent asks for any more is settled, and a session only its subagents
// kept working is ready once none is left.
func (s *Session) settle(set func(State)) {
	if s.subAsks && !s.asking() {
		s.subAsks = false
		if s.State == NeedsPermission {
			s.Tool = ""
			set(Working)
		}
	}
	if s.turnOver && len(s.Subagents) == 0 && s.State == Working {
		set(Idle)
	}
}

// applySubagent folds a report from inside subagent id: it moves the
// subagent, and the session only where a permission is asked.
func (s *Session) applySubagent(e Event, id string, set func(State)) {
	if e.Name == "SubagentStop" {
		s.dropSubagent(id, set)
		return
	}
	a := s.startSubagent(id, e.str("agent_type"), e.At)
	switch e.Name {
	case "PreToolUse":
		a.Tool, a.Asking = e.str("tool_name"), false
		s.launching(e)
	case "PostToolUse", "PostToolUseFailure":
		a.Tool, a.Asking = "", false
		s.launched(e)
		if fileTools[e.str("tool_name")] {
			s.touch(e.toolInput("file_path"))
		}
	case "PermissionRequest":
		a.Tool, a.Asking = e.str("tool_name"), true
		s.Tool, s.subAsks = a.Tool, true
		set(NeedsPermission)
		return
	}
	s.settle(set)
}

// launching notes an Agent call about to start a subagent.
func (s *Session) launching(e Event) {
	if !agentTools[e.str("tool_name")] {
		return
	}
	kind := e.toolInput("subagent_type")
	if kind == "" {
		kind = plainAgent
	}
	s.launches = append(s.launches, launch{e.str("tool_use_id"), kind, firstLine(e.toolInput("description"))})
}

// launched is an Agent call's result: it started (in the background),
// finished or failed, and no longer waits to start. A result naming its
// agent says for certain what that agent was asked.
func (s *Session) launched(e Event) {
	if !agentTools[e.str("tool_name")] {
		return
	}
	call := e.str("tool_use_id")
	s.launches = slices.DeleteFunc(s.launches, func(l launch) bool { return l.call == call })
	res, _ := e.Payload["tool_response"].(map[string]any)
	id, _ := res["agentId"].(string)
	if a := s.subagent(id); a != nil {
		if d := firstLine(e.toolInput("description")); d != "" {
			a.Description = d
		}
	}
}

// stopped ends the session's own turn. Subagents in the background keep it
// working; the report's background tasks say whether there are any, so one
// that ended unreported (interrupted, say) is forgotten.
func (s *Session) stopped(e Event, set func(State)) {
	s.Tool, s.launches, s.turnOver = "", nil, true
	if tasks, ok := e.Payload["background_tasks"].([]any); ok {
		running := map[string]bool{}
		for _, t := range tasks {
			m, _ := t.(map[string]any)
			if kind, _ := m["type"].(string); kind == "subagent" || kind == "teammate" || kind == "workflow" {
				id, _ := m["id"].(string)
				running[id] = true
			}
		}
		// Task and agent IDs may differ: only a match tells them apart.
		match := slices.ContainsFunc(s.Subagents, func(a Subagent) bool { return running[a.ID] })
		switch {
		case len(running) == 0:
			s.Subagents = nil
		case match:
			s.Subagents = slices.DeleteFunc(s.Subagents, func(a Subagent) bool { return !running[a.ID] })
		}
	}
	if len(s.Subagents) > 0 {
		set(Working)
		return
	}
	s.dropStarted(len(s.started))
	s.subAsks = false
	set(Idle)
}

// noSubagents forgets them all: the session started, ended or failed.
func (s *Session) noSubagents() {
	s.Subagents, s.launches, s.subAsks = nil, nil, false
	s.dropStarted(len(s.started)) // nothing it ran goes on
}
