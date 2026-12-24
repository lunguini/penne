package app

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/anchor"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/needles"
	"github.com/lunguini/penne/internal/restore"
)

// A second opinion on a review: another agent reads its changes once
// (agent.AskOpinion) and names what it takes for mistakes, which join what
// there is to look at (reviewneedles.go) as that agent's words, not proved. It
// costs the user's quota, so nothing but a press on the dialog's button starts
// one: no setting, no request of the penne command's (package remote's
// notes), and nothing at a restart. What it said is kept with the review
// (restore.Opinion) and each mistake found by its line's text; one whose line
// is not there now says so, and stays until the user has done with it.
//
// A run belongs to its window: it goes on when the review's tab closes and
// ends when the window or the workspace does (endOpinions).

const (
	idBriefOpinion = idBrief + ".opinion" // the brief's control (with briefMore)

	idOpinion       = "opinion"
	idOpinionAnchor = "opinion.anchor"
	idOpinionAgent  = "opinion.agent"
	idOpinionFocus  = "opinion.focus"
	idOpinionGo     = "opinion.go"

	opinionGlyph   = "?"
	opinionContext = 8   // unchanged lines given around a change
	opinionCode    = 200 // how much of a mistake's line is kept, in bytes
)

// opinionSheet is the dialog.
type opinionSheet struct {
	open   bool
	review string
	kinds  []agent.Kind
	pick   flatui.Select // among kinds
	focus  flatui.TextField
	at     string // the control with the keyboard
}

// opinionRun is an agent asked, or (failed) how the last one asked ended.
type opinionRun struct {
	kind   agent.Kind
	since  time.Time
	stop   context.CancelFunc
	done   chan struct{} // closed once its process is gone
	failed string
}

func (r *opinionRun) running() bool { return r != nil && r.failed == "" }

// end stops it, and waits a moment for its process to be gone.
func (r *opinionRun) end() {
	r.stop()
	select {
	case <-r.done:
	case <-time.After(time.Second):
	}
}

// endOpinions stops every agent asked in this window, which is going.
func (s *State) endOpinions() {
	for id, r := range s.agents.asking {
		if r.running() {
			r.end()
		}
		delete(s.agents.asking, id)
	}
}

// dropOpinions forgets what was said of review.
func (s *State) dropOpinions(review string) {
	if r := s.agents.asking[review]; r.running() {
		r.stop()
	}
	delete(s.agents.asking, review)
	s.agents.opinions = slices.DeleteFunc(s.agents.opinions, func(o restore.Opinion) bool { return o.Review == review })
	s.agents.opinionsVer++
}

// opinionsOf is what agents said of review, the last to be asked first.
func (s *State) opinionsOf(review string) []restore.Opinion {
	var out []restore.Opinion
	for _, o := range s.agents.opinions {
		if o.Review == review {
			out = append(out, o)
		}
	}
	slices.SortStableFunc(out, func(a, b restore.Opinion) int { return b.At.Compare(a.At) })
	return out
}

func (s *State) keptOpinions(sessions []agent.Session) []restore.Opinion {
	var out []restore.Opinion
	for _, o := range s.agents.opinions {
		if s.keepsReview(o.Review, sessions) {
			out = append(out, o)
		}
	}
	return out
}

// restoreOpinions adds those kept with the workspace.
func (s *State) restoreOpinions(kept []restore.Opinion, fx flatte.Effects[State]) {
	for _, o := range kept {
		s.keepOpinion(o)
	}
	for _, cl := range s.changes {
		if len(s.opinionsOf(cl.reviewID())) > 0 && cl.reviews != nil {
			s.lookForNeedles(cl, fx)
		}
	}
}

// keepOpinion keeps o in place of what its agent said of the review before.
func (s *State) keepOpinion(o restore.Opinion) {
	s.agents.opinions = append(slices.DeleteFunc(s.agents.opinions, func(k restore.Opinion) bool { return k.Review == o.Review && k.Agent == o.Agent }), o)
	s.agents.opinionsVer++
}

// moveOpinions gives each mistake's file the name it has now.
func (s *State) moveOpinions(name func(review, path string) string) {
	for i := range s.agents.opinions {
		o := &s.agents.opinions[i]
		if !slices.ContainsFunc(o.Found, func(m restore.Mistake) bool { return name(o.Review, m.Path) != m.Path }) {
			continue
		}
		o.Found = slices.Clone(o.Found) // the old may be being placed
		for k := range o.Found {
			o.Found[k].Path = name(o.Review, o.Found[k].Path)
		}
		s.agents.opinionsVer++
	}
}

