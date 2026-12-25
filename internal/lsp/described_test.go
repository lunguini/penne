package lsp

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/lang"
)

// TestServersSaid holds every server a language has, its choices and what is
// asked of the table to the golden.
func TestServersSaid(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	langs := lang.Now()
	names := langs.Servers()
	for _, id := range langs.Names() {
		if !slices.Contains(names, id) {
			names = append(names, id)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		if id := LanguageID(name); id != name {
			b.WriteString(name + " is " + id + " to servers\n")
		}
		if also := langs.For(name).AlsoServers; len(also) > 0 {
			b.WriteString(name + " has " + strings.Join(also, " ") + " too\n")
		}
		if _, ok := ConfigFor(name); !ok && len(ServerOptions(name)) == 0 {
			continue
		}
		config, ok := ConfigFor(name)
		raw, err := json.Marshal([]any{ok, config, DefaultServerOption(name)})
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(name + " " + string(raw) + "\n")
		for _, o := range ServerOptions(name) {
			raw, err := json.Marshal(o)
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString("\t" + string(raw) + "\n")
		}
	}
	b.WriteString("choices: " + strings.Join(ServerChoiceLanguages(), " ") + "\n")
	for _, name := range ServerNames() {
		b.WriteString(name + ": " + strings.Join(ServedLanguages(name), " "))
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
