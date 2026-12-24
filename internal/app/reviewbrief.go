package app

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/vcs"
)

// The brief opens an agent session's list of changes: what the user asked,
// what the agent says it did, and how the checks it ran went. All of it is
// what the session's hooks reported; what they did not say is left out, or
// said to be unknown.

// Layout IDs of the brief: its parts, and each part's control (the part's
// ID and briefMore), which shows the rest of it.
const (
	idBrief       = "changes.brief"
	idBriefAsked  = idBrief + ".asked"
	idBriefAnswer = idBrief + ".answer"
	idBriefChecks = idBrief + ".checks"
	briefMore     = ".more"
)

// How much of a text shows before its control is used, and how many
// checks (failed ones always show).
const (
	briefLinesMax  = 5
	briefRunes     = 240
	briefChecksMax = 4
)

// reviewBrief is what a list keeps of its brief.
type reviewBrief struct {
	open map[string]bool // the parts shown whole, by ID
	at   string          // the part whose control has the keyboard ("": the files have it)

	// The agent's message parsed, whole and cut short, and what of.
	whole, short docText
	cut          bool
	of           string
}

// briefSession is the session cl's brief is about, or nil.
func (s *State) briefSession(cl *changeList) *agent.Session {
	id := cl.agent
	if id == "" {
		id = cl.session
	}
	if id == "" {
		return nil
	}
	return s.agents.sessions[id]
}

// readBriefs parses the agents' messages the open lists show, when they
// changed.
func (s *State) readBriefs() {
	for _, cl := range s.changes {
		sess, b := s.briefSession(cl), &cl.brief
		if sess == nil || sess.Answer.Text == b.of {
			continue
		}
		b.of = sess.Answer.Text
		short, cut := clipMarkdown(b.of)
		b.whole, b.short, b.cut = docTextOf(b.of, true), docTextOf(short, true), cut
	}
}

// newestChange is when a file of set was last written, by whatever means
// (zero: none there). It runs off the loop.
func newestChange(set vcs.ChangeSet) time.Time {
	var newest time.Time
	for _, c := range set.Files {
		if fi, err := os.Lstat(filepath.Join(set.Top, filepath.FromSlash(c.Path))); err == nil && fi.ModTime().After(newest) { // a deleted file has no time
			newest = fi.ModTime()
		}
	}
	return newest
}

// clipText is the beginning of text when it is long: its first lines, cut
// between words.
func clipText(text string) (string, bool) {
	out, lines := text, strings.SplitAfterN(text, "\n", briefLinesMax+1)
	if len(lines) > briefLinesMax {
		out = strings.Join(lines[:briefLinesMax], "")
	}
	if utf8.RuneCountInString(out) > briefRunes {
		out = string([]rune(out)[:briefRunes])
		if i := strings.LastIndexAny(out, " \n"); i > len(out)/2 {
			out = out[:i]
		}
	}
	if len(out) == len(text) {
		return text, false
	}
	return strings.TrimRight(out, " \n.,;:") + "…", true
}

// clipMarkdown is clipText for Markdown: it stops before a code fence or a
// table rather than inside it, and leaves no emphasis open.
func clipMarkdown(text string) (string, bool) {
	out, cut := clipText(text)
	if !cut {
		return text, false
	}
	at := 0
	for line := range strings.SplitAfterSeq(out, "\n") {
		if t := strings.TrimSpace(line); at > 0 && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") || strings.HasPrefix(t, "|")) {
			out = strings.TrimRight(out[:at], " \n") + "\n\n…"
			break
		}
		at += len(line)
	}
	for _, mark := range []string{"**", "`"} {
		if last := out[strings.LastIndexByte(out, '\n')+1:]; strings.Count(last, mark)%2 == 1 {
			i := strings.LastIndex(out, mark)
			out = out[:i] + out[i+len(mark):]
		}
	}
	return out, true
}

// asked is the request that says what the session is for, and the ones
// after it. A session kept by an older Penne has only its goal.
func asked(sess *agent.Session) (first string, later []agent.Ask) {
	if len(sess.Asks) == 0 {
		if strings.HasPrefix(sess.Goal, "<") {
			return "", nil // not the user's words
		}
		return agent.PlainText(sess.Goal, 0), nil
	}
	i := agent.MainAsk(sess.Asks)
	return sess.Asks[i].Text, sess.Asks[i+1:]
}

