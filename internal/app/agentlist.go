package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
)

// Layout IDs of the Agents list.
const (
	idAgentsView      = "agents.view"    // the list's scrolled window
	idAgentsContent   = "agents.content" // all of the list
	idAgentName       = "agent.name"     // the name being edited
	idAgentCopyHook   = "agents.copyhook"
	idAgentsRows      = "agents.rows"   // the sessions, without the legend
	idAgentsBody      = "agents.body"   // the list and the legend
	idAgentsLegend    = "agents.legend" // what the dots' colors mean
	agentResumePrefix = "agent.resume:"
	agentForgetPrefix = "agent.forget:"
)

// shownSessions is the sessions to list: this workspace's, and live ones
// begun in a folder open earlier.
func (s *State) shownSessions() []*agent.Session {
	root := s.rootAbs()
	var out []*agent.Session
	for _, sess := range s.agents.sessions.Ordered() {
		if sess.State != agent.Done || sess.Root == root {
			out = append(out, sess)
		}
	}
	return out
}

// agentClick handles a press in the Agents pane: Connect, Resume, Forget,
// or a session (showing its terminal; a double-click renames it). It
// reports whether it was one.
func (s *State) agentClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	a := &s.agents
	if m.Target == idAgentConnect {
		s.connectClaude(fx)
		return true
	}
	if m.Target == idAgentCopyHook {
		fx.SetClipboard(agent.ManagedHooks())
		s.notice = "Copied: managed settings with Penne's hook, for your administrator"
		return true
	}
	if m.Target == idAgentName {
		s.focus.Select(int(PaneSessions))
		s.inputEvent(m, fx)
		return true
	}
	if id, ok := strings.CutPrefix(m.Target, agentResumePrefix); ok {
		s.resumeSession(a.sessions[id], fx)
		return true
	}
	if id, ok := strings.CutPrefix(m.Target, agentForgetPrefix); ok {
		delete(a.sessions, id)
		return true
	}
	id, ok := strings.CutPrefix(m.Target, agentPrefix)
	if !ok {
		return false
	}
	s.focus.Select(int(PaneSessions))
	sess := a.sessions[id]
	switch {
	case sess == nil:
	case m.Clicks == 2:
		s.renameSession(sess)
	default:
		s.showSession(sess, fx)
	}
	return true
}

// terminalOf is the terminal a live session runs in, or nil.
func (s *State) terminalOf(sess *agent.Session) *terminal {
	if sess.Terminal == "" || sess.State == agent.Done {
		return nil
	}
	for _, tm := range s.terms.list {
		if strconv.Itoa(tm.id) == sess.Terminal {
			return tm
		}
	}
	return nil
}

// showSession shows the terminal sess runs in and points at it.
func (s *State) showSession(sess *agent.Session, fx flatte.Effects[State]) {
	tm := s.terminalOf(sess)
	if tm == nil {
		return
	}
	s.terms.open = true
	s.showTerminal(tm)
	s.pointAt(tm, fx)
}

// renameSession edits sess's name in place, its title selected.
func (s *State) renameSession(sess *agent.Session) {
	s.cancelFieldPaste(&s.agents.name)
	s.hideSessions = false
	s.agents.renaming, s.agents.name = sess.ID, flatui.TextField{}
	s.agents.name.InsertText(sess.Title())
	s.agents.name.SelectAll()
	s.focus.Select(int(PaneSessions))
}

// commitName keeps the edited name; an empty one, or the goal itself,
// goes back to the goal.
func (s *State) commitName() {
	a := &s.agents
	if sess := a.sessions[a.renaming]; sess != nil {
		sess.Name = strings.TrimSpace(a.name.Value)
		if sess.Name == sess.Goal {
			sess.Name = ""
		}
	}
	a.renaming = ""
}

// renameKey edits the name while one is being edited.
func (s *State) renameKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	a := &s.agents
	if a.renaming == "" || s.focused() != PaneSessions {
		return false
	}
	switch k.Key {
	case flatte.KeyEnter, flatte.KeyTab:
		s.commitName()
	case flatte.KeyEscape:
		a.renaming = ""
	default:
		return s.inputEvent(k, fx)
	}
	return true
}

