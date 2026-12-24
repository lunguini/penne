package app

import (
	"strconv"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/term"
)

// Send to Agent types a place — a file or folder, lines of code or of a
// review, a problem — into an agent session's terminal as a
// reference the agent reads, and never presses Enter: the user finishes
// the prompt. Claude Code gets a file mention (@path#L12-30), other agents
// path:12-30 and, for a selection, the lines in a fence.
//
// Typing while the agent works is safe: its input line keeps the text
// until Enter. A session with a dialog open is the exception (a key there
// answers it: agent.Session.Dialog), so nothing is typed into it then.

// actSendAgent is a Send to Agent menu item: arg is the session's ID,
// sendSep, then the source (sendFromCode, sendFromTree+id,
// sendFromProblem+key).
const (
	actSendAgent    = "agent.send"
	sendSep         = "\x01"
	sendFromCode    = "code"
	sendFromTree    = "tree:"
	sendFromProblem = "problem:"
)

// agentRef is what Send to Agent types.
type agentRef struct {
	path     string   // absolute
	from, to int      // its lines, from 1 (0: the whole file or folder)
	dir      bool     // a folder
	missing  bool     // a file that is not there: named, as there is nothing to mention
	snippet  []string // the selected lines, for agents with no file mentions
	lang     string   // the snippet's fence language
	quote    bool     // the file no longer has the snippet: every agent needs it
	note     string   // said after the place: a problem's message
	sep      string   // between the place and the note
}

// place is where r is, as an agent of kind working in cwd reads it: paths
// relative to cwd when inside it.
func (r agentRef) place(kind agent.Kind, cwd string) string {
	p := r.path
	if rel, ok := within(cwd, r.path); ok && cwd != "" {
		p = rel
	}
	if r.dir {
		p += "/"
	}
	mark := ":"
	if kind == agent.Claude && !r.missing {
		p, mark = "@"+p, "#L"
	}
	p = noBreaks.Replace(p)
	if r.from > 0 {
		p += mark + strconv.Itoa(r.from)
		if r.to > r.from {
			p += "-" + strconv.Itoa(r.to)
		}
	}
	return p
}

// text is r as typed for an agent of kind working in cwd. A fenced snippet needs a bracketed paste, where a
// line break is text rather than Enter. It ends where the user goes on
// typing.
func (r agentRef) text(kind agent.Kind, cwd string, bracketed bool) string {
	out := r.place(kind, cwd)
	if note := strings.Join(strings.Fields(r.note), " "); note != "" {
		out += r.sep + note
	}
	if (kind != agent.Claude || r.quote) && r.note == "" && len(r.snippet) > 0 && bracketed {
		return out + "\n```" + r.lang + "\n" + strings.Join(r.snippet, "\n") + "\n```\n"
	}
	return out + " "
}

// noBreaks turns line breaks into spaces: outside a bracketed paste a
// typed newline is Enter, which would submit the agent's prompt. A note's
// whitespace runs fold to one space too.
var noBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

// noTabs turns tabs into spaces: outside a bracketed paste one completes
// what stands before it.
var noTabs = strings.NewReplacer("\t", " ")

// sendTargets are the live sessions Send to Agent can type into: their
// terminal is here (shown or hidden), or Penne can attach their zmx
// session.
func (s *State) sendTargets() []*agent.Session {
	var out []*agent.Session
	for _, sess := range s.agents.sessions.Ordered() {
		if sess.State == agent.Done {
			continue
		}
		if s.terminalOf(sess) != nil || sess.Zmx != "" && s.zmxProgram() != "" {
			out = append(out, sess)
		}
	}
	return out
}

// sendTarget is the session the shortcut sends to: the one reviewed, else
// the one last sent to,
// else the one selected in Agents, else the shown terminal's, else the
// only one (nil: none, or a choice to make).
func (s *State) sendTarget() *agent.Session {
	targets := s.sendTargets()
	find := func(id string) *agent.Session {
		for _, t := range targets {
			if id != "" && t.ID == id {
				return t
			}
		}
		return nil
	}
	if t := find(s.reviewSession()); t != nil {
		return t // the one whose work is on show
	}
	if t := find(s.agents.sentTo); t != nil {
		return t
	}
	if t := find(s.agents.selected); t != nil {
		return t
	}
	if cur := s.currentSession(); cur != nil && find(cur.ID) != nil {
		return cur
	}
	if len(targets) == 1 {
		return targets[0]
	}
	return nil
}

// sendMenu is the Send to Agent submenu for source: a session per item,
// the shortcut's on the one it sends to.
func (s *State) sendMenu(source string) flatte.MenuItem {
	targets := s.sendTargets()
	item := flatte.MenuItem{Label: commandOf(mSendToAgent).label, Disabled: len(targets) == 0}
	def := s.sendTarget()
	for _, t := range targets {
		it := action(actSendAgent, t.ID+sendSep+source, sessionTitle(t))
		if t == def {
			if k, ok := s.menuKey(mSendToAgent); ok {
				it.Keys = []flatte.KeyEvent{k}
			}
		}
		item.Items = append(item.Items, it)
	}
	return item
}

// sendAction runs a Send to Agent menu item.
func (s *State) sendAction(arg string, fx flatte.Effects[State]) {
	id, source, _ := strings.Cut(arg, sendSep)
	sess := s.agents.sessions[id]
	if sess == nil {
		return
	}
	if ref, ok := s.refFrom(source); ok {
		s.sendToAgent(sess, ref, fx)
	}
}

