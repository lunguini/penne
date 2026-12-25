package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
)

// Reformat with a selection formats its lines and leaves the rest. A server
// that formats a range is asked for it; one that formats whole files only
// (gopls) is asked for that, and what it changes in the lines is taken, as
// long as nothing but space moves: half of a sorted import list would lose
// one.

// lineBlock is lines [from, end).
type lineBlock struct{ from, end int }

// selectedBlocks are the lines the selections touch (none: only carets).
func selectedBlocks(d *editor.View) []lineBlock {
	sels, _ := d.Sels()
	var out []lineBlock
	for _, sel := range sels {
		if sel.Empty() {
			continue
		}
		from, to := sel.Range()
		end := to.Line + 1
		if to.Col == 0 { // up to a line's start: not of that line
			end--
		}
		if n := len(out); n > 0 && out[n-1].end >= from.Line {
			out[n-1].end = max(out[n-1].end, end)
			continue
		}
		out = append(out, lineBlock{from.Line, end})
	}
	return out
}

// errWholeOnly is a selection whose format cannot be told from its file's.
var errWholeOnly = errors.New("this part cannot be formatted by itself: format the file with nothing selected")

func (s *State) reformatLines(svc *languageService, f *openFile, ranges []lineBlock, fx flatte.Effects[State]) {
	s.syncLanguageText(svc, f)
	version, pane, text := f.doc.Version(), s.pane, f.doc.Text()
	query, service, byRange := s.formatQuery(f), svc.service, svc.offers().RangeFormatting
	flatte.Latest(fx, "edit.format", func(ctx context.Context) ([]editor.Replacement, error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		if !byRange {
			edits, err := service.Formatting(ctx, query)
			if err != nil {
				return nil, err
			}
			return formatWithin(ctx, text, applyTextEdits(text, edits), ranges)
		}
		var out []editor.Replacement
		for _, r := range ranges {
			last := r.end - 1
			edits, err := service.RangeFormatting(ctx, query, lsp.Range{
				Start: lsp.TextPosition(text, buffer.Pos{Line: r.from}), End: lsp.TextPosition(text, buffer.Pos{Line: last, Col: len(text.Line(last))}),
			})
			if err != nil {
				return nil, err
			}
			reps, err := formatEdits(ctx, text, edits)
			if err != nil {
				return nil, err
			}
			out = append(out, reps...)
		}
		return out, nil
	}, func(s *State, reps []editor.Replacement, err error) {
		switch {
		case s.files[f.path] != f || s.pane != pane && err == nil:
		case err != nil:
			s.notice = "Reformat failed: " + err.Error()
		case f.doc.Version() != version:
		case len(reps) == 0:
			s.notice = "Already formatted"
		default:
			s.replaceSelected(f, reps, fx)
			s.ensureVisible()
		}
	})
}

// formatEdits are a format's edits of text as the editor makes them. A server
// may answer with the whole document for a few lines of it (Vue's does):
// that is taken line by line, or carets and marks would lose their places.
func formatEdits(ctx context.Context, text buffer.Text, edits []lsp.TextEdit) ([]editor.Replacement, error) {
	if len(edits) != 1 || edits[0].Range.Start.Line == edits[0].Range.End.Line {
		return replacementsOf(edits, text), ctx.Err()
	}
	formatted := applyTextEdits(text, edits)
	var out []editor.Replacement
	for _, h := range lineByLine(textHunks(ctx, text, formatted)) {
		out = append(out, linesReplacement(text, h.A0, h.A1, formatted.LinesRange(nil, h.B0, h.B1)))
	}
	return out, ctx.Err()
}

// lineByLine is hs with those that change as many lines as there were cut
// into one for each.
func lineByLine(hs editor.Hunks) editor.Hunks {
	var out editor.Hunks
	for _, h := range hs {
		if h.A1-h.A0 != h.B1-h.B0 {
			out = append(out, h)
			continue
		}
		for i := range h.A1 - h.A0 {
			out = append(out, editor.Hunk{A0: h.A0 + i, A1: h.A0 + i + 1, B0: h.B0 + i, B1: h.B0 + i + 1})
		}
	}
	return out
}

