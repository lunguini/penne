package app

import (
	"context"
	"fmt"
	"image/color"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/vcs"
)

func TestSemanticResultRejectsStaleInputs(t *testing.T) {
	const key, root, lang = "a.go", "/work", "go"
	dv := &diffView{semanticGen: 4, semanticLang: lang}
	s := &State{root: root, diffs: map[string]*diffView{key: dv}}
	result := semdiff.Result{OK: true, Why: "current"}

	if !applySemanticResult(s, dv, key, root, 4, lang, result, nil) || dv.semantic == nil || dv.semantic.Why != result.Why {
		t.Fatal("current result was not applied")
	}
	dv.semantic = nil
	dv.semanticGen++ // an edit replaced the ops while this result was running
	if applySemanticResult(s, dv, key, root, 4, lang, result, nil) || dv.semantic != nil {
		t.Fatal("result for old ops was applied")
	}
	dv.semanticGen = 4
	if applySemanticResult(s, dv, key, "/other", 4, lang, result, nil) || dv.semantic != nil {
		t.Fatal("result from another root was applied")
	}
	if applySemanticResult(s, &diffView{}, key, root, 4, lang, result, nil) {
		t.Fatal("result for a closed or replaced view was applied")
	}
	dv.semanticLang = "rust"
	if applySemanticResult(s, dv, key, root, 4, lang, result, nil) || dv.semantic != nil {
		t.Fatal("result for another language was applied")
	}
}

func TestSemanticRowsLabelChangesAndMarkMoves(t *testing.T) {
	ops := []diff.Op{
		{Kind: diff.Delete, A0: 1, A1: 2, B0: 1, B1: 1},
		{Kind: diff.Insert, A0: 2, A1: 2, B0: 1, B1: 2},
		{Kind: diff.Equal, A0: 2, A1: 3, B0: 2, B1: 3},
		{Kind: diff.Delete, A0: 3, A1: 4, B0: 3, B1: 3},
		{Kind: diff.Insert, A0: 4, A1: 4, B0: 3, B1: 4},
	}
	result := semdiff.Result{
		OK:    true,
		Pairs: map[int]int{1: 1, 3: 3},
		Changes: []semdiff.Change{
			{A0: 1, A1: 2, B0: 1, B1: 2, From: []int{0}},
			{A0: 3, A1: 4, B0: 3, B1: 4, Comments: true},
		},
		Moves:   []semdiff.Move{{A0: 1, A1: 2, B0: 5, B1: 6, Name: "helper"}},
		Renames: []semdiff.Rename{{From: "limit", To: "maxItems", Count: 6, Lines: []int{1, 3}}},
	}
	rows := diff.Rows(ops, -1, true, result.Pairs)
	got := semanticRows(rows, result, false, nil)
	if len(got) != 5 {
		t.Fatalf("got %d rows, want two notes and three diff rows: %+v", len(got), got)
	}
	if got[0].Kind != diff.Note || got[0].Text != "Moved to line 6 · Renamed limit → maxItems (6 places)" || !got[0].HasJump || !got[0].JumpB || got[0].JumpTo != 5 {
		t.Fatalf("move note = %+v", got[0])
	}
	if got[1].Kind != diff.Changed || got[1].Tone != diff.ToneMoved || got[1].A != 1 || got[1].B != 1 {
		t.Fatalf("moved row = %+v", got[1])
	}
	if got[3].Kind != diff.Note || got[3].Text != "Comments only" {
		t.Fatalf("comment note = %+v", got[3])
	}
	if got[4].Tone != diff.ToneQuiet {
		t.Fatalf("comment row tone = %v", got[4].Tone)
	}
}

func TestSemanticDestinationNoteNamesTheSourceAndEdit(t *testing.T) {
	result := semdiff.Result{
		OK:      true,
		Changes: []semdiff.Change{{A0: 20, A1: 21, B0: 30, B1: 31, To: []int{0}}},
		Moves:   []semdiff.Move{{A0: 11, A1: 12, B0: 29, B1: 30, Edited: true}},
	}
	rows := semanticRows([]diff.Row{{Kind: diff.Changed, A: 20, B: 30}}, result, false, nil)
	if len(rows) != 2 || rows[0].Text != "Moved from line 12 · edited" || !rows[0].HasJump || rows[0].JumpB || rows[0].JumpTo != 11 {
		t.Fatalf("destination note = %+v", rows)
	}
}