// currentSession is the live session in the shown terminal, or nil.
func (s *State) currentSession() *agent.Session {
	tm := s.terms.current()
	if tm == nil {
		return nil
	}
	return s.sessionIn(tm)
}

// sessionIn is the live session running in tm, or nil.
func (s *State) sessionIn(tm *terminal) *agent.Session {
	for _, sess := range s.agents.sessions.Ordered() {
		if sess.State != agent.Done && sess.Terminal == strconv.Itoa(tm.id) {
			return sess
		}
	}
	return nil
}

// termName is tm's tab label: the name the user gave its session, else
// the terminal's own.
func (s *State) termName(tm *terminal) string {
	if sess := s.sessionIn(tm); sess != nil && sess.Name != "" {
		return sess.Name
	}
	return tm.name()
}

// endSessions marks the sessions in terminal id ended: its shell is gone,
// and a killed agent does not always report its end.
func (s *State) endSessions(id int) {
	for _, sess := range s.agents.sessions {
		if sess.Terminal == strconv.Itoa(id) {
			sess.End(s.agents.clock)
			if sess.Changed.Before(sess.Last) {
				sess.Changed = sess.Last
			}
		}
	}
}

// resumable reports an ID safe to type at a shell.
func resumable(id string) bool {
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return id != "" && id[0] != '-'
}

// resumeSession continues an ended session in a new terminal, where it
// ran.
func (s *State) resumeSession(sess *agent.Session, fx flatte.Effects[State]) {
	if sess == nil || sess.State != agent.Done || !resumable(sess.ID) {
		return
	}
	if fi, err := os.Stat(sess.Cwd); err != nil || !fi.IsDir() {
		s.notice = "Cannot resume: " + tildePath(sess.Cwd) + " is gone"
		return
	}
	tm := s.runAgentIn(sess.Cwd, sess.Title(), s.settings.cfg.Agents.AgentCommand()+" --resume "+sess.ID, fx)
	if !tm.exited {
		sess.State, sess.Terminal, sess.Changed = agent.Starting, strconv.Itoa(tm.id), s.agents.clock
	}
}

// overAgents reports a target in the Agents list, for the wheel.
func overAgents(target string) bool {
	return strings.HasPrefix(target, "agent") || target == idSessionsPane
}

func (s *State) scrollAgents(m flatte.MouseEvent) {
	s.glideBy(&s.agents.scroll, m, idAgentsView, idAgentsContent)
}

func (s *State) mouseAgentsScroll(m flatte.MouseEvent) bool {
	if m.Button != flatte.MouseWheelUp && m.Button != flatte.MouseWheelDown || !overAgents(m.Target) {
		return false
	}
	s.scrollAgents(m)
	return true
}

func (s *State) mouseSessionsArea(m flatte.MouseEvent) bool {
	if m.Target != idSessionsPane || m.Button != flatte.MouseLeft {
		return false
	}
	s.focus.Select(int(PaneSessions))
	return true
}

