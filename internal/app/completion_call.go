package app

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// Completing a function or a method writes its call: the parentheses, the
// caret between them with its parameters shown, or after them when it
// takes none. gopls, rust-analyzer and clangd write the call themselves
// (a snippet) and know where a function value is wanted instead; the
// TypeScript server and pyright name the function only, so Penne adds the
// parentheses there but where the code around says a value is meant.

// completedCall is it as accepting it writes it, at the place of its edit:
// before and after are the line's text either side of what it replaces,
// signature what is known of its parameters. inside: the caret goes
// between the parentheses.
func completedCall(it completionItem, lang, before, after, signature string) (text string, stops []tabStop, inside bool) {
	text, stops = it.edit.text, it.stops
	if it.kind != kindFunction && it.kind != kindMethod || it.template {
		return text, stops, false
	}
	open := strings.IndexByte(text, '(')
	if open < 0 {
		if strings.HasPrefix(after, "(") || !it.server || !addsCalls(lang) || wantsFunction(before) {
			return text, stops, false
		}
		if takesNothing(signature, text) {
			return text + "()", nil, false
		}
		return text + "()", callStops(len(text)), true
	}
	end := closingParen(text, open)
	if end < 0 || !isName(lastWord(text[:open])) || slices.ContainsFunc(stops, func(st tabStop) bool { return st.n != 0 && st.from <= open }) {
		return text, stops, false // more than a call: the server's own snippet
	}
	if strings.HasPrefix(after, "(") {
		return text[:open], nil, false // the call is there already
	}
	if end == open+1 && !slices.ContainsFunc(stops, func(st tabStop) bool { return st.n != 0 }) {
		return text, stops, false // it takes nothing
	}
	if end != len(text)-1 {
		return text, stops, true
	}
	return text[:open] + "()", callStops(open), true // the parameters are shown beside, not written in
}

// callStops are the stops of a call whose "(" is at open: between the
// parentheses, then after them.
func callStops(open int) []tabStop {
	return []tabStop{{n: 1, from: open + 1, to: open + 1}, {n: 0, from: open + 2, to: open + 2}}
}

// closingParen is where the parenthesis at open closes (-1: it does not).
func closingParen(text string, open int) int {
	depth := 0
	for i := open; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

func lastWord(text string) string { return text[wordStart(text, len(text)):] }

// takesNothing reports a signature that says name has no parameters (""
// says nothing).
func takesNothing(signature, name string) bool {
	_, rest, ok := strings.Cut(signature, lastWord(name)+"(")
	if !ok {
		return false
	}
	params, _, ok := strings.Cut(rest, ")")
	params = strings.TrimSpace(params)
	return ok && (params == "" || params == "self" || params == "cls")
}

// wantsFunction reports a place where a function's name is likely meant,
// not its call: an import, a decorator, a component, a bare name handed to
// a call.
func wantsFunction(before string) bool {
	head := strings.TrimSpace(before)
	for _, word := range []string{"import ", "import{", "from ", "export {", "export{", "@"} {
		if strings.HasPrefix(head+" ", word) {
			return true
		}
	}
	switch last, _ := utf8.DecodeLastRuneInString(head); last {
	case '(', ',', '<', '{':
		return true
	}
	return head != "" && strings.HasSuffix(before, " ") && slices.Contains([]string{"typeof", "new", "instanceof", "function", "def", "class", "extends"}, lastWord(head))
}

// completionSignature is what the popup knows of item i's parameters.
func (c *completion) completionSignature(i int) string {
	out := c.items[i].detail
	if c.panel.item == i && c.panel.ready {
		out += "\n" + c.panel.signature
	}
	return out
}

// atEachCaret is text and its stops as a replacement at several carets,
// where no session starts: each caret goes to the first stop.
func atEachCaret(r editor.Replacement, text string, stops []tabStop, inside bool) editor.Replacement {
	if r.Text = text; inside {
		if i := slices.IndexFunc(stops, func(st tabStop) bool { return st.n == 1 }); i >= 0 {
			r.Back = len(text) - stops[i].to
		}
	}
	return r
}

// showParameters shows the parameters of the call the caret was just put
// in, and nothing when the server has none to show.
func (s *State) showParameters(fx flatte.Effects[State]) {
	s.closeDocInfo()
	if s.servingService(s.currentFile().openFile) != nil {
		s.askInfo(docSignature, true, fx)
	}
}

// indentSnippet is a snippet's lines indented as the line it goes in, its
// tabs (a level, in a server's snippet) written as unit.
func indentSnippet(snippet string, text buffer.Text, at buffer.Pos, unit string) string {
	if !strings.Contains(snippet, "\n") || at.Line >= text.Lines() {
		return snippet
	}
	return strings.ReplaceAll(reindentText(snippet, "\t", unit), "\n", "\n"+editor.Indent(text.Line(at.Line), at.Col))
}

// addsCalls reports whether lang's server names a function without its call.
func addsCalls(lang string) bool {
	server := described(lang).Server
	return server != nil && server.AddCalls
}
