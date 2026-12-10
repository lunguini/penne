package app

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/term"
)

// A terminal's find bar (⌘F with a terminal focused): the editor's bar
// (findBar, the same controls and keys) over the screen and scrollback.
// It searches a term.Transcript off the loop, so soft-wrapped rows match
// as the line the program wrote, and again as output comes. While it is
// open the program gets no keys; Esc closes it and returns to the live
// output.

// termFindPrefix starts a terminal find bar part's layout ID: the
// editor's bar's ID after it.
const termFindPrefix = "term."

// termFindRefresh is how often matches follow new output.
const termFindRefresh = 250 * time.Millisecond

// termFind is a terminal's find bar and its matches.
type termFind struct {
	findBar

	matches   []term.Span // in reading order
	truncated bool
	err       error // an invalid pattern
	current   int   // the shown match; -1 none
	searching bool
	steps     int // ↩ and ⇧↩ pressed while searching, made when it lands
	// reflows counts the screen's reflows while the bar is open; matches
	// are for the count at shown, and a search runs for searched.
	reflows, shown, searched int
	key                      termFindKey   // what matches are for
	refresh                  pause         // matches follow output
	search                   *flatte.Scope // the search under way; a newer one replaces it
}

// stop ends the search under way and the wait to search again.
func (f *termFind) stop() {
	if f.search != nil {
		f.search.Cancel()
	}
	f.search, f.searching = nil, false
	f.refresh.stop()
}

type termFindKey struct {
	query string
	opts  editor.SearchOptions
}

func (f *termFind) keyNow() termFindKey { return termFindKey{f.query.Value, f.opts} }

// termFindID is base's layout ID in tm's bar.
func (s *State) termFindID(tm *terminal, base string) string {
	return s.paneLayoutID(s.terminalPane(tm), termFindPrefix+base)
}

// isTermFindQuery reports whether id is a terminal bar's query field.
func isTermFindQuery(id string) bool {
	base, ok := termFindBase(id)
	return ok && base == idFindQuery
}

// termFindBase is the editor bar's ID of a terminal bar's part, and ok.
func termFindBase(id string) (string, bool) {
	_, base, _ := paneOf(id)
	base, ok := strings.CutPrefix(base, termFindPrefix)
	if !ok || !strings.HasPrefix(base, "find.") {
		return "", false
	}
	return base, true
}

// openTermFind shows the current terminal's bar, its query seeded from a
// one-line selection, all of it selected so typing replaces it.
func (s *State) openTermFind(fx flatte.Effects[State]) {
	tm := s.terms.current()
	if tm == nil {
		return
	}
	f := &tm.find
	if text := tm.screen.SpanText(tm.sel); text != "" && !strings.Contains(text, "\n") {
		s.cancelFieldPaste(&f.query)
		f.query = flatui.TextField{}
		f.query.InsertText(text)
	}
	f.open, f.focused, f.at = true, true, idFindQuery
	f.query.SelectAll()
	s.focus.Select(int(PaneTerminal))
	s.termSearch(tm, true, fx)
}

// closeTermFind hides tm's bar and returns to the live output.
func (s *State) closeTermFind(tm *terminal) {
	s.cancelFieldPaste(&tm.find.query)
	tm.find.stop()
	tm.find.open, tm.find.focused = false, false
	tm.find.matches, tm.find.current = nil, -1
	tm.back = 0
}

func termFindJob(tm *terminal) string { return fmt.Sprintf("term.find.%d", tm.id) }

// termSearch searches tm's history for the bar's query off the loop. jump
// (the query or an option changed) shows the newest match; otherwise (new
// output) the shown match stays.
func (s *State) termSearch(tm *terminal, jump bool, fx flatte.Effects[State]) {
	f := &tm.find
	k := f.keyNow()
	searcher, err := editor.NewSearcher(k.query, k.opts)
	f.err = err
	if err != nil || k.query == "" {
		f.stop()
		f.matches, f.truncated, f.current, f.searching, f.key = nil, false, -1, false, k
		f.searched, f.shown = f.reflows, f.reflows
		return
	}
	f.searching, f.searched = true, f.reflows
	reflows := f.reflows
	tr := tm.screen.Transcript()
	if f.search != nil {
		f.search.Cancel()
	}
	scope := flatte.NewScope(fx, termFindJob(tm))
	f.search = scope
	flatte.ScopeGo(scope, fx,
		func(ctx context.Context) (termFound, error) { return searchTranscript(ctx, tr, searcher) },
		func(s *State, r termFound, err error) {
			f := &tm.find
			if f.search != scope {
				return
			}
			f.search = nil
			if err != nil || !f.open || f.keyNow() != k || f.reflows != reflows || !slices.Contains(s.terms.list, tm) {
				return
			}
			var shown term.Pos
			keep := !jump && f.key == k && f.current >= 0 && f.current < len(f.matches)
			if keep {
				shown = f.matches[f.current].From
			}
			fromEnd, reflowed := len(f.matches)-f.current, f.shown != reflows
			f.key, f.searching, f.shown, f.matches, f.truncated = k, false, reflows, r.spans, r.truncated
			switch {
			case len(f.matches) == 0:
				f.current = -1
			case keep && reflowed: // the same text reflowed: the same match, counted from the newest
				f.current = max(len(f.matches)-fromEnd, 0)
			case keep:
				f.current = min(sort.Search(len(f.matches), func(i int) bool { return !f.matches[i].From.Before(shown) }), len(f.matches)-1)
			default:
				f.current = len(f.matches) - 1 // the newest: a terminal is read from the bottom
				tm.revealLine(f.matches[f.current].From.Line)
			}
			if n := len(f.matches); n > 0 && f.steps != 0 {
				f.current = ((f.current+f.steps)%n + n) % n
				tm.revealLine(f.matches[f.current].From.Line)
			}
			f.steps = 0
		})
}

