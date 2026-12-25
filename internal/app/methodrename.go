package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
)

// A rename of a Go method. Methods of one name belong together: an
// interface's, those of the types that implement it, and the interfaces
// those implement in turn. gopls renames the ones it meets in an assignment,
// and forgets them in the packages it had done before it met them, so its
// answer differs from run to run and may not compile (gopls 0.21; its
// renameExported). Penne asks for the methods that belong together itself
// and joins the rename of each. A type's method that gopls refuses because
// its interface's has to change too is renamed by its references. When one
// of them cannot be renamed, none is.

// methodAsk is the rename of a method, with what it needs of the State: it
// is answered off the loop.
type methodAsk struct {
	service *lsp.Service
	query   lsp.RenameQuery
	name    string                 // the old one
	roots   []string               // the project's folder, by each of its names
	open    map[string]buffer.Text // the open files' texts, by path on disk
	version map[string]int32       // what the server has of them, by URI

	mu    sync.Mutex
	files map[string]*goFile
}

// goFile is what a rename reads of a file.
type goFile struct {
	lines   []string
	methods map[buffer.Pos]string // where each is declared: Logger.Logf
}

// methodAsk is the rename query asks for; nil when f is not Go.
func (s *State) methodAsk(f *openFile, service *lsp.Service, query lsp.RenameQuery, name string) *methodAsk {
	if f.lang != "go" {
		return nil
	}
	a := &methodAsk{service: service, query: query, name: name, roots: []string{s.languageRoot(f.path)}, open: s.navigationSources(), version: map[string]int32{}, files: map[string]*goFile{}}
	for u, doc := range s.syncedDocs() {
		a.version[u] = doc.version
	}
	return a
}

// methodRename is a rename of methods that belong together.
type methodRename struct {
	edit lsp.WorkspaceEdit
	// also are the methods the server left out of its own answer, and added
	// the changes they brought, by URI.
	also  []string
	added map[string]map[lsp.Range]bool
	// outside are the methods of packages that keep the name.
	outside []string
}

// errNotRenamed is a method that cannot take the new name, so that none does.
type errNotRenamed struct{ of, why string }

func (e errNotRenamed) Error() string { return e.of + " " + e.why }

// methodEdit is a change the rename of a method makes.
type methodEdit struct {
	placedEdit
	of      string // the method
	guessed bool   // one of its references, which are its relatives' too
}

// rename is the rename of the method asked for and of those that belong to
// it; ok is false where the name is no method's.
func (a *methodAsk) rename(ctx context.Context) (out methodRename, ok bool, err error) {
	if real, err := filepath.EvalSymlinks(a.roots[0]); err == nil && real != a.roots[0] {
		a.roots = append(a.roots, real)
	}
	at, err := a.service.Definition(ctx, a.query.PositionQuery)
	if err != nil || len(at) != 1 {
		return out, false, ctx.Err() // the rename itself says what is wrong here
	}
	asked, is := a.methodAt(at[0])
	if !is || !asked.ours {
		return out, false, nil
	}
	methods, outside, err := a.family(ctx, asked)
	if err != nil {
		return out, true, err
	}
	edits := make([][]methodEdit, len(methods))
	if err := eachAtOnce(len(methods), func(i int) (err error) {
		edits[i], err = a.renameOne(ctx, methods[i], methods)
		return err
	}); err != nil {
		return out, true, err
	}
	all := slices.Concat(edits...)
	if len(outside) > 0 || slices.ContainsFunc(all, func(e methodEdit) bool { return e.guessed }) {
		if all, err = a.inside(ctx, all); err != nil {
			return out, true, err
		}
	}
	text := map[placedEdit]string{} // what each place becomes
	places := make([]placedEdit, 0, len(all))
	for _, e := range all {
		was, twice := text[e.where()]
		if !twice {
			text[e.where()] = e.NewText
			places = append(places, e.placedEdit)
		} else if was != e.NewText {
			return out, true, errAtOdds(asked)
		}
	}
	out.edit = editOf(places) // in order
	for i := range places {
		if i > 0 && places[i-1].file == places[i].file && comparePositions(places[i-1].Range.End, places[i].Range.Start) > 0 {
			return out, true, errAtOdds(asked)
		}
	}
	base := map[placedEdit]bool{} // the server's own answer
	for _, e := range edits[slices.Index(methods, asked)] {
		base[e.where()] = true
	}
	for _, m := range methods {
		if m != asked && !base[m.where()] {
			out.also = append(out.also, m.of)
		}
	}
	out.added = map[string]map[lsp.Range]bool{}
	for _, p := range places {
		if u := uri.File(p.file).String(); !base[p.where()] {
			if out.added[u] == nil {
				out.added[u] = map[lsp.Range]bool{}
			}
			out.added[u][p.Range] = true
		}
	}
	for _, m := range outside {
		out.outside = append(out.outside, m.of)
	}
	return out, true, nil
}

