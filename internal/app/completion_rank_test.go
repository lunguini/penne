package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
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
// lately) first, then, of prefixes with their case, what is nearer the
// caret, then the source's preselected item.
func TestRankCompletionByUseThenPreselectThenLocality(t *testing.T) {
	t.Parallel()
	items := []completionItem{
		{label: "Println"},
		{label: "Printf", preselect: true},
		{label: "Print", local: localFile},
		{label: "PrintAll", local: localScope},
		{label: "Prinz"},
	}
	if got, want := rankedLabels(items, "Pri", nil), []string{"PrintAll", "Print", "Printf", "Println", "Prinz"}; !slices.Equal(got, want) {
		t.Fatalf("no history: %v, want %v", got, want)
	}
	accepted := []string{"Prinz", "Println", "Println"}
	if got, want := rankedLabels(items, "Pri", accepted), []string{"Println", "Prinz", "PrintAll", "Print", "Printf"}; !slices.Equal(got, want) {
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

// Of the names that start as the word typed, case and all, one used near the
// caret goes before one that is not, also before the server's own pick; the
// word being typed is no use of itself.
func TestRankCompletionByUseNearby(t *testing.T) {
	t.Parallel()
	items := labelled("ensureViewsForFile", "ensureVisible", "ensurevast")
	items[0].preselect = true
	text := buffer.FromString("func a() {\n\ts.ensureVisible()\n}\n\nfunc b() {\n\ts.ensureV\n}" + strings.Repeat("\n", nearLines) + "ensureViewsForFile()")
	markNear(items, text, buffer.Pos{Line: 5, Col: 10})
	if got := rankedLabels(items, "ensureV", nil); !slices.Equal(got, []string{"ensureVisible", "ensureViewsForFile", "ensurevast"}) {
		t.Errorf("ranked %v", got)
	}
}

// Enter after a keyword starts a line, whatever is suggested; Tab, or Enter
// on a row picked, takes a suggestion.
func TestEnterAfterAKeyword(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, text, typed string
		picks             bool
		want              string
	}{
		{"main.go", "package main\n\nfunc format() {\n\t\n}\n", "for", false, "\tfor\n"},
		{"main.go", "package main\n\nfunc format() {\n\t\n}\n", "for", true, "\tfor"},
		{"main.go", "package main\n\nfunc format() {\n\t\n}\n", "form", false, "\tformat\n"},
		{"a.ts", "const returned = 1\n\nfunction f() {\n  \n}\n", "return", false, "  return\n"},
	} {
		d := templating(t, c.name, c.text, 3)
		s := d.State()
		typeText(d, c.typed)
		d.Settle()
		if !s.completion.open || len(s.completion.hits) == 0 {
			t.Errorf("%s: nothing is suggested", c.typed)
		}
		if c.picks {
			d.Send(key(flatte.KeyDown))
		}
		d.Send(key(flatte.KeyEnter))
		d.Settle()
		got := fileText(s)
		if c.picks {
			if strings.Contains(got, c.want+"\n") {
				t.Errorf("%s, Down and Enter took nothing:\n%s", c.typed, got)
			}
		} else if !strings.Contains(got, c.want) {
			t.Errorf("%s and Enter:\n%s", c.typed, got)
		}
	}
}

// A library's own names, which start with an underscore, go below the
// others: with nothing typed yet, and where letters match inside them. Typed
// with the underscore, or chosen before, they are what is wanted.
func TestRankCompletionPutsPrivateNamesLast(t *testing.T) {
	t.Parallel()
	items := labelled("_customProperties", "_p", "$patch", "count", "customer")
	for _, c := range []struct {
		word     string
		accepted []string
		want     []string
	}{
		{"", nil, []string{"$patch", "count", "customer", "_customProperties", "_p"}},
		{"cu", nil, []string{"customer", "count", "_customProperties"}},
		{"_", nil, []string{"_customProperties", "_p"}},
		{"", []string{"_p"}, []string{"_p", "$patch", "count", "customer", "_customProperties"}},
	} {
		if got := rankedLabels(items, c.word, c.accepted); !slices.Equal(got, c.want) {
			t.Errorf("%q after %v: %v, want %v", c.word, c.accepted, got, c.want)
		}
	}
}
