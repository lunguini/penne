package lang

import (
	"slices"
	"testing"
	"testing/fstest"
)

// What is wrong in a file is said with its line, and only what is wrong is
// left out.
func TestParseSaysWhatIsWrong(t *testing.T) {
	t.Parallel()
	keys, _, wrong := parse("x/language.json", []byte(`// A language.
{
	"name": "X",
	"comments": {"lineComents": "//"},
	"extnsions": [".x"],
	"extensions": ["x"],
	"brackets": [["{", "}"], ["("]],
	"autoClosingPairs": [{"open": "(", "close": ")", "notIn": ["strings"]}],
	"indentationRules": {
		"increaseIndentPattern": "(?=x)",
		"decreaseIndentPattern": "(?=x)" // VS Code's, which Penne does not use
	},
	"strings": {"single": "yes"},
	"indent": {"spaces": "2"},
	"keywords": "end",
	"server": {"command": "x", "args": ["a", 1], "for": ["hovers"]},
	"templates": {"1x": "a", "ok": "${1:a", "lines": ["a", "\t$0"]},
	"testFiles": ["[x"],
	"wordPattern": {"pattern": "(?!x)"},
	"onEnterRules": [{"beforeText": "x"}],
	"name": "Y",
	"grammar": null,
}
`))
	want := []string{
		`x/language.json:4: there is no key "lineComents". Did you mean "lineComment"?`,
		`x/language.json:5: there is no key "extnsions". Did you mean "extensions"?`,
		`x/language.json:6: an extension is written ".go"`,
		`x/language.json:7: a pair is ["(", ")"] or {"open": "(", "close": ")"}`,
		`x/language.json:8: notIn takes "string" and "comment"`,
		"x/language.json:10: Penne cannot read this pattern (invalid or unsupported Perl syntax: `(?=`)",
		`x/language.json:13: this is true or false`,
		`x/language.json:14: this is a whole number`,
		`x/language.json:15: this is a list, in [ and ]`,
		`x/language.json:16: this is a text, in ""`,
		`x/language.json:16: a server is asked for diagnostics, completion, hover, signatureHelp, codeActions, formatting, definition, references, rename, symbols, highlights, links, colors, semanticTokens, inlayHints`,
		`x/language.json:17: the abbreviation "1x" is not a word`,
		`x/language.json:17: a ${ is not closed`,
		`x/language.json:18: a pattern of names is written "*_test.go"`,
		`x/language.json:21: "name" is given twice`,
	}
	var got []string
	for _, p := range wrong {
		got = append(got, p.String())
	}
	for _, l := range want {
		if !slices.Contains(got, l) {
			t.Errorf("not said: %s", l)
		}
	}
	for _, l := range got {
		if !slices.Contains(want, l) {
			t.Errorf("said: %s", l)
		}
	}
	for _, key := range []string{"name", "wordPattern", "onEnterRules", "grammar"} {
		if keys[key] == nil {
			t.Errorf("%s is right and left out", key)
		}
	}
	if len(keys) != 4 {
		t.Errorf("kept: %v", keys)
	}
	for text, want := range map[string]string{
		"{\n\"name\": \"X\"\n\"a\": 1}": `f:3: invalid character '"' after object value (expecting ',' or '}')`,
		"[]":                            "f:1: a language is an object, in { and }",
	} {
		if _, _, wrong := parse("f", []byte(text)); len(wrong) != 1 || wrong[0].String() != want {
			t.Errorf("%q: %v", text, wrong)
		}
	}
}

// Every folder Penne comes with is read as strictly as the user's.
func TestShippedFoldersAreRight(t *testing.T) {
	t.Parallel()
	folders, wrong := Read(shipped())
	for _, p := range wrong {
		if p.File != plain { // which is not the user's to change
			t.Error(p)
		}
	}
	for _, id := range folders.IDs() {
		for _, kind := range QueryKinds {
			if _, err := Builtin().Query(id, kind, ""); err != nil {
				t.Errorf("%s: %v", id, err)
			}
		}
	}
}