func errAtOdds(m method) error {
	return errNotRenamed{m.of, "and the methods that go with it cannot be renamed together"}
}

// family is the project's methods that belong to asked, itself among them,
// and those of packages, each in the order of their places.
func (a *methodAsk) family(ctx context.Context, asked method) (ours, outside []method, err error) {
	seen := map[placedEdit]bool{asked.where(): true}
	for next := []method{asked}; len(next) > 0; {
		if ours = append(ours, next...); len(ours) > maxNames {
			return nil, nil, errNotRenamed{asked.of, fmt.Sprintf("goes with more than %d methods", maxNames)}
		}
		found := make([][]lsp.Location, len(next))
		if err := eachAtOnce(len(next), func(i int) (err error) {
			found[i], err = a.service.Implementation(ctx, a.at(next[i].URI, next[i].Range))
			return err
		}); errors.Is(err, lsp.ErrImplementationUnsupported) {
			return ours, nil, nil
		} else if err != nil {
			return nil, nil, err
		}
		next = nil
		for _, l := range slices.Concat(found...) {
			m, is := a.methodAt(l)
			if !is || seen[m.where()] { // not one: a type of the method's name
				continue
			}
			seen[m.where()] = true
			if m.ours {
				next = append(next, m)
			} else {
				outside = append(outside, m)
			}
		}
	}
	byPlace := func(a, b method) int { return a.where().compare(b.where()) }
	slices.SortFunc(ours, byPlace)
	slices.SortFunc(outside, byPlace)
	return ours, outside, nil
}

// renameOne is what the rename of m alone changes, one of methods.
func (a *methodAsk) renameOne(ctx context.Context, m method, methods []method) ([]methodEdit, error) {
	edit, err := a.service.Rename(ctx, lsp.RenameQuery{PositionQuery: a.at(m.URI, m.Range), NewName: a.query.NewName})
	places, onDisk := placedEdits(edit)
	guessed := false
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil && withOneOf(err, methods):
		if places, err = a.references(ctx, m); err != nil {
			return nil, err
		}
		guessed = true
	case err != nil:
		return nil, errNotRenamed{m.of, "cannot be renamed: " + refusal(err)}
	case !onDisk:
		return nil, errNotRenamed{m.of, "is not only in files"}
	}
	out := make([]methodEdit, len(places))
	for i, e := range places {
		if !a.ours(e.file) {
			return nil, errNotRenamed{m.of, "cannot be renamed: " + filepath.Base(e.file) + " uses it, outside the project"}
		}
		out[i] = methodEdit{e, m.of, guessed}
	}
	return out, nil
}

// coupled is gopls refusing a type's method whose interface has to change
// too, and where that interface has it.
var coupled = regexp.MustCompile(`([^/\s]+/)?([^/\s]+\.go):(\d+):\d+:\s*\(rename .* if you intend to change both types\)`)

// withOneOf reports err being a refusal to rename a method without one of
// methods, which are renamed too.
func withOneOf(err error, methods []method) bool {
	at := coupled.FindStringSubmatch(err.Error())
	return at != nil && slices.ContainsFunc(methods, func(m method) bool {
		dir, name := filepath.Split(m.file)
		return name == at[2] && (at[1] == "" || filepath.Base(dir)+"/" == at[1]) && fmt.Sprint(m.Range.Start.Line+1) == at[3]
	})
}

