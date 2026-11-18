package app

import (
	"context"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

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
	checked   bool   // installed has been read
}

// settingsPath is Claude Code's settings file; tests point it elsewhere.
var settingsPath = agent.SettingsPath

// receiver is where agent reports arrive (an *agent.Receiver).
type receiver interface {
	URL() string
	Events() <-chan agent.Event
	Close() error
}

// listenAgents starts the receiver; tests swap it for one whose events
// they feed.
var listenAgents = func() (receiver, error) { return agent.Listen() }

// startAgents starts the hook receiver, folds its reports into the
// sessions as they arrive, and reads whether the hook is installed.
func (s *State) startAgents(fx flatte.Effects[State]) {
	a := &s.agents
	a.sessions = agent.Sessions{}
	r, err := listenAgents()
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
	s.checkHooks(fx)
}

// agentReport folds one report into the sessions; a report of an agent
// that may have changed files lists its working tree's changes afresh.
func (s *State) agentReport(e agent.Event, fx flatte.Effects[State]) {
	s.agents.sessions.Apply(e)
	switch e.Name {
	case "PostToolUse", "Stop", "SessionEnd":
		id, _ := e.Payload["session_id"].(string)
		if sess := s.agents.sessions[id]; sess != nil {
			s.refreshChanges(sess.Cwd, fx)
		}
	}
}

// checkHooks reads whether Penne's hook is in Claude Code's settings.
func (s *State) checkHooks(fx flatte.Effects[State]) {
	flatte.Go(fx, "agents.check",
		func(context.Context) (bool, error) {
			p, err := settingsPath()
			if err != nil {
				return false, err
			}
			return agent.Installed(p)
		},
		func(s *State, ok bool, err error) {
			s.agents.installed, s.agents.checked = ok && err == nil, true
		})
}

// termEnv is what terminal id's shell gets so Claude Code's hook (when
// installed) reports to this Penne, naming the terminal.
func (s *State) termEnv(id int) []string {
	if s.agents.url == "" {
		return nil
	}
	return []string{agent.EnvHookURL + "=" + s.agents.url, agent.EnvTerminal + "=" + strconv.Itoa(id)}
}

// connectClaude asks before adding Penne's hook to Claude Code's settings
// (Agents ▸ Connect Claude Code…), then adds it.
func (s *State) connectClaude(fx flatte.Effects[State]) {
	path, err := settingsPath()
	if err != nil {
		s.notice = "Could not find Claude Code's settings: " + err.Error()
		return
	}
	flatte.Alert(fx, "agents.connect", flatte.AlertDialog{
		Title: "Show Claude Code sessions in Penne?",
		Message: "Penne will add a hook to " + tildePath(path) + " for " + strconv.Itoa(len(agent.HookEvents)) +
			" Claude Code events. It reports a session's state to Penne only when claude runs in a Penne terminal, and does nothing elsewhere. The current file is kept as settings.json.penne-backup; Disconnect removes the hook.",
		Buttons: []string{"Connect", "Cancel"},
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
				s.agents.installed = true
				s.notice = "Connected: claude sessions in Penne's terminals show under Agents (new terminals)"
			default:
				s.agents.installed = false
				s.notice = "Disconnected Claude Code"
			}
		})
}

// disconnectClaude removes Penne's hook.
func (s *State) disconnectClaude(fx flatte.Effects[State]) {
	path, err := settingsPath()
	if err != nil {
		s.notice = err.Error()
		return
	}
	s.setHooks(false, path, fx)
}

// agentClick handles a press in the Agents pane: Connect, or a session
// (showing its terminal). It reports whether it was one.
func (s *State) agentClick(target string, fx flatte.Effects[State]) bool {
	if target == idAgentConnect {
		s.connectClaude(fx)
		return true
	}
	id, ok := strings.CutPrefix(target, agentPrefix)
	if !ok {
		return false
	}
	s.focus.Select(int(PaneSessions))
	if sess, ok := s.agents.sessions[id]; ok && sess.Terminal != "" {
		for i, tm := range s.terms.list {
			if strconv.Itoa(tm.id) == sess.Terminal {
				s.terms.open, s.terms.cur = true, i
				s.focus.Select(int(PaneTerminal))
			}
		}
	}
	return true
}

// Session state colors: attention warm, working cool, errors red, ended
// grey (with the label always saying the state, so color is never alone).
var (
	attentionFg = color.RGBA{0xe0, 0xa0, 0x40, 0xff}
	workingFg   = color.RGBA{0x5b, 0x9b, 0xe6, 0xff}
	errorFg     = color.RGBA{0xe0, 0x60, 0x5a, 0xff}
)