// termFound is a search's matches.
type termFound struct {
	spans     []term.Span
	truncated bool
}

// searchTranscript finds searcher's matches in tr, newest kept when there
// are more than maxMatches, stopping early when ctx ends.
func searchTranscript(ctx context.Context, tr term.Transcript, searcher *editor.Searcher) (termFound, error) {
	x, err := tr.Lines(ctx)
	if err != nil {
		return termFound{}, err
	}
	const chunk = 2048 // lines between looks at ctx
	var out termFound
	for from := 0; from < len(x.Text); from += chunk {
		if err := ctx.Err(); err != nil {
			return termFound{}, err
		}
		to := min(from+chunk, len(x.Text))
		ms, _ := searcher.FindAll(buffer.New(x.Text[from:to]), maxMatches+1)
		for _, m := range ms {
			if sp := x.Span(from+m.From.Line, m.From.Col, m.To.Col); !sp.Empty() {
				out.spans = append(out.spans, sp)
			}
		}
		if len(out.spans) > 2*maxMatches { // keep the newest without growing without end
			out.spans, out.truncated = append(out.spans[:0], out.spans[len(out.spans)-maxMatches:]...), true
		}
	}
	if len(out.spans) > maxMatches {
		out.spans, out.truncated = out.spans[len(out.spans)-maxMatches:], true
	}
	return out, nil
}

// termFindOutput lets matches follow output while tm's bar is open: a
// search at most every termFindRefresh.
func (s *State) termFindOutput(tm *terminal, fx flatte.Effects[State]) {
	f := &tm.find
	if !f.open || f.query.Value == "" || f.err != nil {
		return
	}
	f.refresh.start(fx, termFindJob(tm)+".refresh", termFindRefresh, "output", func(s *State) {
		if slices.Contains(s.terms.list, tm) && tm.find.open {
			s.termSearch(tm, false, fx)
		}
	})
}

// maxFollowedMatches is how many matches a reflow moves; more are
// searched again (a reflow follows only the positions it is given, and a
// window's edge drag reflows every frame).
const maxFollowedMatches = 256

// follow moves the matches through a reflow (mapPos); it reports false,
// changing nothing, when one was lost.
func (f *termFind) follow(mapPos func(term.Pos) (term.Pos, bool)) bool {
	moved := make([]term.Span, len(f.matches))
	for i, m := range f.matches {
		from, ok1 := mapPos(m.From)
		to, ok2 := mapPos(m.To)
		if !ok1 || !ok2 {
			return false
		}
		moved[i] = term.Span{From: from, To: to}
	}
	f.matches = moved
	return true
}

// refindResized searches again the terminals whose screens reflowed with
// their bar open.
func (s *State) refindResized(fx flatte.Effects[State]) {
	for _, tm := range s.terms.list {
		if f := &tm.find; f.open && f.searched != f.reflows {
			s.termSearch(tm, false, fx)
		}
	}
}

// stepTermMatch shows the next (1) or previous (-1) match, wrapping.
func (s *State) stepTermMatch(d int, fx flatte.Effects[State]) {
	tm := s.terms.current()
	if tm == nil {
		return
	}
	f := &tm.find
	if !f.open {
		s.openTermFind(fx)
		return
	}
	if f.searching {
		f.steps += d
		return
	}
	n := len(f.matches)
	if n == 0 {
		return
	}
	f.current = ((f.current+d)%n + n) % n
	tm.revealLine(f.matches[f.current].From.Line)
}

