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
	idAgentPick       = "agents.pick"   // Connect Another Agent…
	idAgentsRows      = "agents.rows"   // the sessions, without the legend
	idAgentsBody      = "agents.body"   // the list and the legend
	idAgentsLegend    = "agents.legend" // what the dots' colors mean
	idAgentsKey       = "agents.key"    // which agent each mark stands for
	agentResumePrefix = "agent.resume:"
	agentForgetPrefix = "agent.forget:"
	agentTermPrefix   = "agent.term:" // the terminal marker: hides a shown terminal, shows a hidden one, attaches a zmx session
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
		s.connectAgent(agent.Claude, fx)
		return true
	}
	if m.Target == idAgentPick {
		s.pickAgent(fx)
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
	if id, ok := strings.CutPrefix(m.Target, agentAskPrefix); ok {
		s.askOf(id, fx)
		return true
	}
	if id, ok := strings.CutPrefix(m.Target, agentResumePrefix); ok {
		s.resumeSession(a.sessions[id], fx)
		return true
	}
	if id, ok := strings.CutPrefix(m.Target, agentTermPrefix); ok {
		if sess := a.sessions[id]; sess != nil {
			if tm := s.terminalOf(sess); tm != nil && !s.terminalHidden(tm) {
				s.hideTab(tm)
			} else {
				s.showSession(sess, fx)
			}
		}
		return true
	}
	if id, ok := strings.CutPrefix(m.Target, agentForgetPrefix); ok {
		if sess := a.sessions[id]; sess != nil {
			s.forgetSession(sess, fx)
		}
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
		s.selectAgent(sess.ID) // Files follows it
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

// showSession shows the terminal sess runs in and points at it: its tab
// comes back when it was hidden, and a zmx session no terminal here shows
// is attached in a new one. A session Penne cannot show says why.
func (s *State) showSession(sess *agent.Session, fx flatte.Effects[State]) {
	tm := s.terminalOf(sess)
	switch {
	case tm != nil:
		if !s.placeTerminal(tm, true) {
			s.notice = "No room for another terminal pane: close one to show this session"
			return
		}
	case sess.State == agent.Done:
		s.notice = quoteTitle(sess) + " has ended"
		if resumable(sess.ID) {
			s.notice += ": Resume (▶) continues it in a new terminal"
		}
		return
	case s.canAttach(sess):
		if tm = s.attachSession(sess, fx); tm == nil {
			return
		}
	default:
		s.notice = quoteTitle(sess) + " runs in a terminal outside Penne; Penne shows its state here"
		return
	}
	s.terms.open = true
	s.showTerminal(tm)
	s.pointAt(tm, fx)
}

// canAttach reports whether Penne can open a terminal on the zmx session
// sess runs in.
func (s *State) canAttach(sess *agent.Session) bool {
	return sess.Zmx != "" && s.zmxProgram() != ""
}

// attachSession opens a terminal on the zmx session sess runs in (nil when
// no pane can take one). The session goes on as it was: closing the
// terminal ends it only if Penne made it and no other terminal shows it.
func (s *State) attachSession(sess *agent.Session, fx flatte.Effects[State]) *terminal {
	p := s.ensureTerminalLeaf()
	if p < 0 {
		s.notice = "No room for another terminal pane: close one to show this session"
		return nil
	}
	dir := sess.Cwd
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		dir = s.rootAbs()
	}
	tm := s.startTerminal(dir, "", sess.Zmx, fx)
	tm.label = sessionTitle(sess)
	s.panes[p].tabs = append(s.panes[p].tabs, paneTab{terminal: tm})
	s.panes[p].shown = len(s.panes[p].tabs) - 1
	if !tm.exited {
		sess.Terminal, sess.Zmx = strconv.Itoa(tm.id), ""
	}
	return tm
}

// renameSession edits sess's name in place, its title selected.
func (s *State) renameSession(sess *agent.Session) {
	s.cancelFieldPaste(&s.agents.name)
	s.setTool(toolAgents, true)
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
		s.notice = "Cannot resume: " + s.tildePath(sess.Cwd) + " is gone"
		return
	}
	tm := s.runAgentIn(sess.Cwd, sess.Title(), agent.AdapterOf(sess.Agent).ResumeCommand(s.settings.cfg.Agents.AgentCommand(), sess.ID), fx)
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
	if !isWheel(m.Button) || !overAgents(m.Target) {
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
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Children: []layout.Node{inset(n)}}
	}
	switch {
	case a.err != nil:
		return note(emptyState("Agents unavailable", "Penne could not listen for agent reports: "+a.err.Error(), true))
	case len(shown) == 0 && a.checked && !a.anyConnected():
		return note(emptyState("No agent sessions", "Connect an agent to see each of its sessions in Penne's terminals here, with its exact state.", true,
			layout.Col{NodeBase: layout.NodeBase{Gap: 1}, Children: []layout.Node{
				shorter(false, "Connect Claude Code…", "Connect Claude…", func(label string) layout.Node {
					return layout.Button{NodeBase: layout.NodeBase{ID: idAgentConnect}, Label: label}
				}),
				shorter(true, "Connect Another Agent…", "Another Agent…", func(label string) layout.Node {
					return linkRow(idAgentPick, label, "Connect Codex or Gemini CLI")
				}),
			}}))
	case len(shown) == 0:
		return note(emptyState("No agent sessions", "Run "+s.connectedPrograms()+" in a terminal ("+s.chord(mToggleTerm)+"); its sessions show here with their state.", true))
	}
	var rows []layout.Node
	advise := func(text, id, label, tip string) {
		rows = append(rows, layout.Col{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1, PadBottom: 1}, Children: []layout.Node{
			layout.Label{Text: text, Style: subtle, Wrap: true}, shorter(true, label, strings.Replace(label, " Code", "", 1), func(label string) layout.Node { return linkRow(id, label, tip) }),
		}})
	}
	silent, claude := false, false
	for _, sess := range shown {
		silent = silent || sess.Silent && sess.Terminal != "" && sess.State != agent.Done
		claude = claude || sess.Agent == agent.Claude
	}
	switch {
	case !a.checked, !claude: // the advice is about Claude Code's sessions
	case !a.installed:
		advise("Connect Claude Code to also see prompts, tools, subagents and changed files.", idAgentConnect, "Connect Claude Code…", "Add Penne's hook to Claude Code's settings")
	case a.outdated:
		advise("This Penne can also answer permissions.", idAgentConnect, "Update connection…", "Add Penne's hook for the events it now listens to")
	case silent:
		advise("Claude Code is not running Penne's hook. Your organization may allow only managed hooks, so prompts, tools, subagents and changed files are not shown.", idAgentCopyHook, "Copy hook for your administrator", "Managed settings that run Penne's hook")
	}
	// In a window the sessions sit on a card, a hairline between each two,
	// so each reads as one; a terminal keeps a blank line between them.
	group := func(title, tip string, listed []*agent.Session) {
		sessions := make([]layout.Node, len(listed))
		for i, sess := range listed {
			sessions[i] = s.agentRow(sess, g)
		}
		switch {
		case len(sessions) == 0:
		case g:
			sec := kit.Section{Title: title, Card: true, Flush: true, Children: sessions}.Layout().(layout.Col)
			sec.Tooltip = tip
			rows = append(rows, sec)
		default:
			if title != "" {
				rows = append(rows, kit.Divider{Title: title, Tooltip: tip}.Layout())
			}
			rows = append(rows, sessions...)
		}
	}
	here, elsewhere := s.listedSessions()
	group("", "", here)
	group("Elsewhere", "Sessions running outside this workspace and Penne's terminals", elsewhere)
	// Terminal rows use compact state dots and a shared key. Window cards
	// name the state on each row.
	list := layout.Col{NodeBase: layout.NodeBase{ID: idAgentsRows, W: layout.Grow(1)}, Children: rows}
	content := []layout.Node{list}
	if !g {
		content = append(content, legend())
	}
	if key := agentKey(shown); key != nil {
		content = append(content, key)
	}
	scroll := s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: idAgentsView, W: layout.Grow(1), H: layout.Grow(1)},
		Child:    layout.Col{NodeBase: layout.NodeBase{ID: idAgentsContent, W: layout.Grow(1), PanePadding: true}, Children: content},
	}, glide{at: s.clampGlide(a.scroll.at, idAgentsView, idAgentsContent)})
	return layout.Col{NodeBase: layout.NodeBase{ID: idAgentsBody, W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{scroll}}
}