// agentRows is the Agents pane's body: the sessions (waiting ones first),
// or how to get some.
func (s *State) agentRows() []layout.Node {
	a := &s.agents
	shown := a.sessions.Ordered()
	switch {
	case a.err != nil:
		return []layout.Node{emptyState("Agents unavailable", "Penne could not listen for agent reports: "+a.err.Error())}
	case len(shown) == 0 && a.checked && !a.installed:
		return []layout.Node{layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), PadLeft: 2, PadRight: 2, PadTop: 1}, Children: []layout.Node{
			layout.Label{Text: "No agent sessions", Style: body},
			layout.Label{Text: "Connect Claude Code to see each claude session in Penne's terminals here, with its exact state.", Style: subtle, Wrap: true},
			layout.Label{},
			layout.Label{NodeBase: layout.NodeBase{ID: idAgentConnect, Box: layout.Box{Interactive: true, Round: true}}, Text: "Connect Claude Code…", Style: strong},
		}}}
	case len(shown) == 0:
		return []layout.Node{emptyState("No agent sessions", "Run claude in a terminal (⌘J); its sessions show here with their state.")}
	}
	var rows []layout.Node
	for _, sess := range shown {
		rows = append(rows, agentRow(sess, s.reviewable(sess)))
	}
	return rows
}

// agentRow is one session: its state (and tool), its last prompt, and its
// folder and changed files.
func agentRow(sess *agent.Session, review bool) layout.Node {
	st := layout.TextStyle{Bold: true}
	switch {
	case sess.State == agent.Errored:
		st.Fg = errorFg
	case sess.State.Attention():
		st.Fg = attentionFg
	case sess.State == agent.Working || sess.State == agent.Starting:
		st.Fg = workingFg
	default:
		st = subtle
	}
	head := []layout.Run{{Text: "● " + sess.State.String(), Style: st}}
	if sess.Tool != "" {
		head = append(head, layout.Run{Text: " · " + sess.Tool, Style: subtle})
	}
	title := sess.Title
	if sess.Error != "" {
		title = sess.Error
	}
	if title == "" {
		title = "No prompt yet"
	}
	meta := filepath.Base(sess.Cwd) + " · "
	if n := len(sess.Files); n > 0 {
		meta += strconv.Itoa(n) + " file"
		if n > 1 {
			meta += "s"
		}
		meta += " changed · "
	}
	foot := layout.Row{Children: []layout.Node{
		layout.Label{Text: meta, Style: subtle, Truncate: true},
		layout.Label{NodeBase: layout.NodeBase{ID: agentChangesPrefix + sess.ID, Box: layout.Box{Interactive: true, Round: true}}, Text: "Review changes", Style: strong},
	}}
	if !review {
		foot = layout.Row{Children: []layout.Node{layout.Label{Text: strings.TrimSuffix(meta, " · "), Style: subtle, Truncate: true}}}
	}
	return layout.Col{
		NodeBase: layout.NodeBase{ID: agentPrefix + sess.ID, PadLeft: 1, PadRight: 1, PadBottom: 1, Box: layout.Box{Interactive: true, Round: true}},
		Children: []layout.Node{
			layout.Label{Runs: head, Truncate: true},
			layout.Label{Text: title, Style: body, Truncate: true},
			foot,
		},
	}
}

// reviewable reports a session with changes of its own to list: one in a
// folder outside the workspace (its own worktree), or one whose tools
// changed files. A session in the workspace that changed nothing has
// none: the workspace's changes are someone else's.
func (s *State) reviewable(sess *agent.Session) bool {
	if sess.Cwd == "" {
		return false
	}
	if len(sess.Files) > 0 {
		return true
	}
	rel, err := filepath.Rel(s.rootAbs(), sess.Cwd)
	return err == nil && !filepath.IsLocal(rel)
}

// tildePath writes a path under the home directory as ~/….
func tildePath(p string) string {
	if home, err := filepathHome(); err == nil && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

var filepathHome = os.UserHomeDir

// newWorktree makes an agent session's worktree; tests swap it.
var newWorktree = agent.NewWorktree

// newAgentSession starts the agent command in a new terminal (Agents ▸
// New Agent Session): in a git worktree of its own when the setting asks
// for one, else in the workspace. Without a repository it says so and
// uses the workspace.
func (s *State) newAgentSession(fx flatte.Effects[State]) {
	root, _ := filepath.Abs(s.root)
	if !s.settings.cfg.Agents.Worktree {
		s.startAgentIn(root, "", fx)
		return
	}
	s.notice = "Making a worktree…"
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
	s.terms.open = true
	tm := s.newTerminalIn(dir, fx)
	if label == "" {
		label = "agent"
	}
	tm.label = label
	if !tm.exited {
		tm.in.Push([]byte(s.settings.cfg.Agents.AgentCommand() + "\r")) // typed at the shell's prompt
	}
	s.focus.Select(int(PaneTerminal))
}
