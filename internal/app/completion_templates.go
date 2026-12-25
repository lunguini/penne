package app

import (
	"context"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/lang"
	"github.com/lunguini/penne/internal/symbols"
)

// Live templates and postfix completion, as IntelliJ has them. A live
// template is an abbreviation completion offers (fori, iferr, main…) that
// expands to its body; the user's own, in settings.json's "templates",
// join the language's (its folder's, internal/lang) and replace one of the same
// abbreviation. A postfix template follows an expression and a dot
// (err.nn, xs.for, cond.if…): accepting it rewrites the expression, whose
// extent the syntax tree gives (symbols.PostfixExpression), into the
// template. Both bodies are snippets: their tab stops start a snippet
// session, and a tab in a body is one indent level of the file's.

// codeTemplate is a template's abbreviation (or postfix key) and body; in
// a postfix template's body $EXPR is the expression, and in Go's $FAIL is
// the return that passes err on.
type codeTemplate struct {
	key, body string
}

// templatesOf are a language's templates (lang.Language), by key.
func templatesOf(set map[string]lang.Body) (out []codeTemplate) {
	for _, key := range slices.Sorted(maps.Keys(set)) {
		out = append(out, codeTemplate{key: key, body: string(set[key])})
	}
	return out
}

// resolveTemplates reads the templates that go over a language's own: the
// enabled extension packs' snippets, then the settings' valid ones, and
// templateErr the first one that is not valid ("" none), for a notice.
func (st *settingsState) resolveTemplates() {
	st.templates, st.templateErr = st.packTemplates(), ""
	for _, id := range slices.Sorted(maps.Keys(st.cfg.Templates)) {
		set := st.cfg.Templates[id]
		for _, key := range slices.Sorted(maps.Keys(set)) {
			if err := lang.ValidTemplate(key, set[key]); err != nil {
				if st.templateErr == "" {
					st.templateErr = id + " " + key + ": " + err.Error()
				}
				continue
			}
			st.templates[id] = putTemplate(st.templates[id], codeTemplate{key: key, body: set[key]})
		}
	}
}

// putTemplate is set with t in it, replacing one of t's abbreviation.
func putTemplate(set []codeTemplate, t codeTemplate) []codeTemplate {
	return append(slices.DeleteFunc(set, func(o codeTemplate) bool { return o.key == t.key }), t)
}

// liveTemplatesFor is a language's live templates: its own, then the packs'
// and the user's for the family it is of (JavaScript has TypeScript's) and
// for itself.
func (s *State) liveTemplatesFor(id string) []codeTemplate {
	set := templatesOf(lang.For(id).Templates)
	family := lang.Now().Family(id)
	for _, t := range s.settings.templates[family] {
		set = putTemplate(set, t)
	}
	if family != id {
		for _, t := range s.settings.templates[id] {
			set = putTemplate(set, t)
		}
	}
	return set
}

// expandTemplate is body as inserted on a line indented by indent: each
// of its lines after the first indented so, a tab that starts one being
// one level (unit). expr, set, takes $EXPR's place.
func expandTemplate(body, indent, unit, expr string) (string, []tabStop) {
	lines := strings.Split(body, "\n")
	for i := 1; i < len(lines); i++ {
		rest := strings.TrimLeft(lines[i], "\t")
		lines[i] = indent + strings.Repeat(unit, len(lines[i])-len(rest)) + rest
	}
	snippet := strings.Join(lines, "\n")
	if expr != "" {
		snippet = strings.ReplaceAll(snippet, "$EXPR", snippetEscaper.Replace(expr))
	}
	return parseSnippet(snippet)
}

