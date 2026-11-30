package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/agent"
)

// Layout IDs of the Agents pane.
const (
	agentPrefix    = "agent:"
	idAgentConnect = "agents.connect"
)

// agentState is the Agents pane: the sessions Claude Code's hooks report,
// where they report to, and whether Penne's hook is installed.
type agentState struct {
	sessions  agent.Sessions
	url       string // the receiver's URL ("" when it could not start)
	err       error  // why it could not
	installed bool   // Penne's hook is in Claude Code's settings
	outdated  bool   // but not for every event Penne now listens to
	checked   bool   // installed has been read

	clock    time.Time // now, for how long sessions have waited (a tick old)
	listing  bool      // a listing of sessions is being made
	failures int       // listings in a row that failed
	skipped  int       // polls let pass since the last, after failures
	scroll   glide     // where the list is scrolled
	renaming string    // the session whose name is being edited ("": none)
	name     flatui.TextField
}

// receiver is where agent reports arrive (an *agent.Receiver).
type receiver interface {
	URL() string
	Events() <-chan agent.Event
	Close() error
}

// startAgents starts the hook receiver, folds its reports into the
// sessions as they arrive, and reads whether the hook is installed.
func (s *State) startAgents(fx flatte.Effects[State]) {
	a := &s.agents
	a.sessions = agent.Sessions{}
	r, err := s.deps.listenAgents()
	if err != nil {
		a.err = err
		return
	}
	a.url = r.URL()
	flatte.Stream(fx, "agents.events",
		func(ctx context.Context, emit func(agent.Event)) {
			defer r.Close()
			for {
				select {
				case <-ctx.Done():
					return
				case e, ok := <-r.Events():
					if !ok {
						return
					}
					emit(e)
				}
			}
		},
		func(s *State, e agent.Event) { s.agentReport(e, fx) })
	_ = flatte.Every(fx, "agents.clock", agentClockEvery, func(s *State, now time.Time) { s.agents.clock = now })
	s.checkHooks(fx)
	s.listSessions(fx)
	_ = flatte.Every(fx, "agents.poll", agentPollEvery, func(s *State, _ time.Time) { s.listSessions(fx) })
}

// agentPollEvery is how often Claude Code is asked for its sessions.
const agentPollEvery = 5 * time.Second

// After maxListFailures listings in a row failed (no claude, or one too
// old to list), Penne asks only every retryPolls polls.
const (
	maxListFailures = 3
	retryPolls      = 60
)

// listSessions asks Claude Code for its live sessions, off the loop, while
// the pane shows.
func (s *State) listSessions(fx flatte.Effects[State]) {
	a := &s.agents
	if a.listing || s.hideSessions {
		return
	}
	if a.failures >= maxListFailures && a.skipped < retryPolls {
		a.skipped++
		return
	}
	a.listing, a.skipped = true, 0
	claude, root := agent.ClaudeOf(s.settings.cfg.Agents.AgentCommand()), s.rootAbs()
	listAgents, processParents := s.deps.listAgents, s.deps.processParents
	shells, sessions := map[int]string{}, map[string]string{}
	for _, tm := range s.terms.list {
		if tm.proc != nil && !tm.exited {
			shells[tm.proc.Pid()] = strconv.Itoa(tm.id)
			if tm.session != "" {
				sessions[tm.session] = strconv.Itoa(tm.id) // its shell runs under zmx, not under the client
			}
		}
	}
	zmxPath, listSessions := s.zmxProgram(), s.deps.listSessions
	at := time.Now()
	flatte.Go(fx, "agents.list",
		func(ctx context.Context) ([]agent.Listed, error) {
			ls, err := listAgents(ctx, claude)
			if err != nil {
				return nil, err
			}
			if len(sessions) > 0 && len(ls) > 0 && zmxPath != "" {
				if live, err := listSessions(ctx, zmxPath); err == nil {
					for name, id := range sessions {
						if z, ok := live[name]; ok && z.Pid > 0 {
							shells[z.Pid] = id
						}
					}
				}
			}
			var parents map[int]int
			if len(shells) > 0 && len(ls) > 0 {
				parents = processParents(ctx)
			}
			for i := range ls {
				ls[i].Terminal = agent.Under(ls[i].Pid, parents, shells)
				ls[i].Inside = inTree(ls[i].Cwd, root)
			}
			return ls, nil
		},
		func(s *State, ls []agent.Listed, err error) {
			a := &s.agents
			a.listing = false
			if err != nil {
				a.failures++
				return
			}
			a.failures = 0
			if at.After(a.clock) {
				a.clock = at
			}
			for _, sess := range a.sessions.Observe(ls, root, at) {
				s.locate(sess, fx)
			}
		})
}