// briefChecks are the session's checks, failed ones first, then the latest;
// with how many of them always show.
func briefChecks(sess *agent.Session) (checks []agent.Check, always int) {
	checks = slices.Clone(sess.Checks)
	slices.Reverse(checks)
	failed := func(c agent.Check) int {
		if c.Outcome == agent.OutcomeFailed {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(checks, func(a, b agent.Check) int { return failed(a) - failed(b) })
	n := 0
	for n < len(checks) && failed(checks[n]) == 0 {
		n++
	}
	return checks, min(max(n, briefChecksMax), len(checks))
}

// briefControls are the parts of cl's brief that have more to show, by ID,
// top to bottom, each with its control's label.
func (s *State) briefControls(cl *changeList) (ids []string, labels map[string]string) {
	if cl.branch != nil {
		return s.branchControls(cl), nil
	}
	sess := s.briefSession(cl)
	if sess == nil {
		return s.opinionControls(cl), nil
	}
	labels = map[string]string{}
	add := func(id, label string) {
		if cl.brief.open[id] {
			label = "Show less"
		}
		ids, labels[id] = append(ids, id), label
	}
	first, later := asked(sess)
	if _, cut := clipText(first); len(later) > 0 {
		label := "Show " + strconv.Itoa(len(later)) + " later " + pluralWord(len(later), "request", "requests")
		if cut {
			label = "Show all, and " + strconv.Itoa(len(later)) + " later " + pluralWord(len(later), "request", "requests")
		}
		add(idBriefAsked, label)
	} else if cut {
		add(idBriefAsked, "Show all")
	}
	if cl.brief.cut {
		add(idBriefAnswer, "Show all")
	}
	if checks, always := briefChecks(sess); len(checks) > always {
		n := len(checks) - always
		add(idBriefChecks, "Show "+strconv.Itoa(n)+" more "+pluralWord(n, "check", "checks"))
	}
	return append(ids, s.opinionControls(cl)...), labels
}

// briefToggle shows the rest of a part, or less of it. In a branch's brief a
// control may do something else.
func (s *State) briefToggle(cl *changeList, id string, fx flatte.Effects[State]) {
	if id == idBriefOpinion {
		s.opinionPress(cl, fx)
		return
	}
	if cl.branch != nil && s.branchPress(cl, id, fx) {
		return
	}
	b := &cl.brief
	if b.open == nil {
		b.open = map[string]bool{}
	}
	b.open[id] = !b.open[id]
	if top, _, ok := s.briefSpan(id); ok && !b.open[id] {
		cl.scroll.at = min(cl.scroll.at, top) // its end was in view: keep the place
	}
}

// briefClick handles a press on a control.
func (s *State) briefClick(cl *changeList, target string, fx flatte.Effects[State]) bool {
	id, ok := strings.CutSuffix(target, briefMore)
	if ids, _ := s.briefControls(cl); !ok || !slices.Contains(ids, id) {
		return false
	}
	s.briefToggle(cl, id, fx)
	s.focus.Select(int(PaneEditor))
	return true
}

// briefKey moves the keyboard between the first file and the controls
// above it, and shows more or less with Enter or Space. Past the first
// control, Up shows the top of the page.
func (s *State) briefKey(cl *changeList, k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	ids, _ := s.briefControls(cl)
	i := slices.Index(ids, cl.brief.at)
	if i < 0 {
		cl.brief.at = ""
	}
	if k.Mod != 0 {
		return false
	}
	switch {
	case k.Key == flatte.KeyUp && i < 0 && cl.list.Cursor() > 0:
		return false
	case k.Key == flatte.KeyUp && i != 0 && len(ids) > 0:
		if i < 0 {
			i = len(ids)
		}
		cl.brief.at = ids[i-1]
		s.revealBrief(cl, ids[i-1]+briefMore)
		return true
	case (k.Key == flatte.KeyUp || k.Key == flatte.KeyHome || k.Key == flatte.KeyPageUp) && cl.list.Cursor() <= 0:
		cl.scroll.at = 0
		return true
	case i < 0:
		return false
	case k.Key == flatte.KeyEnter || k.Key == flatte.KeyCharacter && k.Rune == ' ':
		s.briefToggle(cl, ids[i], fx)
		return true
	case k.Key == flatte.KeyDown && i+1 < len(ids):
		cl.brief.at = ids[i+1]
		s.revealBrief(cl, ids[i+1]+briefMore)
		return true
	case k.Key == flatte.KeyDown && len(cl.rows) > 0:
		cl.brief.at = ""
		s.revealChange(cl)
		return true
	case k.Key == flatte.KeyEscape:
		return false
	}
	cl.brief.at = "" // any other key is the files'
	return false
}

// briefSpan is where the node id is in the list, in lines from its top.
func (s *State) briefSpan(id string) (top, bottom float64, ok bool) {
	return s.spanIn(idChangesContent, id)
}

// spanIn is where the node id is in a scroll's content, in lines from its top.
func (s *State) spanIn(content, id string) (top, bottom float64, ok bool) {
	r, ok := s.rects[id]
	if !ok {
		return 0, 0, false
	}
	if p, ok := s.pointRects[id]; ok && s.line > 0 {
		c := s.pointRects[content]
		return (p.Y - c.Y) / s.line, (p.Y + p.H - c.Y) / s.line, true
	}
	c := s.rects[content]
	return float64(r.Y - c.Y), float64(r.Y + r.H - c.Y), true
}

func (s *State) revealBrief(cl *changeList, id string) {
	if top, bottom, ok := s.briefSpan(id); ok {
		view, _ := s.glideLines(idChangesView, idChangesContent)
		cl.scroll.at = s.clampGlide(revealSpan(cl.scroll.at, top, bottom, view, s.line <= 0), idChangesView, idChangesContent)
	}
}

// revealChange scrolls to the selected file, below the brief.
func (s *State) revealChange(cl *changeList) {
	view, content := s.glideLines(idChangesView, idChangesContent)
	_, above, _ := s.briefSpan(idBrief)
	cl.scroll.at = above + revealRow(cl.scroll.at-above, cl.lineOf(cl.list.Cursor()), cl.lineOf(len(cl.items)), view, content-above, s.line <= 0)
}

// briefNode is the brief, or nil when there is nothing to say.
func (s *State) briefNode(v paneView, cl *changeList, g bool) layout.Node {
	if cl.branch != nil {
		return s.branchBrief(v, cl, g)
	}
	sess := s.briefSession(cl)
	var parts []layout.Node
	if sess == nil {
		return briefOf(v, append(parts, s.opinionNodes(v, cl)...))
	}
	b := &cl.brief
	_, labels := s.briefControls(cl)
	part := func(id string, kids ...layout.Node) {
		if label := labels[id]; label != "" {
			more := textAction(v.id(id)+briefMore, label, "", layout.TextStyle{Color: layout.ColorAccent}, false)
			more.Focused = b.at == id && v.focused()
			more.Access.Label = label + briefOfPart[id]
			kids = append(kids, layout.Row{Children: []layout.Node{more, layout.NewSpacer()}})
		}
		parts = append(parts, inset(layout.Col{NodeBase: layout.NodeBase{ID: v.id(id), W: layout.Grow(1)}, Children: kids}))
	}
	if first, later := asked(sess); first != "" {
		kids := []layout.Node{briefSpeaker("You")}
		if b.open[idBriefAsked] {
			kids = append(kids, briefText(first))
			if sess.AsksCut {
				kids = append(kids, briefSpeaker("Some requests in between were not kept"))
			}
			for _, a := range later {
				kids = append(kids, layout.Rule{}, briefText(a.Text))
			}
		} else {
			short, _ := clipText(first)
			kids = append(kids, briefText(short))
		}
		part(idBriefAsked, kids...)
	}
	if b.of != "" {
		who := agent.AdapterOf(sess.Agent).Name
		if sess.Answer.Earlier {
			who += ", before the latest request"
		}
		doc := b.short
		if b.open[idBriefAnswer] {
			doc = b.whole
		}
		part(idBriefAnswer, append([]layout.Node{briefSpeaker(who)}, s.docNodes(doc.doc, g, v.id(idBriefAnswer)+".doc:")...)...)
	}
	checks, always := briefChecks(sess)
	if !b.open[idBriefChecks] {
		checks = checks[:always]
	}
	var rows []layout.Node
	for _, c := range checks {
		rows = append(rows, s.briefCheck(cl, c))
	}
	if sess.NoChecks() && !s.agents.hookStatusOf(sess.Agent).outdated { // an older hook does not report all
		rows = append(rows, briefSpeaker("No tests, linters or builds seen"))
	}
	if len(rows) > 0 {
		part(idBriefChecks, rows...)
	}
	if cl.unseen() {
		parts = append(parts, inset(briefSpeaker(unsureWhy(unsureStart))))
	}
	return briefOf(v, append(parts, s.opinionNodes(v, cl)...))
}

// briefOf is a brief of parts (nil: there are none).
func briefOf(v paneView, parts []layout.Node) layout.Node {
	if len(parts) == 0 {
		return nil
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: v.id(idBrief), W: layout.Grow(1), Gap: 1}, Children: append(parts, layout.Rule{})}
}

// briefOfPart ends a control's accessible name: which part it is of.
var briefOfPart = map[string]string{idBriefAsked: " (your requests)", idBriefAnswer: " (the agent's message)", idBriefChecks: " (checks)"}

// briefSpeaker says whose words follow, or a fact in the same quiet voice.
func briefSpeaker(text string) layout.Node {
	return layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: text, Style: layout.TextStyle{Role: layout.TextMeta}, Wrap: true}
}

