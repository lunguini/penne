package app

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/charmbracelet/colorprofile"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
)

// Colors written in a file (a style's #336699), as its language server finds
// them, have a swatch before them: display text, as an inlay hint is
// (inlay.go), that moves with edits until the next answer. A click on one
// lists the other ways to write the color, and Show Quick Fixes on a color
// has them too. A terminal without true color shows none: another color than
// the one written would be worse.

// maxSwatches is how many of a file's colors have one.
const maxSwatches = 1000

// swatchRing stands for swatchMark, byte for byte, where a color would not be
// seen on the code's ground.
const swatchMark, swatchRing = "■", "□"

// swatches reports whether they show here.
func (s *State) swatches() bool {
	return !s.settings.cfg.Editor.NoSwatches && (s.inWindow() || s.deps.trueColor())
}

// terminalTrueColor reports a terminal that shows any color. It is found out
// once: under tmux that asks tmux.
var terminalTrueColor = sync.OnceValue(func() bool {
	return colorprofile.Detect(os.Stdout, os.Environ()) == colorprofile.TrueColor
})

// swatchLines are colors as hints on the lines of text.
func swatchLines(colors []lsp.Color, text buffer.Text) map[int]inlayLine {
	lines := map[int]inlayLine{}
	for _, c := range colors[:min(len(colors), maxSwatches)] {
		at := lsp.TextPos(text, c.Range.Start)
		line := text.Line(at.Line)
		if len(line) > largeLineChars {
			continue
		}
		l := lines[at.Line]
		l.text = line
		l.hints = append(l.hints, inlayHint{col: at.Col, label: swatchMark, padR: true, swatch: &c.Color})
		lines[at.Line] = l
	}
	for _, l := range lines {
		slices.SortStableFunc(l.hints, func(a, b inlayHint) int { return a.col - b.col })
	}
	return lines
}

// swatchAt reports the pointer, at cell (x, y) of the active code view, on
// the swatch of the color at p.
func (s *State) swatchAt(p buffer.Pos, x, y int) bool {
	v := s.paneView(s.pane)
	if !slices.ContainsFunc(v.hints(p.Line), func(h inlayHint) bool { return h.swatch != nil && h.col == p.Col }) {
		return false
	}
	cx, cy, ok := v.cellOf(p)
	return ok && cy == y && x >= cx && x <= cx+1
}

// colorAsk lists the other notations of the color at the caret.
var colorAsk = actionAsk{caption: "Write as", none: "No other way to write this color"}

// askNotations lists them for the color at p, from a click on its swatch.
func (s *State) askNotations(p buffer.Pos, fx flatte.Effects[State]) {
	f := s.currentFile()
	f.doc.SetCursor(p, false)
	s.closeCompletion()
	seq, _ := s.openQuickFix(f, colorAsk)
	notations := s.notations(f.openFile, p)
	flatte.Latest(fx, "quickfix", func(ctx context.Context) ([]fixAction, error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		return notations(ctx), ctx.Err()
	}, func(s *State, own []fixAction, err error) {
		s.quickFixesAnswered(seq, nil, own, err, fx)
	})
}

// notations asks, off the loop, for the other ways to write the color at p
// (none: there is no color).
func (s *State) notations(f *openFile, p buffer.Pos) func(context.Context) []fixAction {
	svc := s.servingService(f)
	if svc == nil || len(f.extras.colors.lines[p.Line].hints) == 0 {
		return func(context.Context) []fixAction { return nil }
	}
	s.syncLanguageText(svc, f)
	service, uri, version, text := svc.service, s.fileURI(f.path), f.lspVersion, f.doc.Text()
	return func(ctx context.Context) []fixAction {
		colors, err := service.Colors(ctx, uri, version)
		if err != nil {
			return nil
		}
		for _, c := range colors {
			from, to := lsp.TextPos(text, c.Range.Start), lsp.TextPos(text, c.Range.End)
			if p.Less(from) || to.Less(p) {
				continue
			}
			found, _ := service.ColorNotations(ctx, uri, version, c)
			var out []fixAction
			for _, n := range found {
				if from.Line == to.Line && strings.EqualFold(n.Label, text.Slice(from, to)) {
					continue // as it is written
				}
				reps := replacementsOf(n.Edits, text)
				out = append(out, fixAction{title: n.Label, code: true, after: true, run: func(s *State, fx flatte.Effects[State]) {
					s.replaceInFile(f, reps, fx)
				}})
			}
			return out
		}
		return nil
	}
}
