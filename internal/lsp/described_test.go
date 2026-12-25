package lsp

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/grammars"
)

// TestServersSaid holds every server a language has, its choices and what is
// asked of the table to the golden.
func TestServersSaid(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for _, e := range grammars.AllLanguages() {
		if id := LanguageID(e.Name); id != e.Name {
			b.WriteString(e.Name + " is " + id + " to servers\n")
		}
		if _, ok := ConfigFor(e.Name); !ok && len(ServerOptions(e.Name)) == 0 {
			continue
		}
		config, ok := ConfigFor(e.Name)
		raw, err := json.Marshal([]any{ok, config, DefaultServerOption(e.Name)})
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(e.Name + " " + string(raw) + "\n")
		for _, o := range ServerOptions(e.Name) {
			raw, err := json.Marshal(o)
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString("\t" + string(raw) + "\n")
		}
	}
	b.WriteString("choices: " + strings.Join(ServerChoiceLanguages(), " ") + "\n")
	for _, name := range ServerNames() {
		b.WriteString(name + ": " + strings.Join(ServerLanguages(name), " "))
		if ServerRequiresNode(name) {
			b.WriteString(" (Node)")
		}
		b.WriteString("\n")
	}
	said := regexp.MustCompile(`,"About":"[^"]*"`).ReplaceAllString(b.String(), "") // the app's golden has it, where Settings shows it
	const file = "testdata/servers.golden"
	want, err := os.ReadFile(file)
	if err != nil || said != string(want) {
		t.Errorf("%s (%v) is not what is said now:\n%s", file, err, said)
	}
}
