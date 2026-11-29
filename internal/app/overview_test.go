package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/semdiff"
)

func overviewFixture(extra int) semdiff.Result {
	result := semanticFixture()
	result.Symbols = []semdiff.Symbol{
		{Kind: "func", Name: "validateToken", What: semdiff.Added, B0: 1, B1: 2},
		{Kind: "func", Name: "authenticateUser", What: semdiff.Modified, A0: 1, A1: 2, B0: 1, B1: 2},
		{Kind: "type", Name: "legacyAuth", What: semdiff.Removed, A0: 2, A1: 3},
	}
	for i := range extra {
		result.Symbols = append(result.Symbols, semdiff.Symbol{Kind: "method", Name: fmt.Sprintf("extra%d", i), What: semdiff.Modified, A0: 2, A1: 3, B0: 2, B1: 3})
	}
	return result
}

func TestDiffOverviewListsChangedDeclarations(t *testing.T) {
	t.Parallel()
	d, _ := semanticWorkspace(t, overviewFixture(0))
	frame := frameText(d.Frame())
	for _, want := range []string{"+ func validateToken", "added", "Δ func authenticateUser", "modified", "− type legacyAuth", "deleted"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("overview lacks %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "symbols…") {
		t.Fatalf("a short overview offered the symbol picker:\n%s", frame)
	}
}

func TestDiffOverviewRowJumpsToItsDeclaration(t *testing.T) {
	t.Parallel()
	d, dv := semanticWorkspace(t, overviewFixture(0))
	s := d.State()
	dv.pos = 2
	x, y := textAt(t, d, "legacyAuth")
	d.Send(click(x, y))
	if dv.pos != 0 {
		t.Fatalf("clicking a declaration scrolled to %v, want 0", dv.pos)
	}
	if s.overviewClick("diff.overview:99") != true {
		t.Fatal("an overview row out of range was not handled")
	}
}

func TestDiffOverviewHidesInTextModeAndWithoutSymbols(t *testing.T) {
	t.Parallel()
	d, dv := semanticWorkspace(t, overviewFixture(0))
	s := d.State()
	s.toggleDiffText()
	if strings.Contains(frameText(d.Frame()), "validateToken") {
		t.Fatal("text mode kept the overview")
	}
	s.toggleDiffText()
	dv.semantic.Symbols = nil
	if s.diffOverview(dv, false, lightPalette()) != nil {
		t.Fatal("an overview with nothing to list")
	}
}

func TestLongDiffOverviewOpensThePicker(t *testing.T) {
	t.Parallel()
	d, dv := semanticWorkspace(t, overviewFixture(10))
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "All 13 symbols…") || strings.Contains(frame, "extra9") {
		t.Fatalf("long overview not capped:\n%s", frame)
	}
	x, y := textAt(t, d, "All 13 symbols…")
	d.Send(click(x, y))
	if !dv.symbols.open {
		t.Fatal("the overview's last row did not open the symbol picker")
	}
}

func TestSymbolTallyCountsInOrder(t *testing.T) {
	t.Parallel()
	syms := overviewFixture(2).Symbols
	var b strings.Builder
	for _, r := range symbolTally(syms, diffColors{}) {
		b.WriteString(r.Text)
	}
	if got := b.String(); got != "1 added · 3 modified · 1 deleted" {
		t.Fatalf("tally = %q", got)
	}
}