// placeOpinions finds what agents said in texts. It runs off the loop.
func placeOpinions(texts []*needleText, opinions []restore.Opinion) []finding {
	byPath, read := map[string]*needleText{}, map[string]*anchor.Text{}
	for _, t := range texts {
		byPath[t.path] = t
	}
	var out []finding
	for _, o := range opinions {
		for _, m := range o.Found {
			f := finding{path: m.Path, by: agent.AdapterOf(o.Agent).Name, low: m.Low, code: m.Code, gone: true, at: []findingAt{{path: m.Path, lines: m.At}},
				Finding: needles.Finding{Path: m.Path, StartLine: m.At.Line + 1, Message: m.Says, Evidence: m.Says + " (" + agent.AdapterOf(o.Agent).Name + " says so: it is not proved)"}}
			sum := textSum("opinion", []string{f.by, m.Says, m.Code})
			f.mark = hex.EncodeToString(sum[:16])
			if t := byPath[m.Path]; t != nil {
				if read[m.Path] == nil {
					read[m.Path] = anchor.Read(t.in.NewLines)
				}
				if span, now := read[m.Path].Find(m.At); span.State == anchor.Here {
					f.gone, f.StartLine = false, span.Line+1
					f.at[0].lines, f.at[0].keys = now, changesOn(t.in.Diff, t.keys, span.Line, span.Line+span.N)
				}
			}
			if !slices.ContainsFunc(out, func(k finding) bool { return k.id() == f.id() }) {
				out = append(out, f)
			}
		}
	}
	return out
}

// commentOnGone begins a comment with f's words on the line it was about.
func (s *State) commentOnGone(cl *changeList, f *finding) {
	at := f.at[0]
	s.openCommentBox(restore.Comment{ID: newCommentID(), Session: cl.reviewID(), Path: at.path, Code: []string{f.code},
		At: at.lines, Now: anchor.Span{State: anchor.Gone, Line: at.lines.Line}})
	s.beginComment(f.words())
}

// opinionInput is what of cl an agent can be given: its files' texts, the
// names of the others, and how many changes the texts have. why it cannot be
// now, if so.
func (cl *changeList) opinionInput() (texts []*needleText, missing []string, changes int, why string) {
	if !cl.loaded || cl.listing || cl.symbolsReading || cl.reviews == nil || cl.reviewsRev != cl.reviewRev() {
		return nil, nil, 0, "Still reading the changes: ask again in a moment"
	}
	add := func(i int) {
		switch r := cl.reviewOf(i); {
		case r != nil && r.renamed():
		case r == nil || r.text == nil || r.text.large || r.text.left:
			missing = append(missing, cl.rows[i].Path)
		case len(r.keys) > 0:
			texts, changes = append(texts, r.text), changes+len(r.keys)
		}
	}
	for _, it := range cl.all {
		add(it.row)
	}
	for i, r := range cl.rows {
		if r.more && cl.moreOpen {
			add(i)
		}
	}
	if len(texts) == 0 {
		why = "There is no changed text to check"
	}
	return texts, missing, changes, why
}

// askOpinionHere is the command.
func (s *State) askOpinionHere(fx flatte.Effects[State]) {
	if s.opinion.open {
		return
	}
	review := s.reviewSession()
	if review == "" {
		s.notice = "Open the review of a session, a branch or a pull request first"
		return
	}
	cl := s.reviewPageOf(review)
	if cl == nil {
		s.notice = "Open the review's list of changes first"
		return
	}
	if r := s.agents.asking[review]; r.running() {
		s.notice = agent.AdapterOf(r.kind).Name + " is checking it already"
		return
	}
	s.openOpinion(cl, fx)
}