// agentRow shows the session title, status, activity and repositories.
// A window keeps the actions on the status line and the title on its own.
func (s *State) agentRow(sess *agent.Session, g bool) layout.Node {
	ended := sess.State == agent.Done
	title := sessionTitle(sess)
	var name layout.Node = layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: title, Style: strong, Truncate: true}
	if s.agents.renaming == sess.ID {
		in := s.agents.name.Layout(idAgentName, s.focused() == PaneSessions)
		in.W = layout.Grow(1)
		name = in
	}
	var head []layout.Node
	tm := s.terminalOf(sess)
	hidden := tm != nil && s.terminalHidden(tm)
	// The terminal's marker is its toggle: the number's chip while shown
	// (a click hides it), the bare number while hidden (shows it), a
	// terminal icon for a zmx session no terminal here shows (attaches it).
	markID := layout.NodeBase{ID: agentTermPrefix + sess.ID, Box: layout.Box{Interactive: true, Round: true}}
	switch {
	case tm != nil:
		chip := s.termNumber(tm).(layout.Label)
		n := chip.Text
		chip.ID, chip.Box.Interactive, chip.Tooltip = markID.ID, true, "Hide terminal "+n+" (it keeps running)"
		if hidden {
			chip.Tooltip = "Show terminal " + n
		}
		head = append(head, chip)
	case !ended && s.canAttach(sess):
		markID.W, markID.Tooltip = layout.Points(16), "Attach the zmx session "+sess.Zmx+" in a terminal"
		head = append(head, layout.Icon{NodeBase: markID, Name: layout.IconTerminal, Text: ">_", Style: subtle}) // a terminal, as kit spells IconTerminal
	}
	var rows []layout.Node
	line := func(parts []layout.Node) layout.Row {
		return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: parts}
	}
	if g {
		// Give the title the full line. Keep actions beside the status so
		// ending a session does not shorten its name.
		rows = append(rows, line([]layout.Node{name, agentIcon(sess.Agent)}))
		status := layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: sess.State.String(), Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorSecondary}, Truncate: true}
		head = append([]layout.Node{stateDot(sess.State), status}, head...)
	} else {
		head = append(head, name)
	}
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
	if !g {
		head = append(head, agentIcon(sess.Agent), stateDot(sess.State))
	}
	rows = append(rows, line(head))
	if l := nowLine(sess, title); l != nil {
		rows = append(rows, l)
	}
	rows = append(rows, subagentRows(sess)...)
	rows = append(rows, s.agentPlaces(sess)...)
	tip := title
	switch {
	case hidden:
		tip += "  (its terminal is hidden: click to show it)"
	case tm == nil && !ended && s.canAttach(sess):
		tip += "  (in zmx session " + sess.Zmx + ": click to open it)"
	case sess.Terminal == "" && !ended:
		tip += "  (runs outside Penne)"
	case s.agents.renaming == "":
		tip += "  (double-click to rename)"
	}
	picked := s.pickedSession() == sess
	active := picked && s.focused() == PaneSessions
	if g { // a row of the pane's card (agentsBody), its selection spanning the card
		return kit.CardRow{ID: agentPrefix + sess.ID, Tooltip: tip, Selected: picked, Active: active, Children: rows}.Layout()
	}
	nb := layout.NodeBase{ID: agentPrefix + sess.ID, Tooltip: tip, PadLeft: 1, PadRight: 1, PadBottom: 1, Box: layout.Box{Interactive: true, Round: true}} // one blank line between sessions
	switch {
	case active:
		nb.Box.Fill = layout.FillSelection
	case picked:
		nb.Box.Fill = layout.FillSelectionInactive
	}
	return layout.Col{NodeBase: nb, Children: rows}
}

