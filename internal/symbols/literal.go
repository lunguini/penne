package symbols

import (
	"strings"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/buffer"
)

// Text kinds LiteralAt names.
const (
	LiteralString  = "string"
	LiteralComment = "comment"
)

// LiteralAt is what pos (a caret) is in by lang's syntax tree: a comment,
// a string, or "" for code (also where the language does not parse here).
func LiteralAt(lang, source string, pos buffer.Pos) string {
	s := newStepsAt(lang, source, pos)
	defer s.release()
	if s.root == nil || pos.Line >= len(s.lines) {
		return ""
	}
	from := pos
	if from.Col > 0 {
		from.Col-- // the character before the caret: a comment's last letter
	}
	return s.literalKind(s.root.NamedDescendantForPointRange(s.point(from), s.point(pos)))
}

// literalKind is "comment" or "string" when n is, or is in, one.
func (s *steps) literalKind(n *gotreesitter.Node) string {
	for ; n != nil; n = n.Parent() {
		kind := n.Type(s.lang)
		switch {
		case strings.Contains(kind, "comment"):
			return LiteralComment
		case strings.Contains(kind, "string") || kind == "char_literal" || kind == "character_literal" || kind == "rune_literal":
			return LiteralString
		}
	}
	return ""
}

// OpenerOf is where the bracket that the closer at pos (one of "})]")
// opens, by lang's syntax tree, and by counting brackets back from pos
// where the tree has no pair (a language without a grammar here, a parse
// error). ok is false when nothing opens it.
func OpenerOf(lang, source string, pos buffer.Pos) (buffer.Pos, bool) {
	s := newStepsAt(lang, source, pos)
	defer s.release()
	if pos.Line >= len(s.lines) || pos.Col >= len(s.lines[pos.Line]) {
		return buffer.Pos{}, false
	}
	closer := s.lines[pos.Line][pos.Col]
	open := map[byte]string{'}': "{", ')': "(", ']': "["}[closer]
	if open == "" {
		return buffer.Pos{}, false
	}
	if s.root != nil {
		leaf := s.root.DescendantForPointRange(s.point(pos), s.point(buffer.Pos{Line: pos.Line, Col: pos.Col + 1}))
		if leaf != nil && leaf.Type(s.lang) == string(closer) {
			if parent := leaf.Parent(); parent != nil {
				for i := 0; i < parent.ChildCount(); i++ {
					if c := parent.Child(i); c != nil && c.Type(s.lang) == open {
						at := c.StartPoint()
						return buffer.Pos{Line: int(at.Row), Col: int(at.Column)}, true
					}
				}
			}
		}
	}
	depth := 0
	for l := pos.Line; l >= 0; l-- {
		line := s.lines[l]
		if l == pos.Line {
			line = line[:pos.Col]
		}
		for c := len(line) - 1; c >= 0; c-- {
			switch line[c] {
			case closer:
				depth++
			case open[0]:
				if depth == 0 {
					return buffer.Pos{Line: l, Col: c}, true
				}
				depth--
			}
		}
	}
	return buffer.Pos{}, false
}