// openOpinion asks which of the installed agents is to check cl.
func (s *State) openOpinion(cl *changeList, fx flatte.Effects[State]) {
	if _, _, _, why := cl.opinionInput(); why != "" {
		s.notice = why
		return
	}
	root, review, find, gives := s.root, cl.reviewID(), s.deps.findProgram, s.deps.givesOpinions
	flatte.Latest(fx, "opinion.programs", func(context.Context) ([]agent.Kind, error) {
		var found []agent.Kind
		for _, ad := range agent.Adapters {
			if gives(ad.Kind) && find(ad.Program) {
				found = append(found, ad.Kind)
			}
		}
		return found, nil
	}, func(s *State, found []agent.Kind, _ error) {
		switch {
		case s.root != root || s.reviewSession() != review:
			return
		case len(found) == 0:
			var names []string
			for _, ad := range agent.Adapters {
				if gives(ad.Kind) {
					names = append(names, ad.Name)
				}
			}
			s.notice = "Install " + strings.Join(names, " or ") + " to have it check"
			return
		}
		s.closeOverlay()
		s.opinion = opinionSheet{open: true, review: review, kinds: s.opinionOrder(review, found), at: idOpinionFocus}
		var names []string
		for _, k := range s.opinion.kinds {
			names = append(names, agent.AdapterOf(k).Name)
		}
		s.opinion.pick.SetInline(true)
		syncChoice(&s.opinion.pick, names, 0)
	})
}

// opinionOrder is found with the one to ask first: of a session's review one
// that did not write it, of a branch's the last used.
func (s *State) opinionOrder(review string, found []agent.Kind) []agent.Kind {
	rank := func(agent.Kind) int { return 0 }
	if sess := s.agents.sessions[review]; sess != nil {
		rank = func(k agent.Kind) int {
			if k == sess.Agent {
				return 1
			}
			return 0
		}
	} else if last, ok := s.lastAgent(); ok {
		rank = func(k agent.Kind) int {
			if k == last {
				return -1
			}
			return 0
		}
	}
	slices.SortStableFunc(found, func(a, b agent.Kind) int { return cmp.Compare(rank(a), rank(b)) })
	return found
}

func (s *State) closeOpinion() {
	s.cancelFieldPaste(&s.opinion.focus)
	s.opinion = opinionSheet{}
}

// kind is the agent chosen.
func (b *opinionSheet) kind() agent.Kind {
	return b.kinds[min(max(b.pick.Selected(), 0), len(b.kinds)-1)]
}

func (b *opinionSheet) stops() []string {
	stops := []string{idOpinionFocus, idOpinionGo}
	if len(b.kinds) > 1 {
		stops = append([]string{idOpinionAgent}, stops...)
	}
	return stops
}

func (s *State) opinionKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	b := &s.opinion
	switch {
	case b.at == idOpinionAgent && b.pick.IsOpen():
		b.pick.Handle(idOpinionAgent, k)
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		s.closeOpinion()
	case k.Key == flatte.KeyTab && (k.Mod == 0 || k.Mod == flatte.ModShift):
		b.at = nextStop(b.stops(), b.at, k.Mod == flatte.ModShift)
	case b.at == idOpinionAgent:
		b.pick.Handle(idOpinionAgent, k)
	case b.at == idOpinionFocus && k.Key == flatte.KeyEnter:
		b.at = idOpinionGo // Enter there asks
	case b.at == idOpinionFocus:
		s.inputEvent(k, fx)
	case k.Mod == 0 && (k.Key == flatte.KeyEnter || k.Key == flatte.KeyCharacter && k.Rune == ' '):
		s.startOpinion(fx)
	}
}

func (s *State) opinionMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	b := &s.opinion
	press := m.Button == flatte.MouseLeft && m.Action == flatte.MousePress
	switch {
	case len(b.kinds) > 1 && b.pick.Handle(idOpinionAgent, m):
	case m.Target == idOpinionFocus:
		if press {
			b.at = idOpinionFocus
		}
		s.inputEvent(m, fx)
	case !press:
	case m.Target == idOpinionGo:
		s.startOpinion(fx)
	case m.Target != idOpinion && !strings.HasPrefix(m.Target, idOpinion+"."):
		s.closeOpinion()
	}
}

func opinionWidth(frameW int, g bool) layout.Size {
	return panelWidth(frameW, g, commentColumns, commentPoints)
}

