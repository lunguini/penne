// Package semdiff says what a line diff means: which tokens changed, which
// changes are formatting only, what moved or was renamed, and which symbols
// are touched. It refines a line diff and never replaces it: whatever it
// cannot be sure of it leaves unlabelled.
package semdiff

import (
	"context"

	"github.com/lunguini/penne/internal/diff"
)

// Result is what is known of a diff's meaning. The zero Result knows
// nothing; Why says why when that is worth telling.
type Result struct {
	OK  bool
	Why string // "too large", "does not parse", "language not supported"; "" when OK

	// Marks are the changed byte ranges of each line in a change, old (0)
	// and new (1), by line. A line in a change with no entry changed whole;
	// an empty entry is a line nothing but layout changed in.
	Marks [2]map[int][][2]int

	// Pairs are old lines shown beside their new ones within a change
	// (old line → new line), in order on both sides.
	Pairs map[int]int

	// Changes are the diff's changes (runs of ops that are not Equal), in
	// order, one for each.
	Changes []Change

	Moves   []Move
	Renames []Rename
	Symbols []Symbol // in order of the new file; removed ones where they were
}

// Change is one run of removed and added lines, [A0,A1) and [B0,B1).
type Change struct {
	A0, A1, B0, B1 int
	Formatting     bool   // the same code laid out otherwise
	Comments       bool   // only comments differ
	From, To       []int  // Moves (by index) whose old, new side is in it
	Symbol         string // the innermost symbol that holds it, qualified; "" for none
	Proof          Proof  // why nothing in it needs judgement (mechanical.go)
}

// Move is a block that went elsewhere in the file: old lines [A0,A1), new
// lines [B0,B1). Edited: not unchanged on the way.
type Move struct {
	A0, A1, B0, B1 int
	Name           string // the symbol it is, if one
	Edited         bool
	anyOrder       bool // where it stands in the file means nothing
}

// Rename is an identifier that became another, everywhere it changed.
type Rename struct {
	From, To string
	Count    int
	Lines    []int // new lines it shows in
}

// What happened to a symbol.
type What uint8

const (
	Modified What = iota
	Added
	Removed
	Renamed
	Moved
	Reformatted
)

// Symbol is a declaration the diff touches. A side it is not on has A0 ==
// A1 (or B0 == B1) at the place it would be.
type Symbol struct {
	Kind           string // "func", "method", "type", "class", …, for display
	Name           string // qualified by what holds it: "State.move"
	Old            string // its old name, when Renamed
	What           What
	A0, A1, B0, B1 int
}

// Compare reads what the line diff ops of a and b (in language lang) mean.
// It stops early, knowing nothing, when ctx is done.
func Compare(ctx context.Context, lang string, a, b []string, ops []diff.Op) Result {
	return compare(ctx, lang, a, b, ops)
}
