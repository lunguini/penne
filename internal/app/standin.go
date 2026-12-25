package app

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/symbols"
)

// A language server that hangs does not hold Go to Definition: after
// standInAfter what Penne knows by itself is taken, where that is certain,
// or listed, where a name may be several things. The request ends there, so
// nothing the server says later moves the caret.
const standInAfter = 2 * time.Second

// standIn is the project's own symbols on the name word at at in f, to be
// asked off the loop.
func (s *State) standIn(r placeRequest, f *openFile, at buffer.Pos, word string) func(context.Context) standInAnswer {
	if !r.fallback {
		return nil
	}
	text, from, lang, files, root := f.doc.Text(), filepath.ToSlash(f.path), f.lang, s.projectSymbols.files, s.rootAbs()
	open := s.navigationSources()
	return func(ctx context.Context) standInAnswer {
		if r.script != nil && r.own != nil {
			if own, ok := r.own(r.script.under(ctx)); ok {
				return standInAnswer{own.targets, true}
			}
		}
		out := standInFor(lang, text, at, word, from, files)
		for i, t := range out.targets {
			out.targets[i].text = lineOf(filepath.Clean(onDisk(root, t.path)), t.line, open)
		}
		if len(out.targets) == 1 && out.targets[0].path == from && out.targets[0].line == at.Line && out.targets[0].col == at.Col {
			return standInAnswer{} // on the declaration: its users are the server's to say
		}
		return out
	}
}

// orStandIn is what ask answers, or instead when that takes longer than
// standInAfter and instead has something.
func orStandIn(ctx context.Context, ask func(context.Context) ([]lsp.Location, error), instead func(context.Context) standInAnswer) ([]lsp.Location, standInAnswer, error) {
	if instead == nil {
		locations, err := ask(ctx)
		return locations, standInAnswer{}, err
	}
	type answer struct {
		locations []lsp.Location
		err       error
	}
	answered := make(chan answer, 1)
	go func() {
		locations, err := ask(ctx)
		answered <- answer{locations, err}
	}()
	late := time.NewTimer(standInAfter)
	defer late.Stop()
	select {
	case a := <-answered:
		return a.locations, standInAnswer{}, a.err
	case <-late.C:
	}
	if own := instead(ctx); len(own.targets) > 0 {
		return nil, own, ctx.Err()
	}
	a := <-answered
	return a.locations, standInAnswer{}, a.err
}

type standInAnswer struct {
	targets []navigationTarget
	certain bool
}

// standInFor is what the project's symbols say of word at at in the file
// from. In Go the file says which package has it, and only a method or a field
// is then a guess; elsewhere the name is all there is to go by.
func standInFor(lang string, text buffer.Text, at buffer.Pos, word, from string, files map[string]indexedSymbolFile) standInAnswer {
	fits := func(string, symbols.Symbol) bool { return true }
	certain := false
	if lang == "go" {
		name, ok := symbols.GoNameAt(text.String(), at)
		switch {
		case !ok:
			return standInAnswer{}
		case name.Here:
			return standInAnswer{[]navigationTarget{{path: from, line: name.Declared.Line, col: name.Declared.Col, width: len(word)}}, true}
		case name.Member:
			fits = func(p string, d symbols.Symbol) bool { return strings.HasSuffix(p, ".go") && d.Container != "" }
		default:
			certain = true
			fits = func(p string, d symbols.Symbol) bool {
				return d.Container == "" && inGoPackage(p, path.Dir(from), name.From)
			}
		}
	}
	var out []navigationTarget
	for p, file := range files {
		for _, d := range file.symbols {
			if d.Name == word && fits(p, d) {
				out = append(out, navigationTarget{path: p, line: d.Line, col: d.Col, width: len(word)})
			}
		}
	}
	return standInAnswer{sortNavigationTargets(out), certain}
}

// inGoPackage reports whether the project's Go file p is of the package
// imported as from, or for "" of that in dir.
func inGoPackage(p, dir, from string) bool {
	in := path.Dir(p)
	if !strings.HasSuffix(p, ".go") {
		return false
	}
	return from == "" && in == dir || from != "" && strings.HasSuffix("/"+from, "/"+in)
}

// lineOf is line i of the file at disk: of the open text, else the disk's;
// "Could not read <name>" for one that cannot be read.
func lineOf(disk string, i int, open map[string]buffer.Text) string {
	if text, ok := open[disk]; ok {
		if i < text.Lines() {
			return text.Line(i)
		}
		return ""
	}
	b, err := os.ReadFile(disk)
	if err != nil {
		return "Could not read " + filepath.Base(disk)
	}
	for line := range strings.Lines(string(b)) {
		if i == 0 {
			return strings.TrimRight(line, "\r\n")
		}
		i--
	}
	return ""
}
