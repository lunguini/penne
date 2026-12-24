// Package agent tracks coding-agent sessions from what the agents report
// about themselves: the hooks of Claude Code, Codex and Gemini CLI (see
// Adapters). State comes from those reports, never from guessing at
// terminal output.
package agent

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
	NeedsInput            // waiting for the user to answer or type (Dialog tells which)
	Idle                  // the turn is done: its result is ready to read
	Done                  // the session ended
	Errored               // the turn failed (an API error)
	Open                  // idle, with nothing known to be ready
)

func (s State) String() string {
	return [...]string{"Starting", "Working", "Permission", "Needs input", "Ready", "Ended", "Error", "Open"}[s]
}

// Attention reports states that wait on a person.
func (s State) Attention() bool {
	return s == NeedsPermission || s == NeedsInput || s == Idle || s == Errored
}

// NeedsUser reports states in which the agent can do nothing until the user
// does: the ones to go through one by one.
func (s State) NeedsUser() bool { return s == NeedsPermission || s == NeedsInput }

// Session is one agent session as its reports describe it.
type Session struct {
	ID       string `json:"id"`
	Agent    Kind   `json:"agent,omitempty"` // which agent it is
	Cwd      string `json:"cwd,omitempty"`
	Root     string `json:"-"`                  // the workspace it was first seen in, which keeps it
	Terminal string `json:"-"`                  // the Penne terminal it runs in ("" unknown)
	Zmx      string `json:"-"`                  // a zmx session it runs in that no Penne terminal shows ("": none)
	State    State  `json:"-"`                  // a kept session comes back ended
	Name     string `json:"name,omitempty"`     // the user's name for it
	Goal     string `json:"goal,omitempty"`     // the prompt that says what it is for, first line
	Prompt   string `json:"prompt,omitempty"`   // the last prompt, first line
	Tool     string `json:"-"`                  // the tool in use or asked about
	Doing    string `json:"doing,omitempty"`    // its to-do list's item in progress
	Activity string `json:"activity,omitempty"` // what its last tool call did, as it ran
	// ActivityPast is the same once the call is over ("Ran go test" for
	// "Running go test").
	ActivityPast string    `json:"activityPast,omitempty"`
	Files        []string  `json:"files,omitempty"`  // files its tools changed, in order first touched
	Places       []Place   `json:"places,omitempty"` // the working trees it works in (its folder's first)
	Resumed      bool      `json:"resumed,omitempty"`
	Error        string    `json:"error,omitempty"`
	Started      time.Time `json:"started"`
	Changed      time.Time `json:"-"` // when State last changed
	Last         time.Time `json:"last"`

	// FirstTool is when it first used a tool: until then it changed nothing.
	FirstTool time.Time `json:"firstTool,omitzero"`

	Asks    []Ask   `json:"asks,omitempty"`    // what the user asked, in full: the one that says what it is for, then the latest
	AsksCut bool    `json:"asksCut,omitempty"` // there were more in between
	Answer  Answer  `json:"answer,omitzero"`   // the agent's last final message
	Checks  []Check `json:"checks,omitempty"`  // the tests, linters and builds it ran, the latest run of each, oldest first
	Whole   bool    `json:"whole,omitempty"`   // its hooks reported all of its life, from its start

	Label    string `json:"label,omitempty"`  // Claude Code's name for it
	Worked   bool   `json:"worked,omitempty"` // it was seen working
	Reported bool   `json:"-"`                // its hooks report, this run
	Listed   bool   `json:"-"`                // Claude Code lists it as live
	Silent   bool   `json:"-"`                // it works, yet its hooks do not report
	Noted    bool   `json:"-"`                // the user's comments are on it, which keeps it on the list

	worked bool      // since it was first listed
	busy   time.Time // when it was first seen working

	Requests []*Request `json:"-"` // the permissions it waits for, oldest first
	calls    []toolCall // the latest tool calls seen starting
	dialog   openDialog // the dialog in its terminal, but for permissions (Dialog)

	Subagents []Subagent `json:"-"` // running ones, in the order they started
	launches  []launch   // subagents being started
	turnOver  bool       // its own turn is done (subagents may still run)
	subAsks   bool       // the permission it waits for is a subagent's

	edited  time.Time            // when a tool last changed a file, this run
	started map[string]time.Time // checks started and not yet reported on, by tool call
}

