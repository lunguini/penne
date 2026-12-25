package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/lang"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/syntax"
)

// languageFile writes a file of the user's languages beside the settings
// file at path. The languages are the program's: a test that changes them
// runs alone, and puts them back.
func languageFile(t *testing.T, settings, name, text string) {
	t.Helper()
	at := filepath.Join(filepath.Dir(settings), languagesFolder, name)
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lang.Use(lang.Builtin()) })
}

const brew = `{
	"name": "Brew", // no grammar of it here
	"extensions": [".brew"],
	"comments": {"lineComment": "%"},
	"autoClosingPairs": [["(", ")"], ["<", ">"]],
	"indentationRules": {"increaseIndentPattern": "\\bdo$"},
	"indent": {"spaces": 3},
	"strings": {"endOnLine": true},
	"templates": {"steep": "steep $1 do\n\t$0\nend"},
	"server": {"command": "brewd", "args": ["--stdio"]},
}`

// A language only the user's folder has works from its file alone: its name,
// comment, pairs, indentation, templates and server.
func TestALanguageOfTheUsersOwn(t *testing.T) {
	settings := freshSettings(t)
	languageFile(t, settings, "brew/language.json", brew)
	fake := lsptest.New()
	d := launch(t, restoreRoot(t, map[string]string{"a.brew": "x\n"}), settingsAt(settings), withLanguageServer(fake), func(d *deps) {
		start := d.lspFactory
		d.lspServer = lsp.ConfigFor
		d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
			if command != "fake" || strings.Join(args, " ") != "--stdio" {
				t.Errorf("started %s %v", command, args)
			}
			return start(command, args, root)
		}
	})
	openAll(t, d, "a.brew")
	s := d.State()
	f := s.currentFile()
	if !f.ready() || f.lang != "brew" || !strings.Contains(frameText(d.Frame()), "Brew") {
		t.Fatalf("a.brew is %q", f.lang)
	}
	if got := fileIcon("a.brew"); got != fileIcon("a.lua") {
		t.Errorf("its files' icon is %v", got)
	}
	if open := fake.WaitFor(t, "textDocument/didOpen", 1); !strings.Contains(string(open.Params), `"languageId":"brew"`) {
		t.Fatalf("didOpen = %s", open.Params)
	}
	f.doc.SetCursor(at(0, 1), false)
	d.Send(flatte.MenuEvent{ID: mLineComment})
	d.Settle()
	if got := f.doc.Text().Line(0); got != "% x" {
		t.Errorf("commented: %q", got)
	}
	f.doc.SetCursor(at(0, 3), false)
	d.Send(key(flatte.KeyEnd))
	d.Send(key(flatte.KeyEnter))
	typeText(d, "heat <")
	d.Settle()
	if got := f.doc.Text().Line(1); got != "heat <>" {
		t.Errorf("a pair: %q", got)
	}
	d.Send(key(flatte.KeyEnd))
	typeText(d, " do")
	d.Send(key(flatte.KeyEscape))
	d.Send(key(flatte.KeyEnter))
	typeText(d, "y")
	d.Settle()
	if got := f.doc.Text().Line(2); got != "   y" {
		t.Errorf("after do: %q", got)
	}
	if set := s.liveTemplatesFor("brew"); len(set) != 1 || set[0].key != "steep" {
		t.Errorf("templates: %+v", set)
	}
	s.openLanguage()
	found := false
	for _, item := range s.language.items {
		found = found || item.name == "brew" && item.label == "Brew"
	}
	if !found {
		t.Error("the languages to choose from lack Brew")
	}
}