func TestSemanticRowsUseResultPairings(t *testing.T) {
	ops := []diff.Op{
		{Kind: diff.Delete, A0: 0, A1: 2, B0: 0, B1: 0},
		{Kind: diff.Insert, A0: 2, A1: 2, B0: 0, B1: 2},
	}
	plain := diff.Rows(ops, -1, true)
	if len(plain) != 2 || plain[0].A != 0 || plain[0].B != 0 || plain[1].A != 1 || plain[1].B != 1 {
		t.Fatalf("default pairing changed: %+v", plain)
	}
	rows := diff.Rows(ops, -1, true, map[int]int{0: 1})
	if len(rows) != 3 || rows[0].Kind != diff.Added || rows[0].B != 0 || rows[1].Kind != diff.Changed || rows[1].A != 0 || rows[1].B != 1 || rows[2].Kind != diff.Removed || rows[2].A != 1 {
		t.Fatalf("semantic pairing = %+v", rows)
	}
}

func TestSemanticRowsFoldFormattingChanges(t *testing.T) {
	ops := []diff.Op{
		{Kind: diff.Delete, A0: 0, A1: 3, B0: 0, B1: 0},
		{Kind: diff.Insert, A0: 3, A1: 3, B0: 0, B1: 3},
	}
	result := semdiff.Result{OK: true, Pairs: map[int]int{0: 0, 1: 1, 2: 2}, Changes: []semdiff.Change{{A0: 0, A1: 3, B0: 0, B1: 3, Formatting: true}}}
	rows := diff.Rows(ops, -1, true, result.Pairs)

	folded := semanticRows(rows, result, true, nil)
	if len(folded) != 1 || folded[0].Kind != diff.FormattingFold || folded[0].N != 3 || folded[0].Text != "⋯ 3 lines differ in formatting only" {
		t.Fatalf("folded formatting rows = %+v", folded)
	}

	opened := semanticRows(rows, result, true, map[int]bool{0: true})
	if len(opened) != 4 || opened[0].Kind != diff.Note || opened[0].Text != "Formatting only" {
		t.Fatalf("opened formatting rows = %+v", opened)
	}
	for _, row := range opened[1:] {
		if row.Tone != diff.ToneQuiet {
			t.Fatalf("opened row tone = %v, want quiet", row.Tone)
		}
	}
}

func TestSemanticRowsKeepEditedMovesVisible(t *testing.T) {
	rows := []diff.Row{
		{Kind: diff.Changed, A: 0, B: 0},
		{Kind: diff.Added, A: -1, B: 1},
	}
	result := semdiff.Result{
		OK: true,
		Changes: []semdiff.Change{
			{A0: 0, A1: 1, B0: 0, B1: 2, Formatting: true, To: []int{0}},
		},
		Moves: []semdiff.Move{{A0: 9, A1: 10, B0: 1, B1: 2, Edited: true}},
	}
	got := semanticRows(rows, result, true, nil)
	if rowIndex(got, diff.FormattingFold) >= 0 || rowIndex(got, diff.Added) < 0 || hasSemanticNote(got, "Formatting only") {
		t.Fatalf("edited move hidden or labelled as formatting: %+v", got)
	}
}

func TestSemanticLineMarksUseResultRanges(t *testing.T) {
	result := &semdiff.Result{OK: true, Marks: [2]map[int][][2]int{
		{1: {{2, 4}}},
		{1: {}},
	}}
	lines := []string{"", "return maxItems"}
	if got := semanticLineMarks(result, 0, lines, 1); len(got) != 1 || got[0] != [2]int{2, 4} {
		t.Fatalf("old marks = %v", got)
	}
	if got := semanticLineMarks(result, 1, lines, 1); got == nil || len(got) != 0 {
		t.Fatalf("formatting mark = %v, want an explicit empty mark", got)
	}
	result.Marks[1] = map[int][][2]int{}
	if got := semanticLineMarks(result, 1, lines, 1); len(got) != 1 || got[0] != [2]int{0, len(lines[1])} {
		t.Fatalf("missing mark = %v, want the whole line", got)
	}
}

