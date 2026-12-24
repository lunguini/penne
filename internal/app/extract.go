package app

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/symbols"
)

// Extract Variable and Extract Function, as one goes through them: with
// nothing selected the expressions (statements) around the caret are
// offered, from the smallest out; the server extracts; then the new name
// is selected wherever the extraction put it, and typing names it (a
// snippetSession with naming set), Enter keeps it. A variable's name is
// first guessed from its expression.

// isExtraction reports a server's action that gives code a new name.
func isExtraction(kind string) bool { return kindUnder(kind, protocol.CodeActionKindRefactorExtract) }

// kindUnder reports whether kind is parent or one under it.
func kindUnder(kind string, parent protocol.CodeActionKind) bool {
	return kind == string(parent) || strings.HasPrefix(kind, string(parent)+".")
}

// extract runs Extract Variable or Extract Function (id) on the selection,
// else on what the user picks of the code around the caret.
func (s *State) extract(id string, fx flatte.Effects[State]) {
	f := s.currentFile()
	if !f.ready() || f.doc.Multi() || hasSelection(f.doc) {
		s.askActions(refactorAsks[id], fx)
		return
	}
	v, file := f.doc, f.openFile
	sels, _ := v.Sels()
	source, lang, at, version, pane := v.Text().String(), f.lang, v.Cursor(), v.Version(), s.pane
	around := symbols.ExpressionsAt
	if id == mExtractFunction {
		around = symbols.StatementsAt
	}
	flatte.Latest(fx, "refactor.around", func(context.Context) ([]symbols.Span, error) { return around(lang, source, at), nil },
		func(s *State, spans []symbols.Span, _ error) {
			if !s.samePlace(file, v, file.path, version, pane, sels) {
				return
			}
			if len(spans) == 0 { // the server may still find something
				s.askActions(refactorAsks[id], fx)
				return
			}
			s.closeCompletion()
			seq, _ := s.openQuickFix(f, actionAsk{caption: commandOf(id).label, apply: true})
			picks := make([]fixAction, len(spans))
			for i, span := range spans {
				picks[i] = fixAction{title: codeSummary(v.Text(), span), icon: layout.IconBraces, code: true, run: func(s *State, fx flatte.Effects[State]) {
					v.Select(span.From, span.To)
					s.askActions(refactorAsks[id], fx)
				}}
			}
			s.quickFixesAnswered(seq, nil, picks, nil, fx)
		})
}

// codeSummary is the code of span on one line, cut when long.
func codeSummary(text buffer.Text, span symbols.Span) string {
	const most = 60
	line := text.Line(span.From.Line)
	if span.To.Line == span.From.Line {
		line = line[:span.To.Col]
	}
	out, cut := strings.TrimSpace(line[span.From.Col:]), span.To.Line > span.From.Line
	if r := []rune(out); len(r) > most {
		out, cut = string(r[:most]), true
	}
	if cut {
		out += " …"
	}
	return out
}

// extraction is an extract action about to be applied to file: the name it
// introduces, and where the caret was.
type extraction struct {
	file  *openFile
	name  string
	caret buffer.Pos
}

// planExtraction finds the name an extract action introduces in origin
// and, for a variable, gives it one guessed from the expression selected;
// it returns the edit to apply. The name is one the edit writes and the
// file has nowhere; ok is false when there is none.
func (s *State) planExtraction(a lsp.CodeAction, edit lsp.WorkspaceEdit, origin *openFile) (lsp.WorkspaceEdit, extraction, bool) {
	at := slices.IndexFunc(edit.Files, func(fe lsp.FileEdit) bool { return s.uriPath(fe.URI) == origin.path })
	if at < 0 {
		return edit, extraction{}, false
	}
	text, v := origin.doc.Text(), s.viewForFile(origin)
	name := newName(edit.Files[at].Edits, text)
	if name == "" {
		return edit, extraction{}, false
	}
	x := extraction{file: origin, name: name, caret: v.Cursor()}
	if !strings.Contains(a.Kind, "variable") && !strings.Contains(a.Kind, "constant") {
		return edit, x, true
	}
	guess := suggestedName(v.SelectedText())
	if guess == "" || hasWord(text, guess) {
		return edit, x, true
	}
	x.name = guess
	out := lsp.WorkspaceEdit{Files: slices.Clone(edit.Files)}
	for i, fe := range out.Files {
		fe.Edits = slices.Clone(fe.Edits)
		for k := range fe.Edits {
			fe.Edits[k].NewText = replaceWord(fe.Edits[k].NewText, name, guess)
		}
		out.Files[i] = fe
	}
	return out, x, true
}

// newName is the name edits introduce to text: a word they write that text
// does not have, one that reads as a server's stand-in first, then one
// written more than once.
func newName(edits []lsp.TextEdit, text buffer.Text) string {
	count := map[string]int{}
	var words []string
	for _, e := range edits {
		eachWord(e.NewText, func(from, to int) {
			w := e.NewText[from:to]
			if r, _ := utf8.DecodeRuneInString(w); unicode.IsDigit(r) {
				return
			}
			if count[w]++; count[w] == 1 {
				words = append(words, w)
			}
		})
	}
	rank := func(w string) int {
		low := strings.ToLower(w)
		for _, stand := range []string{"new", "extracted", "var_name", "fun_name", "const_name"} {
			if strings.HasPrefix(low, stand) {
				return 0
			}
		}
		if count[w] > 1 {
			return 1
		}
		return 2
	}
	slices.SortStableFunc(words, func(a, b string) int { return rank(a) - rank(b) })
	for _, w := range words {
		if rank(w) > 1 {
			break
		}
		if !hasWord(text, w) {
			return w
		}
	}
	return ""
}