// sessionTitle is what sess is called in its row: its title, else its
// folder's name. In a sentence it is quoteTitle.
func sessionTitle(sess *agent.Session) string {
	switch {
	case sess.Title() != "":
		return sess.Title()
	case sess.Cwd != "":
		return filepath.Base(sess.Cwd)
	}
	return "No prompt yet"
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
		return layout.Label{NodeBase: layout.NodeBase{ID: agentAskPrefix + sess.ID, W: layout.Grow(1), Tooltip: "See what it asks", Box: layout.Box{Interactive: true, Round: true}},
			Text: "Asks: " + text, Style: layout.TextStyle{Color: layout.ColorWarning}, Truncate: true}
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

// sessionPlaces is the working trees sess works in, or its folder when it is
// in no repository, or not looked at yet.
func (s *State) sessionPlaces(sess *agent.Session) []agent.Place {
	if len(sess.Places) > 0 || sess.Cwd == "" {
		return sess.Places
	}
	root := s.rootAbs()
	return []agent.Place{{Top: sess.Cwd, Files: len(sess.Files), Outside: filepath.Clean(sess.Cwd) != root && !pathWithin(root, sess.Cwd)}}
}

// reviewTip says what the review of sess's changes in p, its i'th place,
// shows ("": there is nothing of its own to review). A session in the
// workspace that changed nothing has no changes of its own: the workspace's
// are someone else's. One running in a folder outside it (a worktree) has.
func (s *State) reviewTip(sess *agent.Session, i int, p agent.Place) string {
	switch {
	case !sess.Detailed(): // whose changes they are is not known
		if i == 0 && sess.State != agent.Done {
			return "Show every change in " + s.tildePath(p.Top) + " (which are this session's is not known)"
		}
	case p.Files == 1:
		return "Review the file this session changed in " + s.tildePath(p.Top)
	case p.Files > 1:
		return fmt.Sprintf("Review the %d files this session changed in %s", p.Files, s.tildePath(p.Top))
	case i == 0 && p.Outside:
		return "Review the changes in " + s.tildePath(p.Top)
	}
	return ""
}

// agentPlaces is where the session works: a line per repo with its branch
// and, at the right, a chip for its changes. The last line also has Resume
// once the session ended.
func (s *State) agentPlaces(sess *agent.Session) []layout.Node {
	places := s.sessionPlaces(sess)
	line := func(left layout.Node, right ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{Gap: 2}, Align: layout.AlignCenter, Children: append([]layout.Node{left}, right...)}
	}
	if len(places) == 0 {
		return nil
	}
	var out []layout.Node
	for i, p := range places {
		where := s.placeName(p.Top) // as Files names its folder
		if p.Branch != "" {
			where += " · " + p.Branch
		}
		label := "All changes" // the folder's: which are this session's is not known
		switch {
		case p.Files == 1:
			label = "1 file"
		case p.Files > 1:
			label = strconv.Itoa(p.Files) + " files"
		}
		if _, gone := s.removed[p.Top]; gone {
			out = append(out, s.removedLines(p.Top)...)
			continue
		}
		var right []layout.Node
		if tip := s.reviewTip(sess, i, p); tip != "" {
			right = append(right, changesLink(agentChangesPrefix+sess.ID+"\x00"+p.Top, label, tip))
		}
		out = append(out, line(layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), Tooltip: where + "  (" + s.tildePath(p.Top) + ")"}, Text: where, Style: subtle, Truncate: true}, right...))
	}
	return out
}

