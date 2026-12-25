package app

import (
	"context"
	"errors"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/symbols"
)

// Live templates and postfix completion, as IntelliJ has them. A live
// template is an abbreviation completion offers (fori, iferr, main…) that
// expands to its body; the user's own, in settings.json's "templates",
// join the built-in ones (liveTemplates) and replace one of the same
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

// liveTemplates are the built-in live templates, by language.
var liveTemplates = map[string][]codeTemplate{
	"go": {
		{"fori", "for ${1:i} := 0; $1 < ${2:n}; $1++ {\n\t$0\n}"},
		{"forr", "for ${1:_}, ${2:v} := range ${3:xs} {\n\t$0\n}"},
		{"iferr", "if err != nil {\n\t$FAIL\n}$0"},
		{"main", "func main() {\n\t$0\n}"},
		{"test", "func Test${1:Name}(t *testing.T) {\n\t$0\n}"},
	},
	"typescript": {
		{"log", "console.log($1);$0"},
		{"fn", "function ${1:name}($2) {\n\t$0\n}"},
	},
	"python": {
		{"main", "if __name__ == \"__main__\":\n\t${1:main()}$0"},
		{"def", "def ${1:name}($2):\n\t${0:pass}"},
	},
}

// postfixTemplates are the postfix templates, by language.
var postfixTemplates = map[string][]codeTemplate{
	"go": {
		{"if", "if $EXPR {\n\t$0\n}"},
		{"not", "!$EXPR$0"},
		{"nil", "if $EXPR == nil {\n\t$0\n}"},
		{"nn", "if $EXPR != nil {\n\t$0\n}"},
		{"for", "for ${1:_}, ${2:v} := range $EXPR {\n\t$0\n}"},
		{"forr", "for ${1:i} := len($EXPR) - 1; $1 >= 0; $1-- {\n\t$0\n}"},
		{"var", "${1:v} := $EXPR$0"},
		{"return", "return $EXPR$0"},
		{"err", "if err := $EXPR; err != nil {\n\t$FAIL\n}$0"},
	},
	"typescript": {
		{"if", "if ($EXPR) {\n\t$0\n}"},
		{"not", "!$EXPR$0"},
		{"var", "let ${1:v} = $EXPR;$0"},
		{"const", "const ${1:v} = $EXPR;$0"},
		{"log", "console.log($EXPR);$0"},
		{"return", "return $EXPR;$0"},
	},
	"python": {
		{"if", "if $EXPR:\n\t$0"},
		{"not", "not $EXPR$0"},
		{"for", "for ${1:item} in $EXPR:\n\t$0"},
		{"print", "print($EXPR)$0"},
		{"return", "return $EXPR$0"},
	},
	"rust": {
		{"if", "if $EXPR {\n\t$0\n}"},
		{"match", "match $EXPR {\n\t$0\n}"},
		{"let", "let ${1:v} = $EXPR;$0"},
		{"return", "return $EXPR;$0"},
	},
}

// templateLanguage is the language whose built-in templates lang uses:
// JavaScript and the JSX dialects share TypeScript's.
func templateLanguage(lang string) string {
	switch lang {
	case "javascript", "tsx", "jsx":
		return "typescript"
	}
	return lang
}

// resolveTemplates reads the settings' templates: each language's valid
// ones over the enabled extension packs' snippets, over the built-in
// ones, and templateErr the first one that is not valid ("" none), for a
// notice.
func (st *settingsState) resolveTemplates() {
	st.templates, st.templateErr = map[string][]codeTemplate{}, ""
	for lang, set := range liveTemplates {
		st.templates[lang] = slices.Clone(set)
	}
	for lang, set := range st.packTemplates() {
		for _, t := range set {
			st.templates[lang] = putTemplate(st.templates[lang], t)
		}
	}
	for _, lang := range slices.Sorted(maps.Keys(st.cfg.Templates)) {
		set := st.cfg.Templates[lang]
		for _, key := range slices.Sorted(maps.Keys(set)) {
			if err := validTemplate(key, set[key]); err != nil {
				if st.templateErr == "" {
					st.templateErr = lang + " " + key + ": " + err.Error()
				}
				continue
			}
			st.templates[lang] = putTemplate(st.templates[lang], codeTemplate{key: key, body: set[key]})
		}
	}
}

// putTemplate is set with t in it, replacing one of t's abbreviation.
func putTemplate(set []codeTemplate, t codeTemplate) []codeTemplate {
	return append(slices.DeleteFunc(set, func(o codeTemplate) bool { return o.key == t.key }), t)
}

// liveTemplatesFor is lang's live templates (built-in under a dialect's
// language, then the user's for lang itself).
func (s *State) liveTemplatesFor(lang string) []codeTemplate {
	all := s.settings.templates
	if all == nil { // settings not applied yet
		all = liveTemplates
	}
	set := slices.Clone(all[templateLanguage(lang)])
	if base := templateLanguage(lang); base != lang {
		for _, t := range all[lang] {
			set = putTemplate(set, t)
		}
	}
	return set
}

// validTemplate reports why a template written in the settings is not
// one: its abbreviation must be a word, its body a snippet whose ${…}
// close.
func validTemplate(key, body string) error {
	first, _ := utf8.DecodeRuneInString(key)
	if key == "" || unicode.IsDigit(first) || strings.ContainsFunc(key, func(r rune) bool { return !buffer.WordRune(r) }) {
		return errors.New("the abbreviation is not a word")
	}
	if strings.TrimSpace(body) == "" {
		return errors.New("the body is empty")
	}
	depth := 0
	for i := 0; i < len(body); i++ {
		switch {
		case body[i] == '\\':
			i++
		case body[i] == '$' && i+1 < len(body) && body[i+1] == '{':
			depth++
			i++
		case body[i] == '}' && depth > 0:
			depth--
		}
	}
	if depth != 0 {
		return errors.New("a ${ is not closed")
	}
	return nil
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
	set := postfixTemplates[templateLanguage(lang)]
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
			if dir := path.Dir(file); !strings.HasSuffix(file, ".go") || from == "" && dir != own || from != "" && !strings.HasSuffix("/"+from, "/"+dir) {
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
