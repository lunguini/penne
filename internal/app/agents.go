package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/vcs"
)

// Layout IDs of the Agents pane.
const (
	agentPrefix    = "agent:"
	idAgentConnect = "agents.connect"
)

// agentState is the Agents pane: the sessions the agents' hooks report,
// where they report to, and whether Penne's hook is installed in each.
type agentState struct {
	sessions  agent.Sessions
	url       string                    // the receiver's URL ("" when it could not start)
	key       string                    // what a waiting hook knows its answers by
	err       error                     // why it could not
	installed bool                      // Penne's hook is in Claude Code's settings
	outdated  bool                      // but not for every event Penne now listens to
	checked   bool                      // installed has been read
	others    map[agent.Kind]hookStatus // the same for the other agents (agent.Adapters)
	selected  string                    // the session Files follows ("": none)
	sentTo    string                    // the session Send to Agent last typed into
	finding   bool                      // looking for the installed agents off the loop
	last      agent.Kind                // the agent the last New Agent Session started
	hasLast   bool
	// accepted is the changes marked reviewed in each session's review of
	// a file (session, NUL, diff path), by hunkKey (agentreview.go).
	accepted map[string]map[string]bool
	looks    map[string]*fileLook     // what was seen of each file, by the same keys (reviewnew.go)
	shownNew map[string]bool          // the new changes the walk went to, by those keys and theirs
	rounds   map[string]restore.Round // the later rounds of sessions' reviews, by session (reviewround.go)
	marked   []reviewMark             // what Undo takes back in a review, the last at the end (reviewneedles.go)
	comments []restore.Comment        // the user's on sessions' changes, in the order written (comments.go)
	messages []restore.Message        // of comments, reworded and not sent (commentsend.go)
	// What agents asked to check a review said (opinion.go), a count of its
	// changes, and who is asked now or failed, by review.
	opinions    []restore.Opinion
	opinionsVer uint64
	asking      map[string]*opinionRun
	awaited     bool    // the pane was never opened nor closed: the first session opens it
	narrow      bool    // Files and Changed Files show only its files
	touched     touches // what its files are to the tree (refreshTouches)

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
	Key() string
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
	a.url, a.key = r.URL(), r.Key()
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
	s.lookEvery(agentPollEvery, (*State).listSessions, fx)
}

// agentPollEvery is how often Claude Code is asked for its sessions.
const agentPollEvery = 5 * time.Second

// After maxListFailures listings in a row failed (no claude, or one too
// old to list), Penne asks only every retryPolls polls.
const (
	maxListFailures = 3
	retryPolls      = 60
)

// showFirstSession opens the Agents pane when the workspace gets its first
// session, unless the user had it open or closed before.
func (s *State) showFirstSession() {
	if !s.agents.awaited || s.light {
		return
	}
	if here, _ := s.listedSessions(); len(here) > 0 {
		s.setTool(toolAgents, true)
	}
}

// listSessions asks Claude Code for its live sessions, off the loop, while
// the pane shows or waits for the first.
func (s *State) listSessions(fx flatte.Effects[State]) {
	a := &s.agents
	if a.listing || !s.toolOn(toolAgents) && !a.awaited {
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
			others := map[int]string{} // zmx sessions no terminal here shows, by pid
			if len(ls) > 0 && zmxPath != "" {
				if live, err := listSessions(ctx, zmxPath); err == nil {
					for name, z := range live {
						switch id, ok := sessions[name]; {
						case z.Pid <= 0:
						case ok:
							shells[z.Pid] = id
						default:
							others[z.Pid] = name
						}
					}
				}
			}
			var parents map[int]int
			if (len(shells) > 0 || len(others) > 0) && len(ls) > 0 {
				parents = processParents(ctx)
			}
			for i := range ls {
				ls[i].Terminal = agent.Under(ls[i].Pid, parents, shells)
				if ls[i].Terminal == "" {
					ls[i].Zmx = agent.Under(ls[i].Pid, parents, others)
				}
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
			live := s.liveTerminals()
			for _, sess := range a.sessions.Observe(ls, root, at) {
				s.locate(sess, fx)
			}
			s.showFirstSession()
			s.waitingChanged()
			s.forgetReviewOf("") // sessions the listing found gone
			s.returnEnded(live)
		})
}