// agentReport folds one report into the sessions; a report of an agent
// that may have changed files lists its working tree's changes afresh.
func (s *State) agentReport(e agent.Event, fx flatte.Effects[State]) {
	id, _ := e.Payload["session_id"].(string)
	was, files := "", 0
	if sess := s.agents.sessions[id]; sess != nil {
		was, files = sess.Cwd, len(sess.Files)
	}
	s.agents.sessions.Apply(e)
	if e.At.After(s.agents.clock) {
		s.agents.clock = e.At
	}
	sess := s.agents.sessions[id]
	if sess == nil {
		return
	}
	if sess.Root == "" {
		sess.Root = s.rootAbs()
	}
	switch e.Name {
	case "PostToolUse", "Stop", "SessionEnd":
		s.refreshChanges(sess.Cwd, fx)
		for _, p := range sess.Places[min(1, len(sess.Places)):] { // the other repos it works in
			s.refreshChanges(p.Top, fx)
		}
	}
	switch {
	case e.Name == "SessionStart", e.Name == "UserPromptSubmit", e.Name == "Stop", sess.Cwd != was, len(sess.Files) != files:
		s.locate(sess, fx)
	}
}

// agentClockEvery is how often the waiting times move on.
const agentClockEvery = 30 * time.Second

// locate finds, off the loop, the working trees and branches sess works
// in. A newer look supersedes an older one.
func (s *State) locate(sess *agent.Session, fx flatte.Effects[State]) {
	id, root, dirs, files := sess.ID, s.rootAbs(), sess.Dirs(), append([]string(nil), sess.Files...)
	placeOf := s.deps.placeOf
	flatte.Latest(fx, "agents.places:"+id,
		func(ctx context.Context) ([]agent.Place, error) {
			return findPlaces(ctx, root, dirs, files, placeOf), ctx.Err()
		},
		func(s *State, places []agent.Place, err error) {
			if sess := s.agents.sessions[id]; sess != nil && err == nil {
				sess.Places = places
			}
		})
}

