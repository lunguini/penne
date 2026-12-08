package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte/flatui/layout"
)

func TestCalculate(t *testing.T) {
	t.Parallel()
	for expr, want := range map[string]string{
		"1+2":          "3",
		"2 + 3 * 4":    "14",
		"(2+3)*4":      "20",
		"10/4":         "2.5",
		"0.1+0.2":      "0.3",
		"2^10":         "1024",
		"2^3^2":        "512",
		"-3+5":         "2",
		"-(2*3)":       "-6",
		"7 % 3":        "1",
		"1,000 * 3":    "3000",
		"= 6 × 7":      "42",
		"9 ÷ 3":        "3",
		"1.5e3 + 1":    "",
		"42":           "",
		"-42":          "",
		"main.go":      "",
		"1/0":          "",
		"(1+2":         "",
		"1+":           "",
		"":             "",
		"tabs":         "",
		"2*(3+4) - 1 ": "13",
	} {
		got, ok := calculate(expr)
		if ok != (want != "") || got != want {
			t.Errorf("calculate(%q) = %q, %v; want %q", expr, got, ok, want)
		}
	}
}

// The calculator's row wears "=" in the icon's column in a window, the
// result its title; a terminal, with no icon column, leads with it.
func TestCalculatorRowWearsEquals(t *testing.T) {
	t.Parallel()
	entry := quickEntry{kind: quickEntryCalc, label: "42", labelRunes: 2, detail: "6 × 7", glyph: "="}
	window := quickEntryRow(0, entry, true, true)
	if window.Glyph != "=" || runsText(window.Runs) != "42  6 × 7" {
		t.Fatalf("window: glyph %q, title %q", window.Glyph, runsText(window.Runs))
	}
	term := quickEntryRow(0, entry, true, false)
	if term.Glyph != "" || runsText(term.Runs) != "= 42  6 × 7" || term.Runs[len(term.Runs)-1].Style != subtle {
		t.Fatalf("terminal: glyph %q, title %q", term.Glyph, runsText(term.Runs))
	}
}

func runsText(runs []layout.Run) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.Text)
	}
	return b.String()
}