// The user's folders go over Penne's, key by key, and a wrong one leaves the
// language as it was.
func TestUserFolders(t *testing.T) {
	t.Parallel()
	file := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	folders, wrong := Read(fstest.MapFS{
		"go/language.json": file(`{"templates": {"mine": "x$0"}, "extensions": [".gox", 1], "server": null,}`),
		"brew/language.json": file(`{
	"name": "Brew", "extensions": [".brew", ".Brew.txt"], "filenames": ["Brewfile"], "filenamePatterns": ["brew.*"],
	"comments": {"lineComment": "%"}, "autoClosingPairs": [["<", ">"]], "brackets": [["<", ">"]],
	"aliases": ["bru"], "testFiles": ["*_check.brew"],
	"server": {"command": "brewd"},
}`),
		"tsx/language.json":      file(`{"extends": "nowhere", "strings": {"single": false}}`),
		"_mine/language.json":    file(`{"server": {"command": "mined"}}`),
		"css/language.json":      file(`{"alsoServers": ["_mine"]}`),
		"xml/language.json":      file(`{"alsoServers": ["_mine", "_yours"]}`),
		"a/language.json":        file(`{"extends": "b"}`),
		"b/language.json":        file(`{"extends": "a"}`),
		"broken/language.json":   file(`{"name": }`),
		"json/language.json":     file(`{"extensions": [".conf"]}`),
		"Odd Name/language.json": file(`{}`),
		"go/locals.scm":          file(`(x) @x`),
		"go/notes.txt":           file(`mine`),
	})
	s, more := folders.With()
	var got []string
	for _, p := range append(wrong, more...) {
		got = append(got, p.String())
	}
	if want := []string{
		"Odd Name: a language's folder is named in small letters, digits, _ and -",
		"broken/language.json:1: invalid character '}' at start of value",
		`go/language.json:1: an extension is written ".go"`,
		"go/locals.scm: Penne reads language.json, highlights.scm and folds.scm here",
		"a/language.json:1: this language extends itself",
		`tsx/language.json:1: there is no language "nowhere" to extend`,
		`xml/language.json:1: there is no folder "_yours" with a server`,
	}; !slices.Equal(got, want) {
		t.Errorf("said %q\nwant %q", got, want)
	}
	if g := s.For("go"); g.Server != nil || g.Templates["mine"] != "x$0" || len(g.Templates) != 1 || g.Name != "Go" || g.PostfixTemplates["nn"] == "" || g.User {
		t.Errorf("go: %+v", g)
	}
	if Builtin().For("go").Server == nil || Builtin().For("typescript").Strings.Single != true {
		t.Error("the built-in languages changed")
	}
	if !slices.Equal(s.For("css").AlsoServers, []string{"_mine"}) || s.For("xml").AlsoServers != nil || !slices.Contains(s.Servers(), "_mine") || slices.Contains(s.Names(), "_mine") {
		t.Errorf("servers beside: %v, %v of %v", s.For("css").AlsoServers, s.For("xml").AlsoServers, s.Servers())
	}
	b := s.For("brew")
	if !b.User || b.Name != "Brew" || b.Comments.LineComment != "%" || !b.Indentation().Opens("x <") || b.Indentation().Opens("x {") || !b.Indentation().Dedent('>') {
		t.Errorf("brew: %+v", b)
	}
	if p := b.Pairs(); len(p.Auto) != 1 || len(p.Surround) != 1 || p.Surround[0].Open != "<" {
		t.Errorf("brew's pairs: %+v", p)
	}
	for path, want := range map[string]string{"a/x.brew": "brew", "x.BREW": "brew", "x.brew.txt": "brew", "brewfile": "brew", "b/Brewfile": "brew", "brew.lock": "brew", "x.conf": "json", "x.json": "", "x.go": ""} {
		if got := s.Claimed(path); got != want {
			t.Errorf("%s is claimed by %q, want %q", path, got, want)
		}
	}
	if s.Named("Bru") != "brew" || s.Named("brew") != "brew" || s.Named("_braces") != "" || !slices.Contains(s.Names(), "brew") || slices.Contains(s.Names(), "_braces") {
		t.Errorf("names: %v", s.Names())
	}
	if !slices.Equal(s.Tests(".brew"), []string{"*_check.brew"}) {
		t.Errorf("tests: %v", s.Tests(".brew"))
	}
	if s.For("tsx").Name != "TSX" || s.For("tsx").Strings.Single || s.Family("tsx") != "typescript" || s.Family("javascript") != "typescript" || s.Family("go") != "go" {
		t.Errorf("tsx: %+v", s.For("tsx"))
	}
}
