package app

import (
	"reflect"
	"testing"

	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
)

func TestDiagnosticsSetUsesByteColumnsAndMovesWithEdits(t *testing.T) {
	t.Parallel()
	text := buffer.New([]string{"a := \"😀\" + b", "", "c", "d"})
	var d diagnostics
	d.set([]lsp.Diagnostic{
		{Range: lsp.Range{Start: lsp.Position{Line: 3}, End: lsp.Position{Line: 3, Character: 1}}, Severity: lsp.SeverityWarning, Message: "d"},
		// After the emoji (two UTF-16 units, four bytes): "b" is at UTF-16 12.
		{Range: lsp.Range{Start: lsp.Position{Character: 12}, End: lsp.Position{Character: 13}}, Severity: lsp.SeverityError, Message: "b"},
		{Range: lsp.Range{Start: lsp.Position{Line: 2}, End: lsp.Position{Line: 3}}, Severity: lsp.SeverityHint, Message: "c"},
		{Range: lsp.Range{Start: lsp.Position{Line: 9}}, Message: "past the text"},
	}, text, 4)
	if d.version != 4 || len(d.items) != 3 {
		t.Fatalf("set = %+v", d)
	}
	if got := d.items[0]; got.line != 0 || got.from != len("a := \"😀\" + ") || got.to != len("a := \"😀\" + b") {
		t.Fatalf("the emoji line's problem = %+v", got)
	}
	if got := d.items[1]; got.line != 2 || got.from != 0 || got.to != 1 {
		t.Fatalf("a multi-line problem = %+v, want its first line to the end", got)
	}
	if sev, ok := d.mark(0); !ok || sev != lsp.SeverityError {
		t.Fatalf("mark(0) = %v, %v", sev, ok)
	}
	if got, ok := d.covering(0, 0); ok {
		t.Fatalf("covering(0, 0) = %+v: nothing is there", got)
	}
	if got, ok := d.at(0, 0); !ok || got.message != "b" {
		t.Fatalf("at(0, 0) = %+v, %v: the caret's line names its first problem", got, ok)
	}
	if got := problemsCount(d.items); got != "1 error, 1 warning, 1 hint" {
		t.Fatalf("problemsCount = %q", got)
	}

	// Line 1 became three lines: what follows moves down two.
	d.edit(editor.Hunks{{A0: 1, A1: 2, B0: 1, B1: 4}})
	if d.items[1].line != 4 || d.items[2].line != 5 {
		t.Fatalf("after inserting lines: %+v", d.items)
	}
	// Lines 0..4 joined into one: the problem on line 4 goes, line 0's stays.
	d.edit(editor.Hunks{{A0: 0, A1: 5, B0: 0, B1: 1}})
	if len(d.items) != 2 || d.items[0].line != 0 || d.items[1].line != 1 {
		t.Fatalf("after joining lines: %+v", d.items)
	}
}

func TestSemanticTokensCoverageFollowsEdits(t *testing.T) {
	t.Parallel()
	text := buffer.New([]string{"a b", "c d", "e f", "g h", "i j"})
	var tok semanticTokens
	tokens := []lsp.Token{
		{Range: lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 1, Character: 1}}, Kind: syntax.KindParameter},
		{Range: lsp.Range{Start: lsp.Position{Line: 3, Character: 2}, End: lsp.Position{Line: 3, Character: 3}}, Kind: syntax.KindConstant},
	}
	tok.merge(tokens, text, 0, 4, 1)
	if r, ok := tok.uncovered(0, 5); !ok || r != [2]int{4, 5} {
		t.Fatalf("uncovered = %v, %v", r, ok)
	}
	tok.merge(nil, text, 4, 5, 1)
	if _, ok := tok.uncovered(0, 5); ok {
		t.Fatal("all of it is answered")
	}
	// Line 2 became two lines: it is wanted again, line 3's token moves.
	tok.edit(editor.Hunks{{A0: 2, A1: 3, B0: 2, B1: 4}})
	if r, ok := tok.uncovered(0, 6); !ok || r != [2]int{2, 4} {
		t.Fatalf("after the edit uncovered = %v, %v", r, ok)
	}
	if len(tok.line(4)) != 1 || len(tok.line(3)) != 0 || len(tok.line(1)) != 1 {
		t.Fatalf("lines after the edit: %+v", tok.lines)
	}
	// A newer version's answer replaces everything from before.
	tok.merge(nil, text, 0, 2, 2)
	if len(tok.lines) != 0 || !reflect.DeepEqual(tok.covered, [][2]int{{0, 2}}) {
		t.Fatalf("after a newer answer: %+v", tok)
	}
}

func TestSemanticTokensYieldToMoreSpecificGrammarKinds(t *testing.T) {
	t.Parallel()
	// g.times: the grammar calls g a parameter and times a property; the
	// server calls both variables, and msg (plain to the grammar) a
	// variable, and greeting a constant.
	base := []syntax.Span{{Start: 0, End: 1, Kind: syntax.KindParameter}, {Start: 2, End: 7, Kind: syntax.KindProperty}, {Start: 8, End: 16, Kind: syntax.KindVariable}}
	tok := semanticTokens{lines: map[int][]syntax.Span{0: {
		{Start: 0, End: 1, Kind: syntax.KindVariable},
		{Start: 2, End: 7, Kind: syntax.KindVariable},
		{Start: 8, End: 16, Kind: syntax.KindConstant},
		{Start: 17, End: 20, Kind: syntax.KindVariable},
	}}}
	want := []syntax.Span{
		{Start: 0, End: 1, Kind: syntax.KindParameter},
		{Start: 2, End: 7, Kind: syntax.KindProperty},
		{Start: 8, End: 16, Kind: syntax.KindConstant},
		{Start: 17, End: 20, Kind: syntax.KindVariable},
	}
	if got := tok.over(base, 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("over = %+v, want %+v", got, want)
	}
	if got := tok.over(base, 1); !reflect.DeepEqual(got, base) {
		t.Fatalf("a line without tokens = %+v", got)
	}
}

// One table colours a severity: the underline, the gutter mark and the
// status bar's message agree, Information included.
func TestSeverityColorsAgree(t *testing.T) {
	t.Parallel()
	p := darkPalette()
	under := underlinesOf(p)
	for _, sev := range []lsp.Severity{lsp.SeverityError, lsp.SeverityWarning, lsp.SeverityInformation, lsp.SeverityHint} {
		status := layout.TextColorOf(p, layout.TextStyle{Color: severityColor(sev)})
		if under[sev] != status {
			t.Errorf("severity %d: underline %v, status bar %v", sev, under[sev], status)
		}
		if mark := diagnosticStyle(p, sev).GetForeground(); mark != status {
			t.Errorf("severity %d: gutter %v, status bar %v", sev, mark, status)
		}
	}
	if got := problemsCount([]diagnostic{{severity: lsp.SeverityInformation}, {severity: lsp.SeverityInformation}, {severity: lsp.SeverityError}}); got != "1 error, 2 notes" {
		t.Errorf("problemsCount = %q", got)
	}
}
