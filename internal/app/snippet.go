package app

import (
	"slices"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// Snippets: a language server's completion may be an LSP snippet, text
// with tab stops ($1, ${2:placeholder}, $0). Accepting one inserts its
// text (one undo step) and starts a snippetSession: the first stop is
// selected, Tab and ⇧Tab move between them, typing replaces a stop's
// placeholder (every place it repeats at once), and Esc, the caret
// leaving the stop, or undoing the insertion ends it. The stops are the
// view's editor.Marks, so they move with every edit.

// tabStop is one place of a snippet's stop n: bytes [from, to) of its
// text (the placeholder; empty for $n).
type tabStop struct{ n, from, to int }

// snippetText is an LSP snippet as plain text: tab stops and variables
// without a default drop out, a placeholder becomes its default text (a
// repeated $n its stop's), a choice its first option, and escapes their
// character.
func snippetText(snippet string) string {
	text, _ := parseSnippet(snippet)
	return text
}

// parseSnippet is snippet's text and its tab stops, in the order they
// close (a nested stop before the one holding it).
func parseSnippet(snippet string) (string, []tabStop) {
	text, stops := reduceSnippet(snippet, nil)
	defaults := map[int]string{}
	for _, st := range stops {
		if _, ok := defaults[st.n]; !ok && st.to > st.from {
			defaults[st.n] = text[st.from:st.to]
		}
	}
	for _, st := range stops {
		if st.from == st.to && defaults[st.n] != "" { // a repeated $n: it shows its stop's text too
			return reduceSnippet(snippet, defaults)
		}
	}
	return text, stops
}

// snippetReader reduces a snippet to text, noting its stops; defaults is
// the text a bare $n repeats.
type snippetReader struct {
	src      string
	b        strings.Builder
	stops    []tabStop
	defaults map[int]string
}

func reduceSnippet(snippet string, defaults map[int]string) (string, []tabStop) {
	r := &snippetReader{src: snippet, defaults: defaults}
	r.into(0, false)
	return r.b.String(), r.stops
}

// into writes the snippet from i, up to the "}" that ends a placeholder
// when nested; it returns the index after what it consumed.
func (r *snippetReader) into(i int, nested bool) int {
	src := r.src
	for i < len(src) {
		c := src[i]
		switch {
		case c == '\\' && i+1 < len(src) && strings.IndexByte(`$}\`, src[i+1]) >= 0:
			r.b.WriteByte(src[i+1])
			i += 2
		case c == '}' && nested:
			return i + 1
		case c == '$' && i+1 < len(src) && src[i+1] == '{':
			i = r.placeholder(i + 2)
		case c == '$' && i+1 < len(src) && isSnippetName(src[i+1]):
			i++ // $1 or $name
			start, digits := i, isDigit(src[i])
			for i < len(src) && (isDigit(src[i]) || !digits && isSnippetName(src[i])) {
				i++
			}
			if digits {
				r.stop(stopNumber(src[start:i]), func() { r.b.WriteString(r.defaults[stopNumber(src[start:i])]) })
			}
		default:
			r.b.WriteByte(c)
			i++
		}
	}
	return i
}

// stop notes stop n around what write writes.
func (r *snippetReader) stop(n int, write func()) {
	from := r.b.Len()
	write()
	r.stops = append(r.stops, tabStop{n: n, from: from, to: r.b.Len()})
}

// placeholder writes what ${...} from i (after "${") reduces to: ${1},
// ${1:default}, ${1|one,two|}, ${name:default} or a transform
// ${name/regex/format/}, which inserts nothing.
func (r *snippetReader) placeholder(i int) int {
	src := r.src
	start := i
	for i < len(src) && isSnippetName(src[i]) {
		i++
	}
	if i >= len(src) {
		return i
	}
	name := src[start:i]
	numbered := name != "" && isDigit(name[0])
	switch src[i] {
	case ':':
		if !numbered {
			return r.into(i+1, true)
		}
		end := i
		r.stop(stopNumber(name), func() { end = r.into(i+1, true) })
		return end
	case '|':
		end := i
		r.stop(stopNumber(name), func() { end = r.choice(i + 1) })
		return end
	case '}':
		if numbered {
			r.stop(stopNumber(name), func() { r.b.WriteString(r.defaults[stopNumber(name)]) })
		}
		return i + 1
	}
	// A transform: skip to the closing brace, escapes included.
	for i < len(src) && src[i] != '}' {
		if src[i] == '\\' {
			i++
		}
		i++
	}
	return min(i+1, len(src))
}

// choice writes a choice's first option and skips past its "|}".
func (r *snippetReader) choice(i int) int {
	src := r.src
	first := true
	for i < len(src) {
		c := src[i]
		switch {
		case c == '\\' && i+1 < len(src):
			if first {
				r.b.WriteByte(src[i+1])
			}
			i += 2
		case c == ',':
			first = false
			i++
		case c == '|' && i+1 < len(src) && src[i+1] == '}':
			return i + 2
		default:
			if first {
				r.b.WriteByte(c)
			}
			i++
		}
	}
	return i
}

// stopNumber is a stop's number from its digits (a huge one: the last).
func stopNumber(digits string) int {
	n := 0
	for _, c := range []byte(digits) {
		n = min(n*10+int(c-'0'), 1<<20)
	}
	return n
}

func isSnippetName(c byte) bool {
	return c == '_' || isDigit(c) || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// snippetSession is the stops of the snippet last inserted, while the
// caret is in one; State.snippet is nil without one.
type snippetSession struct {
	view    *editor.View
	path    string
	pane    int
	version uint64  // the document's version right after the insertion
	stops   [][]int // each stop's marks in the view, in Tab order (1, 2, … then 0)
	at      int     // the stop selected
	naming  bool    // it names what was extracted (extract.go): one stop, which Enter keeps
}

// startSnippet makes the stops of text, just inserted at start in v, the
// view's marks and selects the first; the last ($0, or the end of the
// text when it has none) only places the caret, so a snippet with no
// other stop starts no session.
func (s *State) startSnippet(f *paneFileView, start buffer.Pos, text string, stops []tabStop) {
	s.endSnippet()
	if len(stops) == 0 {
		return
	}
	v := f.doc
	numbers := []int{}
	for _, st := range stops {
		if st.n != 0 && !slices.Contains(numbers, st.n) {
			numbers = append(numbers, st.n)
		}
	}
	slices.Sort(numbers)
	numbers = append(numbers, 0)
	var marks []editor.Mark
	groups := make([][]int, len(numbers))
	for _, st := range stops {
		g := slices.Index(numbers, st.n)
		groups[g] = append(groups[g], len(marks))
		marks = append(marks, editor.Mark{From: posAfter(start, text[:st.from]), To: posAfter(start, text[:st.to])})
	}
	if last := len(groups) - 1; len(groups[last]) == 0 { // no $0: the end
		end := posAfter(start, text)
		groups[last] = []int{len(marks)}
		marks = append(marks, editor.Mark{From: end, To: end})
	}
	v.SetMarks(marks)
	if len(groups) == 1 {
		v.SelectMarks(groups[0])
		v.SetMarks(nil)
		return
	}
	s.snippet = &snippetSession{view: v, path: f.path, pane: s.pane, version: v.Version(), stops: groups}
	v.SelectMarks(groups[0])
}

// posAfter is where text written at start ends.
func posAfter(start buffer.Pos, text string) buffer.Pos {
	nl := strings.Count(text, "\n")
	if nl == 0 {
		return buffer.Pos{Line: start.Line, Col: start.Col + len(text)}
	}
	return buffer.Pos{Line: start.Line + nl, Col: len(text) - strings.LastIndexByte(text, '\n') - 1}
}

// endSnippet ends the session, its marks dropped.
func (s *State) endSnippet() {
	if s.snippet != nil {
		s.snippet.view.SetMarks(nil)
		s.snippet = nil
	}
}

// snippetKey is a key the session takes: Tab and ⇧Tab move between its
// stops, Esc ends it.
func (s *State) snippetKey(k flatte.KeyEvent) bool {
	sn := s.snippet
	if sn == nil {
		return false
	}
	switch {
	case sn.naming && k.Mod == 0 && (k.Key == flatte.KeyEnter || k.Key == flatte.KeyTab || k.Key == flatte.KeyEscape):
		s.endSnippet()
		sn.view.Collapse()
		sn.view.SetCursor(sn.view.Cursor(), false) // after the name
	case k.Key == flatte.KeyTab && k.Mod == 0:
		s.moveSnippet(1)
	case k.Key == flatte.KeyTab && k.Mod == flatte.ModShift:
		s.moveSnippet(-1)
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		s.endSnippet()
	default:
		return false
	}
	return true
}

// moveSnippet selects the stop n after the one selected (before it, n
// negative); reaching the last ends the session.
func (s *State) moveSnippet(n int) {
	sn := s.snippet
	sn.at = min(max(sn.at+n, 0), len(sn.stops)-1)
	sn.view.SelectMarks(sn.stops[sn.at])
	if sn.at == len(sn.stops)-1 {
		s.endSnippet()
	}
}

// followSnippet ends the session once it no longer applies, after every
// event: another file or pane, the caret out of the stop selected, or the
// insertion undone.
func (s *State) followSnippet() {
	sn := s.snippet
	if sn == nil {
		return
	}
	f := s.currentFile()
	if !f.ready() || f.path != sn.path || s.pane != sn.pane || s.focused() != PaneEditor || f.doc.Version() < sn.version {
		s.endSnippet()
		return
	}
	marks := f.doc.Marks()
	cur := f.doc.Cursor()
	for _, i := range sn.stops[sn.at] {
		if i < len(marks) && !cur.Less(marks[i].From) && !marks[i].To.Less(cur) {
			return
		}
	}
	s.endSnippet()
}

// snippetPlaces is the session's stops other than the one selected that
// have text on one line, in pane v: drawn as find matches are, so the
// places Tab goes to show.
func (s *State) snippetPlaces(v paneView) []editor.Mark {
	sn := s.snippet
	if sn == nil || v.index != sn.pane || !v.file.ready() || v.file.path != sn.path {
		return nil
	}
	var out []editor.Mark
	marks := v.file.doc.Marks()
	for g, idx := range sn.stops {
		for _, j := range idx {
			if g != sn.at && j < len(marks) && marks[j].From.Line == marks[j].To.Line && marks[j].From.Col < marks[j].To.Col {
				out = append(out, marks[j])
			}
		}
	}
	return out
}
