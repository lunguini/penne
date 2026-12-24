package app

import (
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/syntax"
)

type surroundTemplate struct {
	label      string
	body       string
	indentExpr bool
}

// surroundTemplates are Surround With's choices for lang: the language's
// own, the usual pairs and those an enabled pack adds, a region comment
// in the language's comment, and a tag in markup.
func (s *State) surroundTemplates(lang string) []surroundTemplate {
	var language []surroundTemplate
	switch templateLanguage(lang) {
	case "go":
		language = []surroundTemplate{
			{"if…", "if ${1:condition} {\n\t$EXPR\n}$0", true},
			{"if err != nil", "if err != nil {\n\t$EXPR\n}$0", true},
			{"for…", "for ${1:i} := 0; $1 < ${2:n}; $1++ {\n\t$EXPR\n}$0", true},
			{"func…", "func ${1:name}() {\n\t$EXPR\n}$0", true},
			{"block {}", "{\n\t$EXPR\n}$0", true},
		}
	case "typescript":
		language = []surroundTemplate{
			{"if…", "if (${1:condition}) {\n\t$EXPR\n}$0", true},
			{"try / catch", "try {\n\t$EXPR\n} catch (${1:error}) {\n\t$0\n}", true},
			{"for…", "for (let ${1:i} = 0; $1 < ${2:n}; $1++) {\n\t$EXPR\n}$0", true},
			{"function…", "function ${1:name}($2) {\n\t$EXPR\n}$0", true},
		}
	case "python":
		language = []surroundTemplate{
			{"if…", "if ${1:condition}:\n\t$EXPR\n$0", true},
			{"try / except", "try:\n\t$EXPR\nexcept ${1:Exception} as ${2:error}:\n\t$0", true},
			{"with…", "with ${1:context}:\n\t$EXPR\n$0", true},
			{"for…", "for ${1:item} in ${2:items}:\n\t$EXPR\n$0", true},
		}
	case "rust":
		language = []surroundTemplate{
			{"if…", "if ${1:condition} {\n\t$EXPR\n}$0", true},
			{"loop", "loop {\n\t$EXPR\n}$0", true},
			{"block {}", "{\n\t$EXPR\n}$0", true},
		}
	}

	templates := append([]surroundTemplate(nil), language...)
	templates = append(templates,
		surroundTemplate{"quotes \"\"", "\"${1:$EXPR}\"$0", false},
		surroundTemplate{"parentheses ()", "(${1:$EXPR})$0", false},
		surroundTemplate{"square brackets []", "[${1:$EXPR}]$0", false},
		surroundTemplate{"braces {}", "{${1:$EXPR}}$0", false},
	)
	for _, p := range s.settings.packPairs(lang) {
		pair := p[0] + p[1]
		if slices.ContainsFunc(templates, func(t surroundTemplate) bool { return strings.HasSuffix(t.label, " "+pair) }) {
			continue
		}
		templates = append(templates, surroundTemplate{"pair " + pair, snippetEscaper.Replace(p[0]) + "${1:$EXPR}" + snippetEscaper.Replace(p[1]) + "$0", false})
	}
	if comment, ok := s.lineComment(lang); ok {
		templates = append(templates, surroundTemplate{
			label:      "region comment",
			body:       comment + " region\n\t$EXPR\n" + comment + " endregion$0",
			indentExpr: true,
		})
	} else if open, close, ok := s.blockComment(lang); ok {
		templates = append(templates, surroundTemplate{
			label:      "region comment",
			body:       open + " region " + close + "\n\t$EXPR\n" + open + " endregion " + close + "$0",
			indentExpr: true,
		})
	}
	switch strings.ToLower(lang) {
	case "html", "xml", "jsx", "tsx":
		templates = append(templates, surroundTemplate{"HTML/XML tag", "<${1:tag}>$EXPR</$1>$0", false})
	}
	return templates
}

// openSurroundWith offers live templates for the primary selection, or the
// non-indentation part of the current line.
func (s *State) openSurroundWith(fx flatte.Effects[State]) {
	f := s.currentFile()
	if !f.ready() || s.focused() != PaneEditor || s.activeOverlay() != overlayNone {
		return
	}
	sels, _ := f.doc.Sels()
	if len(sels) != 1 {
		s.notice = "Surround With needs one caret or selection"
		return
	}
	s.structureNow(f.openFile, fx)
	s.closeCompletion()
	seq, _ := s.openQuickFix(f, actionAsk{caption: "Surround With", none: "No surround templates here"})
	capturedFile, capturedPane, capturedVersion := f.openFile, s.pane, f.doc.Version()
	capturedSels := slices.Clone(sels)
	var actions []fixAction
	for _, template := range s.surroundTemplates(f.langAt(sels[0].Cursor)) {
		actions = append(actions, fixAction{title: template.label, icon: layout.IconBraces, run: func(s *State, fx flatte.Effects[State]) {
			current := s.currentFile()
			if !current.ready() {
				return
			}
			currentSels, _ := current.doc.Sels()
			if current.openFile != capturedFile || s.pane != capturedPane || current.doc.Version() != capturedVersion ||
				!slices.Equal(currentSels, capturedSels) {
				return
			}
			s.applySurround(current, template, capturedSels[0], fx)
		}})
	}
	s.quickFixesAnswered(seq, nil, actions, nil, fx)
}

