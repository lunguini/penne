package app

import (
	"cmp"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/lsp"
)

// What the language servers say of themselves (lsp's says.go). Work that
// goes on for a while is a quiet word in the status bar, and its details are
// on the server's row in Settings; an error or a warning is said once, in
// the status bar, and stays in the server's log (serverlog.go); a question
// waits beside it for its answer, and takes the keyboard from nobody.

const (
	busyPatience = time.Second            // how long a server works before the status bar says so
	busyStays    = 700 * time.Millisecond // how long that stays at least
	maxSaid      = 100                    // the messages of a server remembered as said
	maxQuestions = 8                      // those waiting; more are answered with nothing
	answerRoom   = 3                      // the most answers with a button each in the status bar
	sayLength    = 200                    // of a message, the characters in the status bar

	idServerBusy   = "server.busy"
	idServerAnswer = "server.answer:" // + which of the answers
	idServerAsk    = "server.ask"     // the question as an alert
	idServerNotNow = "server.notNow"
)

// serverSays is what one server said and does.
type serverSays struct {
	works     []lsp.Progress
	busy      bool      // the status bar says it works
	busySince time.Time // since when
	busyWait  pause     // until it says so, or no more
	busyIn    *State    // the window whose wait that is
	said      []string  // the errors and warnings said
	questions []lsp.ServerMessage
}

// serverSaid takes what a server says of itself, once for every window
// (users); false for another event.
func (s *State) serverSaid(svc *languageService, e lsp.Event, users []hubWindow) bool {
	first := users[0]
	switch e.Kind {
	case lsp.EventProgress:
		svc.works = svc.service.Progress()
		first.s.paceBusy(svc, first.fx)
		for _, w := range users {
			w.s.followServerLog(svc, w.fx)
		}
	case lsp.EventMessage:
		text := sayLine(e.Message.Text)
		if slices.Contains(svc.said, text) {
			return true
		}
		svc.said = append(svc.said[max(len(svc.said)-maxSaid, 0):], text)
		for _, w := range users {
			w.s.notice = filepath.Base(svc.server) + ": " + text
		}
	case lsp.EventQuestion:
		if len(svc.questions) >= maxQuestions {
			e.Message.Choose("")
			return true
		}
		svc.questions = append(svc.questions, e.Message)
	case lsp.EventShow:
		first.s.showForServer(e.Show, first.fx)
	case lsp.EventRestarting, lsp.EventFailed, lsp.EventUnavailable:
		svc.works, svc.busy, svc.questions = nil, false, nil // it hears no answer any more
		svc.busyWait.stop()
		return false
	default:
		return false
	}
	return true
}

// sayLine is the first line of what a server says, safe and short.
func sayLine(text string) string {
	line, _, _ := strings.Cut(agent.PlainText(text, 0), "\n")
	return agent.PlainText(line, sayLength)
}

// paceBusy has the status bar say that svc works once it has for a while,
// and for long enough to be read.
func (s *State) paceBusy(svc *languageService, fx flatte.Effects[State]) {
	if svc.busyIn != s { // the window that waited may be closed
		svc.busyWait.stop()
		svc.busyIn = s
	}
	works := len(svc.works) > 0
	if works == svc.busy {
		if !works || svc.busyWait.key != "shown" {
			svc.busyWait.stop() // it was over, or began, before anything was said
		}
		return
	}
	now := s.deps.now()
	if works {
		svc.busyWait.start(fx, "lsp.busy", busyPatience, "wait", func(*State) {
			if len(svc.works) > 0 {
				svc.busy, svc.busySince = true, s.deps.now()
			}
		})
		return
	}
	left := busyStays - now.Sub(svc.busySince)
	if left <= 0 {
		svc.busyWait.stop()
		svc.busy = false
		return
	}
	svc.busyWait.start(fx, "lsp.busy", left, "shown", func(*State) { svc.busy = len(svc.works) > 0 })
}

// workWords is the work as the status bar has it: "Indexing 40%".
func workWords(w lsp.Progress) string {
	out := cmp.Or(sayLine(w.Title), sayLine(w.Message), "Working")
	if w.Percent >= 0 {
		return strings.TrimRight(out, "….") + " " + strconv.Itoa(w.Percent) + "%"
	}
	return strings.TrimRight(out, "….") + "…"
}

// doing is what a server does now, for its row in Settings.
func (svc *languageService) doing() string {
	var b strings.Builder
	for _, w := range svc.works {
		b.WriteString(" " + workWords(w))
		if w.Message != "" && w.Title != "" {
			b.WriteString(" " + sayLine(w.Message))
		}
	}
	return b.String()
}

// servicesHere are this window's services, the current file's first, then by
// folder and language.
func (s *State) servicesHere() []*languageService {
	var out []*languageService
	for key, svc := range s.servers.services {
		if s.wantsService(key) {
			out = append(out, svc)
		}
	}
	own := s.servingService(s.currentFile().openFile)
	slices.SortFunc(out, func(a, b *languageService) int {
		if (a == own) != (b == own) {
			if a == own {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.key.root, b.key.root), cmp.Compare(a.key.lang, b.key.lang))
	})
	return out
}

// runningServer is this window's service that runs the program name.
func (s *State) runningServer(name string) *languageService {
	for _, svc := range s.servicesHere() {
		if svc.server == name {
			return svc
		}
	}
	return nil
}