// refusalPlace is where a line of gopls's refusal is about.
var refusalPlace = regexp.MustCompile(`^\S+\.go:\d+:\d+:\s*`)

// refusal is why the server refused a rename, in a line: gopls says what it
// was asked first, then what is in the way.
func refusal(err error) string {
	lines := strings.Split(strings.TrimSpace(err.Error()), "\n")
	if len(lines) > 1 {
		lines = lines[1:]
	}
	for i, line := range lines {
		lines[i] = strings.TrimSpace(refusalPlace.ReplaceAllString(strings.TrimSpace(line), ""))
	}
	return strings.Join(lines, " ")
}

// references is the rename of m by its references: the names, and those in
// the comment above it, as the server renames them.
func (a *methodAsk) references(ctx context.Context, m method) ([]placedEdit, error) {
	found, err := a.service.References(ctx, lsp.ReferenceQuery{PositionQuery: a.at(m.URI, m.Range), IncludeDeclaration: true})
	if err != nil {
		return nil, err
	}
	var out []placedEdit
	for _, l := range found {
		file := filepath.Clean(uri.URI(l.URI).FsPath())
		if a.text(file, l.Range) != a.name {
			return nil, errNotRenamed{m.of, "cannot be renamed: " + filepath.Base(file) + " has it by another name"}
		}
		out = append(out, placedEdit{file, lsp.TextEdit{Range: l.Range, NewText: a.query.NewName}})
	}
	lines := a.file(m.file).lines
	word := regexp.MustCompile(`\b` + regexp.QuoteMeta(a.name) + `\b`)
	for i := int(m.Range.Start.Line) - 1; i >= 0 && i < len(lines); i-- {
		line := lines[i]
		text := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(text, "//") {
			break
		}
		if directive.MatchString(text) {
			continue
		}
		for _, at := range word.FindAllStringIndex(line, -1) {
			from, to := lsp.PositionIn(lines, i, at[0]), lsp.PositionIn(lines, i, at[1])
			out = append(out, placedEdit{m.file, lsp.TextEdit{Range: lsp.Range{Start: from, End: to}, NewText: a.query.NewName}})
		}
	}
	return out, nil
}

// directive is a comment for a tool: //go:generate.
var directive = regexp.MustCompile(`^//(line |extern |export |[a-z0-9]+:[a-z0-9])`)

// inside is edits without the references that are a package's method's, such
// as a Close called on an io.Closer. A rename that changes one of those would
// not compile, as one of the methods is used as the package's.
func (a *methodAsk) inside(ctx context.Context, edits []methodEdit) ([]methodEdit, error) {
	var places []placedEdit
	at := map[placedEdit]int{}
	for _, e := range edits {
		if _, ok := at[e.where()]; !ok {
			at[e.where()] = len(places)
			places = append(places, e.where())
		}
	}
	outside := make([]string, len(places))
	if err := eachAtOnce(len(places), func(i int) error {
		p := places[i]
		if a.text(p.file, p.Range) != a.name {
			return nil
		}
		found, err := a.service.Definition(ctx, a.at(uri.File(p.file).String(), p.Range))
		if err != nil || len(found) != 1 {
			return ctx.Err() // a word in a comment
		}
		if m, is := a.methodAt(found[0]); is && !m.ours {
			outside[i] = m.of
		}
		return nil
	}); err != nil {
		return nil, err
	}
	out := edits[:0]
	for _, e := range edits {
		switch of := outside[at[e.where()]]; {
		case of == "":
			out = append(out, e)
		case !e.guessed:
			return nil, errNotRenamed{e.of, "cannot be renamed: it is used as " + of + ", outside the project"}
		}
	}
	return out, nil
}

// method is a method's declaration.
type method struct {
	lsp.Location
	file string
	of   string // Logger.Logf
	ours bool   // the project's, not a package's
}

func (m method) where() placedEdit { return placedEdit{m.file, lsp.TextEdit{Range: m.Range}} }

// where is the place of p alone.
func (p placedEdit) where() placedEdit {
	p.NewText = ""
	return p
}