// replacementsOf are a server's edits of text as the editor makes them.
func replacementsOf(edits []lsp.TextEdit, text buffer.Text) []editor.Replacement {
	reps := make([]editor.Replacement, len(edits))
	for i, te := range edits {
		reps[i] = editor.Replacement{From: lsp.TextPos(text, te.Range.Start), To: lsp.TextPos(text, te.Range.End), Text: te.NewText}
	}
	return reps
}

// replaceSelected is replaceInFile with the selections kept on their text.
func (s *State) replaceSelected(f *openFile, reps []editor.Replacement, fx flatte.Effects[State]) {
	v := s.viewForFile(f)
	sels, primary := v.Sels()
	others := v.Marks()
	marks := slices.Clone(others)
	for _, sel := range sels {
		from, to := sel.Range()
		marks = append(marks, editor.Mark{From: from, To: to, Grow: true})
	}
	v.SetMarks(marks)
	s.replaceInFile(f, reps, fx)
	marks = v.Marks()
	v.SetMarks(marks[:len(others)])
	for i, m := range marks[len(others):] {
		if sels[i].Cursor.Less(sels[i].Anchor) {
			m.From, m.To = m.To, m.From
		}
		sels[i].Anchor, sels[i].Cursor = m.From, m.To
	}
	v.SetSels(sels, primary)
}

// formatWithin are the changes from text to formatted, its whole file's
// format, in ranges.
func formatWithin(ctx context.Context, text, formatted buffer.Text, ranges []lineBlock) ([]editor.Replacement, error) {
	in := func(from, end int) bool {
		return slices.ContainsFunc(ranges, func(r lineBlock) bool { return from >= r.from && end <= r.end })
	}
	var out []editor.Replacement
	was, is := "", ""
	split := false
	for _, h := range lineByLine(textHunks(ctx, text, formatted)) { // so that a selection may end among them
		if !in(h.A0, h.A1) {
			split = split || slices.ContainsFunc(ranges, func(r lineBlock) bool { return h.A0 < r.end && h.A1 > r.from })
			continue
		}
		old, now := text.LinesRange(nil, h.A0, h.A1), formatted.LinesRange(nil, h.B0, h.B1)
		was, is = was+strings.Join(old, ""), is+strings.Join(now, "")
		out = append(out, linesReplacement(text, h.A0, h.A1, now))
	}
	if unspaced(was) != unspaced(is) || len(out) == 0 && split {
		return nil, errWholeOnly
	}
	return out, ctx.Err()
}

// linesReplacement makes lines [from, end) of text into now, touching only
// what differs. The lines around them are looked at too, for the breaks that
// lines which come or go bring with them.
func linesReplacement(text buffer.Text, from, end int, now []string) editor.Replacement {
	lo, hi := from, end
	if end-from != len(now) {
		lo, hi = max(from-1, 0), min(end+1, text.Lines())
	}
	before := buffer.New(text.LinesRange(nil, lo, hi))
	after := buffer.New(slices.Concat(text.LinesRange(nil, lo, from), now, text.LinesRange(nil, end, hi)))
	c, _ := lsp.ChangeBetween(before, after)
	a, z := lsp.TextPos(before, c.Range.Start), lsp.TextPos(before, c.Range.End)
	return editor.Replacement{From: buffer.Pos{Line: lo + a.Line, Col: a.Col}, To: buffer.Pos{Line: lo + z.Line, Col: z.Col}, Text: c.Text}
}

// unspaced is text without its spaces, its characters in order of value:
// the same for two texts of which one is the other formatted or sorted.
func unspaced(text string) string {
	runes := slices.DeleteFunc([]rune(text), unicode.IsSpace)
	slices.Sort(runes)
	return string(runes)
}