// asking is the first service here with a question.
func (s *State) asking() *languageService {
	for _, svc := range s.servicesHere() {
		if len(svc.questions) > 0 {
			return svc
		}
	}
	return nil
}

// serverNews is what the status bar says of the servers: one at work, and a
// question, theirs or that of a move they were asked about.
func (s *State) serverNews() (runs [][]layout.Run) {
	for _, svc := range s.servicesHere() {
		if svc.busy && len(svc.works) > 0 {
			runs = append(runs, []layout.Run{{Text: filepath.Base(svc.server) + ": " + workWords(svc.works[0]), Style: subtle, ID: idServerBusy}})
			break
		}
	}
	if line := s.moveNews(); line != "" { // last: its answers follow
		runs = append(runs, []layout.Run{{Text: line, Style: strong}})
	} else if svc := s.asking(); svc != nil {
		runs = append(runs, []layout.Run{{Text: filepath.Base(svc.server) + ": " + sayLine(svc.questions[0].Text), Style: strong}})
	}
	return runs
}

// serverAnswers are the buttons of the question the status bar shows.
func (s *State) serverAnswers() (out []layout.Node) {
	if s.moveNews() != "" { // one question at a time
		return []layout.Node{layout.Button{NodeBase: layout.NodeBase{ID: idMoveShow, Tooltip: s.tip("Show it", mShowMove)}, Label: "Show…", Plain: true}}
	}
	svc := s.asking()
	if svc == nil {
		return nil
	}
	q := svc.questions[0]
	if len(q.Actions) > answerRoom || sayLine(q.Text) != strings.TrimSpace(q.Text) {
		out = append(out, layout.Button{NodeBase: layout.NodeBase{ID: idServerAsk, Tooltip: agent.PlainText(q.Text, 0)}, Label: "Answer…", Plain: true})
	} else {
		for i, a := range q.Actions {
			out = append(out, layout.Button{NodeBase: layout.NodeBase{ID: idServerAnswer + strconv.Itoa(i)}, Label: sayLine(a), Plain: true})
		}
	}
	return append(out, kit.Action{ID: idServerNotNow, Icon: layout.IconClose, Glyph: "×", Tooltip: "Dismiss"}.Layout())
}

// answer gives svc's first question its answer ("": none).
func (svc *languageService) answer(action string) {
	svc.questions[0].Choose(action)
	svc.questions = slices.Clone(svc.questions[1:])
}

// answerServer shows the first question whole, with its answers.
func (s *State) answerServer(fx flatte.Effects[State]) {
	svc := s.asking()
	if svc == nil {
		s.notice = "No language server is asking anything"
		return
	}
	q := svc.questions[0]
	s.alert(fx, "server.ask", flatte.AlertDialog{Title: filepath.Base(svc.server) + " asks", Message: agent.PlainText(q.Text, 0), Buttons: append(slices.Clone(q.Actions), "Not Now")},
		func(_ *State, button int, err error) {
			if err != nil || len(svc.questions) == 0 || svc.questions[0].Text != q.Text || button < 0 {
				return // it stays in the status bar
			}
			if button < len(q.Actions) {
				svc.answer(q.Actions[button])
				return
			}
			svc.answer("")
		})
}

func (s *State) serverAnswerItem() flatte.MenuItem {
	item := s.commandItem(mServerAnswer)
	item.Disabled = s.asking() == nil
	return item
}

// serverSaysClick is a press on what the status bar says of the servers.
func (s *State) serverSaysClick(target string, fx flatte.Effects[State]) bool {
	switch target {
	case idMoveShow:
		s.showMove()
		return true
	case idServerBusy:
		s.openSettings(fx)
		s.settings.group = "languages"
		return true
	case idServerAsk:
		s.answerServer(fx)
		return true
	}
	svc := s.asking()
	if svc == nil {
		return false
	}
	if target == idServerNotNow {
		svc.answer("")
		return true
	}
	which, ok := strings.CutPrefix(target, idServerAnswer)
	if i, err := strconv.Atoi(which); ok && err == nil && i < len(svc.questions[0].Actions) {
		svc.answer(svc.questions[0].Actions[i])
		return true
	}
	return false
}

// showForServer shows the file or the web address a server wants shown.
func (s *State) showForServer(show lsp.Show, fx flatte.Effects[State]) {
	u, err := uri.Parse(show.URI)
	switch {
	case err != nil:
		show.Done(false)
	case strings.HasPrefix(show.URI, "https://"), strings.HasPrefix(show.URI, "http://"):
		s.openURL(show.URI, fx)
		show.Done(s.deps.openURL != nil)
	case !u.IsFile() || show.External:
		show.Done(false) // no other program is started for a server
	default:
		p := place{path: s.uriPath(show.URI)}
		if show.Range != nil {
			p.line, p.col = int(show.Range.Start.Line)+1, 1
			if f := s.files[p.path]; f.ready() {
				p.col = lsp.TextPos(f.doc.Text(), show.Range.Start).Col + 1
			}
		}
		s.openAt(p, fx)
		show.Done(true)
	}
}

// refreshTokens asks for the semantic tokens of svc's documents again; those
// shown stay until the new ones come.
func (s *State) refreshTokens(svc *languageService) {
	svc.noTokens = false
	for _, doc := range s.servers.docs {
		if s.serves(svc, doc.key) {
			doc.file.tokens.outdated()
		}
	}
}
