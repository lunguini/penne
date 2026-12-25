package app

import (
	"fmt"
	"go/token"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/codestyle"
	"github.com/lunguini/penne/internal/lang/langtest"
	"github.com/lunguini/penne/internal/syntax"
)

// TestLanguagesInTheApp holds what the app does by a file's language, for
// every language, to the golden: templates, Surround With, the words a line
// may end with, indentation, calls, Node, joined strings, and what Settings
// says of its servers.
func TestLanguagesInTheApp(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.applySettings(s.settings.cfg)
	said := map[string]map[string][]string{}
	say := func(question, answer, lang string) {
		if said[question] == nil {
			said[question] = map[string][]string{}
		}
		said[question][answer] = append(said[question][answer], lang)
	}
	templates := func(set []codeTemplate) string {
		var out []string
		for _, t := range set {
			out = append(out, fmt.Sprintf("%s: %q", t.key, t.body))
		}
		slices.Sort(out) // a list of suggestions is sorted by abbreviation
		return strings.Join(out, "\n")
	}
	words := append(slices.Clone(described("typescript").Keywords), described("python").Keywords...)
	for tok := token.BREAK; tok <= token.VAR; tok++ {
		words = append(words, tok.String())
	}
	slices.Sort(words)
	words = slices.Compact(words)
	langs := []string{"", "plain", "unheard-of"}
	for _, l := range syntax.Languages() {
		langs = append(langs, l.Name)
	}
	slices.Sort(langs[3:])
	for _, lang := range langs {
		name := lang
		if name == "" {
			name = `""`
		}
		say("live templates", templates(s.liveTemplatesFor(lang)), name)
		say("postfix templates", templates(templatesOf(described(lang).PostfixTemplates)), name)
		var around []string
		for _, w := range s.surroundTemplates(lang) {
			around = append(around, fmt.Sprintf("%s: %q %v", w.label, w.body, w.indentExpr))
		}
		say("surround with", strings.Join(around, "\n"), name)
		var bare []string
		for _, w := range words {
			if bareKeyword(lang, w) {
				bare = append(bare, w)
			}
		}
		say("words a line ends with", strings.Join(bare, " "), name)
		var units []string
		for _, spaces := range []bool{false, true} {
			s.settings.cfg.Editor.SpacesForTab = spaces
			for _, st := range []codestyle.Style{{}, {Indent: codestyle.Tabs}, {Indent: codestyle.Spaces, Size: 3}, {Size: 5}} {
				for _, own := range []string{"", "  ", "\t"} {
					units = append(units, fmt.Sprintf("%q", s.indentBy(lang, st, func() string { return own })))
				}
			}
		}
		s.settings.cfg.Editor.SpacesForTab = false
		say("a level", strings.Join(units, " "), name)
		say("a call is added", fmt.Sprint(addsCalls(lang)), name)
		say("means Node", fmt.Sprint(described(lang).Node), name)
		say("joins '", fmt.Sprint(described(lang).Strings.Single), name)
	}
	var b strings.Builder
	for _, q := range slices.Sorted(maps.Keys(said)) {
		fmt.Fprintf(&b, "# %s\n", q)
		for _, answer := range slices.Sorted(maps.Keys(said[q])) {
			fmt.Fprintf(&b, "%s\n\t= %s\n", answer, strings.Join(said[q][answer], " "))
		}
	}
	s.settings.allServers = true
	b.WriteString("# settings\n")
	for _, d := range slices.Concat(s.serverSettings(), s.formatterSettings(), s.formatSettings()) {
		fmt.Fprintf(&b, "%s | %s | %s | %s\n", d.key, d.name, d.about, d.also)
	}
	const file = "testdata/described.golden"
	want, err := os.ReadFile(file)
	asked := map[string]bool{`""`: true}
	for _, l := range langs {
		asked[l] = true
	}
	if err != nil || b.String() != langtest.AskedOnly(string(want), asked) {
		t.Errorf("%s (%v) is not what is said now:\n%s", file, err, b.String())
	}
}
