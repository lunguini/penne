package app

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/testfile"
)

// Go to Test (IntelliJ's ⇧⌘T) leads from a file to its test and back
// (testfile.Pair), from a function to the test named after it. A file with
// none is offered one.

// testAsk is Go to Test for a file, answered off the loop.
type testAsk struct {
	path, lang string // the file, as the workspace names it
	disk       string
	text       buffer.Text
	line       int
	list       *symbolLister     // the project's files, listed by find
	files      map[string]string // those, by path and on disk
	index      map[string]indexedSymbolFile
	open       map[string]buffer.Text // by path
}

// testPlace is where it leads: a file and, when line is not negative, a
// place in it.
type testPlace struct {
	path       string
	line, col  int
	missing    string // the function no test is named after
	unreadable string // the pair's file, which could not be read
	make       string // there is none: the test file to make
	body       string // its text, the caret at its |
	subject    bool   // the file is a test
}

func (s *State) testAsk(f *paneFileView) *testAsk {
	a := &testAsk{path: f.path, lang: f.lang, disk: s.diskPath(f.path), text: f.doc.Text(), line: f.doc.Cursor().Line,
		list: s.symbolFiles().list, index: s.projectSymbols.files, open: s.navigationSources()}
	return a
}

func (s *State) goToTest(fx flatte.Effects[State]) {
	f := s.currentFile()
	if !f.ready() || isPage(f.path) {
		s.notice = s.whyNot(mGoToTest)
		return
	}
	a, root, pane := s.testAsk(f), s.root, s.pane
	flatte.Latest(fx, "navigation.test", func(ctx context.Context) (testPlace, error) {
		return a.find(), ctx.Err()
	}, func(s *State, to testPlace, err error) {
		if err != nil || s.root != root || s.pane != pane || s.currentPath() != a.path {
			return
		}
		switch {
		case to.unreadable != "":
			s.notice = "Could not read " + to.unreadable
		case to.make != "":
			s.offerTest(to, fx)
		case to.path == "" && to.subject:
			s.notice = "No file found that " + baseName(a.path) + " tests"
		case to.path == "":
			s.notice = "Tests of " + syntax.DisplayName(a.lang) + " files are not files of their own"
		case to.line < 0:
			s.navigationWatch.asked = true // Go Back returns to where the caret was
			s.openTab(to.path, false, fx)
			if to.missing != "" {
				s.notice = "No test is named after " + to.missing
			}
		default:
			s.openAt(place{path: to.path, line: to.line + 1, col: to.col + 1}, fx)
		}
	})
}

// find is where the caret's function, or the file, has its test, or what the
// test is of.
func (a *testAsk) find() testPlace {
	a.files = a.list.get().files
	files := slices.Collect(maps.Keys(a.files))
	dir := path.Dir(a.path)
	if entries, err := os.ReadDir(filepath.Dir(a.disk)); err == nil { // one made just now, or outside the project
		for _, e := range entries {
			if p := path.Join(dir, e.Name()); a.files[p] == "" && e.Type().IsRegular() {
				files = append(files, p)
			}
		}
	}
	slices.Sort(files)
	_, isTest := testfile.Subject(a.path)
	pair := testfile.Pair(a.path, files)
	fn, named := functionAt(symbols.Extract(a.lang, a.text.String()), a.line)
	to := testPlace{path: pair, line: -1, subject: isTest}
	if named {
		if at, ok := a.function(fn, pair, isTest, files); ok {
			return at
		}
		if pair != "" && !isTest {
			to.missing = fn.Name
		}
	}
	if pair == "" && !isTest {
		if to.make = testfile.New(a.path, files); to.make != "" {
			if !named {
				fn = symbols.Symbol{}
			}
			to.body = a.newTest(fn)
		}
	}
	return to
}

