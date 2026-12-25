package app

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/syntax"
)

// A usage's runs cost what its spans cost, not what its bytes do: no style
// a byte of the row, on every frame the popover draws it. Not in parallel:
// it counts the bytes allocated.
func TestCodeRunsCostIsInItsSpansNotItsBytes(t *testing.T) {
	kinds := map[syntax.Kind]lipgloss.Style{syntax.KindKeyword: lipgloss.NewStyle().Foreground(lipgloss.Color("203"))}
	var spans []syntax.Span
	for i := range 50 {
		spans = append(spans, syntax.Span{Start: i * 8, End: i*8 + 5, Kind: syntax.KindKeyword})
	}
	cost := func(n int) float64 { // the bytes a call allocates, the least of three tries
		text := strings.Repeat("keyword ", n/8+1)
		best := math.MaxFloat64
		for range 3 {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			const calls = 10
			for range calls {
				codeRuns(text, 0, spans, kinds, 1, 2)
			}
			runtime.ReadMemStats(&after)
			best = min(best, float64(after.TotalAlloc-before.TotalAlloc)/calls)
		}
		return best
	}
	small, large := cost(400), cost(4000)
	if large > small*3/2 {
		t.Errorf("%.0f bytes a run for a row of 4000 bytes, %.0f for one of 400", large, small)
	}
}

func TestCodeRunsColorsTheSpansAndBoldsTheMatch(t *testing.T) {
	t.Parallel()
	red := lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	spans := []syntax.Span{{Start: 0, End: 6, Kind: syntax.KindKeyword}, {Start: 7, End: 8, Kind: syntax.KindVariable}}
	kinds := map[syntax.Kind]lipgloss.Style{syntax.KindKeyword: red} // Variable: the palette lacks it
	runs := codeRuns("return x", 0, spans, kinds, 7, 8)
	var text strings.Builder
	for _, r := range runs {
		text.WriteString(r.Text)
	}
	if text.String() != "return x" || len(runs) != 3 {
		t.Fatalf("runs %d for %q", len(runs), text.String())
	}
	if runs[0].Text != "return" || runs[0].Style.Fg == nil || runs[0].Style.Role != layout.TextCode || runs[0].Style.Bold {
		t.Errorf("the keyword's run: %+v", runs[0])
	}
	if runs[1].Text != " " || runs[1].Style.Fg != nil {
		t.Errorf("the plain run: %+v", runs[1])
	}
	if runs[2].Text != "x" || !runs[2].Style.Bold || runs[2].Style.Fg != nil {
		t.Errorf("the match's run: %+v", runs[2])
	}
}

// shopUsages opens the shop with Total's usages in the popover, or, kept,
// in the pane.
func shopUsages(t *testing.T, kept bool) *flatest.Driver[State] {
	t.Helper()
	root := restoreRoot(t, shopFiles)
	at := func(name string, line, col uint32) protocol.Location {
		return protocol.Location{URI: uri.File(filepath.Join(root, name)), Range: protocol.Range{Start: protocol.Position{Line: line, Character: col}, End: protocol.Position{Line: line, Character: col + 5}}}
	}
	fake := lsptest.New()
	fake.References = func(context.Context, *protocol.ReferenceParams) ([]protocol.Location, error) {
		return []protocol.Location{at("cart/twice.go", 2, 38), at("cart/cart.go", 4, 14), at("api/handler.go", 4, 40), at("cmd/shop/main.go", 4, 36)}, nil
	}
	fake.Definition = func(context.Context, *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{at("cart/cart.go", 4, 14)}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	openAll(t, d, "cart/cart.go")
	waitFor(t, d, "the language server", func(s *State) bool { return s.servingService(s.currentFile().openFile) != nil })
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 16}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyF7, Mod: flatte.ModAlt})
	waitFor(t, d, "the usages", func(s *State) bool { return s.navigation != nil })
	if kept {
		d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
		d.Settle()
	}
	return d
}