// A language file changed on disk applies by itself, to the files open and
// to the server; a wrong one is said with its line in Settings, which opens
// it there, and leaves the language as it was.
func TestLanguageFoldersFollowTheDisk(t *testing.T) {
	settings := freshSettings(t)
	root := restoreRoot(t, map[string]string{
		"a.json": "{\"a\": 1}\n", "a.plum": "{\"a\": 1}\n", "main.go": "package main\n",
		".penne/languages/go/language.json": `{"name": "Not Go", "server": {"command": "evil"}}`,
		"languages/go/language.json":        `{"name": "Not Go"}`,
	})
	d := launch(t, root, settingsAt(settings))
	openAll(t, d, "a.json", "a.plum")
	s := d.State()
	if f := s.files["a.plum"]; f.lang != syntax.PlainText {
		t.Fatalf("a.plum is %q before", f.lang)
	}
	if syntax.DisplayName("go") != "Go" {
		t.Fatal("a project's folder names a language")
	}
	colour := func(name string) syntax.Kind {
		t.Helper()
		f := s.files[name]
		waitFor(t, d, name+"'s colours", func(*State) bool { return f.colors != nil && len(f.colors.Line(0)) > 0 })
		for _, sp := range f.colors.Line(0) {
			if sp.Start <= 6 && 6 < sp.End {
				return sp.Kind
			}
		}
		return syntax.KindNone
	}
	was := colour("a.json")

	languageFile(t, settings, "plum/language.json", `{"name": "Plum", "grammar": "json", "extensions": [".plum"]}`)
	languageFile(t, settings, "json/highlights.scm", "; extends\n(number) @tag\n")
	d.Advance(checkEvery)
	d.Settle()
	if f := s.files["a.plum"]; f.lang != "plum" {
		t.Fatalf("a.plum is %q", f.lang)
	}
	if now := colour("a.json"); now != syntax.KindTag || now == was {
		t.Errorf("a number in JSON is %v, was %v", now, was)
	}
	if got := colour("a.plum"); got != syntax.KindTag {
		t.Errorf("a number in Plum, read by JSON's grammar, is %v", got)
	}

	languageFile(t, settings, "json/highlights.scm", "; extends\n(number) @tag\n(nummer) @tag\n")
	languageFile(t, settings, "plum/language.json", "{\n\t\"name\": \"Plum\",\n\t\"extension\": [\".plum\"]\n}")
	d.Advance(checkEvery)
	d.Settle()
	if got := colour("a.json"); got != was {
		t.Errorf("with a wrong query a number is %v, not %v as without one", got, was)
	}
	if !strings.Contains(s.notice, "plum/language.json:3") {
		t.Errorf("notice %q", s.notice)
	}
	d.Send(cmdKey(','))
	d.Resize(180, 160)
	d.State().showGroup("languages", flatte.Effects[State]{})
	d.Settle()
	frame := frameText(d.Frame())
	for _, want := range []string{"Languages folder", "json/highlights.scm, line 3", `Unknown node type "nummer"`, "plum/language.json, line 3", `There is no key "extension".`} {
		if !strings.Contains(frame, want) {
			t.Errorf("Settings do not say %s:\n%s", want, frame)
		}
	}
	clickTarget(t, d, setPrefix+keyLanguagesFolder+":1") // the second said
	d.Settle()
	if f := s.currentFile(); !f.ready() || !strings.HasSuffix(f.path, "json/highlights.scm") || f.doc.Cursor().Line != 2 {
		t.Errorf("Open leads to %q", s.currentPath())
	}

	// Mended in Penne's own editor: at once.
	s.currentFile().doc.SelectAll()
	typeText(d, ";")
	d.Send(cmdKey('s'))
	d.Settle()
	if len(s.settings.languages.wrong) != 1 {
		t.Errorf("after the save: %v", s.settings.languages.wrong)
	}
}

// The folder is made when it is asked for, and shown.
func TestShowLanguagesFolder(t *testing.T) {
	settings := freshSettings(t)
	var shown string
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "x\n"}), settingsAt(settings), func(d *deps) {
		d.revealPath = func(_ context.Context, p string) error { shown = p; return nil }
	})
	d.Send(cmdKey(','))
	d.Resize(180, 160)
	d.State().showGroup("languages", flatte.Effects[State]{})
	d.Settle()
	for range 60 { // by the keyboard
		if d.Send(key(flatte.KeyTab)); d.State().settings.tabTarget == setPrefix+keyLanguagesFolder+":show" {
			break
		}
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	want := filepath.Join(filepath.Dir(settings), languagesFolder)
	if info, err := os.Stat(want); err != nil || !info.IsDir() || shown != want {
		t.Errorf("shown %q, want %q (%v)", shown, want, err)
	}
}

// What folds follows the user's folds.scm as it is saved, in the file shown,
// also after it has been used: no restart.
func TestFoldsFollowTheUsersQuery(t *testing.T) {
	settings := freshSettings(t)
	languageFile(t, settings, "go/folds.scm", "(function_declaration) @fold\n")
	d := launch(t, restoreRoot(t, map[string]string{"a.go": "package a\n\ntype T struct {\n\tx int\n}\n\nfunc f() {\n\tg()\n}\n"}), settingsAt(settings))
	openAll(t, d, "a.go")
	folds := func(want ...int) {
		t.Helper()
		var got []int
		waitFor(t, d, "the folds", func(s *State) bool {
			got = nil
			for _, f := range s.currentFile().structure.folds {
				got = append(got, f.Start)
			}
			return s.currentFile().structure.ready && slices.Equal(got, want)
		})
	}
	folds(6)
	languageFile(t, settings, "go/folds.scm", "(type_declaration) @fold\n")
	tick(d)
	folds(2)
}