func TestSemanticDiffTonesKeepTextReadable(t *testing.T) {
	palettes := theme.Default()
	for _, p := range []*theme.Palette{&palettes.Light, &palettes.Dark} {
		colors := diffColorsOf(p)
		backgrounds := []color.Color{colors.delQuiet, colors.addQuiet, colors.moved}
		foregrounds := []color.NRGBA{p.Text, p.Syntax.Keyword, p.Syntax.String, p.Syntax.Comment, p.Syntax.Number, p.Syntax.Type, p.Syntax.Func}
		for _, bg := range backgrounds {
			for _, fg := range foregrounds {
				if ratio := theme.Contrast(fg, bg.(color.NRGBA)); ratio < 4.5 {
					t.Fatalf("%v on semantic background %v has contrast %.2f", fg, bg, ratio)
				}
			}
		}
	}
}

func useSemanticResult(t *testing.T, result semdiff.Result) {
	t.Helper()
	previous := semCompare
	semCompare = func(context.Context, string, []string, []string, []diff.Op) semdiff.Result { return result }
	t.Cleanup(func() { semCompare = previous })
}

func semanticFixture() semdiff.Result {
	return semdiff.Result{
		OK:      true,
		Pairs:   map[int]int{1: 1},
		Marks:   [2]map[int][][2]int{{1: {{9, 14}}}, {1: {{9, 17}}}},
		Changes: []semdiff.Change{{A0: 1, A1: 2, B0: 1, B1: 2}},
		Renames: []semdiff.Rename{{From: "limit", To: "maxItems", Count: 6, Lines: []int{1}}},
		Symbols: []semdiff.Symbol{{Kind: "func", Name: "f", Old: "old", What: semdiff.Renamed, A0: 0, A1: 3, B0: 0, B1: 3}},
	}
}

func semanticWorkspace(t *testing.T, result semdiff.Result) (*flatest.Driver[State], *diffView) {
	t.Helper()
	useSemanticResult(t, result)
	root := gitWorkspace(t,
		map[string]string{"a.go": "func f() int {\n\treturn limit\n}\n"},
		map[string]string{"a.go": "func f() int {\n\treturn maxItems\n}\n"})
	d := openWorkspace(t, root, 200)
	return d, openForDiff(t, d, "a.go")
}

func TestBranchesReplaceDiffSymbolPicker(t *testing.T) {
	d, dv := semanticWorkspace(t, semanticFixture())
	s := d.State()
	s.openDiffSymbols(dv)
	s.branches.info = vcs.BranchState{Top: s.root}
	d.Send(flatte.MenuEvent{ID: mBranches})
	if dv.symbols.open || !s.branches.open {
		t.Fatal("Branches did not replace the symbol picker")
	}
	typeText(d, "x")
	if s.branches.query.Value != "x" || dv.symbols.query.Value != "" {
		t.Fatal("typing did not go to the visible branch field")
	}
	d.Send(key(flatte.KeyEscape))
	if dv.symbols.open || s.branches.open {
		t.Fatal("a picker remained after Escape")
	}
}

func TestSemanticModeShowsNotesSummaryAndReviewToggle(t *testing.T) {
	d, dv := semanticWorkspace(t, semanticFixture())
	s := d.State()
	if s.diffText || !s.semanticActive(dv) {
		t.Fatal("semantic mode is not the default")
	}
	rowVariant := 0
	if s.sideBySide() {
		rowVariant = 1
	}
	cached, key := dv.rows[rowVariant], dv.rowsKey[rowVariant]
	_ = View(s, flatte.RenderContext{Width: 200, Height: 24})
	if len(cached) == 0 || &dv.rows[rowVariant][0] != &cached[0] || dv.rowsKey[rowVariant] != key {
		t.Fatal("View recomputed or replaced cached diff rows")
	}
	frame := frameText(d.Frame())
	for _, want := range []string{"Text diff", "Renamed limit → maxItems (6 places)", "1 renamed", "1 symbol"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("frame lacks %q:\n%s", want, frame)
		}
	}
	d.Send(flatte.MenuEvent{ID: mSemanticDiff})
	if !s.diffText || s.semanticActive(dv) {
		t.Fatal("Review menu did not switch to text mode")
	}
	x, y := textAt(t, d, "Semantic")
	d.Send(click(x, y))
	if s.diffText {
		t.Fatal("diff bar did not switch back to semantic mode")
	}
}