func (s *State) applySurround(f *paneFileView, template surroundTemplate, selection editor.Sel, fx flatte.Effects[State]) {
	doc := f.doc
	from, to := selection.Range()
	text := doc.Text()
	var expr string
	prefixIndent := false
	if from != to {
		expr = text.Slice(from, to)
		if to.Col == 0 && to.Line > from.Line {
			expr = strings.TrimSuffix(expr, "\n")
		}
	} else {
		line := doc.Line(from.Line)
		indent := editor.Indent(line, len(line))
		from.Col = len(indent)
		to = buffer.Pos{Line: from.Line, Col: len(line)}
		expr = line[from.Col:to.Col]
		prefixIndent = line == ""
	}
	indent := s.surroundIndent(f.openFile, from.Line)
	unit := s.indentUnits().of(indent)
	if template.indentExpr {
		expr = indentSurroundExpr(expr, indent, unit)
	}
	inserted, stops := expandTemplate(template.body, indent, unit, expr)
	if prefixIndent {
		inserted = indent + inserted
	}
	edit := doc.ReplaceEach([]editor.Replacement{{From: from, To: to, Text: inserted}}, nil)
	s.afterFileEdit(f.openFile, edit, fx)
	s.startSnippet(f, from, inserted, stops)
	s.ensureVisible()
}

// surroundIndent uses cached syntax-tree folds on a blank line and falls
// back to the file's existing indentation.
func (s *State) surroundIndent(f *openFile, line int) string {
	raw := f.doc.Line(line)
	indent := editor.Indent(raw, len(raw))
	if strings.TrimSpace(raw) != "" || !f.structure.ready || f.structure.version != f.doc.Version() {
		return indent
	}
	best, span := editor.Fold{}, int(^uint(0)>>1)
	for _, fold := range f.structure.folds {
		if fold.Start < line && line <= fold.End && fold.End-fold.Start < span {
			best, span = fold, fold.End-fold.Start
		}
	}
	if span == int(^uint(0)>>1) {
		return indent
	}
	for i := line - 1; i > best.Start; i-- {
		candidate := f.doc.Line(i)
		if strings.TrimSpace(candidate) != "" {
			return editor.Indent(candidate, len(candidate))
		}
	}
	parent := f.doc.Line(best.Start)
	parentIndent := editor.Indent(parent, len(parent))
	return parentIndent + s.indentUnits().of(parentIndent)
}

func indentSurroundExpr(expr, indent, unit string) string {
	lines := strings.Split(expr, "\n")
	for i, line := range lines {
		if indent != "" && strings.HasPrefix(line, indent) {
			line = strings.TrimPrefix(line, indent)
		}
		if i > 0 {
			line = indent + unit + line
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// wrapSelectedPair is typing an opener over selections that are all
// non-empty: each is wrapped in the language's pair (its surrounding
// pairs) instead of replaced.
func wrapSelectedPair(v *editor.View, typed rune, pairs syntax.Pairs) (editor.Edit, bool) {
	i := slices.IndexFunc(pairs.Surround, func(p syntax.Pair) bool { return p.Open == string(typed) })
	if i < 0 {
		return editor.Edit{}, false
	}
	pair := pairs.Surround[i]
	sels, _ := v.Sels()
	if len(sels) == 0 || slices.ContainsFunc(sels, func(sel editor.Sel) bool { return sel.Empty() }) {
		return editor.Edit{}, false
	}
	text := v.Text()
	if len(sels) == 1 {
		from, to := sels[0].Range()
		last := text.Lines() - 1
		if from == (buffer.Pos{}) && to == (buffer.Pos{Line: last, Col: len(text.Line(last))}) {
			return editor.Edit{}, false // Select All is normally replaced, not wrapped
		}
	}
	replacements := make([]editor.Replacement, len(sels))
	for i, sel := range sels {
		from, to := sel.Range()
		replacements[i] = editor.Replacement{From: from, To: to, Text: pair.Open + text.Slice(from, to) + pair.Close}
	}
	return v.ReplaceEach(replacements, nil), true
}
