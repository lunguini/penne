package syntax

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"text/tabwriter"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/lunguini/penne/internal/lang"
)

// complete are the languages that lack nothing a folder can say.
var complete = []string{"go", "javascript", "python", "tsx", "typescript"}

// facts are what a language's folder can say of it, in the report's order;
// own is said by it, or by the one it extends.
var facts = []struct {
	what string
	own  func(l *lang.Language) bool
}{
	{"comment", func(l *lang.Language) bool {
		_, _, block := l.BlockComment()
		return block || l.Comments.LineComment != ""
	}},
	{"strings", func(l *lang.Language) bool { return l.Strings.EndOnLine }},
	{"server", func(l *lang.Language) bool { return l.Server != nil || len(l.ServerChoices.Others) > 0 }},
	{"templates", func(l *lang.Language) bool { return len(l.Templates) > 0 }},
	{"postfix", func(l *lang.Language) bool { return len(l.PostfixTemplates) > 0 }},
	{"surround", func(l *lang.Language) bool { return len(l.SurroundTemplates) > 0 }},
	{"keywords", func(l *lang.Language) bool { return len(l.Keywords) > 0 }},
	{"tests", func(l *lang.Language) bool { return len(l.TestFiles) > 0 }},
	{"highlights", func(l *lang.Language) bool { return queried(l.ID, "highlights") }},
	{"folds", func(l *lang.Language) bool { return queried(l.ID, "folds") }},
}

func queried(id, kind string) bool {
	q, err := lang.Now().Query(id, kind, "")
	return err == nil && q != ""
}

// unreleased are the languages with a folder whose grammar a release leaves
// out for its licence (scripts/grammars.sh): there they work from their
// language.json alone.
var unreleased = []string{"nim"}

// TestLanguageFolders holds every language's folder to what a language has:
// a grammar, a name, queries that compile and whose captures have a colour.
// With -v it reports what each has and lacks.
func TestLanguageFolders(t *testing.T) {
	t.Parallel()
	var report strings.Builder
	w := tabwriter.NewWriter(&report, 0, 0, 2, ' ', 0)
	fmt.Fprint(w, "language\tfiles")
	for _, h := range facts {
		fmt.Fprint(w, "\t", h.what)
	}
	fmt.Fprintln(w)
	langs := lang.Now()
	for _, id := range langs.Names() {
		l := langs.For(id)
		if id != PlainText {
			grammar := Grammar(id)
			if grammar == nil {
				if !slices.Contains(unreleased, id) {
					t.Errorf("%s has no grammar", id)
				}
				continue
			}
			checkQueries(t, id, grammar)
		}
		fmt.Fprintf(w, "%s\t%d", id, len(l.Extensions)+len(l.Filenames)+len(l.FilenamePatterns))
		for _, h := range facts {
			mark := "-"
			if h.own(l) {
				mark = "yes"
			} else if slices.Contains(complete, id) {
				t.Errorf("%s lacks %s", id, h.what)
			}
			fmt.Fprint(w, "\t", mark)
		}
		fmt.Fprintln(w)
		for _, e := range l.Extensions {
			if got, ok := Language("x" + string(e)); !ok || got != id {
				t.Errorf("%s is said to be of %s, and opens as %q", e, id, got)
			}
		}
		for _, name := range l.Filenames {
			if got, ok := Language(name); !ok || got != id {
				t.Errorf("%s is said to be of %s, and opens as %q", name, id, got)
			}
		}
		for _, alias := range l.Aliases {
			if got, ok := ResolveLanguage(alias); !ok || got != id {
				t.Errorf("%s is said to be another name of %s, and is %q", alias, id, got)
			}
		}
	}
	_ = w.Flush()
	var bare []string
	for _, e := range grammars.AllLanguages() {
		if !langs.Has(e.Name) {
			bare = append(bare, e.Name)
		}
	}
	t.Logf("what each language has, its own or of the one it extends:\n%s\n%d more are only highlighted, by their grammar's query: %s", report.String(), len(bare), strings.Join(bare, " "))
}

func checkQueries(t *testing.T, id string, grammar *grammars.LangEntry) {
	t.Helper()
	for _, kind := range lang.QueryKinds {
		text, err := lang.Now().Query(id, kind, "") // Penne's alone: the grammars' are theirs
		if err != nil {
			t.Errorf("%s's %s: %v", id, kind, err)
		}
		if text == "" {
			continue
		}
		q, err := gotreesitter.NewQuery(text, grammar.Language())
		if err != nil {
			t.Errorf("%s's %s: %v", id, kind, err)
			continue
		}
		if kind != "highlights" {
			continue
		}
		for _, c := range q.CaptureNames() {
			if !strings.HasPrefix(c, "_") && KindOf(c) == KindNone {
				t.Errorf("%s's highlights capture @%s, which has no colour", id, c)
			}
		}
	}
}
