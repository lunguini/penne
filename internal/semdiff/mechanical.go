package semdiff

import (
	"go/token"
	"go/types"
	"sort"
	"strings"
)

// Proof is why a change needs no judgement: nothing in it can mean
// anything else than before. It is claimed only when every line of the
// change is accounted for; whatever is not proven is Unproven, as a wrong
// proof hides a bug from its reviewer.
type Proof uint8

const (
	Unproven  Proof = iota
	Formatted       // the same code laid out otherwise
	Relocated       // whole declarations that went elsewhere, unchanged
	Renaming        // nothing but identifiers of Result.Renames
)

// proveMechanical sets each change's Proof.
func proveMechanical(budget *workBudget, result *Result, a, b parsedSide) {
	if a.hasErrors || b.hasErrors {
		return // what the parser made of the rest is a guess
	}
	renames := safeRenames(budget, result.Renames, a, b)
	for i := range result.Changes {
		budget.take(1)
		change := &result.Changes[i]
		switch moved := len(change.From)+len(change.To) > 0; {
		case moved && movesOnly(budget, *change, result.Moves, a, b):
			change.Proof = Relocated
		case moved:
		case change.Formatting:
			change.Proof = Formatted
		case len(renames) > 0 && renamesOnly(budget, *change, renames, a, b):
			change.Proof = Renaming
		}
	}
}

// anyOrder reports a file-level declaration that means the same wherever
// it stands in its file. Statements, variables (their initialization
// order), Go's init functions (they run in the file's order) and what
// scripts run from top to bottom do not.
func anyOrder(language, kind, name string) bool {
	switch language {
	case "go":
		return kind == "func" && name != "init" || kind == "method"
	case "java", "c_sharp":
		return kind == "class" || kind == "interface" || kind == "enum" || kind == "type"
	}
	return false
}

// movesOnly reports a change that is unedited moves of declarations and
// blank lines, on both sides.
func movesOnly(budget *workBudget, change Change, moves []Move, a, b parsedSide) bool {
	for _, links := range [][]int{change.From, change.To} {
		for _, i := range links {
			if moves[i].Edited || !moves[i].anyOrder {
				return false
			}
		}
	}
	covered := func(side parsedSide, from, to int, links []int, lines func(Move) (int, int)) bool {
		at := lineRange(side.starts, side.lineCount, from, to, side.source)[0]
		// A comment right above would stand over something else.
		if i := sort.Search(len(side.tokens), func(i int) bool { return side.tokens[i].start >= at }); i > 0 && side.tokens[i-1].comment {
			return false
		}
		for line := from; line < to; line++ {
			budget.take(1 + len(links))
			inMove := false
			for _, i := range links {
				m0, m1 := lines(moves[i])
				inMove = inMove || m0 <= line && line < m1
			}
			if !inMove && !blankLine(side, line) {
				return false
			}
		}
		return true
	}
	return covered(a, change.A0, change.A1, change.From, func(m Move) (int, int) { return m.A0, m.A1 }) &&
		covered(b, change.B0, change.B1, change.To, func(m Move) (int, int) { return m.B0, m.B1 })
}

// blankLine reports a line of nothing but space that is in no token (a
// string over several lines).
func blankLine(side parsedSide, line int) bool {
	if !horizontalSpace([]byte(side.sourceLines[line])) {
		return false
	}
	at := side.starts[line]
	i := sort.Search(len(side.tokens), func(i int) bool { return side.tokens[i].end > at })
	return i == len(side.tokens) || side.tokens[i].start >= at
}

// safeRenames are the renames, old name → new, that change nothing but a
// name. A function's name means something where it is exported (other
// packages and go test read it), is main or init (the runtime calls it), is
// a predeclared one (it hides that in the whole package), or is named by a
// directive.
func safeRenames(budget *workBudget, renames []Rename, a, b parsedSide) map[string]string {
	out := map[string]string{}
	for _, r := range renames {
		if namedElsewhere(r.From) || namedElsewhere(r.To) || inDirective(budget, a, r.From) || inDirective(budget, b, r.To) {
			continue
		}
		out[r.From] = r.To
	}
	return out
}

func namedElsewhere(name string) bool {
	return token.IsExported(name) || name == "main" || name == "init" || name == "_" || types.Universe.Lookup(name) != nil
}

// inDirective reports name in a comment that may be more than a remark
// (//go:linkname, //export).
func inDirective(budget *workBudget, side parsedSide, name string) bool {
	for _, t := range side.tokens {
		budget.take(1)
		if t.comment && strings.Contains(t.text, name) && !ordinaryComment(side, t) {
			return true
		}
	}
	return false
}

// renamesOnly reports a change whose every difference is one of renames.
func renamesOnly(budget *workBudget, change Change, renames map[string]string, a, b parsedSide) bool {
	if a.escaped || b.escaped || change.A0 == change.A1 || change.B0 == change.B1 {
		return false
	}
	as := lineRange(a.starts, a.lineCount, change.A0, change.A1, a.source)
	bs := lineRange(b.starts, b.lineCount, change.B0, change.B1, b.source)
	return triviaOnly(budget, a, b, tokensIn(a.tokens, as), tokensIn(b.tokens, bs), as, bs, false, renames)
}