// findPlaces is the working trees holding dirs, each with how many of
// files it holds (a nested tree counts its own).
func findPlaces(ctx context.Context, root string, dirs, files []string, placeOf func(context.Context, string) (string, string, error)) []agent.Place {
	var out []agent.Place
	index := map[string]int{}
	for _, d := range dirs {
		if ctx.Err() != nil {
			return nil
		}
		top, branch, err := placeOf(ctx, d)
		if err != nil {
			continue
		}
		if _, ok := index[top]; !ok {
			index[top] = len(out)
			out = append(out, agent.Place{Top: top, Branch: branch, Outside: !inTree(top, root) && !inTree(root, top)})
		}
	}
	for _, f := range files {
		for d := filepath.Dir(realPath(f)); ; d = filepath.Dir(d) {
			if i, ok := index[d]; ok {
				out[i].Files++
				break
			}
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	return out
}

// checkHooks reads whether Penne's hook is in Claude Code's settings.
func (s *State) checkHooks(fx flatte.Effects[State]) {
	settingsPath := s.deps.settingsPath
	flatte.Go(fx, "agents.check",
		func(context.Context) ([2]bool, error) {
			p, err := settingsPath()
			if err != nil {
				return [2]bool{}, err
			}
			some, all, err := agent.Installed(p)
			return [2]bool{some, all}, err
		},
		func(s *State, has [2]bool, err error) {
			a := &s.agents
			a.checked = true
			a.installed, a.outdated = has[0] && err == nil, has[0] && !has[1] && err == nil
		})
}

// termEnv is what terminal id's shell gets so Claude Code's hook (when
// installed) reports to this Penne, naming the terminal.
func (s *State) termEnv(id int) []string {
	env := colorFGBGEnv(s.appearance, os.LookupEnv)
	if s.agents.url == "" {
		return env
	}
	return append(env, agent.EnvHookURL+"="+s.agents.url, agent.EnvTerminal+"="+strconv.Itoa(id))
}

// connectClaude asks before adding Penne's hook to Claude Code's settings
// (Agents ▸ Connect Claude Code…), then adds it.
func (s *State) connectClaude(fx flatte.Effects[State]) {
	path, err := s.deps.settingsPath()
	if err != nil {
		s.notice = "Could not find Claude Code's settings: " + err.Error()
		return
	}
	title, ok := "Show Claude Code sessions in Penne?", "Connect"
	if s.agents.outdated {
		title, ok = "Update Penne's connection to Claude Code?", "Update"
	}
	flatte.Alert(fx, "agents.connect", flatte.AlertDialog{
		Title: title,
		Message: "Penne will add a hook to " + tildePath(path) + " for " + strconv.Itoa(len(agent.HookEvents)) +
			" Claude Code events. It reports a session's state to Penne only when claude runs in a Penne terminal, and does nothing elsewhere. The current file is kept as settings.json.penne-backup; Disconnect removes the hook.",
		Buttons: []string{ok, "Cancel"},
	}, func(s *State, button int, err error) {
		if err != nil || button != 0 {
			return
		}
		s.setHooks(true, path, fx)
	})
}

// setHooks installs or removes the hook off the loop.
func (s *State) setHooks(on bool, path string, fx flatte.Effects[State]) {
	flatte.Go(fx, "agents.install",
		func(context.Context) (struct{}, error) {
			if on {
				return struct{}{}, agent.Install(path)
			}
			return struct{}{}, agent.Uninstall(path)
		},
		func(s *State, _ struct{}, err error) {
			switch {
			case err != nil:
				s.notice = "Claude Code settings not changed: " + err.Error()
			case on:
				s.agents.installed, s.agents.outdated = true, false
				s.notice = "Connected: claude sessions in Penne's terminals show under Agents (new terminals)"
			default:
				s.agents.installed, s.agents.outdated = false, false
				s.notice = "Disconnected Claude Code"
			}
		})
}

// disconnectClaude removes Penne's hook.
func (s *State) disconnectClaude(fx flatte.Effects[State]) {
	path, err := s.deps.settingsPath()
	if err != nil {
		s.notice = err.Error()
		return
	}
	s.setHooks(false, path, fx)
}

// tildePath writes a path under the home directory as ~/….
func tildePath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

// newAgentSession starts the agent command in a new terminal (Agents ▸
// New Agent Session): in a git worktree of its own when the setting asks
// for one, else in the workspace. Without a repository it says so and
// uses the workspace.
func (s *State) newAgentSession(fx flatte.Effects[State]) {
	root := s.project()
	if !s.settings.cfg.Agents.Worktree {
		s.startAgentIn(root, "", fx)
		return
	}
	s.notice = "Making a worktree…"
	newWorktree := s.deps.newWorktree
	flatte.Go(fx, "agents.worktree",
		func(ctx context.Context) ([2]string, error) {
			path, branch, err := newWorktree(ctx, root)
			return [2]string{path, branch}, err
		},
		func(s *State, wt [2]string, err error) {
			if err != nil {
				s.notice = "No worktree (" + err.Error() + "): the agent runs in the workspace"
				s.startAgentIn(root, "", fx)
				return
			}
			s.notice = "Agent session on branch " + wt[1] + " in " + tildePath(wt[0])
			s.startAgentIn(wt[0], filepath.Base(wt[0]), fx)
		})
}

// startAgentIn opens a terminal in dir that runs the agent command, named
// label until the agent sets a title.
func (s *State) startAgentIn(dir, label string, fx flatte.Effects[State]) {
	s.runAgentIn(dir, label, s.settings.cfg.Agents.AgentCommand(), fx)
}

// runAgentIn is startAgentIn with the command to run.
func (s *State) runAgentIn(dir, label, command string, fx flatte.Effects[State]) *terminal {
	s.terms.open = true
	tm := s.newTerminalIn(dir, fx)
	if label == "" {
		label = "agent"
	}
	tm.label = label
	if !tm.exited {
		tm.in.Push([]byte(command + "\r")) // typed at the shell's prompt
	}
	s.focus.Select(int(PaneTerminal))
	return tm
}