// The popover lists the declaration apart and counts the usages alone.
func TestUsagesPopoverSetsTheDeclarationApart(t *testing.T) {
	t.Parallel()
	d := shopUsages(t, false)
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "Usages of Total · 3") || strings.Index(frame, "Declaration") > strings.Index(frame, "api/handler.go") {
		t.Fatalf("the popover:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter)) // the first usage is picked
	d.Settle()
	if s := d.State(); s.currentFile().path != "api/handler.go" || s.navigation != nil {
		t.Fatalf("Enter opened %s", s.currentFile().path)
	}
}

// Go to Definition on the declaration itself lists who uses it: there is
// nowhere else to go.
func TestGoToDefinitionOnTheDeclarationFindsUsages(t *testing.T) {
	t.Parallel()
	d := shopUsages(t, false)
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	s := d.State()
	if s.navigation != nil || s.currentFile().path != "cart/cart.go" {
		t.Fatal("not back in the code")
	}
	d.Send(cmdKey('b'))
	waitFor(t, d, "the usages", func(s *State) bool { return s.navigation != nil })
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Usages of Total · 3") {
		t.Fatalf("⌘B on the declaration:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(cmdKey('b')) // and on a use it goes to the declaration
	waitFor(t, d, "the declaration", func(s *State) bool { return s.currentFile().path == "cart/cart.go" })
	if s.navigation != nil {
		t.Fatal("a use listed the usages")
	}
}

// Open in Pane keeps the usages: the next and previous result keys step
// through them from the editor, they follow the edits made on the way, and
// closing them gives the pane back to searching.
func TestUsagesKeptInThePane(t *testing.T) {
	t.Parallel()
	d := shopUsages(t, false)
	s := d.State()
	clickText(t, d, "Open in Pane", 0, 1000, flatte.MouseLeft, 1)
	d.Settle()
	frame := frameText(d.Frame())
	for _, want := range []string{"3 usages of Total", "Declaration", "handler.go", "twice.go"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the pane omits %q:\n%s", want, frame)
		}
	}
	if s.navigation != nil || s.focused() != PaneSearch || strings.Contains(frame, "Files to include") {
		t.Fatalf("popover %v, focus %v:\n%s", s.navigation != nil, s.focused(), frame)
	}
	down := flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModAlt | flatte.ModSuper}
	up := flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModAlt | flatte.ModSuper}
	d.Send(key(flatte.KeyEnter)) // the usage picked in the popover
	d.Settle()
	at := func(want string, line int) {
		t.Helper()
		d.Settle()
		if s.currentFile().path != want || s.currentFile().doc.Cursor().Line != line || s.focused() != PaneEditor {
			t.Fatalf("at %s %v, focus %v; want %s line %d", s.currentFile().path, s.currentFile().doc.Cursor(), s.focused(), want, line)
		}
	}
	at("api/handler.go", 4)
	d.Send(down)
	at("cart/twice.go", 2)
	s.currentFile().doc.SetCursor(buffer.Pos{}, false)
	d.Send(key(flatte.KeyEnter)) // a line above it
	d.Send(down)
	at("cmd/shop/main.go", 4)
	d.Send(down)
	if s.notice != "That was the last result" {
		t.Fatalf("notice %q", s.notice)
	}
	d.Send(up)
	at("cart/twice.go", 3)
	clickID(t, d, idUsagesClose)
	d.Settle()
	if frame := frameText(d.Frame()); s.search.usages != nil || !strings.Contains(frame, "Files to include") {
		t.Fatalf("closing left:\n%s", frame)
	}
	s.focus.Select(int(PaneEditor))
	s.currentFile().doc.SetCursor(buffer.Pos{}, false)
	d.Send(down) // no results: a cursor below, as before
	if !s.currentFile().doc.Multi() {
		t.Fatal("⌥⌘↓ without results adds no cursor")
	}
}

// Hiding and showing the pane keeps the usages; its keys move through them.
func TestUsagesPaneKeys(t *testing.T) {
	t.Parallel()
	d := shopUsages(t, true)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	d.Settle()
	if s.search.usages == nil || s.focused() != PaneSearch {
		t.Fatalf("usages %v, focus %v", s.search.usages, s.focused())
	}
	for range 5 {
		d.Send(key(flatte.KeyUp))
	}
	typeText(d, "x")
	d.Settle()
	if s.search.field != "" || s.search.rows[s.search.sel].section != usageDeclared || s.search.query.Value != "" {
		t.Fatalf("field %q, row %+v", s.search.field, s.search.rows[s.search.sel])
	}
}

// Find Usages where no file's text shows: a page alone, in an app that has
// opened no file.
func TestFindUsagesWithoutAFile(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	d.Send(flatte.MenuEvent{ID: mSettings})
	d.Send(flatte.MenuEvent{ID: mFindUsages})
	d.Settle()
	if d.State().navigation != nil {
		t.Fatal("usages of nothing")
	}
}