// Place is a git working tree a session works in.
type Place struct {
	Top    string `json:"top"`
	Branch string `json:"branch,omitempty"` // a short commit when detached
	Files  int    `json:"files,omitempty"`  // how many of the session's files are in it
	// Outside: it is neither the workspace's tree nor in it, so a session
	// running there (in a worktree, say) owns its changes.
	Outside bool `json:"outside,omitempty"`
	// Repo is, for a linked worktree, its repository's git folder: what it
	// was of, once its folder is gone.
	Repo string `json:"repo,omitempty"`
}

// Title is what the session is called: the user's name for it, else what
// it is for. Unlike the last prompt it stays put as the session goes on.
func (s *Session) Title() string {
	if s.Name != "" {
		return s.Name
	}
	if s.Goal != "" {
		return s.Goal
	}
	return s.Label
}

// Detailed reports a session whose hooks said what it did: its prompts
// and the files its tools changed.
func (s *Session) Detailed() bool {
	return s.Reported || s.Prompt != "" || len(s.Files) > 0
}

// ask takes a prompt: the last one, and the goal until a prompt says
// enough to be one ("hi" or "/model" gives way to the next).
func (s *Session) ask(prompt string, at time.Time) {
	if strings.HasPrefix(strings.TrimSpace(prompt), "<task-notification") {
		return // a background task reporting back, not the user
	}
	s.keepAsk(prompt, at)
	s.Prompt = firstLine(PlainText(prompt, 0))
	if s.Prompt != "" && (s.Goal == "" || slight(s.Goal) && !slight(s.Prompt)) {
		s.Goal = s.Prompt
	}
}

// slight reports a prompt too short to say what a session is for, or one
// that is not the user's words (a command, or an injected <notification>).
func slight(p string) bool {
	if commanded(p) {
		return true
	}
	return len(strings.Fields(p)) < 3 && len([]rune(p)) < 20
}

