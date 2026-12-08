package app

import "testing"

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