// snippetEscaper escapes text to stand for itself in a snippet.
var snippetEscaper = strings.NewReplacer(`\`, `\\`, `$`, `\$`, `}`, `\}`)

// templateItem is template t as a suggestion replacing [from, to) on a
// line indented by indent (unit a level), expr its $EXPR: its key, its
// expansion's first line as the detail (less the key when it starts so) and the whole in the side panel,
// in lang's code.
func templateItem(t codeTemplate, lang string, from, to buffer.Pos, indent, unit, expr string) completionItem {
	text, stops := expandTemplate(t.body, indent, unit, expr)
	preview, _ := expandTemplate(t.body, "", unit, expr)
	first, _, _ := strings.Cut(preview, "\n")
	if rest, ok := strings.CutPrefix(first, t.key+" "); ok {
		first = rest // the label says it: "return" and "os.Remove(p)"
	}
	return completionItem{
		label: t.key, detail: first, kind: kindSnippet, template: true,
		doc: "```" + lang + "\n" + preview + "\n```", md: true,
		sort: "~" + t.key, // after the source's own when they tie
		edit: textEdit{from: from, to: to, text: text}, stops: stops,
	}
}

// templateSource offers f's live templates by abbreviation: for the word
// typed (any word when asked by hand), not after a dot, nor in a comment
// or a string.
func (s *State) templateSource(f *openFile, pos buffer.Pos) completionSource {
	lang := f.langAt(pos)
	set := s.liveTemplatesFor(lang)
	if len(set) == 0 {
		return nil
	}
	unit, file := s.indentAtPos(f, pos), f.lang
	fail := s.failing(f)
	return func(_ context.Context, req completionRequest) (completionList, error) {
		line := req.text.Line(req.pos.Line)
		start := wordStart(line, req.pos.Col)
		if start > 0 && line[start-1] == '.' || start == req.pos.Col && !req.manual {
			return completionList{}, nil
		}
		word := line[start:req.pos.Col]
		if !slices.ContainsFunc(set, func(t codeTemplate) bool { _, _, ok := fuzzy.Match(word, t.key); return ok }) ||
			!symbols.InCode(file, req.text.String(), req.pos) {
			return completionList{}, nil // nothing to offer, or in a comment or a string
		}
		indent := editor.Indent(line, start)
		from := buffer.Pos{Line: req.pos.Line, Col: start}
		var out completionList
		for _, t := range set {
			out.items = append(out.items, templateItem(fail(t, req.text, from), lang, from, req.pos, indent, unit, ""))
		}
		return out, nil
	}
}

// postfixSource offers f's postfix templates after an expression and a
// dot: the word typed after the dot filters them.
func (s *State) postfixSource(f *openFile, pos buffer.Pos) completionSource {
	lang := f.langAt(pos)
	set := templatesOf(described(lang).PostfixTemplates)
	if len(set) == 0 {
		return nil
	}
	file, unit := f.lang, s.indentAtPos(f, pos)
	fail := s.failing(f)
	return func(ctx context.Context, req completionRequest) (completionList, error) {
		line := req.text.Line(req.pos.Line)
		start := wordStart(line, req.pos.Col)
		if start == 0 || line[start-1] != '.' {
			return completionList{}, nil
		}
		dot := buffer.Pos{Line: req.pos.Line, Col: start - 1}
		source, _ := req.text.Replace(dot, req.pos, "")
		if ctx.Err() != nil {
			return completionList{}, ctx.Err()
		}
		span, ok := symbols.PostfixExpression(file, source.String(), dot)
		if !ok {
			return completionList{}, nil
		}
		expr := req.text.Slice(span.From, span.To)
		indent := editor.Indent(req.text.Line(span.From.Line), span.From.Col)
		var out completionList
		for _, t := range set {
			out.items = append(out.items, templateItem(fail(t, req.text, span.From), lang, span.From, req.pos, indent, unit, expr))
		}
		return out, nil
	}
}

// failing writes a Go template's $FAIL for the function it goes in: err
// where the function returns its error, and the zero value of each other
// result. It is for a source, off the loop.
func (s *State) failing(f *openFile) func(t codeTemplate, text buffer.Text, at buffer.Pos) codeTemplate {
	files, own := s.projectSymbols.files, path.Dir(filepath.ToSlash(f.path))
	kindOf := func(from, name string) string {
		kind := ""
		for file, syms := range files {
			if !inGoPackage(file, own, from) {
				continue
			}
			for _, sym := range syms.symbols {
				if sym.Name != name || !symbols.TypeKind(sym.Kind) {
					continue
				}
				if kind != "" && kind != sym.Kind {
					return "" // two of the name
				}
				kind = sym.Kind
			}
		}
		return kind
	}
	fail := ""
	return func(t codeTemplate, text buffer.Text, at buffer.Pos) codeTemplate {
		if !strings.Contains(t.body, "$FAIL") {
			return t
		}
		if fail == "" {
			fail = "return ${1:err}"
			if zeros, failed, ok := symbols.GoZeros(text.String(), at, kindOf); ok {
				for i := range zeros {
					zeros[i] = snippetEscaper.Replace(zeros[i])
				}
				if failed >= 0 {
					zeros[failed] = "${1:err}"
				}
				fail = strings.TrimSuffix("return "+strings.Join(zeros, ", "), " ")
			}
		}
		t.body = strings.ReplaceAll(t.body, "$FAIL", fail)
		return t
	}
}