// agentsBody is the Agents pane's body: the sessions (waiting ones first),
// or how to get some.
func (s *State) agentsBody(g bool) layout.Node {
	a := &s.agents
	shown := s.shownSessions()
	note := func(n layout.Node) layout.Node {
		// Inset a row's own step inside the body's, in line with the title.
		inset := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1}, Children: []layout.Node{n}}
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Children: []layout.Node{inset}}
	}
	switch {
	case a.err != nil:
		return note(emptyState("Agents unavailable", "Penne could not listen for agent reports: "+a.err.Error(), true))
	case len(shown) == 0 && a.checked && !a.installed:
		return note(emptyState("No agent sessions", "Connect Claude Code to see each claude session in Penne's terminals here, with its exact state.", true,
			layout.Button{NodeBase: layout.NodeBase{ID: idAgentConnect}, Label: "Connect Claude Code…"}))
	case len(shown) == 0:
		return note(emptyState("No agent sessions", "Run claude in a terminal ("+s.chord(mToggleTerm)+"); its sessions show here with their state.", true))
	}
	var rows, elsewhere []layout.Node
	advise := func(text, id, label, tip string) {
		rows = append(rows, layout.Col{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1, PadBottom: 1}, Children: []layout.Node{
			layout.Label{Text: text, Style: subtle, Wrap: true}, linkRow(id, label, tip),
		}})
	}
	silent := false
	for _, sess := range shown {
		silent = silent || sess.Silent && sess.Terminal != "" && sess.State != agent.Done
	}
	switch {
	case !a.checked:
	case !a.installed:
		advise("Connect Claude Code to also see prompts, tools, subagents and changed files.", idAgentConnect, "Connect Claude Code…", "Add Penne's hook to Claude Code's settings")
	case a.outdated:
		advise("This Penne can also show subagents.", idAgentConnect, "Update connection…", "Add Penne's hook for the events it now listens to")
	case silent:
		advise("Claude Code is not running Penne's hook. Your organization may allow only managed hooks, so prompts, tools, subagents and changed files are not shown.", idAgentCopyHook, "Copy hook for your administrator", "Managed settings that run Penne's hook")
	}
	for _, sess := range shown {
		if sess.Root == "" {
			elsewhere = append(elsewhere, s.agentRow(sess, g))
		} else {
			rows = append(rows, s.agentRow(sess, g))
		}
	}
	if len(elsewhere) > 0 {
		rows = append(rows, kit.Divider{Title: "Elsewhere", Tooltip: "Sessions running outside this workspace and Penne's terminals"}.Layout())
		rows = append(rows, elsewhere...)
	}
	// The legend sits at the pane's foot while the sessions leave room for
	// it; once they need that room it goes after the last one, and the
	// sessions take its place.
	list := layout.Col{NodeBase: layout.NodeBase{ID: idAgentsRows, W: layout.Grow(1)}, Children: rows}
	content := []layout.Node{list}
	// Measured on the body, the same in both places, so it cannot flip.
	body, room := s.rects[idAgentsBody].H, s.rects[idAgentsLegend].H
	if room == 0 {
		room = 2
	}
	below := body > 0 && s.rects[idAgentsRows].H+2*room >= body
	if below {
		content = append(content, legend())
	}
	scroll := s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: idAgentsView, W: layout.Grow(1), H: layout.Grow(1)},
		Child:    layout.Col{NodeBase: layout.NodeBase{ID: idAgentsContent, W: layout.Grow(1), PanePadding: true}, Children: content},
	}, glide{at: s.clampGlide(a.scroll.at, idAgentsView, idAgentsContent)})
	kids := []layout.Node{scroll}
	if !below {
		kids = append(kids, layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PanePadding: true}, Children: []layout.Node{legend()}})
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: idAgentsBody, W: layout.Grow(1), H: layout.Grow(1)}, Children: kids}
}

// agentRow is one session. On the left: what it is for, its last prompt and
// each repo it works in. On the right: its tool and how long it has been
// waiting, and at the bottom its state and what can be done with it.
func (s *State) agentRow(sess *agent.Session, g bool) layout.Node {
	ended := sess.State == agent.Done
	title := sess.Title()
	if title == "" {
		title = "No prompt yet"
		if sess.Cwd != "" {
			title = filepath.Base(sess.Cwd)
		}
	}
	var name layout.Node = layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: title, Style: strong, Truncate: true}
	if s.agents.renaming == sess.ID {
		in := s.agents.name.Layout(idAgentName, s.focused() == PaneSessions)
		in.W = layout.Grow(1)
		name = in
	}
	// The state is a dot in its status color, named in the pane's legend
	// and the dot's tooltip.
	head := []layout.Node{stateDot(sess.State)}
	tm := s.terminalOf(sess)
	if tm != nil { // the number of the terminal tab it runs in
		head = append(head, s.termNumber(tm))
	}
	head = append(head, name)
	if s.agents.renaming != sess.ID {
		if t := ago(s.agents.clock.Sub(sess.Changed)); t != "" && (ended || sess.State.Attention()) {
			head = append(head, layout.Label{Text: t, Style: subtle})
		}
		if ended && resumable(sess.ID) {
			head = append(head, kit.Action{ID: agentResumePrefix + sess.ID, Icon: layout.IconPlay, Glyph: "▶", Tooltip: "Resume: continue this session in a new terminal"}.Layout())
		}
		if ended {
			head = append(head, kit.Action{ID: agentForgetPrefix + sess.ID, Icon: layout.IconClose, Glyph: "✕", Tooltip: "Remove from the list"}.Layout())
		}
	}
	rows := []layout.Node{layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: head}}
	if l := nowLine(sess, title); l != nil {
		rows = append(rows, l)
	}
	rows = append(rows, subagentRows(sess)...)
	rows = append(rows, s.agentPlaces(sess)...)
	tip := title
	switch {
	case sess.Terminal == "" && !ended:
		tip += "  (runs outside Penne)"
	case s.agents.renaming == "":
		tip += "  (double-click to rename)"
	}
	nb := layout.NodeBase{ID: agentPrefix + sess.ID, Tooltip: tip, Box: layout.Box{Interactive: true, Round: true}}
	if tm != nil && s.terms.open && tm == s.terms.current() {
		nb.Box.Fill = layout.FillSelectionInactive
	}
	if g { // the same space above and below, inside the hover highlight
		nb.ItemPadding = true
	} else { // one blank line between sessions
		nb.PadLeft, nb.PadRight, nb.PadBottom = 1, 1, 1
	}
	return layout.Col{NodeBase: nb, Children: rows}
}