// terminalFindMenu runs Find, Find Next and Find Previous in a focused
// terminal; it reports whether id was one of them there.
func (s *State) terminalFindMenu(id string, fx flatte.Effects[State]) bool {
	if s.focused() != PaneTerminal || s.terms.current() == nil || s.activeOverlay() != overlayNone {
		return false
	}
	switch id {
	case mFind:
		s.openTermFind(fx)
	case mFindNext:
		s.stepTermMatch(1, fx)
	case mFindPrev:
		s.stepTermMatch(-1, fx)
	default:
		return false
	}
	return true
}

// termFindKey handles a key while tm's bar is open: none reaches the
// program. It reports false for a key the app's shortcuts may take (a ⌘
// or Ctrl chord the bar has no use for).
func (s *State) termFindKey(tm *terminal, k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	f := &tm.find
	at := f.focusedControl()
	onButton := at != idFindQuery
	switch {
	case k.Key == flatte.KeyEscape:
		s.closeTermFind(tm)
	case k.Key == flatte.KeyTab && k.Mod.Contains(flatte.ModShift):
		f.stepControl(-1)
	case k.Key == flatte.KeyTab:
		f.stepControl(1)
	case onButton && (k.Key == flatte.KeyEnter || k.Key == flatte.KeyCharacter && k.Rune == ' ' && k.Mod == 0):
		s.pressTermFind(tm, at, fx)
	case onButton && (k.Key == flatte.KeyLeft || k.Key == flatte.KeyRight):
		f.stepControl(map[bool]int{true: -1, false: 1}[k.Key == flatte.KeyLeft])
	case k.Key == flatte.KeyEnter && k.Mod.Contains(flatte.ModShift):
		s.stepTermMatch(-1, fx)
	case k.Key == flatte.KeyEnter:
		s.stepTermMatch(1, fx)
	case optionToggle(k, 'c'):
		s.pressTermFind(tm, idFindCase, fx)
	case optionToggle(k, 'r'):
		s.pressTermFind(tm, idFindRegex, fx)
	case optionToggle(k, 'w'):
		s.pressTermFind(tm, idFindWord, fx)
	case !onButton && s.inputEvent(k, fx):
	default:
		return k.Mod.Contains(flatte.ModSuper) || k.Mod.Contains(flatte.ModCtrl)
	}
	return true
}

// pressTermFind does what tm's bar's button base does.
func (s *State) pressTermFind(tm *terminal, base string, fx flatte.Effects[State]) {
	f := &tm.find
	switch base {
	case idFindCase:
		f.opts.Case = !f.opts.Case
		s.termSearch(tm, true, fx)
	case idFindRegex:
		f.opts.Regex = !f.opts.Regex
		s.termSearch(tm, true, fx)
	case idFindWord:
		f.opts.Word = !f.opts.Word
		s.termSearch(tm, true, fx)
	case idFindPrev:
		s.stepTermMatch(-1, fx)
	case idFindNext:
		s.stepTermMatch(1, fx)
	case idFindClose:
		s.closeTermFind(tm)
	}
}

// termFindMouse handles a press on a terminal's bar (its pane already
// active); it reports whether the press was one.
func (s *State) termFindMouse(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	base, ok := termFindBase(m.Target)
	tm := s.terms.current()
	if !ok || tm == nil || !tm.find.open || m.Button != flatte.MouseLeft {
		return false
	}
	s.focus.Select(int(PaneTerminal))
	tm.find.focused = true
	if base == idFindQuery {
		tm.find.at = idFindQuery
		s.inputEvent(m, fx)
		return true
	}
	s.pressTermFind(tm, base, fx)
	return true
}

// termFindStatus is the bar's count.
func (tm *terminal) termFindStatus() string {
	f := &tm.find
	return findCount(f.query.Value, f.err, f.searching, len(f.matches), f.truncated, f.current)
}

// termFindBar is tm's bar, in pane pn.
func (s *State) termFindBar(tm *terminal, g bool) layout.Node {
	return s.findBarOf(&tm.find.findBar, tm.termFindStatus(), func(base string) string { return s.termFindID(tm, base) }, g)
}

// termFindPaints are tm's matches in the view, the shown one in the
// selection's color.
func termFindPaints(tm *terminal, p *theme.Palette) []term.Paint {
	f := &tm.find
	if !f.open || f.shown != f.reflows || len(f.matches) == 0 {
		return nil
	}
	top := tm.screen.At(tm.back, 0, 0).Line
	bottom := top + tm.rows()
	first := sort.Search(len(f.matches), func(i int) bool { return f.matches[i].To.Line >= top })
	var out []term.Paint
	for i := first; i < len(f.matches) && f.matches[i].From.Line < bottom; i++ {
		bg := p.Match
		if i == f.current {
			bg = p.TextSelection
		}
		out = append(out, term.Paint{Span: f.matches[i], Bg: bg})
	}
	return out
}