// functionAt is the innermost function or method around line.
func functionAt(defs []symbols.Symbol, line int) (fn symbols.Symbol, ok bool) {
	for _, d := range defs {
		if (d.Kind == symbols.KindFunction || d.Kind == symbols.KindMethod) && d.Line <= line && line <= d.EndLine && (!ok || d.Line >= fn.Line) {
			fn, ok = d, true
		}
	}
	return fn, ok
}

// function is the test of fn, or what the test fn is of: in pair, else in Go
// in a file beside it.
func (a *testAsk) function(fn symbols.Symbol, pair string, isTest bool, files []string) (testPlace, bool) {
	if a.lang != "go" {
		if isTest || pair == "" {
			return testPlace{}, false
		}
		says := regexp.MustCompile(`\b(?:describe|it|test)[\w.]*\(\s*['"\x60]` + regexp.QuoteMeta(fn.Name) + `\b`)
		text, err := a.read(pair)
		if err != nil {
			return testPlace{unreadable: baseName(pair)}, true
		}
		for i, line := range strings.Split(text, "\n") {
			if at := says.FindStringIndex(line); at != nil {
				return testPlace{path: pair, line: i, col: at[0]}, true
			}
		}
		return testPlace{}, false
	}
	about, tests := strings.CutPrefix(fn.Name, "Test")
	for _, kind := range []string{"Benchmark", "Fuzz", "Example"} {
		if !tests {
			about, tests = strings.CutPrefix(fn.Name, kind)
		}
	}
	if isTest && !tests {
		return testPlace{}, false // a helper
	}
	fits := func(d symbols.Symbol) (whole, start bool) {
		if d.Kind != symbols.KindFunction && d.Kind != symbols.KindMethod {
			return false, false
		}
		test, of := d.Name, fn
		if isTest {
			test, of = "Test"+about, d
		}
		return namesTest(test, of)
	}
	if pair != "" {
		text, err := a.read(pair)
		if err != nil {
			return testPlace{unreadable: baseName(pair)}, true
		}
		defs := symbols.Extract("go", text)
		started := -1
		for i, d := range defs {
			whole, start := fits(d)
			if whole {
				return testPlace{path: pair, line: d.Line, col: d.Col}, true
			}
			if start && (started < 0 || isTest && len(d.Name) > len(defs[started].Name)) {
				started = i
			}
		}
		if started >= 0 {
			return testPlace{path: pair, line: defs[started].Line, col: defs[started].Col}, true
		}
	}
	for _, f := range files {
		if _, test := testfile.Subject(f); f == pair || test == isTest || path.Dir(f) != path.Dir(a.path) || path.Ext(f) != ".go" {
			continue
		}
		for _, d := range a.index[f].symbols {
			if whole, _ := fits(d); whole {
				return testPlace{path: f, line: d.Line, col: d.Col}, true
			}
		}
	}
	return testPlace{}, false
}

// namesTest reports whether test is the name of a test of fn: whole, or only
// how it starts (TestRenameTwice of Rename).
func namesTest(test string, fn symbols.Symbol) (whole, start bool) {
	about, ok := strings.CutPrefix(test, "Test")
	if !ok {
		return false, false
	}
	names := []string{capital(fn.Name), "_" + fn.Name}
	if fn.Container != "" {
		names = append(names, capital(fn.Container)+"_"+capital(fn.Name), capital(fn.Container)+"_"+fn.Name, capital(fn.Container)+capital(fn.Name))
	}
	for _, name := range names {
		rest, ok := strings.CutPrefix(about, name)
		if ok && rest == "" {
			return true, true
		}
		if next, _ := utf8.DecodeRuneInString(rest); ok && !unicode.IsLower(next) {
			start = true
		}
	}
	return false, start
}

func capital(name string) string {
	first, n := utf8.DecodeRuneInString(name)
	return string(unicode.ToUpper(first)) + name[n:]
}