func TestSemanticComparisonIsDebouncedAndSupersededByEdits(t *testing.T) {
	previous := semCompare
	calls := 0
	semCompare = func(_ context.Context, _ string, _ []string, work []string, _ []diff.Op) semdiff.Result {
		calls++
		return semdiff.Result{OK: true, Why: strings.Join(work, "\n")}
	}
	t.Cleanup(func() { semCompare = previous })
	root := gitWorkspace(t,
		map[string]string{"a.go": "func f() int {\n\treturn limit\n}\n"},
		map[string]string{"a.go": "func f() int {\n\treturn maxItems\n}\n"})
	d := openWorkspace(t, root, 200)
	selectPath(t, d, "a.go")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(cmdKey('\\')) // same file in two panes
	d.Settle()
	d.Send(showChangesKey)
	d.Settle()
	s := d.State()
	dv := s.shownDiff()
	if calls != 1 || dv == nil || dv.semantic == nil {
		t.Fatalf("initial comparison count=%d result=%+v", calls, dv)
	}
	d.Send(cmdKey('1')) // edit the buffer in the other pane
	typeText(d, "x")
	if dv.semantic != nil {
		t.Fatal("the old semantic result remained visible after an edit")
	}
	typeText(d, "y")
	if calls != 1 {
		t.Fatalf("comparison ran on the input loop: %d calls", calls)
	}
	d.Settle()
	if calls != 2 || dv.semantic == nil || !strings.Contains(dv.semantic.Why, "xy") {
		t.Fatalf("superseded comparisons: calls=%d result=%+v", calls, dv.semantic)
	}
	typeText(d, "z")
	d.Send(cmdChord('2'))
	d.Send(cmdKey('w')) // close the diff while the next comparison is debounced
	d.Settle()
	if _, open := s.diffs["a.go"]; open || calls != 2 {
		t.Fatalf("closed diff kept a result or ran stale work: open=%v calls=%d", open, calls)
	}
}

func TestSemanticFailureTooltipExplainsParseAndSizeLimits(t *testing.T) {
	for why, want := range map[string]string{"does not parse": "A text diff: the file does not parse", "too large": "A text diff: the file is too large", "language not supported": ""} {
		t.Run(why, func(t *testing.T) {
			result := semdiff.Result{Why: why}
			d, _ := semanticWorkspace(t, result)
			root := View(d.State(), flatte.RenderContext{Width: 200, Height: 24, Graphical: true}).Root
			tooltip := layoutTooltip(root, idDiffText)
			if tooltip != want { // no button without the language
				t.Fatalf("tooltip for %q = %q", why, tooltip)
			}
		})
	}
}

func layoutTooltip(n layout.Node, id string) string {
	switch n := n.(type) {
	case layout.Button:
		if n.ID == id {
			return n.Tooltip
		}
	case layout.Row:
		if n.ID == id {
			return n.Tooltip
		}
	case layout.Col:
		if n.ID == id {
			return n.Tooltip
		}
	case layout.Label:
		if n.ID == id {
			return n.Tooltip
		}
	}
	if children, ok := n.(interface{ GetChildren() []layout.Node }); ok {
		for _, child := range children.GetChildren() {
			if tooltip := layoutTooltip(child, id); tooltip != "" {
				return tooltip
			}
		}
	}
	return ""
}