// eachWord calls f with the bounds of each word of text.
func eachWord(text string, f func(from, to int)) {
	for i := 0; i < len(text); {
		if to := wordEnd(text, i); to > i {
			f(i, to)
			i = to
			continue
		}
		_, n := utf8.DecodeRuneInString(text[i:])
		i += n
	}
}

// hasWord reports whether text has word as a whole word.
func hasWord(text buffer.Text, word string) bool {
	for i := range text.Lines() {
		if line := text.Line(i); strings.Contains(line, word) && len(wordPlaces(line, word)) > 0 {
			return true
		}
	}
	return false
}

// wordPlaces is where word starts, as a whole word, in line.
func wordPlaces(line, word string) []int {
	var out []int
	eachWord(line, func(from, to int) {
		if line[from:to] == word {
			out = append(out, from)
		}
	})
	return out
}

// replaceWord is text with each whole word old become name.
func replaceWord(text, old, name string) string {
	places := wordPlaces(text, old)
	for _, at := range slices.Backward(places) {
		text = text[:at] + name + text[at+len(old):]
	}
	return text
}

// suggestedName is a name for the value of expr, from the last name it
// calls or selects: "total" for c.GetTotal(x), "item" for c.items[0]. ""
// for an operation, a literal, a bare name, or a word the languages keep.
func suggestedName(expr string) string {
	expr = strings.TrimSpace(expr)
	indexed := strings.HasSuffix(expr, "]")
	for strings.HasSuffix(expr, ")") || strings.HasSuffix(expr, "]") {
		depth, i := 0, len(expr)-1
		for ; i >= 0; i-- {
			if strings.IndexByte(")]", expr[i]) >= 0 {
				depth++
			} else if strings.IndexByte("([", expr[i]) >= 0 {
				if depth--; depth == 0 {
					break
				}
			}
		}
		if i <= 0 {
			return ""
		}
		expr = expr[:i]
	}
	start := wordStart(expr, len(expr))
	name := expr[start:]
	depth := 0
	for _, r := range expr[:start] { // names and calls joined by selections only
		switch {
		case r == '(' || r == '[':
			depth++
		case r == ')' || r == ']':
			depth--
		case depth == 0 && !buffer.WordRune(r) && !strings.ContainsRune(".:>-?!&*", r):
			return ""
		}
	}
	for _, verb := range []string{"get_", "new_", "Get", "New", "get", "new"} {
		if rest, ok := strings.CutPrefix(name, verb); ok && rest != "" && (strings.HasSuffix(verb, "_") || unicode.IsUpper(rune(rest[0]))) {
			name = rest
			break
		}
	}
	if one, ok := strings.CutSuffix(name, "s"); ok && indexed && len(one) > 1 && !strings.HasSuffix(one, "s") {
		name = one
	}
	name = lowerFirst(name)
	if !isName(name) || slices.Contains(keptWords, name) || name == expr {
		return ""
	}
	return name
}

// lowerFirst is name as a variable begins: its first capitals small, but
// the one a next word starts with ("URLPath" is "urlPath").
func lowerFirst(name string) string {
	r := []rune(name)
	for i := range r {
		if !unicode.IsUpper(r[i]) || i > 0 && i+1 < len(r) && unicode.IsLower(r[i+1]) {
			break
		}
		r[i] = unicode.ToLower(r[i])
	}
	return string(r)
}

// keptWords are the words a guessed name must not be: keywords and
// predeclared names of the languages servers extract in.
var keptWords = strings.Fields(`append as async await bool break byte cap case catch chan class clear close complex const continue copy crate def default
	defer del delete do dyn elif else enum error except export extends false finally float fn for from func function go goto if impl import in int interface
	is iter lambda len let list loop make map match max min mod move mut new nil none not null object of or package panic pass print println pub raise range real
	recover ref return rune select self set static str string struct super switch this throw trait true try tuple type typeof union uint unsafe use var void where while with yield`)

// startNaming selects x's name wherever the extraction wrote it, the place
// nearest the caret first: typing names them all, Enter or Escape ends it.
// before is the text the extraction was made in.
func (s *State) startNaming(x extraction, before buffer.Text) {
	f := s.currentFile()
	if f.openFile != x.file || !f.ready() || s.focused() != PaneEditor {
		return
	}
	e, ok := editor.EditBetween(before, f.doc.Text())
	if !ok {
		return
	}
	var marks []editor.Mark
	for i := e.From; i < e.From+e.Lines; i++ {
		for _, col := range wordPlaces(f.doc.Line(i), x.name) {
			marks = append(marks, editor.Mark{From: buffer.Pos{Line: i, Col: col}, To: buffer.Pos{Line: i, Col: col + len(x.name)}})
		}
	}
	if len(marks) == 0 {
		return
	}
	caret := f.doc.Cursor().Line // where the edit moved it
	away := func(m editor.Mark) int { return max(m.From.Line-caret, caret-m.From.Line) }
	slices.SortStableFunc(marks, func(a, b editor.Mark) int { return away(a) - away(b) })
	stop := make([]int, len(marks))
	for i := range stop {
		stop[i] = i
	}
	s.endSnippet()
	s.closeCompletion()
	f.doc.SetMarks(marks)
	s.snippet = &snippetSession{view: f.doc, path: f.path, pane: s.pane, version: f.doc.Version(), stops: [][]int{stop}, naming: true}
	f.doc.SelectMarks(stop)
	s.ensureVisible()
}