func (s *State) opinionView(frameW int, g bool) layout.Node {
	b := &s.opinion
	name := agent.AdapterOf(b.kind()).Name
	who := []layout.Node{agentIcon(b.kind()), layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: name, Style: strong, Truncate: true}}
	if len(b.kinds) > 1 {
		who = []layout.Node{b.pick.LayoutSegmented(kit.Segmented{ID: idOpinionAgent, Focused: b.at == idOpinionAgent}), layout.NewSpacer()}
	}
	says := "The changes are being read again."
	can := false
	if cl := s.reviewPageOf(b.review); cl != nil {
		if texts, missing, changes, why := cl.opinionInput(); why == "" {
			can = true
			says = "It reads " + strconv.Itoa(len(texts)) + " " + pluralWord(len(texts), "file", "files") + " with " + strconv.Itoa(changes) + " " + pluralWord(changes, "change", "changes")
			if n := len(missing); n > 0 {
				says += ", not " + strconv.Itoa(n) + " too large or not text"
			}
			says += ". It uses your own account and may cost usage."
		}
	}
	in := b.focus.Layout(idOpinionFocus, b.at == idOpinionFocus)
	in.W, in.Placeholder, in.Access.Label = layout.Grow(1), "Look especially at…", "Look especially at"
	body := []layout.Node{
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Align: layout.AlignCenter, Children: who},
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: says, Wrap: true},
		in,
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Align: layout.AlignCenter, Children: []layout.Node{
			layout.NewSpacer(),
			layout.Button{NodeBase: layout.NodeBase{ID: idOpinionGo}, Label: "Ask " + name, Focused: b.at == idOpinionGo, Disabled: !can},
		}},
	}
	return kit.Popover{ID: idOpinion, Anchor: idOpinionAnchor, Width: opinionWidth(frameW, g), Inset: true,
		Children: []layout.Node{layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1, PadTop: 1, PadBottom: 1}, Children: body}}}.Layout()
}

// opinionAskOf is what an agent is told of cl, but for its files.
func (s *State) opinionAskOf(cl *changeList) agent.OpinionAsk {
	ask := agent.OpinionAsk{Dir: cl.set.Top, Compared: "the files as they are now with what they were before the author began"}
	if br := cl.branch; br != nil {
		ask.Compared = br.refName(br.ref) + " with " + br.refName(br.got.Base) + ", as that was where the branch left it"
		if cl.fixed() {
			ask.Commits = br.got.Fork + ".." + br.got.Tip
		} else {
			ask.Compared += ", with what is not committed"
		}
		for _, c := range br.got.Commits {
			ask.Said = append(ask.Said, strings.TrimSpace(c.Summary+"\n\n"+c.Body))
		}
		if br.pull.loaded {
			ask.Said = append(ask.Said, strings.TrimSpace(br.pull.got.Title+"\n\n"+br.pull.got.Body))
		}
	}
	if sess := s.briefSession(cl); sess != nil {
		first, later := asked(sess)
		ask.Asked = append(ask.Asked, first)
		for _, a := range later {
			ask.Asked = append(ask.Asked, a.Text)
		}
		ask.Said = append(ask.Said, sess.Answer.Text)
	}
	return ask
}

// startOpinion asks the agent chosen: the one place that does.
func (s *State) startOpinion(fx flatte.Effects[State]) {
	b := &s.opinion
	cl := s.reviewPageOf(b.review)
	if cl == nil {
		return
	}
	texts, missing, _, why := cl.opinionInput()
	if why != "" || s.agents.asking[b.review].running() {
		return
	}
	ask := s.opinionAskOf(cl)
	ask.Kind, ask.Focus, ask.Missing = b.kind(), b.focus.Value, missing
	review, run := b.review, s.deps.askOpinion
	s.closeOpinion()
	cl.brief.at = ""

	ctx, stop := context.WithCancel(fx.Ctx())
	r := &opinionRun{kind: ask.Kind, since: s.deps.now(), stop: stop, done: make(chan struct{})}
	if s.agents.asking == nil {
		s.agents.asking = map[string]*opinionRun{}
	}
	s.agents.asking[review] = r
	flatte.Go(fx, "review.opinion", func(context.Context) (restore.Opinion, error) {
		defer close(r.done)
		defer stop()
		byName := map[string]*needleText{}
		for _, t := range texts {
			text, shown := diff.Numbered(t.in.OldLines, t.in.NewLines, t.in.Diff, opinionContext)
			ask.Files, byName[t.in.Path] = append(ask.Files, agent.OpinionFile{Path: t.in.Path, Text: text, Shown: shown}), t
		}
		got, err := run(ctx, ask)
		o := restore.Opinion{Review: review, Agent: ask.Kind, Elsewhere: got.Elsewhere}
		read := map[string]*anchor.Text{}
		for _, m := range got.Found {
			t := byName[m.Path]
			if t == nil || m.Line < 1 || m.Line > len(t.in.NewLines) {
				o.Elsewhere++
				continue
			}
			if read[m.Path] == nil {
				read[m.Path] = anchor.Read(t.in.NewLines)
			}
			code := t.in.NewLines[m.Line-1]
			if len(code) > opinionCode {
				code = strings.ToValidUTF8(code[:opinionCode], "") + "…"
			}
			o.Found = append(o.Found, restore.Mistake{Path: t.path, Says: agent.PlainText(m.Says, 0), Low: m.Low, Code: code, At: read[m.Path].At(m.Line-1, 1)})
		}
		return o, err
	}, func(s *State, o restore.Opinion, err error) {
		if s.agents.asking[review] != r {
			return // cancelled, or the review is gone
		}
		if err != nil {
			if errors.Is(err, context.Canceled) {
				delete(s.agents.asking, review)
				return
			}
			r.failed = cmp.Or(err.Error(), "it failed")
		} else {
			delete(s.agents.asking, review)
			o.At = s.deps.now()
			s.keepOpinion(o)
		}
		shown := false
		for _, cl := range s.changes {
			if cl.reviewID() == review {
				shown = shown || cl == s.shownChanges()
				s.lookForNeedles(cl, fx)
			}
		}
		if !shown { // else the page says it
			s.notice = strings.Join(s.opinionSaid(review), ". ")
		}
	})
}

