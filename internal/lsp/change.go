package lsp

import (
	"strings"
	"unicode/utf8"

	"github.com/lunguini/penne/internal/buffer"
)

// Change is one incremental replacement of the document last sent to the
// server: the text in Range (LSP coordinates of that document) became Text.
type Change struct {
	Range Range
	Text  string
}

// ChangeBetween is how after differs from before: the lines buffer.Diff
// finds changed, refined to the bytes the first and last changed lines
// share, as one replacement in before's coordinates. Text is LF-joined,
// as the server sees documents. Versions of one text share their unchanged
// chunks, so the cost follows the change, not the file.
func ChangeBetween(before, after buffer.Text) (Change, bool) {
	from, oldEnd, newEnd, same := buffer.Diff(before, after)
	if same {
		return Change{}, false
	}
	lines := func(t buffer.Text, a, b int) string {
		parts := make([]string, 0, b-a)
		for i := a; i < b; i++ {
			parts = append(parts, t.Line(i))
		}
		return strings.Join(parts, "\n")
	}
	switch {
	case oldEnd == from: // lines inserted before old line from
		text := lines(after, from, newEnd)
		if from < before.Lines() {
			return Change{Range: Range{Start: Position{Line: uint32(from)}, End: Position{Line: uint32(from)}}, Text: text + "\n"}, true
		}
		// After the last line: the insertion point is its end, and the new
		// lines follow its (new) line break.
		last, col := before.Lines()-1, before.Line(before.Lines()-1)
		at := Position{Line: uint32(last), Character: UTF16Column(col, len(col))}
		return Change{Range: Range{Start: at, End: at}, Text: "\n" + text}, true

	case newEnd == from: // old lines [from, oldEnd) deleted
		if oldEnd < before.Lines() {
			return Change{Range: Range{Start: Position{Line: uint32(from)}, End: Position{Line: uint32(oldEnd)}}, Text: ""}, true
		}
		// Through the end: from the end of the line before them to the end
		// of the last one (a position on a line past the text is not ours
		// to send).
		first := max(from-1, 0)
		col := before.Line(first)
		start := Position{Line: uint32(first), Character: UTF16Column(col, len(col))}
		last := before.Line(before.Lines() - 1)
		return Change{Range: Range{Start: start, End: Position{Line: uint32(before.Lines() - 1), Character: UTF16Column(last, len(last))}}, Text: ""}, true
	}

	first, last := before.Line(from), before.Line(oldEnd-1)
	newFirst, newLast := after.Line(from), after.Line(newEnd-1)
	prefix := commonPrefix(first, newFirst)
	// The suffix shares a line with the prefix wherever a side kept to
	// one line; it must stay clear of it there.
	limit := len(last)
	if oldEnd-1 == from {
		limit = min(limit, len(first)-prefix)
	}
	if newEnd-1 == from {
		limit = min(limit, len(newFirst)-prefix)
	}
	suffix := commonSuffix(last, newLast, max(limit, 0))
	start := Position{Line: uint32(from), Character: UTF16Column(first, prefix)}
	end := Position{Line: uint32(oldEnd - 1), Character: UTF16Column(last, len(last)-suffix)}
	text := newFirst[prefix:]
	for i := from + 1; i < newEnd; i++ {
		text += "\n" + after.Line(i)
	}
	text = strings.TrimSuffix(text, newLast[len(newLast)-suffix:])
	return Change{Range: Range{Start: start, End: end}, Text: text}, true
}

// commonPrefix is the byte length of the longest run of equal bytes at the
// starts of a and b, ending on a rune boundary of both.
func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	for n > 0 && (!boundary(a, n) || !boundary(b, n)) {
		n--
	}
	return n
}

// commonSuffix is the byte length of the longest run of equal bytes at the
// ends of a and b, at most limit long and starting on a rune boundary of
// both.
func commonSuffix(a, b string, limit int) int {
	n := 0
	for n < limit && n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	for n > 0 && (!boundary(a, len(a)-n) || !boundary(b, len(b)-n)) {
		n--
	}
	return n
}

// boundary reports whether i is the first byte of a rune in s, or its end.
func boundary(s string, i int) bool { return i >= len(s) || utf8.RuneStart(s[i]) }
