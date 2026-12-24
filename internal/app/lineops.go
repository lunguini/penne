package app

import (
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/syntax"
)

// The line operations on the editor's own primitives, as IntelliJ's keymap
// binds them: Duplicate (⌘D), Delete Line (⌘⌫), Move Line (⌥⇧↑ and ⌥⇧↓)
// and Select All Occurrences (⌃⌘G), each one undo step through afterEdit.

func (s *State) duplicateLine(fx flatte.Effects[State]) {
	f := s.currentFile()
	s.afterEdit(f.doc.Duplicate(), fx)
	s.ensureVisible()
}

func (s *State) deleteLine(fx flatte.Effects[State]) {
	f := s.currentFile()
	s.afterEdit(f.doc.DeleteLines(), fx)
	s.ensureVisible()
}

// joinLines is Join Lines (IntelliJ's ⌃⇧J): the next line, or the selected
// lines, onto one, in the language's comment and string syntax.
func (s *State) joinLines(fx flatte.Effects[State]) {
	f := s.currentFile()
	rules := editor.JoinRules{BlockStar: true}
	lang := f.langAt(f.doc.Cursor())
	if c, ok := syntax.LineComment(lang); ok {
		rules.LineComment = c
	}
	rules.Quotes = "\"`"
	if joinsSingleQuotes[lang] {
		rules.Quotes += "'"
	}
	s.afterEdit(f.doc.JoinLines(rules), fx)
	s.ensureVisible()
}

// joinsSingleQuotes are the languages whose apostrophe quotes a string
// (not a character, as C's and Rust's does).
var joinsSingleQuotes = map[string]bool{"javascript": true, "typescript": true, "tsx": true, "python": true, "ruby": true, "bash": true, "php": true}

// startLine is Start New Line (before: Start New Line Before): an empty
// line under each caret's (over it), indented as Enter at its end would,
// the line itself left whole.
func (s *State) startLine(before bool, fx flatte.Effects[State]) {
	d := s.currentFile().doc
	sels, primary := d.Sels()
	var at []editor.Sel // one caret a line: two on one line start one
	main := 0
	for i, sel := range sels {
		line := sel.Cursor.Line
		if len(at) == 0 || at[len(at)-1].Cursor.Line != line {
			at = append(at, editor.Sel{Anchor: sel.Cursor, Cursor: sel.Cursor})
		}
		if i == primary {
			main = len(at) - 1
		}
	}
	if len(at) != len(sels) {
		d.SetSels(at, main)
	}
	ends := make([]editor.Sel, len(at))
	for i, sel := range at {
		line := sel.Cursor.Line
		if before && line > 0 && startsWithCloser(d.Line(line)) {
			line-- // the last line of the block it closes
		}
		end := buffer.Pos{Line: line, Col: len(d.Line(line))}
		ends[i] = editor.Sel{Anchor: end, Cursor: end}
	}
	own := s.breaks(d, ends)
	for i, sel := range at {
		if line := sel.Cursor.Line; before && ends[i].Cursor.Line == line {
			start := buffer.Pos{Line: line}
			text := d.Line(line)
			own[i] = editor.Replacement{From: start, To: start, Text: editor.Indent(text, len(text)) + "\n", Back: 1}
		}
	}
	s.afterEdit(d.ReplaceEach(own, nil), fx)
	s.ensureVisible()
}

// startsWithCloser reports a line that closes a block.
func startsWithCloser(line string) bool {
	line = strings.TrimLeft(line, " 	")
	return line != "" && strings.IndexByte(")]}", line[0]) >= 0
}

func (s *State) moveLine(up bool, fx flatte.Effects[State]) {
	f := s.currentFile()
	s.afterEdit(f.doc.MoveLines(up), fx)
	s.ensureVisible()
}

func (s *State) selectAllOccurrences(_ flatte.Effects[State]) {
	if s.currentFile().doc.SelectAllOccurrences() {
		s.ensureVisible()
	}
}

// columnDrag is where an ⌥-drag in the code began: from there to the
// pointer a column is selected (a caret on every line between, each
// between the two columns), as IntelliJ's column selection; nil when no
// button is held with ⌥.
type columnDrag struct {
	from *buffer.Pos
}

// columnSelect drags the column selection to the cell (x, y) of the code
// view once the pointer has moved (a press with ⌥ only adds a caret).
func (s *State) columnSelect(x, y int) {
	f := s.currentFile()
	if s.columnDrag.from == nil || !s.codeDrag.moved || !f.ready() {
		return
	}
	f.doc.SelectColumns(*s.columnDrag.from, s.posAt(x, y))
}

func (s *State) endColumnDrag() { s.columnDrag.from = nil }
