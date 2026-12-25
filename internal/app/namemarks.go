package app

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
)

// The name at the caret is marked where the file uses it, as its language
// server says, once the caret has rested on it. The marks are of one version
// of the text: an edit takes them away until the next answer, so they are no
// line follower. Moving from one of them to another leaves them as they are.
//
// Without a server nothing is marked. Whole words out of comments and
// strings, compared with gopls over 300 names of this repository, were the
// same places for 45 in 100 names, and for 80 within the block around the
// caret: a mark on another's name misleads.

// nameMarksDelay is how long the caret rests on a name before it is asked for.
const nameMarksDelay = 250 * time.Millisecond

// namePlace is a use of the name on one line, in bytes.
type namePlace struct {
	line, from, to int
	write          bool // it is given a value there
}

// nameMarks are the marked places, in text order, of version of file's text.
type nameMarks struct {
	wait    pause
	asked   string // what was last asked for (nameWant.key)
	file    *openFile
	version uint64
	places  []namePlace
	step    int // Next or Previous asked for before the answer
}

// nameWant is a request for the name at the caret.
type nameWant struct {
	f   *openFile
	svc *languageService
	at  buffer.Pos // where the name starts
	key string
}

// oneCaret reports a caret alone, with nothing selected.
func oneCaret(d *editor.View) bool { return !d.Multi() && d.Cursor() == d.Anchor() }

// nameWanted is the name at the caret of the active pane's file, when there
// is one alone and a server that marks names.
func (s *State) nameWanted() (nameWant, bool) {
	f := s.currentFile()
	if s.settings.cfg.Editor.NoNameMarks || !f.ready() || f.lspVersion == 0 || !oneCaret(f.doc) || s.snippet != nil {
		return nameWant{}, false
	}
	svc := s.servingService(f.openFile)
	if !svc.offers().Highlights || s.paneView(s.pane).live() {
		return nameWant{}, false
	}
	_, at, ok := wordUnderCaret(f.doc)
	if !ok {
		return nameWant{}, false
	}
	return nameWant{f: f.openFile, svc: svc, at: at, key: fmt.Sprintf("%s@%d:%d:%d", f.path, f.lspVersion, at.Line, at.Col)}, true
}

// nameMarksLater follows the caret: the marks stay while it is on one of
// them, go as it leaves, and are asked for once it rests on another name.
func (s *State) nameMarksLater(fx flatte.Effects[State]) {
	n := &s.names
	if s.nameAtCaret() >= 0 {
		n.wait.stop()
		return
	}
	n.places, n.file = nil, nil
	w, ok := s.nameWanted()
	if !ok {
		n.wait.stop()
		n.asked, n.step = "", 0
		return
	}
	if n.asked == w.key {
		return
	}
	n.asked = ""
	n.wait.start(fx, "lsp.names", nameMarksDelay, w.key, func(s *State) {
		if w, ok := s.nameWanted(); ok {
			s.askNameMarks(w, fx)
		}
	})
}

// askNameMarks asks for w off the loop; the answer shows if the caret is
// still on one of its places and the text the same.
func (s *State) askNameMarks(w nameWant, fx flatte.Effects[State]) {
	s.names.wait.stop()
	s.names.asked = w.key
	text, version := w.f.doc.Text(), w.f.doc.Version()
	q := lsp.PositionQuery{URI: s.fileURI(w.f.path), Version: w.f.lspVersion, At: lsp.TextPosition(text, w.at)}
	service := w.svc.service
	flatte.Latest(fx, "lsp.names", func(ctx context.Context) ([]namePlace, error) {
		found, err := service.Highlights(ctx, q)
		return namePlaces(found, text), err
	}, func(s *State, places []namePlace, _ error) {
		n := &s.names
		if n.asked != w.key {
			return // the caret has gone on
		}
		step := n.step
		n.step = 0
		if f := s.currentFile(); f.openFile != w.f || w.f.doc.Version() != version || len(places) < 2 {
			return // a name used once needs no mark
		}
		n.file, n.version, n.places = w.f, version, places
		if s.nameAtCaret() < 0 {
			n.places, n.file = nil, nil
			return
		}
		if step != 0 {
			s.stepName(step, fx)
		}
	})
}