// read is a file's text: the open one's (any window's), else the disk's.
func (a *testAsk) read(p string) (string, error) {
	disk := a.files[p]
	if disk == "" {
		disk = filepath.Join(filepath.Dir(a.disk), path.Base(p))
	}
	if text, ok := a.open[filepath.Clean(disk)]; ok {
		return text.String(), nil
	}
	b, err := os.ReadFile(disk)
	return string(b), err
}

var packageClause = regexp.MustCompile(`(?m)^package\s+(\w+)`)

// newTest is the text of a new test of the file, for fn when it has a name;
// | is where the caret goes.
func (a *testAsk) newTest(fn symbols.Symbol) string {
	if a.lang == "go" {
		name := "|"
		if fn.Name != "" {
			if name = capital(fn.Name); fn.Container != "" {
				name = capital(fn.Container) + "_" + name
			}
		}
		pkg := "main"
		if m := packageClause.FindStringSubmatch(a.text.String()); m != nil {
			pkg = m[1]
		}
		body := "\t|\n"
		if fn.Name == "" {
			body = ""
		}
		return "package " + pkg + "\n\nimport \"testing\"\n\nfunc Test" + name + "(t *testing.T) {\n" + body + "}\n"
	}
	out := ""
	for dir := filepath.Dir(a.disk); ; dir = filepath.Dir(dir) {
		if b, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
			if strings.Contains(string(b), `"vitest"`) {
				out = "import { describe, expect, it } from 'vitest'\n"
			}
			break
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	ext := path.Ext(a.path)
	name := strings.TrimSuffix(path.Base(a.path), ext)
	switch {
	case !slices.Contains([]string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"}, ext):
		out += "import " + name + " from './" + name + ext + "'\n"
	case fn.Name != "" && fn.Container == "":
		out += "import { " + fn.Name + " } from './" + name + "'\n"
		name = fn.Name
	}
	if out != "" {
		out += "\n"
	}
	return out + "describe('" + name + "', () => {\n  it('|', () => {\n  })\n})\n"
}

// untested offers, off the loop, to make the test of a file that has none.
func (s *State) untested(f *paneFileView) func() []fixAction {
	a := s.testAsk(f)
	return func() []fixAction {
		to := a.find()
		if to.make == "" {
			return nil
		}
		return []fixAction{{title: "Create " + baseName(to.make), icon: layout.IconHammer, after: true, run: func(s *State, fx flatte.Effects[State]) { s.makeTest(to, fx) }}}
	}
}

// offerTest asks whether to make the test file that is not there.
func (s *State) offerTest(to testPlace, fx flatte.Effects[State]) {
	root := s.root
	s.alert(fx, "test.make", flatte.AlertDialog{Title: "Create " + baseName(to.make) + "?", Message: baseName(s.currentPath()) + " has no test.", Buttons: []string{"Create", "Cancel"}},
		func(s *State, button int, err error) {
			if err == nil && button == 0 && s.root == root {
				s.makeTest(to, fx)
			}
		})
}

func (s *State) makeTest(to testPlace, fx flatte.Effects[State]) {
	before, after, _ := strings.Cut(to.body, "|")
	at := place{path: to.make, line: strings.Count(before, "\n") + 1, col: len(before) - strings.LastIndexByte(before, '\n')}
	root, disk, write := s.root, s.diskPath(to.make), s.penneNew()
	flatte.Go(fx, "test.make", func(context.Context) (struct{}, error) {
		return withFileSystemLock(func() (struct{}, error) { return struct{}{}, write(disk, []byte(before+after)) })
	}, func(s *State, _ struct{}, err error) {
		if s.root != root {
			return
		}
		if err != nil && !errors.Is(err, fs.ErrExist) { // one there meanwhile is what was asked for
			s.notice = "Could not create " + baseName(to.make) + ": " + err.Error()
			return
		}
		if err == nil {
			s.shared().wrote(disk, lsp.FileCreated)
		}
		s.openAt(at, fx)
	})
}