func TestHideFormattingFoldsAndOpensChange(t *testing.T) {
	result := semdiff.Result{OK: true, Pairs: map[int]int{1: 1}, Changes: []semdiff.Change{{A0: 1, A1: 2, B0: 1, B1: 2, Formatting: true}}}
	d, dv := semanticWorkspace(t, result)
	s := d.State()
	if dv.hideFormatting || !strings.Contains(frameText(d.Frame()), "Hide formatting 1") {
		t.Fatal("formatting filter is not shown off by default")
	}
	rows := s.diffRows(dv)
	if len(diff.Changes(rows)) != 1 || !hasSemanticNote(rows, "Formatting only") {
		t.Fatalf("unfolded formatting rows = %+v", rows)
	}
	x, y := textAt(t, d, "Hide formatting 1")
	d.Send(click(x, y))
	rows = s.diffRows(dv)
	fold := rowIndex(rows, diff.FormattingFold)
	if fold < 0 || rows[fold].N != 1 {
		t.Fatalf("folded formatting rows = %+v", rows)
	}
	if !strings.Contains(frameText(d.Frame()), "⋯ 1 line differ in formatting only") {
		t.Fatalf("fold label missing:\n%s", frameText(d.Frame()))
	}
	r := s.editorBody
	y = r.Y + fold - int(dv.pos)
	d.Send(flatte.MouseEvent{X: r.X + 2, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Target: idEditorBody, TargetRect: r})
	rows = s.diffRows(dv)
	if !hasSemanticNote(rows, "Formatting only") || rowIndex(rows, diff.Changed) < 0 {
		t.Fatalf("opened formatting rows = %+v", rows)
	}
}

func TestChangeSteppingKeepsItsNoteVisible(t *testing.T) {
	d, dv := semanticWorkspace(t, semanticFixture())
	s := d.State()
	rows := s.diffRows(dv)
	stops := diff.Changes(rows)
	if len(stops) != 1 || rows[stops[0]-1].Kind != diff.Note {
		t.Fatalf("change rows %v: %+v", stops, rows)
	}
	s.stepChange(1)
	note := stops[0] - 1
	if int(dv.pos) > note || int(dv.pos)+s.editorRows <= note {
		t.Fatalf("change note at row %d is not visible from %v over %d rows", note, dv.pos, s.editorRows)
	}
}

func TestSemanticRowsAndCacheStayWithEachDiffView(t *testing.T) {
	ops := []diff.Op{{Kind: diff.Delete, A0: 0, A1: 1}, {Kind: diff.Insert, A0: 1, B0: 0, B1: 1}}
	first := &diffView{ops: ops, semantic: &semdiff.Result{OK: true, Changes: []semdiff.Change{{A0: 0, A1: 1, B0: 0, B1: 1, Formatting: true}}}}
	second := &diffView{ops: ops, semantic: &semdiff.Result{OK: true, Changes: []semdiff.Change{{A0: 0, A1: 1, B0: 0, B1: 1, Comments: true}}}}
	s := &State{editorBody: layout.Rect{W: 140}}
	a, b := s.diffRows(first), s.diffRows(second)
	if !hasSemanticNote(a, "Formatting only") || !hasSemanticNote(b, "Comments only") {
		t.Fatalf("rows were shared: first=%+v second=%+v", a, b)
	}
	if len(a) > 0 && &a[0] == &b[0] {
		t.Fatal("diff views share a cached row slice")
	}
}

func TestDiffRowsCacheBothWidthKindsForSplitViews(t *testing.T) {
	d, dv := semanticWorkspace(t, semanticFixture())
	s := d.State()
	side := s.diffRowsAt(dv, true)
	unified := s.diffRowsAt(dv, false)
	if len(side) != len(unified)-1 {
		t.Fatalf("side rows=%+v unified rows=%+v", side, unified)
	}
	narrow := *s
	narrow.editorBody.W = sideBySideMin - 1
	if got := narrow.viewDiffRows(dv); len(got) != len(unified) || &got[0] != &unified[0] {
		t.Fatalf("narrow pane got rows %+v, want unified cache %+v", got, unified)
	}
}

func TestInactiveDiffWheelUsesItsOwnView(t *testing.T) {
	ops := []diff.Op{{Kind: diff.Delete, A0: 0, A1: 20, B0: 0, B1: 0}, {Kind: diff.Insert, A0: 20, A1: 20, B0: 0, B1: 20}}
	first, second := &diffView{path: "a", ops: ops}, &diffView{path: "b", ops: ops}
	s := &State{
		file:       &openFile{path: diffTab("b")},
		diffs:      map[string]*diffView{"a": first, "b": second},
		panes:      []editorView{{path: diffTab("a")}, {path: diffTab("b")}},
		pane:       1,
		paneBodies: map[int]layout.Rect{0: {W: 80, H: 5}, 1: {W: 120, H: 5}},
	}
	m := flatte.MouseEvent{Target: paneID(0) + idEditorBody, Button: flatte.MouseWheelDown, Action: flatte.MousePress, Scroll: 2, HasPrecise: true}
	if !s.paneMouse(&m) || first.pos != 2 || second.pos != 0 || !first.rowsCached[0] {
		t.Fatalf("inactive diff scroll: first=%v second=%v cache=%v", first.pos, second.pos, first.rowsCached)
	}
}

