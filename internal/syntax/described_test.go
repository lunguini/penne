package syntax

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/grammars"
)

// answers are what is said of each language, by question: the languages with
// one answer share a line of the golden.
type answers map[string]map[string][]string

func (a answers) say(question, answer, lang string) {
	if a[question] == nil {
		a[question] = map[string][]string{}
	}
	a[question][answer] = append(a[question][answer], lang)
}

func (a answers) String() string {
	var b strings.Builder
	for _, q := range slices.Sorted(maps.Keys(a)) {
		fmt.Fprintf(&b, "# %s\n", q)
		for _, answer := range slices.Sorted(maps.Keys(a[q])) {
			fmt.Fprintf(&b, "%s\n\t%s\n", answer, strings.Join(a[q][answer], " "))
		}
	}
	return b.String()
}

func pairsSaid(ps []Pair) string {
	var out []string
	for _, p := range ps {
		one := p.Open + p.Close
		if len(p.NotIn) > 0 {
			one += "(" + strings.Join(p.NotIn, ",") + ")"
		}
		out = append(out, one)
	}
	return strings.Join(out, " ")
}

// TestWhatIsSaidOfLanguages holds every answer the package gives about a
// language, for all of them, to the golden.
func TestWhatIsSaidOfLanguages(t *testing.T) {
	t.Parallel()
	said := answers{}
	langs := []string{`""`, "plain", "unheard-of"}
	paths := strings.Fields(`.env .env.local .npmrc .babelrc .eslintrc .jsfmtrc .jshintrc .prettierrc .swcrc .yarnrc .gitignore .dockerignore
		.gitattributes Dockerfile Dockerfile.dev dockerfile.test Containerfile containerfile.x go.work go.mod go.sum Makefile GNUmakefile
		Rakefile Gemfile CMakeLists.txt .bashrc .zshrc .tmux.conf nginx.conf my.conf .editorconfig .gitconfig .gitmodules
		a.jsonc a.ndjson a.tmLanguage a.sublime-settings a.sublime-commands a.code-workspace a.code-snippets a.env a.plist a.svg a.xsl a.xslt
		a.rng a.qrc a.tld a.atom a.xul a.xbl a.xspf a.ipr a.iws a.txt a.log a.TXT a.YML a.JSONC a.mts a.cts a.d.ts a.jsx a.pyi a.pyw a.htm a.xhtml
		a.bash a.zsh a.rake a.gemspec a.kts a.h a.hpp a.m a.mm a.sass a.styl a.markdown a.mdown a.mkd a.mdx a.unknown noext LICENSE README
		a.phtml a.tf a.nomad a.service a.cfg a.csx a.lock Cargo.lock poetry.lock package.json tsconfig.json`)
	for _, e := range grammars.AllLanguages() {
		langs = append(langs, e.Name)
		for _, ext := range e.Extensions {
			paths = append(paths, "x"+ext)
		}
	}
	slices.Sort(langs[3:])
	slices.Sort(paths)
	for _, name := range langs {
		lang := strings.Trim(name, `"`)
		said.say("name shown", DisplayName(lang), name)
		line, ok := LineComment(lang)
		said.say("line comment", fmt.Sprint(line, " ", ok), name)
		from, to, ok := BlockComment(lang)
		said.say("block comment", fmt.Sprint(from, " ", to, " ", ok), name)
		p := PairsFor(lang)
		said.say("pairs closed", pairsSaid(p.Auto), name)
		said.say("pairs around a selection", pairsSaid(p.Surround), name)
		var opens []string
		for _, code := range []string{"x {", "x(", "x[", "x:", "case x:", "\tdefault:", "default x:", "in case x:", "x;", "x)", "x"} {
			if IndentFor(lang).Opens(code) {
				opens = append(opens, fmt.Sprintf("%q", code))
			}
		}
		said.say("deeper after", strings.Join(opens, " "), name)
		said.say("a block ends with its indentation", fmt.Sprint(Offside(lang)), name)
		dedents := ""
		for _, r := range "}])>:e" {
			if IndentFor(lang).Dedent(r) {
				dedents += string(r)
			}
		}
		said.say("back at", dedents, name)
		var lit []string
		for _, c := range []struct{ above, line string }{
			{"", "x = 1"}, {"", `x = "a`}, {"", `x = "a" + b`}, {"", "x // a"}, {"", "x # a"}, {"", "x -- a"}, {"", "x /* a"}, {"", "x `a`"},
			{"", "x `a` b"}, {"", "x / 2"}, {"", "# <a>"}, {"/* a", "x"}, {"a `b", "x"}, {`"""`, "x"}, {"'''", "x"}, {`R"(`, "x"}, {`a \`, "x"},
		} {
			kind, ok := LiteralOnLine(lang, []string{c.above}, c.line, len(c.line))
			switch {
			case !ok:
				kind = "?"
			case kind == "":
				kind = "code"
			}
			lit = append(lit, kind)
		}
		said.say("in a literal, by its line", strings.Join(lit, " "), name)
	}
	for _, path := range slices.Compact(paths) {
		lang, ok := Language(path)
		said.say("language of a file", fmt.Sprint(lang, " ", ok), path)
	}
	names := strings.Fields(`ts js jsx tsx babel ecmascript mjs postcss pcss yml md htm sh shell zsh py rb jsonc shellscript typescriptreact javascriptreact
		makefile csharp objective-c dockercompose golang c++ text plaintext Go PLAIN`)
	for _, name := range append(names, "plain text") {
		lang, ok := ResolveLanguage(name)
		said.say("language of a name", fmt.Sprint(lang, " ", ok), name)
		said.say("language of a tag's lang", namedLang(strings.ToLower(name)), name)
	}
	golden(t, "testdata/described.golden", said.String(), said.asked())
}

// asked are the words the questions were asked about.
func (a answers) asked() map[string]bool {
	out := map[string]bool{}
	for _, of := range a {
		for _, about := range of {
			for _, one := range about {
				for _, word := range strings.Fields(one) {
					out[word] = true
				}
			}
		}
	}
	return out
}

// askedOnly is the golden without what this build does not ask about: a
// release leaves some grammars out (scripts/grammars.sh), the languages and
// the file names they bring.
func askedOnly(golden string, asked map[string]bool) string {
	var b strings.Builder
	lines := strings.SplitAfter(golden, "\n")
	for i := 0; i < len(lines); i++ {
		if i+1 == len(lines) || !strings.HasPrefix(lines[i+1], "\t") {
			b.WriteString(lines[i])
			continue
		}
		about := slices.DeleteFunc(strings.Fields(lines[i+1]), func(word string) bool { return !asked[word] })
		if len(about) > 0 {
			b.WriteString(lines[i] + "\t" + strings.Join(about, " ") + "\n")
		}
		i++
	}
	return b.String()
}

// golden compares got with the file, as far as it is asked about, and says
// the lines that differ.
func golden(t *testing.T, file, got string, asked map[string]bool) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := askedOnly(string(b), asked)
	was, now := strings.Split(want, "\n"), strings.Split(got, "\n")
	for _, l := range was {
		if !slices.Contains(now, l) {
			t.Errorf("%s: no longer said: %s", file, l)
		}
	}
	for _, l := range now {
		if !slices.Contains(was, l) {
			t.Errorf("%s: said now: %s", file, l)
		}
	}
	if !t.Failed() && got != want {
		t.Errorf("%s: the order changed:\n%s", file, got)
	}
}
