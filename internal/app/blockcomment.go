package app

import (
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// Block comment (⌥⌘/): the selection is wrapped in the language's
// block-comment delimiters, or they come off when they are beside its
// ends; a plain caret opens an empty comment, unless it is inside one,
// which loses its delimiters (IntelliJ's ⌥⌘/). Text in strings and line
// comments is not told apart.
func (s *State) toggleBlockComment(fx flatte.Effects[State]) {
	f := s.currentFile()
	d := f.doc
	at, _, _ := d.Selection() // a selection's start says whose comment it gets
	lang := f.langAt(at)
	open, close, ok := s.blockComment(lang)
	if !ok {
		s.notice = "No block comment syntax for " + lang + "."
		return
	}
	if sels, _ := d.Sels(); len(sels) == 1 {
		from, to := sels[0].Range()
		if cfrom, cto, wrapped := commentHolding(d, from, to, open, close); wrapped {
			s.afterEdit(uncomment(d, cfrom, cto, open, close), fx)
			s.ensureVisible()
			return
		}
		if sels[0].Empty() {
			if cfrom, cto, inside := blockCommentAround(d, from, open, close); inside {
				s.afterEdit(uncomment(d, cfrom, cto, open, close), fx)
				s.ensureVisible()
				return
			}
		}
	}
	s.afterEdit(commentSelections(d, open, close), fx)
	s.ensureVisible()
}

// commentSelections wraps every selection in the delimiters (a space
// within, on either side), keeping the selections on what they held; a
// plain cursor gets an empty comment with the cursor in it.
func commentSelections(d *editor.View, open, close string) editor.Edit {
	sels, primary := d.Sels()
	matches := make([]editor.Match, 0, 2*len(sels))
	texts := make([]string, 0, 2*len(sels))
	for _, sel := range sels {
		from, to := sel.Range()
		if sel.Empty() {
			matches, texts = append(matches, editor.Match{From: from, To: to}), append(texts, open+close)
			continue
		}
		matches = append(matches, editor.Match{From: from, To: from}, editor.Match{From: to, To: to})
		texts = append(texts, open+" ", " "+close)
	}
	// Where a position lands once the delimiters are in: past those before
	// it on its line, and past those at it when it starts a selection (a
	// selection's own opening one; another's closing one, ending there).
	shifted := func(p buffer.Pos, start bool) buffer.Pos {
		col := p.Col
		for i, m := range matches {
			if m.From.Line == p.Line && (m.From.Col < p.Col || m.From.Col == p.Col && start) {
				col += len(texts[i])
			}
		}
		return buffer.Pos{Line: p.Line, Col: col}
	}
	after := make([]editor.Sel, len(sels))
	for i, sel := range sels {
		from, to := sel.Range()
		if sel.Empty() {
			inside := shifted(from, false)
			inside.Col += len(open)
			after[i] = editor.Sel{Anchor: inside, Cursor: inside}
			continue
		}
		from, to = shifted(from, true), shifted(to, false)
		after[i] = editor.Sel{Anchor: from, Cursor: to}
		if sel.Cursor.Less(sel.Anchor) {
			after[i] = editor.Sel{Anchor: to, Cursor: from}
		}
	}
	e := d.ReplaceRanges(matches, texts, false)
	d.SetSels(after, primary)
	d.Move(true, func(p buffer.Pos) buffer.Pos { return p }) // each selection's goal is its own again
	return e
}

// uncomment takes the delimiters off the comment from cfrom to cto (the
// start of its close), with a space beside either; the selections move
// with the text.
func uncomment(d *editor.View, cfrom, cto buffer.Pos, open, close string) editor.Edit {
	after := buffer.Pos{Line: cfrom.Line, Col: cfrom.Col + len(open)}
	if line := d.Line(after.Line); after.Col < len(line) && line[after.Col] == ' ' {
		after.Col++
	}
	end := buffer.Pos{Line: cto.Line, Col: cto.Col + len(close)}
	if cto.Col > 0 && strings.HasSuffix(d.Line(cto.Line)[:cto.Col], " ") {
		cto.Col--
	}
	return d.ReplaceRanges(
		[]editor.Match{{From: cfrom, To: after}, {From: cto, To: end}},
		[]string{"", ""}, true,
	)
}

// commentHolding is the block comment whose delimiters lie exactly beside
// the selection from–to (a space may be between), as Toggle Block
// Comment leaves them.
func commentHolding(d *editor.View, from, to buffer.Pos, open, close string) (cfrom, cto buffer.Pos, ok bool) {
	if from == to {
		return cfrom, cto, false
	}
	if cfrom, cto, ok = blockCommentAround(d, from, open, close); !ok {
		return cfrom, cto, false
	}
	head := d.Text().Slice(cfrom, from)
	tail := d.Text().Slice(to, cto)
	if head != open && head != open+" " || tail != "" && tail != " " {
		return cfrom, cto, false
	}
	return cfrom, cto, true
}

// blockCommentAround is the block comment at is in: the latest open before
// it with no close in between, and that comment's close.
func blockCommentAround(d *editor.View, at buffer.Pos, open, close string) (from, to buffer.Pos, ok bool) {
	found := false
	for line := at.Line; line >= 0 && !found; line-- {
		text := d.Line(line)
		if line == at.Line {
			text = text[:min(at.Col, len(text))]
		}
		o, c := strings.LastIndex(text, open), strings.LastIndex(text, close)
		switch {
		case c > o:
			return from, to, false // the comment before at is closed
		case o >= 0:
			from, found = buffer.Pos{Line: line, Col: o}, true
		}
	}
	if !found {
		return from, to, false
	}
	for line := from.Line; line < d.Lines(); line++ {
		text, col := d.Line(line), 0
		if line == from.Line {
			col = from.Col + len(open)
			text = text[min(col, len(text)):]
		}
		if j := strings.Index(text, close); j >= 0 {
			return from, buffer.Pos{Line: line, Col: col + j}, true
		}
	}
	return from, to, false // never closed: not a comment to take off
}
