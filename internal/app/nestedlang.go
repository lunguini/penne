package app

import (
	"strings"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

// langAt is the language at a caret at pos: in a file that holds others (a
// component's script, style and expressions) the one there, else the
// file's. What typing, commenting and completing do goes by it. The file's
// colors answer for their own language; made for another, they are not
// asked.
func (f *openFile) langAt(pos buffer.Pos) string {
	if f.colors != nil && f.colors.Language() == f.lang {
		return f.colors.LanguageAt(pos)
	}
	return f.lang
}

// nestedAt is the nested range around a caret at pos, as far as it goes in
// the piece of the file it is colored with.
func (f *openFile) nestedAt(pos buffer.Pos) (syntax.Nested, bool) {
	if f.colors == nil {
		return syntax.Nested{}, false
	}
	return f.colors.NestedAt(pos)
}

// lineLang is the language line is commented in: that of its first
// character, so a script's end tag is the template's.
func (f *openFile) lineLang(line int) string {
	text := f.doc.Line(line)
	at := buffer.Pos{Line: line, Col: len(text) - len(strings.TrimLeft(text, " \t"))}
	if n, ok := f.nestedAt(at); ok && at == n.End {
		return f.lang
	}
	return f.langAt(at)
}

// nestedLines is lines, the file's from line first, with what is outside n
// blank, for a reader of n's language alone.
func nestedLines(lines []string, first int, n syntax.Nested) []string {
	n.Start.Line -= first
	n.End.Line -= first
	if n.Start.Line < 0 {
		n.Start = buffer.Pos{}
	}
	return strings.Split(syntax.Mask(lines, n), "\n")
}
