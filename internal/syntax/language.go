package syntax

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/lunguini/penne/internal/lang"
)

// What a language is said to be is in its folder (internal/lang); here are
// the questions asked of it by name, and which grammar and folder a file or
// a name stands for.

// LineComment returns the language's line-comment prefix, when it has one.
func LineComment(language string) (string, bool) {
	c := lang.For(language).Comments.LineComment
	return string(c), c != ""
}

// BlockComment returns the language's block-comment delimiters, when it
// has them.
func BlockComment(language string) (open, close string, ok bool) {
	return lang.For(language).BlockComment()
}

// Pair is an opener and the closer typed with it: brackets, quotes.
type Pair = lang.Pair

// Pairs is what a language does with brackets and quotes as they are typed.
type Pairs = lang.Pairs

// Kinds of text a pair's NotIn names.
const (
	InString  = lang.InString
	InComment = lang.InComment
)

// PairsFor is language's bracket and quote pairs. The lists are not the
// caller's to change.
func PairsFor(language string) Pairs { return lang.For(language).Pairs() }

// Indent is how a language's lines open a block.
type Indent = lang.Indent

// IndentFor is language's indentation rules: none for plain text and
// Markdown, whose lines keep their indentation as they are.
func IndentFor(language string) Indent { return lang.For(language).Indentation() }

// Closing is the closer typed with the bracket open, or 0 when open is not
// one.
func Closing(open rune) rune {
	switch open {
	case '{':
		return '}'
	case '[':
		return ']'
	case '(':
		return ')'
	}
	return 0
}

// DisplayName is how a language is named to people (the status bar): the
// grammar's name as editors spell it, "Plain Text" for none.
func DisplayName(language string) string {
	if language == "" || language == PlainText || lang.Now().Has(language) {
		return lang.For(language).Name
	}
	return strings.ToUpper(language[:1]) + language[1:]
}

// plainText reports files that are prose, whatever a grammar claims:
// .txt is vim's help format to tree-sitter, but a notes file anywhere else.
func plainText(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".txt" || ext == ".log"
}

// Language returns the language path's text is taken for, by its name, and
// false for none. It builds no grammar. What the user's folders claim goes
// first; then the languages' whole names and patterns over the grammars'
// detection, which knows most names and endings; and their endings where it
// found nothing (it sees none in a dotfile, and does not know .jsonc or
// .plist) or matched a grammar by the same ending (it gives .conf to
// Hyprlang, where an INI file is far likelier). A file it knows by name
// (nginx.conf) keeps its answer.
func Language(path string) (string, bool) {
	langs := lang.Now()
	if own := langs.Claimed(path); own != "" {
		return ResolveLanguage(own)
	}
	if plainText(path) {
		return "", false
	}
	if named := langs.NamedFile(path); named != "" {
		return ResolveLanguage(named)
	}
	e := grammars.DetectLanguage(path)
	if by, ext := langs.Suffixed(path); by != "" &&
		(e == nil || slices.ContainsFunc(e.Extensions, func(claimed string) bool { return strings.EqualFold(claimed, ext) })) {
		return ResolveLanguage(by)
	}
	if e = highlighted(e); e != nil {
		return e.Name, true
	}
	return "", false
}

// ResolveLanguage returns the canonical name for a language's name or
// alias. Plain Text is a valid explicit choice; unknown names are not.
func ResolveLanguage(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if strings.EqualFold(name, PlainText) || strings.EqualFold(name, "plain text") {
		return PlainText, true
	}
	langs := lang.Now()
	if id := strings.ToLower(name); langs.Has(id) {
		return id, true // with a grammar or without, before another's alias (Terraform's is HCL's)
	}
	if e := highlighted(grammars.DetectLanguageByName(name)); e != nil && name != "" {
		return e.Name, true
	}
	id := langs.Named(name)
	return id, id != ""
}

// Grammar is the grammar language is read with, nil for none.
func Grammar(language string) *grammars.LangEntry { return grammarIn(lang.Now(), language) }

func grammarIn(langs *lang.Set, language string) *grammars.LangEntry {
	language = strings.TrimSpace(language)
	if language == "" || language == PlainText {
		return nil
	}
	if g := langs.For(language).Grammar; g != "" {
		language = g
	}
	return highlighted(grammars.DetectLanguageByName(language))
}

func highlighted(e *grammars.LangEntry) *grammars.LangEntry {
	if e == nil || e.HighlightQuery == "" {
		return nil
	}
	return e
}