// Dirs are the folders whose working trees the session works in: where it
// runs, the trees already known, and where its changed files are.
func (s *Session) Dirs() []string {
	var out []string
	seen := map[string]bool{}
	add := func(d string) {
		if d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	add(s.Cwd)
	for _, p := range s.Places {
		add(p.Top)
	}
	for _, f := range s.Files {
		if filepath.IsAbs(f) {
			add(filepath.Dir(f))
		}
	}
	return out
}

// End marks the session ended at t.
func (s *Session) End(t time.Time) {
	s.Tool, s.dialog = "", openDialog{}
	s.Listed, s.Reported, s.Silent, s.worked = false, false, false, false
	s.settleRequests(nil)
	s.noSubagents()
	if s.State != Done {
		s.State, s.Changed = Done, t
	}
}

// maxKept is how many ended sessions a workspace remembers.
const maxKept = 20

// Keep is the sessions to remember for the workspace root, newest first:
// live ones, the latest ended ones, and all with comments.
func (ss Sessions) Keep(root string) []Session {
	var out []Session
	ended := 0
	all := ss.Ordered()
	sort.SliceStable(all, func(i, j int) bool { return all[i].Last.After(all[j].Last) })
	for _, s := range all {
		if s.Root != root {
			continue
		}
		if s.State == Done {
			if ended++; ended > maxKept && !s.Noted {
				continue
			}
		}
		k := *s
		if s.State != Done || len(s.started) > 0 {
			k.Whole = false // it may go on, or end, with no Penne to see it
		}
		out = append(out, k)
	}
	return out
}

// Restore puts kept sessions of the workspace root back, as ended ones. One
// that already reported this run keeps its state and takes its name, goal
// and history.
func (ss Sessions) Restore(root string, kept []Session) {
	for _, k := range kept {
		if k.ID == "" {
			continue
		}
		s, live := ss[k.ID]
		if !live {
			k.Root, k.State, k.Changed = root, Done, k.Last
			ss[k.ID] = &k
			continue
		}
		if s.Name == "" {
			s.Name = k.Name
		}
		if k.Goal != "" && (!slight(k.Goal) || slight(s.Goal)) {
			s.Goal = k.Goal
		}
		if s.Prompt == "" {
			s.Prompt = k.Prompt
		}
		files := s.Files
		s.Files = k.Files
		for _, f := range files {
			s.touch(f)
		}
		if len(s.Places) == 0 {
			s.Places = k.Places
		}
		if !k.FirstTool.IsZero() {
			s.FirstTool = k.FirstTool
		}
		s.restoreRecord(k)
		s.Root, s.Started = root, k.Started
	}
}

// Event is one hook report: the event's name and payload, and the terminal
// it came from.
type Event struct {
	Name     string
	Agent    Kind // the agent that reports (see Normalized)
	Terminal string
	Payload  map[string]any
	At       time.Time
	// Prior is, for a PreToolUse of a tool that changes files, those
	// files as they were before it ran (read before the hook was
	// answered, so the tool has not written yet), by path; files missing
	// or larger than MaxPrior are left out.
	Prior map[string][]byte
	// Absent are the files of that tool that were not there.
	Absent []string
	// Lost: reports before this one did not get through (the queue was
	// full, or one was too large), of any session.
	Lost bool
	// Ask is what a PermissionRequest asks, read by the receiver (nil:
	// Apply reads it).
	Ask *Request

	over *Hold // not a report: the hook of a request ended unanswered
}

// MaxPrior is the largest file kept in Event.Prior.
const MaxPrior = 5 << 20

// maxPriorFiles is the most files one event keeps in Prior.
const maxPriorFiles = 50

// Files is the files the event's tool call changes, or changed: Claude
// Code's and Gemini CLI's file tools, and Codex's apply_patch.
func (e Event) Files() []string { return changedFiles(e) }

// maxPriorBytes is the most bytes of files one event keeps in Prior, with
// the receiver's queue empty (priorBudget).
const maxPriorBytes = 16 << 20

// priorBudget is the bytes an event may keep in Prior with queued events
// waiting: less the fuller the queue, so a burst of edits to big files
// while Penne is busy holds a bounded total.
func priorBudget(queued int) int64 { return maxPriorBytes / int64(1+queued) }

// readPrior reads the files a PreToolUse's tool is about to change,
// within budget bytes, and lists those that are not there.
func readPrior(e Event, budget int64) (prior map[string][]byte, absent []string) {
	if e.Name != "PreToolUse" {
		return nil, nil
	}
	files := e.Files()
	for _, f := range files[:min(len(files), maxPriorFiles)] {
		if _, err := os.Lstat(f); filepath.IsAbs(f) && errors.Is(err, fs.ErrNotExist) {
			absent = append(absent, f)
		}
	}
	return readPriorOf(files, budget), absent
}

// readPriorOf reads paths (absolute, regular, at most MaxPrior each) while
// they fit in budget bytes; one that does not fit is left out, and a
// smaller one after it may still fit.
func readPriorOf(paths []string, budget int64) map[string][]byte {
	var out map[string][]byte
	for _, path := range paths {
		if len(out) >= maxPriorFiles || !filepath.IsAbs(path) {
			continue
		}
		fi, err := os.Stat(path)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > min(MaxPrior, budget) {
			continue
		}
		data, err := readAtMost(path, min(MaxPrior, budget))
		if err != nil {
			continue
		}
		budget -= int64(len(data))
		if out == nil {
			out = map[string][]byte{}
		}
		out[path] = data
	}
	return out
}

// readAtMost reads the file at path, failing when it holds more than
// limit bytes (it may have grown since it was looked at).
func readAtMost(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errors.New("too large")
	}
	return data, err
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

// fileTools change the file named by their tool_input.file_path: Claude
// Code's, and Gemini CLI's replace and write_file.
var fileTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true, "replace": true, "write_file": true}