// agentMarks are each agent's monochrome mark in a session's card: an icon
// in the window, a glyph in a terminal.
var agentMarks = map[agent.Kind]struct {
	icon  layout.IconName
	glyph string
}{
	agent.Claude: {layout.IconAsterisk, "✻"},
	agent.Codex:  {layout.IconHexagon, "⬡"}, // no arrow (it read as a disclosure), and not IconTerminal: a row's "attach the zmx session"
	agent.Gemini: {layout.IconBraces, "◇"},
}

// agentIcon is agent k's mark, named in its tooltip.
func agentIcon(k agent.Kind) layout.Node {
	m := agentMarks[k]
	return layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(16), Tooltip: agent.AdapterOf(k).Name}, Name: m.icon, Text: m.glyph, Style: subtle}
}

// agentKey names the agents' marks, under the state legend, when the
// list holds sessions of more than Claude Code (nil otherwise).
func agentKey(shown []*agent.Session) layout.Node {
	seen := map[agent.Kind]bool{}
	for _, sess := range shown {
		seen[sess.Agent] = true
	}
	if len(seen) == 0 || len(seen) == 1 && seen[agent.Claude] {
		return nil
	}
	var items, stacked []layout.Node
	for _, ad := range agent.Adapters { // by program, which is short and what is typed to start it
		if seen[ad.Kind] {
			if len(items) > 0 { // a step between agents in a window, two cells in a terminal
				items = append(items, &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Steps(1).Cells(2)}})
			}
			item := layout.Row{NodeBase: layout.NodeBase{Tooltip: ad.Name}, Align: layout.AlignCenter, Children: []layout.Node{
				// The state legend's gap between a mark and its name, in a
				// window (a terminal's mark is two cells, its glyph and a space).
				agentIcon(ad.Kind), &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Points(4).Cells(0)}},
				layout.Label{Text: ad.Program, Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorSecondary}},
			}}
			items, stacked = append(items, item), append(stacked, item)
		}
	}
	base := layout.NodeBase{ID: idAgentsKey, PadLeft: 1, PadRight: 1, PadTop: 1}
	return layout.Fit{Preferred: layout.Row{NodeBase: base, Align: layout.AlignCenter, Children: items}, Fallback: layout.Col{NodeBase: base, Children: stacked}}
}

