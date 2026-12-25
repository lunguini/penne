package app

import (
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/syntax"
)

// windowScene is s as a window 140 columns wide and 40 lines tall draws it.
func windowScene(s *State) layout.Scene {
	m, th := windowMetrics, theme.Default()
	m.Step, m.Sizes = th.Space[1], th.Size
	return layout.LayoutScene(View(s, flatte.RenderContext{Width: 140, Height: 40, Graphical: true}).Root, 140*m.Column, 40*m.Line, m)
}

// textAtX is where the text starting with prefix starts, in any case.
func textAtX(t *testing.T, sc layout.Scene, prefix string) float64 {
	t.Helper()
	for _, op := range sc.Ops {
		if x, ok := op.(layout.TextOp); ok && strings.HasPrefix(strings.ToLower(opText(x)), strings.ToLower(prefix)) {
			return x.Rect.X
		}
	}
	t.Fatalf("no text %q", prefix)
	return 0
}

func opText(op layout.TextOp) string {
	if len(op.Runs) == 0 {
		return op.Text
	}
	var b strings.Builder
	for _, r := range op.Runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

// A page's title, its captions and what its cards say start at one edge.
func TestPagesStartTheirTextAtOneEdge(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mSettings})
	d.Settle()
	line := func(page string, sc layout.Scene, texts ...string) {
		t.Helper()
		want := textAtX(t, sc, texts[0])
		for _, text := range texts[1:] {
			if x := textAtX(t, sc, text); math.Abs(x-want) > .5 {
				t.Errorf("%s: %q starts at %v, %q at %v", page, text, x, texts[0], want)
			}
		}
	}
	s.settings.group = "terminal"
	sc := windowScene(s)
	for _, op := range sc.Ops {
		if x, ok := op.(layout.TextOp); ok && x.Style.Role == layout.TextPageTitle {
			if want := textAtX(t, sc, "Shell"); math.Abs(x.Rect.X-want) > .5 {
				t.Errorf("settings: the title starts at %v, the cards' text at %v", x.Rect.X, want)
			}
		}
	}
	d.Send(flatte.MenuEvent{ID: mShowWelcome})
	d.Settle()
	line("welcome", windowScene(s), "Which keys", "Welcome to", "Open a project", "Start", "Recent workspaces", "None yet", "Set up")
	m, th := windowMetrics, theme.Default()
	m.Step, m.Sizes = th.Space[1], th.Size
	line("new tab", layout.LayoutScene(s.newTabPage(true, 90), 90*m.Column, 40*m.Line, m), "New Tab", "Open a workspace", "Start", "Recent workspaces", "None yet")
}

// The outline's marks stand in a column of their own, and say a
// definition's kind once: only a type's word tells it from other types.
func TestOutlineSaysAKindOnce(t *testing.T) {
	t.Parallel()
	s := outlineApp(t, "main.go", outlineFixture).State()
	sc := windowScene(s)
	pane := sc.Rects[idOutlinePane]
	var words []string
	for _, op := range sc.Ops {
		if x, ok := op.(layout.TextOp); ok && x.Rect.X >= pane.X {
			words = append(words, opText(x))
		}
	}
	text := strings.Join(words, "|") + "|"
	for _, not := range []string{"ƒ ", "|func|", "|method|"} {
		if strings.Contains(text, not) {
			t.Errorf("the outline says %q: %s", not, text)
		}
	}
	for _, want := range []string{"|main|", "|struct|"} {
		if !strings.Contains(text, want) {
			t.Errorf("the outline lacks %q: %s", want, text)
		}
	}
}