// changedFiles is the files a finished tool call changed: its file_path,
// or each file a Codex apply_patch names (relative to the session's
// folder).
func changedFiles(e Event) []string {
	tool := e.str("tool_name")
	if fileTools[tool] {
		return []string{e.toolInput("file_path")}
	}
	if tool != "apply_patch" {
		return nil
	}
	in, _ := e.Payload["tool_input"].(map[string]any)
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		text, _ := in[k].(string)
		for _, line := range strings.Split(text, "\n") {
			for _, head := range []string{"*** Update File: ", "*** Add File: ", "*** Delete File: ", "*** Move to: "} {
				if p, ok := strings.CutPrefix(line, head); ok && strings.TrimSpace(p) != "" {
					p = strings.TrimSpace(p)
					if !filepath.IsAbs(p) && e.str("cwd") != "" {
						p = filepath.Join(e.str("cwd"), p)
					}
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// geminiEvents are Gemini CLI's hook events in Claude Code's words.
var geminiEvents = map[string]string{
	"BeforeAgent": "UserPromptSubmit",
	"BeforeTool":  "PreToolUse",
	"AfterTool":   "PostToolUse",
	"AfterAgent":  "Stop",
}

// Normalized is the event in Claude Code's vocabulary, which Apply speaks:
// another agent's event names and notification types become Claude Code's
// (Codex already uses them). It is idempotent, and leaves the payload the
// event came with unchanged.
func (e Event) Normalized() Event {
	if e.Agent != Gemini {
		return e
	}
	if name, ok := geminiEvents[e.Name]; ok {
		e.Name = name
	}
	if e.Name == "Notification" && e.str("notification_type") == "ToolPermission" {
		p := make(map[string]any, len(e.Payload))
		for k, v := range e.Payload {
			p[k] = v
		}
		p["notification_type"] = "permission_prompt"
		e.Payload = p
	}
	return e
}

// Sessions is every session seen, by ID.
type Sessions map[string]*Session

// Apply folds one report into the sessions: the session it names is
// created on first sight and moved to the state the event means. Unknown
// events only mark activity. It reports whether anything changed.
func (ss Sessions) Apply(e Event) bool {
	e = e.Normalized()
	if e.Lost {
		for _, s := range ss {
			s.Whole = false
		}
	}
	id := e.str("session_id")
	if id == "" {
		return false
	}
	s, ok := ss[id]
	if e.over != nil {
		if ok {
			s.gone(e.over, e.At)
		}
		return ok
	}
	if !ok {
		s = &Session{ID: id, Agent: e.Agent, State: Starting, Started: e.At, Changed: e.At}
		ss[id] = s
	}
	sub := e.str("agent_id") // the subagent it comes from ("": the session itself)
	if cwd := e.str("cwd"); cwd != "" && (sub == "" || s.Cwd == "") {
		s.Cwd = cwd // a subagent may run in a worktree of its own
	}
	if e.Terminal != "" {
		s.Terminal = e.Terminal
	}
	s.Last = e.At
	if e.Name == "SessionStart" && sub == "" && e.str("source") != "compact" {
		s.begins(e)
	}
	s.Reported, s.Silent = true, false
	if s.FirstTool.IsZero() && slices.Contains([]string{"PreToolUse", "PostToolUse", "PostToolUseFailure"}, e.Name) {
		s.FirstTool = e.At
	}
	set := func(st State) {
		if st == Working && (s.subAsks && s.asking() || s.waitsHere()) {
			st = NeedsPermission // the rest goes on, but a call waits for the user
		}
		if s.State != st {
			s.State, s.Changed = st, e.At
		}
	}
	s.asked(e)
	s.follow(e)
	s.check(e) // a subagent's checks and edits are the session's
	if sub != "" {
		s.applySubagent(e, sub, set)
		return true
	}
	switch e.Name {
	case "SessionStart":
		if src := e.str("source"); src != "compact" {
			s.noSubagents()
			s.turnOver = false
		}
		if e.str("source") == "resume" {
			s.Resumed = true
		}
		set(NeedsInput)
	case "UserPromptSubmit":
		s.ask(e.str("prompt"), e.At)
		s.launches, s.turnOver, s.subAsks = nil, false, false
		for i := range s.Subagents { // nothing is asked while the user types
			s.Subagents[i].Asking = false
		}
		s.Tool, s.Error, s.Doing, s.Activity, s.ActivityPast = "", "", "", "", ""
		set(Working)
	case "PreToolUse":
		s.Tool, s.turnOver = e.str("tool_name"), false
		s.note(e)
		s.launching(e)
		set(Working)
	case "PostToolUse", "PostToolUseFailure":
		for _, f := range changedFiles(e) {
			s.touch(f)
		}
		s.Tool = ""
		s.launched(e)
		set(Working)
	case "PermissionRequest":
		s.Tool = e.str("tool_name")
		s.note(e)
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
		s.answered(e)
		s.stopped(e, set)
	case "Interrupt": // Codex: the user stopped the turn, and has the prompt
		s.Tool, s.launches, s.turnOver = "", nil, true
		s.noSubagents()
		set(NeedsInput)
	case "StopFailure":
		s.Tool, s.Error = "", firstLine(e.str("error"))
		s.noSubagents()
		set(Errored)
	case "SessionEnd":
		s.Listed = false
		if s.Empty() {
			delete(ss, id) // claude opened and closed (or resumed another): nothing to show
			return true
		}
		s.End(e.At)
	}
	return true
}

// Empty reports a session with nothing to show yet: no prompt, no changed
// file, no permission asked, no comment on it, and no earlier conversation
// it resumed.
func (s *Session) Empty() bool {
	if s.Noted || s.Listed && !s.Reported || s.Worked && s.Label != "" || len(s.Requests) > 0 {
		return false
	}
	return s.Goal == "" && s.Name == "" && s.Error == "" && len(s.Files) == 0 && !s.Resumed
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