// nowLine says what the session is doing, or did last: an error, its to-do
// item or last tool call, else its last prompt (nil: nothing to say).
func nowLine(sess *agent.Session, title string) layout.Node {
	text, style := sess.Now(), subtle
	switch {
	case sess.Error != "":
		text, style = sess.Error, layout.TextStyle{Color: layout.ColorDanger}
	case text != "":
	case sess.Prompt != "" && sess.Prompt != title:
		text = "› " + sess.Prompt
	case sess.Tool != "":
		text = sess.Tool
	default:
		return nil
	}
	if sess.State == agent.NeedsPermission && sess.Tool != "" && sess.Error == "" {
		text, style = "Asks: "+text, layout.TextStyle{Color: layout.ColorWarning}
	}
	return layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), Tooltip: text}, Text: text, Style: style, Truncate: true}
}

// maxSubagents is how many of a session's subagents are listed.
const maxSubagents = 6

// subagentRows is a line per running subagent: what it does, and its tool
// or that it asks for a permission (those first).
func subagentRows(sess *agent.Session) []layout.Node {
	subs := slices.Clone(sess.Subagents)
	slices.SortStableFunc(subs, func(a, b agent.Subagent) int {
		switch {
		case a.Asking == b.Asking:
			return 0
		case a.Asking:
			return -1
		}
		return 1
	})
	var out []layout.Node
	for i, a := range subs {
		if i == maxSubagents-1 && len(subs) > maxSubagents {
			out = append(out, layout.Label{NodeBase: layout.NodeBase{PadLeft: 2}, Text: fmt.Sprintf("+%d more", len(subs)-i), Style: subtle})
			break
		}
		kind := a.Type
		if kind == "" {
			kind = "subagent"
		}
		what, tip := a.Description, kind+": "+a.Description
		if what == "" {
			what, tip = kind, kind
		}
		now := layout.Label{Text: a.Tool, Style: subtle}
		if a.Asking {
			now.Text, now.Style = strings.TrimSpace("asks "+a.Tool), layout.TextStyle{Color: layout.ColorWarning}
		}
		out = append(out, layout.Row{NodeBase: layout.NodeBase{Gap: 1, Tooltip: tip}, Children: []layout.Node{
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: "↳ " + what, Style: subtle, Truncate: true},
			now,
		}})
	}
	return out
}