// agentReport folds one report into the sessions; a report of an agent
// that may have changed files lists its working tree's changes afresh.
func (s *State) agentReport(e agent.Event, fx flatte.Effects[State]) {
	id, _ := e.Payload["session_id"].(string)
	was, files, first := "", 0, true
	if sess := s.agents.sessions[id]; sess != nil {
		was, files, first = sess.Cwd, len(sess.Files), !sess.Reported
	}
	live, asked := s.liveTerminals(), s.lastAsk(id)
	s.agents.sessions.Apply(e)
	if s.agents.sessions[id] == nil {
		s.forgetReviewOf(id) // ended with nothing to show
	}
	defer s.followTouches()
	defer s.readBriefs()
	defer s.waitingChanged()
	defer s.showFirstSession()
	defer s.returnEnded(live)
	if e.At.After(s.agents.clock) {
		s.agents.clock = e.At
	}
	sess := s.agents.sessions[id]
	if sess == nil {
		return
	}
	s.keepSessionStart(e, sess, first, fx)
	s.keepAgentFiles(e, sess, fx)
	if sess.Root == "" {
		sess.Root = s.rootAbs()
	}
	s.followAsks(id, asked, fx)
	s.followWork(id)
	switch e.Name {
	case "PostToolUse", "Stop", "SessionEnd":
		dirs := []string{sess.Cwd}
		for _, p := range sess.Places[min(1, len(sess.Places)):] { // the other repos it works in
			dirs = append(dirs, p.Top)
		}
		s.followReport(fx, dirs...)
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
	placeOf, prior := s.deps.placeOf, slices.Clone(sess.Places)
	flatte.Latest(fx, "agents.places:"+id,
		func(ctx context.Context) ([]agent.Place, error) {
			return findPlaces(vcs.Background(ctx), root, dirs, files, prior, placeOf), ctx.Err()
		},
		func(s *State, places []agent.Place, err error) {
			if sess := s.agents.sessions[id]; sess != nil && err == nil {
				sess.Places = places
			}
		})
}

// findPlaces is the working trees holding dirs, each with how many of
// files it holds (a nested tree counts its own). A worktree of prior whose
// folder is gone stays as it was: what was in it is not looked for above it.
func findPlaces(ctx context.Context, root string, dirs, files []string, prior []agent.Place, placeOf func(context.Context, string) (string, string, error)) []agent.Place {
	var gone []string
	for _, p := range prior {
		if p.Repo != "" && missingDir(p.Top) {
			gone = append(gone, p.Top)
		}
	}
	inGone := func(path string) bool {
		return slices.ContainsFunc(gone, func(top string) bool { return path == top || pathWithin(top, path) })
	}
	var out []agent.Place
	index := map[string]int{}
	for _, d := range dirs {
		if ctx.Err() != nil {
			return nil
		}
		if inGone(d) {
			continue
		}
		top, branch, err := placeOf(ctx, d)
		if err != nil {
			continue
		}
		if _, ok := index[top]; !ok {
			index[top] = len(out)
			out = append(out, agent.Place{Top: top, Branch: branch, Outside: !inTree(top, root) && !inTree(root, top), Repo: vcs.LinkedRepo(top)})
		}
	}
	for _, f := range files {
		if inGone(f) {
			continue
		}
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
	for i, p := range prior { // where they were in the list
		if p.Repo != "" && slices.Contains(gone, p.Top) {
			out = slices.Insert(out, min(i, len(out)), p)
		}
	}
	return out
}

// termEnv is what terminal id's shell gets so Claude Code's hook (when
// installed) reports to this Penne, naming the terminal.
func (s *State) termEnv(id int) []string {
	env := colorFGBGEnv(s.appearance, os.LookupEnv)
	if s.agents.url == "" {
		return env
	}
	return append(env, agent.EnvHookURL+"="+s.agents.url, agent.EnvTerminal+"="+strconv.Itoa(id), agent.EnvHookKey+"="+s.agents.key)
}

// hookFile is where zmx session's hooks find the Penne showing it, which
// may not be the one whose environment its shell has ("": nowhere).
func (s *State) hookFile(session string) string {
	dir, err := s.deps.stateDir()
	if session == "" || err != nil {
		return ""
	}
	return filepath.Join(dir, "hooks", session)
}

// zmxHookEnv points tm's hooks at its session's hook file, and writes this
// Penne's receiver and tm's id in it: a shell that outlives Penne reports
// to the next one that attaches.
func (s *State) zmxHookEnv(tm *terminal, env []string) []string {
	file := s.hookFile(tm.session)
	if file == "" || s.agents.url == "" {
		return env
	}
	if err := agent.WriteHookFile(file, s.agents.url, tm.id, s.agents.key); err != nil {
		s.notice = "Agents in this terminal may not report after a relaunch: " + err.Error()
		return env
	}
	return append(env, agent.EnvHookFile+"="+file)
}

// tildePath writes a path under the home directory as ~/….
func (s *State) tildePath(p string) string {
	home, _ := s.deps.homeDir()
	return tildeIn(home, p)
}

// tildeIn is p with home ("" for none) written ~, off the loop.
func tildeIn(home, p string) string {
	if home != "" && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

// newAgentSession starts an agent in a new terminal (Agents ▸ New Agent
// Session): in a git worktree of its own when the setting asks for one,
// else in the workspace. Without a repository it says so and uses the
// workspace. Which agent (agentChoices): the last used, else the one the
// user set a command for. It asks when several are installed and nothing
// tells which, or when told to (New Agent Session With…). With dir it runs
// there instead (a folder's New Agent Session Here). The installed ones are
// looked for off the loop.
func (s *State) newAgentSession(ask bool, dir string, fx flatte.Effects[State]) {
	a := &s.agents
	if a.finding {
		return
	}
	a.finding = true
	root, find := s.project(), s.deps.findProgram
	flatte.Go(fx, "agents.programs", func(context.Context) ([]agent.Kind, error) {
		var found []agent.Kind
		for _, ad := range agent.Adapters {
			if find != nil && find(ad.Program) {
				found = append(found, ad.Kind)
			}
		}
		return found, nil
	}, func(s *State, found []agent.Kind, _ error) {
		s.agents.finding = false
		if s.project() != root {
			return
		}
		order, sure := s.agentChoices(found)
		if len(order) > 1 && (ask || !sure) {
			s.pickNewAgent(order, root, dir, fx)
			return
		}
		s.startAgentKind(order[0], dir, fx)
	})
}

// agentChoices is the agents a new session can start, the one to start
// first: those found on PATH, and the one the user set a command for,
// which may be elsewhere. sure: something says which it is, the last used
// or that setting. With none it is the configured command's.
func (s *State) agentChoices(found []agent.Kind) (order []agent.Kind, sure bool) {
	cfg := s.settings.cfg.Agents
	set := agentOfCommand(cfg.AgentCommand())
	if (cfg.Command != "" || len(found) == 0) && !slices.Contains(found, set) {
		found = append([]agent.Kind{set}, found...)
	}
	first := found[0]
	if cfg.Command != "" {
		first, sure = set, true
	}
	if last, ok := s.lastAgent(); ok && slices.Contains(found, last) {
		first, sure = last, true
	}
	return append([]agent.Kind{first}, slices.DeleteFunc(slices.Clone(found), func(k agent.Kind) bool { return k == first })...), sure
}

// lastAgent is the agent started last from here, else the one of the
// session that began last, which outlives a restart.
func (s *State) lastAgent() (kind agent.Kind, ok bool) {
	if s.agents.hasLast {
		return s.agents.last, true
	}
	var began time.Time
	for _, sess := range s.agents.sessions {
		if !ok || sess.Started.After(began) {
			kind, began, ok = sess.Agent, sess.Started, true
		}
	}
	return kind, ok
}

// agentOfCommand is the agent a command line starts, by its program's
// name. One naming no adapter (a script of the user's) is Claude Code's:
// what the setting has always been for.
func agentOfCommand(command string) agent.Kind {
	fields := strings.Fields(command)
	for _, ad := range agent.Adapters {
		if len(fields) > 0 && ad.Program == filepath.Base(fields[0]) {
			return ad.Kind
		}
	}
	return agent.Claude
}

// agentCommand is the command that starts kind: the configured one when it
// is kind's, else the agent's own program.
func agentCommand(kind agent.Kind, configured string) string {
	if agentOfCommand(configured) == kind {
		return configured
	}
	return agent.AdapterOf(kind).Program
}

// pickNewAgent asks which of order starts a session, the first as the
// default button.
func (s *State) pickNewAgent(order []agent.Kind, root, dir string, fx flatte.Effects[State]) {
	buttons := make([]string, 0, len(order)+1)
	for _, kind := range order {
		buttons = append(buttons, agent.AdapterOf(kind).Name)
	}
	s.alert(fx, "agents.new", flatte.AlertDialog{Title: "Start which agent?", Buttons: append(buttons, "Cancel")},
		func(s *State, button int, err error) {
			if err != nil || button < 0 || button >= len(order) || s.project() != root {
				return
			}
			s.startAgentKind(order[button], dir, fx)
		})
}

// startAgentKind runs kind's command, in dir when one is given, and
// remembers it as last used.
func (s *State) startAgentKind(kind agent.Kind, dir string, fx flatte.Effects[State]) {
	s.agents.last, s.agents.hasLast = kind, true
	command := agentCommand(kind, s.settings.cfg.Agents.AgentCommand())
	if dir != "" {
		s.runAgentIn(dir, "", command, fx)
		return
	}
	s.startAgentCommand(command, fx)
}

// startAgentCommand opens a terminal for command in the workspace or in a
// new worktree, as the setting asks.
func (s *State) startAgentCommand(command string, fx flatte.Effects[State]) {
	root := s.project()
	if !s.settings.cfg.Agents.Worktree {
		s.runAgentIn(root, "", command, fx)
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
				s.runAgentIn(root, "", command, fx)
				return
			}
			s.notice = "Agent session on branch " + wt[1] + " in " + s.tildePath(wt[0])
			s.runAgentIn(wt[0], filepath.Base(wt[0]), command, fx)
		})
}

// runAgentIn opens a terminal in dir with command until the agent sets a title.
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
