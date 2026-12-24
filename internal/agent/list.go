package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Listed is a session as `claude agents --json` lists it: Claude Code's
// own account of every live session on this machine. It needs no hooks,
// so it works where an organization allows only its own.
type Listed struct {
	SessionID  string `json:"sessionId"`
	Cwd        string `json:"cwd"`
	Name       string `json:"name"`
	Pid        int    `json:"pid"`
	Status     string `json:"status"` // busy, waiting, idle (while its process lives)
	WaitingFor string `json:"waitingFor"`
	State      string `json:"state"` // working, blocked, done, … (background sessions)
	StartedAt  int64  `json:"startedAt"`

	Terminal string `json:"-"` // the Penne terminal it runs in
	Zmx      string `json:"-"` // else the zmx session it runs in ("": none)
	Inside   bool   `json:"-"` // it runs in the workspace
}

// List asks claude (a command name or path) for its sessions.
func List(ctx context.Context, claude string) ([]Listed, error) {
	if _, ok := ctx.Deadline(); !ok { // a caller's deadline wins; else answer within 5s
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, claude, "agents", "--json")
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var ls []Listed
	if err := json.Unmarshal(bytes.TrimSpace(out), &ls); err != nil {
		return nil, fmt.Errorf("claude agents --json: %w", err)
	}
	return ls, nil
}

// ClaudeOf is the claude to ask, given the command agents are started
// with: its program when that is a claude, else the one in PATH.
func ClaudeOf(command string) string {
	if f := strings.Fields(command); len(f) > 0 && filepath.Base(f[0]) == "claude" {
		return f[0]
	}
	return "claude"
}

// Parents is each process's parent (nil where that is not known).
func Parents(ctx context.Context) map[int]int {
	if runtime.GOOS == "windows" {
		return nil
	}
	out, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=").Output()
	if err != nil {
		return nil
	}
	ps := map[int]int{}
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Fields(l); len(f) == 2 {
			pid, _ := strconv.Atoi(f[0])
			ps[pid], _ = strconv.Atoi(f[1])
		}
	}
	return ps
}

// Under is the name of the shell (by pid) that pid runs under, "" for none.
func Under(pid int, parents map[int]int, shells map[int]string) string {
	for n := 0; pid > 1 && n < 100; n++ {
		if t, ok := shells[pid]; ok {
			return t
		}
		pid = parents[pid]
	}
	return ""
}

// state is what the listing says, given the state known before. A session
// that went idle after working is ready; one found idle is just open.
func (l Listed) state(before State, worked bool) State {
	idle := Open
	if worked || before == Idle {
		idle = Idle
	}
	waiting := NeedsInput
	if strings.HasPrefix(l.WaitingFor, "permission") || strings.HasPrefix(l.WaitingFor, "sandbox") {
		waiting = NeedsPermission
	}
	switch l.State {
	case "working":
		return Working
	case "blocked":
		return waiting
	case "failed":
		return Errored
	case "stopped":
		return Done
	case "done":
		return idle
	}
	switch l.Status {
	case "busy":
		return Working
	case "waiting":
		return waiting
	}
	return idle
}

// quietFor is how long after a report the listing may overrule it (an
// interrupted turn is not reported), and how long a session may work
// without a report before its hooks count as not running.
const quietFor = 10 * time.Second

// Observe folds a listing asked for at the given time into the sessions
// and returns those that are new or whose state it changed. Reports know
// more and sooner, so for a session that reports it only settles what
// reports miss: an interrupted turn, and an end. It reports a session gone
// from the listing ended, and forgets one that is not the workspace's.
func (ss Sessions) Observe(ls []Listed, root string, at time.Time) []*Session {
	var changed []*Session
	seen := map[string]bool{}
	for _, l := range ls {
		if l.SessionID == "" {
			continue
		}
		seen[l.SessionID] = true
		s, ok := ss[l.SessionID]
		if ok && s.State == Done && s.Changed.Add(quietFor).After(at) {
			continue // it just ended: its process may linger
		}
		if !ok {
			s = &Session{ID: l.SessionID, State: Open, Started: time.UnixMilli(l.StartedAt), Changed: at}
			ss[l.SessionID] = s
		}
		was := s.State
		if was == Done && ok { // an ended one, resumed
			s.State, s.worked = Open, false
		}
		s.Listed = true
		s.Label = firstLine(l.Name)
		if l.Terminal != "" {
			s.Terminal = l.Terminal
		}
		s.Zmx = l.Zmx
		if s.Root == "" && (l.Inside || s.Terminal != "") {
			s.Root = root
		}
		st := l.state(s.State, s.worked)
		if s.Reported {
			s.overrule(st, at)
		} else {
			if l.Cwd != "" {
				s.Cwd = l.Cwd
			}
			s.Tool = ""
			if st == NeedsInput {
				s.Tool = firstLine(l.WaitingFor)
			}
			if s.State = st; st != was || !ok {
				s.Last = at // not each time: what is kept would change with every listing
			}
		}
		if st == Working {
			if !s.worked {
				s.worked, s.Worked, s.busy = true, true, at
			}
			if !s.Reported && at.Sub(s.busy) >= quietFor {
				s.Silent = true
			}
		}
		if s.State != was || !ok {
			if s.State != was {
				s.Changed = at
			}
			changed = append(changed, s)
		}
	}
	for id, s := range ss {
		if !s.Listed || seen[id] || s.Last.After(at) {
			continue
		}
		s.End(at)
		if s.Root == "" || s.Empty() {
			delete(ss, id)
		}
	}
	return changed
}

// overrule takes the listing's word where reports have been silent: a
// turn or a question that is over, with nothing to say so.
func (s *Session) overrule(st State, at time.Time) {
	if at.Sub(s.Last) < quietFor || len(s.Subagents) > 0 {
		return
	}
	if st == Idle || st == Open {
		s.dialog = openDialog{} // left with Escape, which nothing reports
	}
	switch {
	case (s.State == Working || s.State == NeedsPermission) && (st == Idle || st == Open):
		s.Tool, s.State, s.turnOver = "", Idle, true
		s.settleRequests(nil)
	case s.State == NeedsPermission && st == Working:
		s.Tool, s.State = "", Working // answered in the terminal
		s.settleRequests(nil)
	}
}

// ManagedHooks is Penne's hook as managed settings an administrator can
// deploy where only managed hooks run.
func ManagedHooks() string {
	hooks := map[string]any{}
	for _, ev := range HookEvents {
		hooks[ev] = []any{AdapterOf(Claude).group(ev)}
	}
	b, _ := json.MarshalIndent(map[string]any{"hooks": hooks}, "", "  ")
	return string(b) + "\n"
}