// agentPlaces is where the session works: a line per repo with its branch
// and, at the right, a chip for its changes. The last line also has Resume
// once the session ended.
func (s *State) agentPlaces(sess *agent.Session) []layout.Node {
	places, ended := sess.Places, sess.State == agent.Done
	if len(places) == 0 && sess.Cwd != "" { // not in a repository, or not looked at yet
		rel, err := filepath.Rel(s.rootAbs(), sess.Cwd)
		places = []agent.Place{{Top: sess.Cwd, Files: len(sess.Files), Outside: err == nil && !filepath.IsLocal(rel)}}
	}
	line := func(left layout.Node, right ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{Gap: 2}, Align: layout.AlignCenter, Children: append([]layout.Node{left}, right...)}
	}
	if len(places) == 0 {
		return nil
	}
	var out []layout.Node
	for i, p := range places {
		where := filepath.Base(p.Top)
		if p.Branch != "" {
			where += " · " + p.Branch
		}
		label := "Changes"
		switch {
		case p.Files == 1:
			label = "1 file"
		case p.Files > 1:
			label = strconv.Itoa(p.Files) + " files"
		}
		// A session in the workspace that changed nothing has no changes of
		// its own: the workspace's are someone else's. One running in a
		// folder outside it (a worktree) has.
		tip := ""
		switch {
		case !sess.Detailed(): // whose changes they are is not known
			if i == 0 && !ended {
				tip = "Show every change in " + tildePath(p.Top) + " (which are this session's is not known)"
			}
		case p.Files == 1:
			tip = "Review the file this session changed in " + tildePath(p.Top)
		case p.Files > 1:
			tip = fmt.Sprintf("Review the %d files this session changed in %s", p.Files, tildePath(p.Top))
		case i == 0 && p.Outside:
			tip = "Review the changes in " + tildePath(p.Top)
		}
		var right []layout.Node
		if tip != "" {
			right = append(right, changesLink(agentChangesPrefix+sess.ID+"\x00"+p.Top, label, tip))
		}
		out = append(out, line(layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), Tooltip: where + "  (" + tildePath(p.Top) + ")"}, Text: where, Style: subtle, Truncate: true}, right...))
	}
	return out
}

// changesLink is a repo line's changes: quiet text like the line's own,
// with the hover wash under it, so a row has one strong line (its title).
func changesLink(id, label, tip string) layout.Node {
	return layout.Row{NodeBase: layout.NodeBase{ID: id, H: layout.Fixed(1), PadLeft: 1, PadRight: 1, NoPadding: true, Tooltip: tip, Box: layout.Box{Round: true, Interactive: true}},
		Align: layout.AlignCenter, Children: []layout.Node{layout.Label{Text: label, Style: subtle}}}
}

// stateLegend is each state color's meaning, in the order a list sorts
// them.
var stateLegend = []struct {
	color layout.TextColor
	label string
}{
	{layout.ColorWarning, "Needs you"},
	{layout.ColorSuccess, "Ready"},
	{layout.ColorDanger, "Error"},
	{layout.ColorInfo, "Working"},
	{layout.ColorSecondary, "Ended"},
}

// stateColor is the dot's color for st.
func stateColor(st agent.State) layout.TextColor {
	switch st {
	case agent.NeedsPermission, agent.NeedsInput:
		return layout.ColorWarning
	case agent.Idle:
		return layout.ColorSuccess
	case agent.Errored:
		return layout.ColorDanger
	case agent.Starting, agent.Working:
		return layout.ColorInfo
	}
	return layout.ColorSecondary
}

// stateDot is a session's state as a dot in its color.
func stateDot(st agent.State) layout.Node {
	// The legend's glyph at the legend's size, so the two read as one.
	return layout.Label{NodeBase: layout.NodeBase{Tooltip: st.String()}, Text: "●", Style: layout.TextStyle{Role: layout.TextMeta, Color: stateColor(st)}}
}

// legend says what the dots' colors mean, wrapping as the pane narrows.
func legend() layout.Node {
	var runs []layout.Run
	for i, l := range stateLegend {
		if i > 0 {
			runs = append(runs, layout.Run{Text: "  ", Style: layout.TextStyle{Role: layout.TextMeta}})
		}
		meta := layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorSecondary}
		runs = append(runs, layout.Run{Text: "●", Style: layout.TextStyle{Role: layout.TextMeta, Color: l.color}}, layout.Run{Text: "\u00a0" + l.label, Style: meta})
	}
	return layout.Label{NodeBase: layout.NodeBase{ID: idAgentsLegend, W: layout.Grow(1), PadLeft: 1, PadRight: 1}, Runs: runs, Wrap: true}
}

// linkRow is a text action on a line of its own.
func linkRow(id, label, tip string) layout.Node {
	return layout.Row{Children: []layout.Node{
		layout.Button{NodeBase: layout.NodeBase{ID: id, NoPadding: true, Tooltip: tip}, Label: label, Style: layout.TextStyle{Color: layout.ColorAccent}, Plain: true},
		layout.NewSpacer(),
	}}
}

// ago is a duration in its largest unit ("" under a minute).
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return ""
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}
