package app

import (
	"slices"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/restore"
)

// rankedLabels is items ranked by word, by label.
func rankedLabels(items []completionItem, word string, accepted []string) []string {
	var out []string
	for _, h := range rankCompletion(items, word, accepted) {
		out = append(out, items[h.Index].label)
	}
	return out
}

func labelled(labels ...string) []completionItem {
	items := make([]completionItem, len(labels))
	for i, l := range labels {
		items[i] = completionItem{label: l}
	}
	return items
}

// The whole word beats a prefix with its case, which beats a prefix
// folded, which beats any other match; a fuzzy match with the letters'
// case beats one without; the source's order decides the rest.
func TestRankCompletionByMatch(t *testing.T) {
	t.Parallel()
	items := labelled("sprint", "printer", "Println", "Pr", "Process", "aPrb", "zzz")
	want := []string{"Pr", "Println", "Process", "printer", "aPrb", "sprint"}
	if got := rankedLabels(items, "Pr", nil); !slices.Equal(got, want) {
		t.Fatalf("ranked %v, want %v", got, want)
	}
	// A filter text other than the label is what is matched.
	items = []completionItem{{label: "x", filter: "zeta"}, {label: "zeta"}, {label: "y", filter: "ze"}}
	if got := rankedLabels(items, "ze", nil); !slices.Equal(got, []string{"y", "x", "zeta"}) {
		t.Fatalf("by filter text: %v", got)
	}
}

// Within a kind of match: what was chosen before (more often, and
// lately) first, then the source's preselected item, then what is nearer
// the caret.
func TestRankCompletionByUseThenPreselectThenLocality(t *testing.T) {
	t.Parallel()
	items := []completionItem{
		{label: "Println"},
		{label: "Printf", preselect: true},
		{label: "Print", local: localFile},
		{label: "PrintAll", local: localScope},
		{label: "Prinz"},
	}
	if got, want := rankedLabels(items, "Pri", nil), []string{"Printf", "PrintAll", "Print", "Println", "Prinz"}; !slices.Equal(got, want) {
		t.Fatalf("no history: %v, want %v", got, want)
	}
	accepted := []string{"Prinz", "Println", "Println"}
	if got, want := rankedLabels(items, "Pri", accepted), []string{"Println", "Prinz", "Printf", "PrintAll", "Print"}; !slices.Equal(got, want) {
		t.Fatalf("with history: %v, want %v", got, want)
	}
	// History never lifts a fuzzy match over a prefix.
	if got := rankedLabels(labelled("xPrint", "Pretty"), "Pr", []string{"xPrint"}); !slices.Equal(got, []string{"Pretty", "xPrint"}) {
		t.Fatalf("history over the match: %v", got)
	}
	// Nothing typed (after a dot): history, then preselection, then order.
	if got := rankedLabels(items, "", []string{"Print"}); !slices.Equal(got, []string{"Print", "Printf", "PrintAll", "Println", "Prinz"}) {
		t.Fatalf("empty word: %v", got)
	}
}

// Choosing a suggestion counts for its language, bounded, and the
// history is kept with the workspace.
func TestAcceptedSuggestionsAreRememberedPerLanguage(t *testing.T) {
	t.Parallel()
	d := suggesting(t, "Pr", nil)
	s := d.State()
	d.Send(ctrlSpace)
	d.Settle()
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got := s.accepted["go"]; !slices.Equal(got, []string{"Println"}) {
		t.Fatalf("accepted = %v", s.accepted)
	}
	for range acceptedLimit + 5 {
		s.rememberAccepted("go", "x")
	}
	if n := len(s.accepted["go"]); n != acceptedLimit {
		t.Fatalf("history grew to %d", n)
	}
	w := s.snapshot()
	if len(w.Accepted["go"]) != acceptedLimit || w.Accepted["go"][0] != "x" {
		t.Fatalf("snapshot accepted = %d", len(w.Accepted["go"]))
	}
	s.accepted = nil
	s.applyState(restore.Workspace{Accepted: map[string][]string{"python": {"print"}}}, false, flatte.Effects[State]{})
	if !slices.Equal(s.accepted["python"], []string{"print"}) || len(s.accepted["go"]) != 0 {
		t.Fatalf("restored accepted = %v", s.accepted)
	}
}

// A word typed while a ranking is out shows the rows already ranked
// until it lands; accepting meanwhile ranks by the word at once, so what
// is accepted is what the word chooses.
func TestCompletionAcceptRanksTheWordTyped(t *testing.T) {
	t.Parallel()
	d := suggesting(t, "Pr", nil)
	s := d.State()
	d.Send(ctrlSpace)
	d.Settle()
	c := &s.completion
	c.ranking = "Pri" // a ranking out for another word: none lands for this one
	typeText(d, "i")
	if c.ranked != "Pr" {
		t.Fatalf("ranked %q before the ranking landed", c.ranked)
	}
	s.rankCompletionNow(flatte.Effects[State]{})
	if c.ranked != "Pri" || suggested(s)[0] != "Println" {
		t.Fatalf("ranked %q: %v", c.ranked, suggested(s))
	}
}

// Templates stay under the source's own items, a fuzzy match of those
// included, unless the word typed is a template's key whole.
func TestRankCompletionTemplatesBelowTheSource(t *testing.T) {
	t.Parallel()
	items := []completionItem{
		{label: "fori", template: true},
		{label: "format"},
		{label: "xfxoxr"},
		{label: "for", template: true},
	}
	if got, want := rankedLabels(items, "fo", []string{"fori"}), []string{"format", "xfxoxr", "fori", "for"}; !slices.Equal(got, want) {
		t.Fatalf("by a prefix: %v, want %v", got, want)
	}
	if got, want := rankedLabels(items, "for", nil), []string{"for", "format", "xfxoxr", "fori"}; !slices.Equal(got, want) {
		t.Fatalf("by a key typed whole: %v, want %v", got, want)
	}
}