func TestMoveNoteJumpsToOtherSide(t *testing.T) {
	var a, b []string
	for i := range 20 {
		a = append(a, fmt.Sprintf("line %d", i+1))
		b = append(b, fmt.Sprintf("line %d", i+1))
	}
	ops := []diff.Op{
		{Kind: diff.Equal, A0: 0, A1: 2, B0: 0, B1: 2},
		{Kind: diff.Delete, A0: 2, A1: 3, B0: 2, B1: 2},
		{Kind: diff.Equal, A0: 3, A1: 14, B0: 2, B1: 13},
		{Kind: diff.Insert, A0: 14, A1: 14, B0: 13, B1: 14},
		{Kind: diff.Equal, A0: 14, A1: 20, B0: 14, B1: 20},
	}
	dv := &diffView{ops: ops, base: vcsBase(a), work: b, semantic: &semdiff.Result{
		OK:      true,
		Changes: []semdiff.Change{{A0: 2, A1: 3, B0: 2, B1: 2, From: []int{0}}, {A0: 14, A1: 14, B0: 13, B1: 14, To: []int{0}}},
		Moves:   []semdiff.Move{{A0: 2, A1: 3, B0: 13, B1: 14}},
	}}
	dv.path = "a"
	s := &State{editorRows: 10, editorBody: layout.Rect{W: 140}, diffText: false, file: &openFile{path: diffTab("a")}, diffs: map[string]*diffView{"a": dv}}
	rows := s.diffRows(dv)
	note := -1
	for i, row := range rows {
		if row.Kind == diff.Note && row.HasJump && row.JumpB {
			note = i
			break
		}
	}
	if note < 0 {
		t.Fatalf("no move note: %+v", rows)
	}
	s.hoverDiffNote(flatte.MouseEvent{Target: idEditorBody, Y: note + 5, TargetRect: layout.Rect{Y: 5}})
	if !dv.noteHovered || dv.hoverNote != note {
		t.Fatal("move note did not get its hover cue")
	}
	target := -1
	for i, row := range rows {
		if row.B == 13 {
			target = i
			break
		}
	}
	if target < 0 {
		t.Fatalf("move destination missing: %+v", rows)
	}
	s.diffBodyClick(dv, float64(note))
	want := min(max(target-diffContext, 0), max(len(rows)-s.editorRows, 0))
	if dv.pos != float64(want) {
		t.Fatalf("jump scrolled to %v, want %d", dv.pos, want)
	}
}

