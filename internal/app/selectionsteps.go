package app

import (
	"context"
	"slices"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/symbols"
)

// Extend and Shrink Selection (⌥↑ and ⌥↓ in IntelliJ's keymap) and Move
// Statement (⇧⌘↑ and ⇧⌘↓) read the file's syntax tree, parsed off the
// loop (symbols.Next and symbols.Prev, symbols.MoveStatement); what they
// find is made when the parse lands, if the caret and the text are still
// where they were. A press made while a parse runs is one more step once
// it lands; a caret moved meanwhile drops them.

// stepResult is one step per selection.
type stepResult struct {
	spans []symbols.Span
	found []bool
}

// stepQueue keeps the presses made while a step's parse runs: each is one
// more step once the one before it has landed (run), or none when the
// caret was moved meanwhile.
type stepQueue struct {
	pending  int
	inFlight bool
	run      func(fx flatte.Effects[State])
	trail    []stepTaken // Extend Selection's steps that led to the selections now
}

// stepTaken is a step of Extend Selection in a file, in one pane: Shrink Selection
// takes it back while what it made is still selected.
type stepTaken struct {
	file          *openFile
	pane          int // its viewID
	version       uint64
	before, after []editor.Sel
	primary       int // the primary selection's index before
}

// took notes a step, the first of a new trail unless it goes on from the
// last one.
func (q *stepQueue) took(t stepTaken) {
	if n := len(q.trail); n > 0 && !q.trail[n-1].leadsTo(t.file, t.pane, t.before) {
		q.trail = nil
	}
	if !slices.Equal(t.before, t.after) {
		q.trail = append(q.trail, t)
	}
}

// back is the last step, taken off the trail, when it led to sels in f.
func (q *stepQueue) back(f *openFile, pane int, sels []editor.Sel) (stepTaken, bool) {
	n := len(q.trail)
	if n == 0 || !q.trail[n-1].leadsTo(f, pane, sels) {
		q.trail = nil
		return stepTaken{}, false
	}
	t := q.trail[n-1]
	q.trail = q.trail[:n-1]
	return t, true
}

func (t stepTaken) leadsTo(f *openFile, pane int, sels []editor.Sel) bool {
	return t.file == f && t.pane == pane && t.version == f.doc.Version() && slices.Equal(t.after, sels)
}

// queued reports whether press joins the steps waiting on a parse; it is
// then run when that one lands.
func (q *stepQueue) queued(press func(fx flatte.Effects[State])) bool {
	if q.inFlight {
		q.pending++
		return true
	}
	q.inFlight, q.run = true, press
	return false
}

// landed is the parse's fold: what it found is stale when why says so;
// the presses waiting follow it, or are dropped then.
func (q *stepQueue) landed(stale bool, fx flatte.Effects[State]) {
	q.inFlight = false
	if stale {
		q.pending = 0
		return
	}
	if q.pending > 0 {
		q.pending--
		q.run(fx)
	}
}

func (s *State) stepSelection(shrink bool, fx flatte.Effects[State]) {
	v := s.currentFile().doc
	if v == nil || !s.currentFile().ready() {
		return
	}
	f := s.currentFile().openFile
	if s.steps.queued(func(fx flatte.Effects[State]) { s.stepSelection(shrink, fx) }) {
		return
	}
	sels, primary := v.Sels()
	if shrink {
		if t, ok := s.steps.back(f, s.activePane().viewID, sels); ok {
			v.SetSels(t.before, t.primary)
			s.ensureVisible()
			s.steps.landed(false, fx)
			return
		}
	}
	source, lang, path, version, pane := v.Text().String(), f.lang, f.path, v.Version(), s.pane
	flatte.Go(fx, "selection.step:"+path, func(context.Context) (stepResult, error) {
		st := symbols.NewStepper(lang, source)
		defer st.Close()
		res := stepResult{spans: make([]symbols.Span, len(sels)), found: make([]bool, len(sels))}
		for i, sel := range sels {
			from, to := sel.Range()
			r := symbols.Span{From: from, To: to}
			if shrink {
				res.spans[i], res.found[i] = st.Prev(r)
			} else {
				res.spans[i], res.found[i] = st.Next(r)
			}
		}
		return res, nil
	}, func(s *State, res stepResult, err error) {
		if stale := err != nil || !s.samePlace(f, v, path, version, pane, sels); stale {
			s.steps.landed(true, fx)
			return
		}
		out := make([]editor.Sel, len(sels))
		for i, sel := range sels {
			switch {
			case !res.found[i] && !shrink:
				out[i] = sel // the whole file already
			case !res.found[i]:
				out[i] = editor.Sel{Anchor: sel.Cursor, Cursor: sel.Cursor} // a word or a caret: nothing smaller
			case sel.Cursor.Less(sel.Anchor):
				out[i] = editor.Sel{Anchor: res.spans[i].To, Cursor: res.spans[i].From} // as it was selected: backwards
			default:
				out[i] = editor.Sel{Anchor: res.spans[i].From, Cursor: res.spans[i].To}
			}
		}
		v.SetSels(out, primary)
		v.Move(true, func(p buffer.Pos) buffer.Pos { return p }) // each selection's goal is its own again
		if !shrink {
			after, _ := v.Sels()
			s.steps.took(stepTaken{file: f, pane: s.activePane().viewID, version: version, before: sels, after: after, primary: primary})
		}
		s.ensureVisible()
		s.steps.landed(false, fx) // the presses waiting follow this step
	})
}

// moveStatement moves the statement the selection touches over the one
// before or after it (⇧⌘↑ and ⇧⌘↓); where the language has no statement
// to find, the lines move as Move Line does.
func (s *State) moveStatement(up bool, fx flatte.Effects[State]) {
	v := s.currentFile().doc
	if v == nil || !s.currentFile().ready() {
		return
	}
	f := s.currentFile().openFile
	if s.steps.queued(func(fx flatte.Effects[State]) { s.moveStatement(up, fx) }) {
		return
	}
	sels, _ := v.Sels()
	from, to, _ := v.Selection()
	source, lang, path, version, pane := v.Text().String(), f.lang, f.path, v.Version(), s.pane
	flatte.Go(fx, "statement.move:"+path, func(context.Context) (moveResult, error) {
		st, how := symbols.MoveStatement(lang, source, symbols.Span{From: from, To: to}, up)
		return moveResult{st, how}, nil
	}, func(s *State, res moveResult, err error) {
		if stale := err != nil || !s.samePlace(f, v, path, version, pane, sels); stale {
			s.steps.landed(true, fx)
			return
		}
		st, how := res.statement, res.how
		switch how {
		case symbols.MoveByLines:
			s.afterEdit(v.MoveLines(up), fx)
		case symbols.MoveSwap:
			s.afterEdit(v.SwapBlocks(st.Block[0], st.Block[1], st.Other[0], st.Other[1]), fx)
		}
		s.ensureVisible()
		s.steps.landed(false, fx)
	})
}

// moveResult is what a statement move found.
type moveResult struct {
	statement symbols.Statement
	how       symbols.Move
}

// samePlace reports whether the file f is still shown in pane through the
// view v, with the text at version and the selections sels: what a step
// was computed for.
func (s *State) samePlace(f *openFile, v *editor.View, path string, version uint64, pane int, sels []editor.Sel) bool {
	if s.files[path] != f || s.currentFile().openFile != f || s.pane != pane || v.Version() != version {
		return false
	}
	now, _ := v.Sels()
	return slices.Equal(now, sels)
}
