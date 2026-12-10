package app

import (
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
	if c, ok := syntax.LineComment(f.lang); ok {
		rules.LineComment = c
	}
	rules.Quotes = "\"`"
	if joinsSingleQuotes[f.lang] {
		rules.Quotes += "'"
	}
	s.afterEdit(f.doc.JoinLines(rules), fx)
	s.ensureVisible()
}

// joinsSingleQuotes are the languages whose apostrophe quotes a string
// (not a character, as C's and Rust's does).
var joinsSingleQuotes = map[string]bool{"javascript": true, "typescript": true, "tsx": true, "python": true, "ruby": true, "bash": true, "php": true}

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