// connectedPrograms names the programs of the connected agents ("claude,
// codex or gemini"); claude when none is.
func (s *State) connectedPrograms() string {
	var names []string
	for _, ad := range agent.Adapters {
		if s.agents.hookStatusOf(ad.Kind).installed {
			names = append(names, ad.Program)
		}
	}
	if len(names) == 0 {
		return "claude"
	}
	return joinWords(names, "or")
}

// joinWords lists words as a sentence does, the last after conj: "a",
// "a or b", "a, b and c".
func joinWords(words []string, conj string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " " + conj + " " + words[len(words)-1]
}

// changesLink is a quiet, inline text action: a row has one strong line
// (its title).
func changesLink(id, label, tip string) layout.Node {
	return textAction(id, label, tip, subtle, true)
}

type agentStateGroup struct {
	states []agent.State
	color  layout.TextColor
	label  string
}

// stateLegend is the source for both each dot's color and the legend. Open
// is a live but idle session with nothing known to be ready; Ended is
// disabled, so the two states have separate neutral colors.
var stateLegend = []agentStateGroup{
	{[]agent.State{agent.NeedsPermission, agent.NeedsInput}, layout.ColorWarning, "Needs you"},
	{[]agent.State{agent.Idle}, layout.ColorSuccess, "Ready"},
	{[]agent.State{agent.Errored}, layout.ColorDanger, "Error"},
	{[]agent.State{agent.Starting, agent.Working}, layout.ColorInfo, "Working"},
	{[]agent.State{agent.Open}, layout.ColorSecondary, "Open"},
	{[]agent.State{agent.Done}, layout.ColorDisabled, "Ended"},
}

// stateColor is the dot's color for st.
func stateColor(st agent.State) layout.TextColor {
	for _, group := range stateLegend {
		if slices.Contains(group.states, st) {
			return group.color
		}
	}
	return layout.ColorSecondary
}

// stateLabel is what the legend calls st.
func stateLabel(st agent.State) string {
	for _, group := range stateLegend {
		if slices.Contains(group.states, st) {
			return group.label
		}
	}
	return st.String()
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
	return layout.Label{NodeBase: layout.NodeBase{ID: idAgentsLegend, W: layout.Grow(1), PadLeft: 1, PadRight: 1, PadTop: 1}, Runs: runs, Wrap: true}
}

// textAction builds the quiet inline or accent row text action.
func textAction(id, label, tip string, style layout.TextStyle, inline bool) layout.Button {
	base := layout.NodeBase{ID: id, NoPadding: true, Tooltip: tip}
	if inline {
		base.H, base.PadLeft, base.PadRight = layout.Fixed(1), 1, 1
		base.Box = layout.Box{Round: true, Interactive: true}
	}
	return layout.Button{NodeBase: base, Label: label, Style: style, Plain: true}
}

// shorter is a control labelled long where that fits, else short.
func shorter(plain bool, long, short string, control func(label string) layout.Node) layout.Node {
	return layout.Fit{Preferred: control(long), Measure: layout.Button{Label: long, Plain: plain}, Fallback: control(short)}
}

// linkRow is an accent text action on a line of its own.
func linkRow(id, label, tip string) layout.Node {
	return layout.Row{Children: []layout.Node{
		textAction(id, label, tip, layout.TextStyle{Color: layout.ColorAccent}, false),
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