// opinionControls is the brief's control, once there is something to check.
func (s *State) opinionControls(cl *changeList) []string {
	if !cl.isReview() || !cl.loaded || len(cl.rows) == 0 {
		return nil
	}
	return []string{idBriefOpinion}
}

// opinionPress does what the control says.
func (s *State) opinionPress(cl *changeList, fx flatte.Effects[State]) {
	if r := s.agents.asking[cl.reviewID()]; r.running() {
		r.stop()
		delete(s.agents.asking, cl.reviewID())
		s.notice = "Cancelled"
		return
	}
	s.openOpinion(cl, fx)
}

// opinionSaid is how asking about review stands, in lines (nil: nobody was).
// Nothing found is no promise that there is nothing.
func (s *State) opinionSaid(review string) []string {
	r := s.agents.asking[review]
	if r.running() {
		return []string{agent.AdapterOf(r.kind).Name + " is checking this, since " + r.since.Local().Format("15:04")}
	}
	if r != nil {
		return []string{agent.AdapterOf(r.kind).Name + " could not check this: " + r.failed}
	}
	all := s.opinionsOf(review)
	if len(all) == 0 {
		return nil
	}
	o := all[0]
	said := agent.AdapterOf(o.Agent).Name + " found nothing it was sure of"
	if n := len(o.Found); n > 0 {
		said = agent.AdapterOf(o.Agent).Name + " found " + strconv.Itoa(n) + " " + pluralWord(n, "thing", "things")
	}
	if t := ago(s.agents.clock.Sub(o.At)); t != "" && !s.agents.clock.IsZero() {
		said += ", " + t + " ago"
	}
	lines := []string{said}
	if n := o.Elsewhere; n > 0 {
		more := " "
		if len(o.Found) > 0 {
			more = " more "
		}
		lines = append(lines, strconv.Itoa(n)+more+pluralWord(n, "was", "were")+" about lines not in this review")
	}
	return lines
}

// opinionNodes are the brief's part about it.
func (s *State) opinionNodes(v paneView, cl *changeList) []layout.Node {
	if len(s.opinionControls(cl)) == 0 {
		return nil
	}
	var kids []layout.Node
	for _, l := range s.opinionSaid(cl.reviewID()) {
		kids = append(kids, briefSpeaker(l))
	}
	label := commandOf(mAskOpinion).label
	if s.agents.asking[cl.reviewID()].running() {
		label = "Cancel"
	}
	b := textAction(v.id(idBriefOpinion)+briefMore, label, "", layout.TextStyle{Color: layout.ColorAccent}, false)
	b.Focused = cl.brief.at == idBriefOpinion && v.focused()
	kids = append(kids, layout.Row{Children: []layout.Node{b, layout.NewSpacer()}})
	return []layout.Node{inset(layout.Col{NodeBase: layout.NodeBase{ID: v.id(idBriefOpinion), W: layout.Grow(1)}, Children: kids})}
}