// sendShortcut sends what has focus — the selected file or folder in
// Files, the selected problem, else the editor's selection or caret line —
// to sendTarget.
func (s *State) sendShortcut(fx flatte.Effects[State]) {
	source := sendFromCode
	switch s.focused() {
	case PaneTree:
		if row, ok := s.cursorRow(); ok {
			source = sendFromTree + row.ID
		}
	case PaneProblems:
		source = sendFromProblem + s.problems.sel
	}
	ref, ok := s.refFrom(source)
	if !ok {
		return
	}
	sess := s.sendTarget()
	if sess == nil {
		if len(s.sendTargets()) == 0 {
			s.notice = "No agent session to send to: start one (" + s.chord(mNewAgent) + ") or run one in a terminal"
		} else {
			s.notice = "Several agent sessions: select one in Agents, or right-click ▸ Send to Agent"
		}
		return
	}
	s.sendToAgent(sess, ref, fx)
}

// refFrom is what source names, as a reference; false (with a notice)
// when there is nothing to send.
func (s *State) refFrom(source string) (agentRef, bool) {
	switch {
	case source == sendFromCode:
		return s.codeRef()
	case strings.HasPrefix(source, sendFromTree):
		id := strings.TrimPrefix(source, sendFromTree)
		if id == "" || strings.HasSuffix(id, placeholderSuffix) {
			break
		}
		return agentRef{path: s.copyPath(id), dir: s.dirs[id]}, true
	case strings.HasPrefix(source, sendFromProblem):
		rows := s.problemRows()
		i := problemRowIndex(rows, strings.TrimPrefix(source, sendFromProblem))
		if i < 0 {
			break
		}
		r := rows[i]
		if r.file {
			return agentRef{path: s.copyPath(r.path)}, true
		}
		return agentRef{path: s.copyPath(r.path), from: r.problem.line + 1, note: r.problem.message, sep: ": "}, true
	}
	s.notice = "Nothing to send: select a file, a problem or some code"
	return agentRef{}, false
}

// codeRef is the editor's selection (its lines, the text for a fence) or
// the caret's line.
func (s *State) codeRef() (agentRef, bool) {
	if dv := s.shownDiff(); dv != nil && dv.reviewing() {
		return s.diffRef(dv)
	}
	f := s.currentFile()
	if !f.ready() || isPage(f.path) {
		s.notice = "Nothing to send: open a file, or select one in Files"
		return agentRef{}, false
	}
	lang, _ := s.languageFor(f.path)
	ref := agentRef{path: s.copyPath(f.path), lang: lang}
	from, to, ok := f.doc.Selection()
	if !ok {
		line := f.doc.Cursor().Line + 1
		ref.from, ref.to = line, line
		return ref, true
	}
	last := to.Line
	if to.Col == 0 && to.Line > from.Line {
		last-- // a selection of whole lines ends at the next one's start
	}
	ref.from, ref.to = from.Line+1, last+1
	ref.snippet = strings.Split(f.doc.SelectedText(), "\n")
	return ref, true
}

// sendToAgent types ref into sess's terminal, showing it (a hidden one
// comes back, a zmx session is attached).
func (s *State) sendToAgent(sess *agent.Session, ref agentRef, fx flatte.Effects[State]) {
	s.typeToAgent(sess, func(cwd string, bracketed bool) string { return ref.text(sess.Agent, cwd, bracketed) }, fx)
}

// dialogAsks says what a session with a dialog open does.
var dialogAsks = map[agent.Dialog]string{
	agent.PermissionDialog: "asks for a permission",
	agent.QuestionDialog:   "asks you a question",
	agent.PlanDialog:       "asks about its plan",
	agent.InputDialog:      "asks you to fill in a form",
}

// cannotType is why text must not be typed for the user into sess's
// terminal now, as what follows its name ("": it may be). A key would answer
// a dialog, a line break would be Enter where pastes are not told from
// typing, and before the agent has its prompt the shell reads it, or a
// question the agent starts with.
func (s *State) cannotType(sess *agent.Session, text string) string {
	tm := s.terminalOf(sess)
	switch {
	case sess.State == agent.Starting && s.agents.hookStatusOf(sess.Agent).installed: // else nothing tells when it has
		return "is starting: wait for its prompt"
	case sess.Dialog() != agent.NoDialog:
		return dialogAsks[sess.Dialog()] + ", and typing now would answer that"
	case tm != nil && tm.exited:
		return "has no running terminal"
	case tm != nil && !tm.screen.BracketedPaste() && strings.ContainsAny(text, "\r\n"):
		return "does not take several lines at once now"
	}
	return ""
}

// typeToAgent types text, made for its folder and terminal, into sess's
// terminal, showing that. False, with a notice, when it cannot. All that
// Penne types for the user goes through here.
func (s *State) typeToAgent(sess *agent.Session, text func(cwd string, bracketed bool) string, fx flatte.Effects[State]) bool {
	may := func(text string) bool {
		why := s.cannotType(sess, text)
		if why != "" {
			s.notice = quoteTitle(sess) + " " + why
		}
		return why == ""
	}
	if !may("") {
		return false
	}
	s.showSession(sess, fx)
	tm := s.terminalOf(sess)
	if tm == nil || tm.exited || s.terminalHidden(tm) {
		return false // showSession said why
	}
	cwd := sess.Cwd
	if cwd == "" {
		cwd = tm.restoreDir()
	}
	bracketed := tm.screen.BracketedPaste()
	out := text(cwd, bracketed)
	if !bracketed {
		out = noTabs.Replace(out)
	}
	if !may(out) {
		return false
	}
	tm.back, tm.sel = 0, term.Span{}
	tm.screen.Paste(out)
	s.agents.sentTo = sess.ID
	return true
}