func briefText(text string) layout.Node {
	return layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: text, Wrap: true, Selectable: true}
}

// briefCheck is a check's row: its command and how it went, on two lines
// where one has no room for both.
func (s *State) briefCheck(cl *changeList, c agent.Check) layout.Node {
	icon, color, went := layout.IconCircle, layout.ColorSecondary, "result unknown"
	switch c.Outcome {
	case agent.OutcomePassed:
		icon, went = layout.IconCheck, "passed"
		if !c.Outdated { // not of the files as they are now: no green
			color = layout.ColorSuccess
		}
	case agent.OutcomeFailed:
		icon, color, went = layout.IconClose, layout.ColorDanger, "failed"
	}
	if t := ago(s.agents.clock.Sub(c.At)); t != "" {
		if c.Outcome == agent.OutcomeUnknown {
			went += ","
		}
		went += " " + t + " ago"
	}
	if c.Outdated {
		went += ", files changed since"
	}
	row := kit.ListRow{Leading: []layout.Node{kit.Icon(icon, color)}, Title: c.Command, Code: true, Tooltip: c.Command, Bleed: true}
	if at := s.checkPlace(cl, c.Dir); at != "" {
		row.Detail = "in " + at
	}
	result := layout.Label{Text: went, Style: layout.TextStyle{Role: layout.TextMeta}}
	wide := row
	wide.Trailing = []layout.Node{result}
	// The second line starts where the command does. It wraps: that it can
	// is also what has the layout measure the row again at its width, and
	// so give it two lines.
	below := layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{
		&layout.Spacer{NodeBase: layout.NodeBase{W: layout.Points(0).Cells(1)}}, // a ListRow's inset, which Bleed takes back in a window
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Children: []layout.Node{
			layout.Icon{NodeBase: layout.NodeBase{W: layout.IconSize()}, Name: layout.IconBlank, Text: " "},
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: went, Style: result.Style, Wrap: true}}},
	}}
	return layout.Fit{Preferred: wide.Layout(), Measure: wide.Natural(), Fallback: layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{row.Layout(), below}}}
}

// checkPlace is the folder a check ran in, when that is not the top of the
// working tree listed.
func (s *State) checkPlace(cl *changeList, dir string) string {
	if dir == "" {
		return ""
	}
	for _, top := range []string{cl.set.Top, cl.dir} {
		if top != "" && filepath.Clean(dir) == filepath.Clean(top) {
			return ""
		}
		if rel, ok := within(top, dir); ok {
			return rel
		}
	}
	return s.tildePath(dir)
}