// namePlaces are a server's highlights in text order, in bytes: those on one
// line, as a name is.
func namePlaces(found []lsp.Highlight, text buffer.Text) []namePlace {
	var out []namePlace
	for _, h := range found {
		from, to := lsp.TextPos(text, h.Range.Start), lsp.TextPos(text, h.Range.End)
		if from.Line == to.Line && from.Col < to.Col {
			out = append(out, namePlace{from.Line, from.Col, to.Col, h.Write})
		}
	}
	slices.SortFunc(out, func(a, b namePlace) int {
		if a.line != b.line {
			return a.line - b.line
		}
		return a.from - b.from
	})
	apart := out[:0]
	for _, p := range out {
		if n := len(apart); n == 0 || apart[n-1].line != p.line || apart[n-1].to <= p.from {
			apart = append(apart, p)
		}
	}
	return apart
}

// nameMarksOf are f's marked places (none while they are of another text).
func (s *State) nameMarksOf(f *openFile) []namePlace {
	if n := &s.names; n.file != nil && n.file == f && f.doc.Version() == n.version {
		return n.places
	}
	return nil
}

// nameAtCaret is the marked place the caret is on (-1: none).
func (s *State) nameAtCaret() int {
	f := s.currentFile()
	places := s.nameMarksOf(f.openFile)
	if len(places) == 0 || s.settings.cfg.Editor.NoNameMarks || !oneCaret(f.doc) {
		return -1
	}
	at := f.doc.Cursor()
	i := sort.Search(len(places), func(i int) bool {
		return places[i].line > at.Line || places[i].line == at.Line && places[i].to >= at.Col
	})
	if i < len(places) && places[i].line == at.Line && places[i].from <= at.Col {
		return i
	}
	return -1
}

// stepName goes to the next (1) or previous (-1) use of the name at the
// caret, around the file's ends; one not marked yet is asked for first.
func (s *State) stepName(d int, fx flatte.Effects[State]) {
	i := s.nameAtCaret()
	if i < 0 {
		w, ok := s.nameWanted()
		switch {
		case !ok:
			s.notice = "Place the caret on a name"
		case s.names.asked == w.key && s.names.step == 0:
			s.notice = "No other usage in this file"
		default:
			s.names.step = d
			if s.names.asked != w.key {
				s.askNameMarks(w, fx)
			}
		}
		return
	}
	places := s.names.places
	p := places[(i+d+len(places))%len(places)]
	s.currentFile().doc.SetCursor(buffer.Pos{Line: p.line, Col: p.from}, false)
	s.ensureVisible()
}

// canStepNames reports whether there is a name to step through.
func (s *State) canStepNames() bool {
	_, ok := s.nameWanted()
	return ok
}

// markNames puts the uses in lines [first, end) in out.
func (v paneView) markNames(first, end int, out map[int]lineSel) {
	if v.index != v.state.pane || v.state.nameAtCaret() < 0 {
		return
	}
	places := v.state.nameMarksOf(v.file.openFile)
	for _, p := range places[sort.Search(len(places), func(i int) bool { return places[i].line >= first }):] {
		if p.line >= end {
			break
		}
		ls := out[p.line]
		ls.names = append(ls.names, p)
		out[p.line] = ls
	}
}

// nameStyles are the fills of a use that reads the name and of one that
// gives it a value: shades of the code's own ground, which find matches,
// selections and problems stand out from.
func (s *State) nameStyles(p *theme.Palette) (read, write lipgloss.Style) {
	ground := s.codeGround(p)
	return bg(theme.Mix(ground, p.Text, nameReadFill)), bg(theme.Mix(ground, p.Accent, nameWriteFill))
}

const (
	nameReadFill  = 0.10
	nameWriteFill = 0.16
)

// stepUse is Next and Previous Use; in a diff or a merge they step between
// changes, as VS Code's F7 does.
func (s *State) stepUse(next bool, fx flatte.Effects[State]) {
	if s.shownDiff() != nil || s.shownMerge() != nil || s.shownChanges() != nil {
		s.menu(map[bool]string{true: mNextChange, false: mPrevChange}[next], fx)
		return
	}
	if s.notice = s.whyNot(mNextUse); s.notice != "" || !s.currentFile().ready() {
		return
	}
	s.stepName(map[bool]int{true: 1, false: -1}[next], fx)
}