// methodAt is the method of the name asked for that is declared at l.
func (a *methodAsk) methodAt(l lsp.Location) (method, bool) {
	file := filepath.Clean(uri.URI(l.URI).FsPath())
	if a.text(file, l.Range) != a.name {
		return method{}, false
	}
	m := method{Location: l, file: file, ours: a.ours(file)}
	f := a.file(file)
	at := buffer.Pos{Line: int(l.Range.Start.Line), Col: lsp.ByteColumn(f.lines[l.Range.Start.Line], l.Range.Start.Character)}
	if m.of = f.methods[at]; m.of != "" && !m.ours {
		m.of = path.Base(filepath.ToSlash(filepath.Dir(file))) + "." + m.of
	}
	return m, m.of != ""
}

// ours reports a file of the project, not of a package it uses.
func (a *methodAsk) ours(file string) bool {
	slashed := filepath.ToSlash(file)
	if strings.Contains(slashed, "/vendor/") || strings.Contains(slashed, "/pkg/mod/") {
		return false
	}
	return slices.ContainsFunc(a.roots, func(root string) bool { _, ok := within(root, file); return ok })
}

// at asks about the name at r in a file, as the server has it.
func (a *methodAsk) at(u string, r lsp.Range) lsp.PositionQuery {
	return lsp.PositionQuery{URI: u, Version: a.version[u], At: r.Start}
}

// text is what is at r, within a line of file.
func (a *methodAsk) text(file string, r lsp.Range) string {
	lines := a.file(file).lines
	if r.Start.Line != r.End.Line || int(r.Start.Line) >= len(lines) {
		return ""
	}
	line := lines[r.Start.Line]
	from, to := lsp.ByteColumn(line, r.Start.Character), lsp.ByteColumn(line, r.End.Character)
	return line[from:max(from, to)]
}

// file reads file once: the open text, or the disk's.
func (a *methodAsk) file(name string) *goFile {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f := a.files[name]; f != nil {
		return f
	}
	f := &goFile{}
	a.files[name] = f
	var text string
	if open, ok := a.open[name]; ok {
		text = open.String()
	} else if b, err := os.ReadFile(name); err == nil {
		text = string(b)
	}
	f.lines, f.methods = strings.Split(text, "\n"), methodsIn(text)
	return f
}

// methodsIn is where a Go file declares methods, each with what has it:
// Logger.Logf. (Go's own parser, not the outline's: that one gives up on a
// slow machine, and a method missed here breaks the build.)
func methodsIn(source string) map[buffer.Pos]string {
	files := token.NewFileSet()
	file, _ := parser.ParseFile(files, "", source, parser.SkipObjectResolution|parser.AllErrors) // what parses, of a text with errors
	out := map[buffer.Pos]string{}
	if file == nil {
		return out
	}
	add := func(of string, name *ast.Ident) {
		at := files.PositionFor(name.Pos(), false)
		out[buffer.Pos{Line: at.Line - 1, Col: at.Column - 1}] = of + "." + name.Name
	}
	in := map[*ast.InterfaceType]string{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			if n.Recv != nil && len(n.Recv.List) == 1 {
				add(receiverName(n.Recv.List[0].Type), n.Name)
			}
		case *ast.TypeSpec:
			if t, ok := n.Type.(*ast.InterfaceType); ok {
				in[t] = n.Name.Name
			}
		case *ast.InterfaceType:
			for _, m := range n.Methods.List {
				for _, name := range m.Names {
					add(cmp.Or(in[n], "interface"), name)
				}
			}
		}
		return true
	})
	return out
}

// receiverName is the name of a receiver's type.
func receiverName(t ast.Expr) string {
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.ParenExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			return x.Name
		default:
			return "type"
		}
	}
}

// eachAtOnce runs do for 0 to n-1, a few at a time, and is the error of the
// first that failed.
func eachAtOnce(n int, do func(i int) error) error {
	errs := make([]error, n)
	places := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range n {
		places <- struct{}{}
		wg.Go(func() {
			errs[i] = do(i)
			<-places
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