// A result's row whose line is cut on both sides stays whole text: the
// highlighting's spans do not reach into its "…".
func TestCutResultRowsStayWholeText(t *testing.T) {
	t.Parallel()
	const line = `import { createMemoryHistory, createRouter, createWebHashHistory } from "vue-router";`
	s := &State{}
	s.hitColors.lines = map[hitLine][]syntax.Span{}
	from := strings.Index(line, "createRouter")
	hit := search.Hit{Text: line, Match: editor.Match{From: buffer.Pos{Col: from}, To: buffer.Pos{Col: from + len("createRouter")}}}
	sr := &searchState{sel: -1, rows: []searchRow{{kind: searchHit, hit: hit}}}
	s.hitColors.lines[sr.rows[0].line()] = []syntax.Span{{Start: 0, End: len(line), Kind: syntax.KindVariable}, {Start: from - 2, End: from - 1, Kind: syntax.KindString}}
	pal := theme.Default().Dark
	kinds := codePaletteOf(&pal).kinds
	for _, lead := range hitLeads {
		text, a, b := hit.Preview(lead)
		got := ""
		for _, r := range s.hitRuns(sr, 0, text, a, b, kinds) {
			if !utf8.ValidString(r.Text) {
				t.Errorf("lead %d: a run is broken text: %q", lead, r.Text)
			}
			got += r.Text
		}
		if got != text {
			t.Errorf("lead %d: runs say %q, want %q", lead, got, text)
		}
	}
}

// The Find window says that nothing was found once.
func TestFindWindowSaysNoResultsOnce(t *testing.T) {
	t.Parallel()
	d, _, _ := searchWorkspace(t)
	d.Send(cmdKey('f', flatte.ModShift))
	typeText(d, "nowhere to be found")
	d.Settle()
	if text := frameText(d.Frame()); strings.Count(text, "No results") != 1 {
		t.Fatalf("not once:\n%s", text)
	}
}

// Commit's buttons stand off the pane's foot in a low pane too, and its
// Fetch looks as the branches popover's.
func TestCommitFormStandsOffThePanesFoot(t *testing.T) {
	t.Parallel()
	s := commitSnapshot(t)
	s.line = windowMetrics.Line
	sc := windowScene(s)
	pane, button := sc.Rects[idCommitPane], sc.Rects[idCommitButton]
	// The scene has the button as tall as its text, in a row a control tall.
	size := theme.Default().Size.Control
	if room := pane.Y + pane.H - button.Y - (button.H+size)/2; button.H == 0 || room < theme.Default().Space[1] {
		t.Fatalf("%v points under the buttons, want at least %v", room, theme.Default().Space[1])
	}
}

// A count beside a side bar's icon stays off the window's edge.
func TestRailCountStaysOffTheEdge(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	for _, id := range []string{"a", "b"} {
		s.agents.sessions[id] = &agent.Session{ID: id, Goal: "x", Root: s.rootAbs(), Cwd: s.rootAbs(), State: agent.NeedsPermission, Reported: true}
	}
	sc := windowScene(s)
	b := sc.Rects[toolPrefix+toolAgents]
	for _, op := range sc.Ops {
		if x, ok := op.(layout.TextOp); ok && x.Text == "2" && x.Rect.X >= b.X && x.Rect.Y >= b.Y && x.Rect.Y < b.Y+b.H {
			if room := b.X + b.W - x.Rect.X - x.Rect.W; room < 2 {
				t.Fatalf("the count ends %v points from its button's edge", room)
			}
			return
		}
	}
	t.Fatal("no count on the Agents button")
}

// The find bar's arrows and cross have icons the size of every bar's, and
// the toggles beside them their room: people click them over and over. A
// terminal's are as wide as the narrowest toggle at least.
func TestFindBarStepsHaveTheTogglesRoom(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	d.Send(cmdKey('f'))
	sc := windowScene(d.State())
	word, term := sc.Rects[idFindWord], onScreen(d)
	for _, id := range []string{idFindPrev, idFindNext, idFindClose} {
		if r := sc.Rects[id]; math.Abs(r.W-word.W) > .5 || math.Abs(r.H-word.H) > .5 {
			t.Errorf("%s is %vx%v, the toggle beside it %vx%v", id, r.W, r.H, word.W, word.H)
		}
		if r := term[id]; r.W < term[idFindWord].W || r.H != 1 {
			t.Errorf("in a terminal %s is %+v, the toggle beside it %+v", id, r, term[idFindWord])
		}
	}
	for _, op := range sc.Ops {
		if x, ok := op.(layout.ControlOp); ok && (x.ID == idFindPrev || x.ID == idFindNext || x.ID == idFindClose) {
			t.Errorf("%s draws an icon half its size", x.ID)
		}
	}
}