// The popover of usages is up to half the window tall, its rows whole and
// their code in the editor's font and colors, cut around the name.
func TestUsagesPopupShowsHalfAWindowOfCode(t *testing.T) {
	t.Parallel()
	d := launch(t, languageFixture(t))
	f := openMain(t, d)
	s := d.State()
	r := navigationResult{}
	for i := range 40 {
		line := fmt.Sprintf("\t\treturn useStore(%d) // here", i)
		if i == 3 {
			line = "\tconst " + strings.Repeat("aVeryLongName, ", 20) + "store = useStore()"
		}
		r.targets = append(r.targets, navigationTarget{path: f.path, line: i, col: strings.Index(line, "useStore"), text: line, spans: lineSpans(f.path, line)})
	}
	r.total = len(r.targets)
	s.showUsages("useStore", buffer.Pos{Line: 1}, r)
	for _, window := range []bool{true, false} {
		for _, height := range []int{50, 30} {
			rects := listFrame(s, window, 180, height)
			list, panel := rects[idNavigationList], rects[idNavigationPanel]
			line := 1.0
			if window {
				line = windowMetrics.Line
			}
			half := float64(height) * line / 2
			row := 1.0
			if window {
				row = s.design().Size.Row
			}
			if panel.H > half+0.5 || panel.H <= half-row {
				t.Errorf("window %v, %d lines: the popover is %v tall, want the most rows of %v that fit in %v", window, height, panel.H, row, half)
			}
			shown := 0
			for i := range r.targets {
				row, ok := rects[navigationRowID(i)]
				if !ok {
					continue
				}
				shown++
				if row.Y < list.Y-0.01 || row.Y+row.H > list.Y+list.H+0.01 {
					t.Errorf("window %v: row %d is cut: %+v in %+v", window, i, row, list)
				}
			}
			if want := s.navigationRows() - 1; shown != want { // and the file's
				t.Errorf("window %v: %d usages shown, want %d", window, shown, want)
			}
			if more, _ := s.navigationMore(); more != "↓ "+strconv.Itoa(len(r.targets)-shown)+" more" || rects[idNavigationMore].H == 0 {
				t.Errorf("window %v, %d lines: %d usages shown and it says %q at %+v", window, height, shown, more, rects[idNavigationMore])
			}
		}
	}
	// ↓ to the last one and back up keeps the pick in view, with its file.
	for range 45 {
		d.Send(key(flatte.KeyDown))
	}
	if _, ok := listFrame(s, false, 180, 50)[navigationRowID(39)]; !ok || s.navigation.cursor != 39 {
		t.Fatalf("the last usage is out of view: cursor %d, top %d", s.navigation.cursor, s.navigation.top)
	}
	for range 45 {
		d.Send(key(flatte.KeyUp))
	}
	if s.navigation.top != 0 {
		t.Fatalf("back at the first, the file's row is out of view: top %d", s.navigation.top)
	}
	d.Resize(160, 40) // a press on how many more there are shows them
	d.Settle()
	clickID(t, d, idNavigationMore)
	if s.navigation == nil || s.navigation.top == 0 {
		t.Fatal("a press on the rest shows none of them")
	}

	pal := s.termPalette()
	kinds := codePaletteOf(&pal).kinds
	runs := codeRuns("return useStore(0)", 2, r.targets[0].spans, kinds, 7, 15)
	var text string
	colored, bold := map[string]bool{}, ""
	for _, run := range runs {
		text += run.Text
		if run.Style.Role != layout.TextCode {
			t.Errorf("%q is not in the code font", run.Text)
		}
		if run.Style.Fg != nil {
			colored[run.Text] = true
		}
		if run.Style.Bold {
			bold += run.Text
		}
	}
	if text != "return useStore(0)" || !colored["return"] || bold != "useStore" {
		t.Errorf("runs %+v", runs)
	}
}

// A line of a Vue file is read as its script's, or as its template's when
// it starts with a tag.
func TestLineSpansOfAVueFile(t *testing.T) {
	t.Parallel()
	for line, want := range map[string]syntax.Kind{
		"const store = useStore();": syntax.KindKeyword,
		"  <NCheckbox />":           syntax.KindTag,
	} {
		if !slices.ContainsFunc(lineSpans("a.vue", line), func(sp syntax.Span) bool { return sp.Kind == want }) {
			t.Errorf("%q: %+v has no kind %v", line, lineSpans("a.vue", line), want)
		}
	}
}