func TestSymbolPickerFiltersJumpsAndStaysWithItsDiff(t *testing.T) {
	result := semanticFixture()
	result.Symbols = []semdiff.Symbol{
		{Kind: "func", Name: "State.move", What: semdiff.Modified, A0: 1, A1: 2, B0: 1, B1: 2},
		{Kind: "type", Name: "termPane", What: semdiff.Added, B0: 1, B1: 2},
		{Kind: "func", Name: "old", What: semdiff.Removed, A0: 9, A1: 10},
		{Kind: "func", Name: "renamed", Old: "before", What: semdiff.Renamed, A0: 11, A1: 12, B0: 13, B1: 14},
		{Kind: "func", Name: "moved", What: semdiff.Moved, A0: 14, A1: 15, B0: 16, B1: 17},
	}
	for i := range 15 {
		result.Symbols = append(result.Symbols, semdiff.Symbol{Kind: "func", Name: fmt.Sprintf("extra%d", i), What: semdiff.Modified, A0: 1, A1: 2, B0: 1, B1: 2})
	}
	d, dv := semanticWorkspace(t, result)
	s := d.State()
	x, y := textAt(t, d, "20 symbols")
	d.Send(click(x, y))
	frame := frameText(d.Frame())
	for _, want := range []string{"State.move", "L2", "+ type termPane"} {
		if !dv.symbols.open || !strings.Contains(frame, want) {
			t.Fatalf("symbol popover did not render rows and ranges:\n%s", frameText(d.Frame()))
		}
	}
	d.Send(char('t'))
	d.Send(char('e'))
	d.Send(char('r'))
	d.Send(char('m'))
	if len(dv.symbols.hits) != 1 || dv.symbols.items[dv.symbols.hits[0].Index].symbol.Name != "termPane" {
		t.Fatalf("filtered symbols = %+v", dv.symbols.hits)
	}
	d.Send(key(flatte.KeyEnter))
	if dv.symbols.open || int(dv.pos) > 5 {
		t.Fatalf("symbol selection left picker open or missed its line: open=%v pos=%v", dv.symbols.open, dv.pos)
	}
	s.openDiffSymbols(dv)
	for range 3 {
		x, y = textAt(t, d, "Filter symbols")
		d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	}
	if dv.symbols.top == 0 {
		t.Fatal("symbol wheel did not scroll")
	}
	frame = frameText(d.Frame())
	for _, want := range []string{"− func old", "→ renamed before → renamed", "↕ moved moved"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("symbol rows lack %q after scrolling:\n%s", want, frame)
		}
	}
	label := dv.symbols.items[dv.symbols.hits[dv.symbols.top].Index].label
	x, y = textAt(t, d, label)
	d.Send(click(x, y))
	if dv.symbols.open {
		t.Fatal("clicking a symbol did not choose it")
	}
	s.openDiffSymbols(dv)
	d.Send(key(flatte.KeyEscape))
	if dv.symbols.open {
		t.Fatal("Escape did not close the symbol picker")
	}
	other := &diffView{}
	s.openDiffSymbols(dv)
	if !dv.symbols.open || other.symbols.open {
		t.Fatal("symbol picker state leaked between diff views")
	}
	s.closeDiffSymbols(dv)
}

func vcsBase(lines []string) vcs.Base { return vcs.Base{Lines: lines} }

func rowIndex(rows []diff.Row, kind diff.RowKind) int {
	for i, row := range rows {
		if row.Kind == kind {
			return i
		}
	}
	return -1
}

func hasSemanticNote(rows []diff.Row, text string) bool {
	for _, row := range rows {
		if row.Kind == diff.Note && row.Text == text {
			return true
		}
	}
	return false
}

func TestDiffRowAtFindsTheFoldThatHoldsALine(t *testing.T) {
	rows := []diff.Row{
		{Kind: diff.Note, A: -1, B: -1},
		{Kind: diff.Same, A: 0, B: 0},
		{Kind: diff.Fold, A: 1, B: 1, N: 10},
		{Kind: diff.Added, A: -1, B: 11},
		{Kind: diff.Same, A: 11, B: 12},
	}
	for _, tc := range []struct {
		line  int
		sideB bool
		want  int
	}{{0, true, 1}, {5, true, 2}, {11, true, 3}, {12, true, 4}, {5, false, 2}, {11, false, 4}, {99, true, 4}} {
		if got := diffRowAt(rows, tc.line, tc.sideB); got != tc.want {
			t.Errorf("%+v: row %d", tc, got)
		}
	}
	if diffRowAt(nil, 3, true) != -1 {
		t.Error("a row in no rows")
	}
}

// Notes that arrive above leave the line at the top where it is.
func TestSemanticResultKeepsThePlace(t *testing.T) {
	a := strings.Split(strings.Repeat("x\n", 60), "\n")
	b := append([]string{"new"}, a...)
	ops := diff.Lines(a, b)
	dv := &diffView{path: "a", ops: ops, base: vcsBase(a), work: b, all: true, pos: 30.5}
	s := &State{editorRows: 10, editorBody: layout.Rect{W: 140}, file: &openFile{path: diffTab("a")}, diffs: map[string]*diffView{"a": dv}}
	before := s.diffRows(dv)[30]
	s.keepDiffPlace(dv, s.sideBySide(), func() {
		dv.semantic = &semdiff.Result{OK: true, Changes: []semdiff.Change{{B1: 1, Comments: true}}}
		dv.resultVersion++
	})
	after := s.diffRows(dv)
	if len(after) != 63 || dv.pos != 31.5 || after[31].A != before.A || after[31].B != before.B {
		t.Fatalf("%d rows, at %v", len(after), dv.pos)
	}
}
