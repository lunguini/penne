package lang

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// The page for people names every key there is and none there is not, and
// its first example is right.
func TestTheGuideNamesEveryKey(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("../../docs/languages.md")
	if err != nil {
		t.Fatal(err)
	}
	_, table, _ := strings.Cut(string(b), "## Every key")
	table, rest, _ := strings.Cut(table, "\nVS Code's other keys")
	var named []string
	for _, row := range strings.Split(table, "\n") {
		if cells := strings.Split(row, "|"); len(cells) > 2 && strings.HasPrefix(cells[1], " `") {
			for _, k := range strings.Split(cells[1], ",") {
				named = append(named, strings.Trim(k, " `"))
			}
		}
	}
	known := slices.Collect(maps.Keys(fields()))
	for _, k := range named {
		if !slices.Contains(known, k) {
			t.Errorf("%s is no key", k)
		}
	}
	for _, k := range known {
		if !slices.Contains(named, k) && !slices.Contains([]string{"wordPattern", "onEnterRules", "autoCloseBefore", "colorizedBracketPairs", "folding"}, k) {
			t.Errorf("%s is not in the guide", k)
		}
	}
	if !strings.Contains(rest, "`wordPattern`") {
		t.Error("the keys accepted and not used are not named")
	}
	_, example, _ := strings.Cut(string(b), "```jsonc\n")
	example, _, _ = strings.Cut(example, "```")
	if keys, _, wrong := parse("brew", []byte(example)); len(wrong) > 0 || len(keys) != 4 {
		t.Errorf("the first example: %v %v", keys, wrong)
	}
}
