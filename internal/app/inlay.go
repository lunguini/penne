package app

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/livemd"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
)

// Inlay hints: what a language server notes in the code without it being
// part of it (a variable's type, an argument's parameter name), drawn as
// quiet pills in the line. They are display text only: a line with hints
// shows as livemd.Inserted, so every position, row, click and column goes
// through the view's display mapping (v.display, toDisp, toSrc, lineText)
// as a live Markdown line's does, and the source (carets, selections,
// copying, edits) never holds them. The visible lines' hints are asked for
// off the loop after edits and scrolling pause, and move with edits until
// the answer lands. Editor ▸ Inlay hints chooses the kinds shown.

// inlayDelay is how long after the last edit or scroll the visible lines'
// hints are asked for.
const inlayDelay = 300 * time.Millisecond

// inlayHint is one hint on a line, at a byte column of the line's text.
type inlayHint struct {
	col        int
	label      string
	kind       lsp.InlayHintKind
	padL, padR bool
	swatch     *color.NRGBA // a color's swatch (swatches.go), not a hint of the server's
}

// inlayLine is a line's hints and the text they were placed in: a line
// whose text is no longer that shows none (an edit the hints did not
// follow).
type inlayLine struct {
	text  string
	hints []inlayHint
}

// inlayHints is a file's hints by line, and the request last made for it
// (what was wanted: a new want asks again).
type inlayHints struct {
	lines map[int]inlayLine
	asked string
}

// inlayState is the pending hint request: its debounce, what it is for,
// and the servers that answered they offer none.
type inlayState struct {
	wait        pause // keyed by what it is for
	unsupported map[*languageService]bool
}

// inlayKinds reports whether hints of kind show under the setting.
func (s *State) inlayKinds(kind lsp.InlayHintKind) bool {
	switch s.settings.cfg.Editor.InlayHints {
	case config.InlayOff:
		return false
	case config.InlayTypes:
		return kind == lsp.InlayType
	case config.InlayParameters:
		return kind == lsp.InlayParameter
	}
	return true
}

// hints are the hints and the swatches that line i shows, in column order;
// none for a live view (Markdown has its own display) or a line edited
// since they were placed.
func (v paneView) hints(i int) []inlayHint {
	inlays, some := v.file.inlays.lines[i]
	colors, colored := v.file.extras.colors.lines[i]
	if !some && !colored || v.live() {
		return nil
	}
	var out []inlayHint
	line := v.file.doc.Line(i)
	if some && inlays.text == line {
		for _, h := range inlays.hints {
			if v.state.inlayKinds(h.kind) {
				out = append(out, h)
			}
		}
	}
	if colored && colors.text == line && v.state.swatches() {
		out = append(out, colors.hints...)
		slices.SortStableFunc(out, func(a, b inlayHint) int { return a.col - b.col })
	}
	return out
}

// inserts are line i's hints as display insertions.
func (v paneView) inserts(i int) []livemd.Insert {
	hints := v.hints(i)
	if len(hints) == 0 {
		return nil
	}
	out := make([]livemd.Insert, 0, len(hints))
	for _, h := range hints {
		text := h.label
		if h.padL {
			text = " " + text
		}
		if h.padR {
			text += " "
		}
		out = append(out, livemd.Insert{At: h.col, Text: text})
	}
	return out
}

// hinted reports line i showing hints: its display is not its source.
func (v paneView) hinted(i int) bool { return len(v.hints(i)) > 0 }

// anyHinted reports a line that may show hints, so moving up and down goes
// by the text as shown.
func (v paneView) anyHinted() bool {
	if len(v.file.extras.colors.lines) > 0 && v.state.swatches() {
		return true
	}
	for i := range v.file.inlays.lines {
		if v.hinted(i) {
			return true
		}
	}
	return false
}

// hintedRuns are a hinted line's runs over its display dl: the syntax
// spans (source bytes) mapped to display bytes, cut around the hints,
// and each hint's label in its style (padding left as the line's).
func hintedRuns(dl livemd.Display, spans []hintSpan, styles []lipgloss.Style) []styRun {
	var runs []styRun
	for _, sp := range spans {
		a, z := dl.Disp(sp.start), dl.Disp(sp.end)
		for _, in := range dl.Inserts {
			if in[0] >= a && in[1] <= z { // a hint inside the span: the span goes around it
				if a < in[0] {
					runs = append(runs, styRun{a, in[0], sp.style, sp.styled})
				}
				a = in[1]
			}
		}
		if a < z {
			runs = append(runs, styRun{a, z, sp.style, sp.styled})
		}
	}
	for k, in := range dl.Inserts {
		a, z := in[0], in[1]
		if strings.HasPrefix(dl.Text[a:z], " ") {
			a++
		}
		if strings.HasSuffix(dl.Text[a:z], " ") {
			z--
		}
		runs = append(runs, styRun{a, z, styles[min(k, len(styles)-1)], true})
	}
	slices.SortStableFunc(runs, func(a, b styRun) int { return a.start - b.start })
	return runs
}

// drawHints are the styles of line i's hints, a pill or a swatch's color, and
// its display dl with the swatches that would not be seen as rings.
func (v paneView) drawHints(i int, dl livemd.Display, st codeStyle) (livemd.Display, []lipgloss.Style) {
	hints := v.hints(i)
	out := make([]lipgloss.Style, len(hints))
	for k, h := range hints {
		out[k] = st.inlay
		if h.swatch == nil || k >= len(dl.Inserts) {
			continue
		}
		shown, seen := swatchColor(*h.swatch, st.ground)
		if out[k] = fg(shown); !seen {
			out[k] = st.ring
			at := dl.Inserts[k][0]
			dl.Text = dl.Text[:at] + swatchRing + dl.Text[at+len(swatchMark):]
		}
	}
	return dl, out
}

// swatchColor is c as it shows on ground, and whether it is seen there.
func swatchColor(c, ground color.NRGBA) (shown color.NRGBA, seen bool) {
	shown = theme.Over(c, ground)
	return shown, theme.Contrast(shown, ground) >= swatchSeen
}

// swatchSeen is the least contrast with the code's ground at which a color is
// told from it.
const swatchSeen = 1.2

// hintSpan is a syntax span with its style resolved, in source bytes.
type hintSpan struct {
	start, end int
	style      lipgloss.Style
	styled     bool
}

// inlayPill is how a hint's label is drawn: the muted text on a fill a
// step from the code's ground toward its text (darker in light, lighter
// in dark), so it reads as a note and not as code.
func (s *State) inlayPill(p *theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(p.TextMuted).Background(theme.Mix(s.codeGround(p), p.Text, inlayFill))
}

// codeGround is what is behind the code: a shade over the window's ground
// where the pane draws one.
func (s *State) codeGround(p *theme.Palette) color.NRGBA {
	ground, _ := layout.FillColor(p, s.paneFill())
	if ground.A < 0xff {
		ground = theme.Over(ground, p.Chrome)
	}
	return ground
}

// inlayFill is how far a hint's fill is from the code's ground toward its
// text.
const inlayFill = 0.07

// edit follows a change: hints on lines it left move with them; a line it
// rewrote keeps the hints before and after what differs in it, shifted by
// what it inserted (a hint at the change goes after it, as the caret shows
// before it); hints on lines that are gone go.
func (h *inlayHints) edit(hs editor.Hunks, text buffer.Text) {
	if len(hs) == 0 || len(h.lines) == 0 {
		return
	}
	lines := make(map[int]inlayLine, len(h.lines))
	for i, l := range h.lines {
		at, fate := hs.At(i)
		switch fate {
		case editor.Kept:
			lines[at] = l
		case editor.Rewritten:
			if moved, ok := shiftHints(l, text.Line(at)); ok {
				lines[at] = moved
			}
		}
	}
	h.lines = lines
}

// shiftHints moves l's hints into the line's new text: the bytes the two
// texts share at the start and the end bound the change.
func shiftHints(l inlayLine, now string) (inlayLine, bool) {
	old := l.text
	prefix := 0
	for prefix < len(old) && prefix < len(now) && old[prefix] == now[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(old)-prefix && suffix < len(now)-prefix && old[len(old)-1-suffix] == now[len(now)-1-suffix] {
		suffix++
	}
	out := inlayLine{text: now}
	for _, hint := range l.hints {
		switch {
		case hint.col >= len(old)-suffix:
			hint.col += len(now) - len(old)
		case hint.col > prefix:
			continue // inside what changed
		}
		out.hints = append(out.hints, hint)
	}
	return out, len(out.hints) > 0
}

// inlayHintsLater (re)starts the wait before asking for the shown files'
// hints, when what is wanted changed: another version of the text, other
// lines in view, the setting turned on.
func (s *State) inlayHintsLater(fx flatte.Effects[State]) {
	wanted := s.inlaysWanted()
	if len(wanted) == 0 {
		s.stopInlayHints()
		return
	}
	s.inlay.wait.start(fx, "lsp.inlays", inlayDelay, fmt.Sprint(wanted), func(s *State) {
		for _, w := range s.inlaysWanted() {
			s.askInlayHints(w, fx)
		}
	})
}

func (s *State) stopInlayHints() { s.inlay.wait.stop() }

// inlaysWanted are the requests the panes' files need: those whose lines
// in view were not last asked for at this version (one per file; a live
// Markdown view shows none).
func (s *State) inlaysWanted() []rangeWant {
	if s.settings.cfg.Editor.InlayHints == config.InlayOff {
		return nil
	}
	seen := map[*openFile]bool{}
	return s.rangesWanted(func(v paneView, w rangeWant) bool {
		if v.live() || seen[w.f] || s.inlay.unsupported[w.svc] || w.f.inlays.asked == w.key {
			return false
		}
		seen[w.f] = true
		return true
	})
}

// askInlayHints asks for w off the loop; the answer lands only for the
// version it was asked about.
func (s *State) askInlayHints(w rangeWant, fx flatte.Effects[State]) {
	f, svc := w.f, w.svc
	f.inlays.asked = w.key
	q := lsp.RangeQuery{URI: s.fileURI(f.path), Version: f.lspVersion, Range: w.r}
	text, version := f.doc.Text(), f.lspVersion
	service := svc.service
	flatte.Latest(fx, "lsp.inlays."+f.path, func(ctx context.Context) ([]lsp.InlayHint, error) {
		return service.InlayHints(ctx, q)
	}, func(s *State, hints []lsp.InlayHint, err error) {
		s.inlayHintsFor(svc, f, version, text, w.first, w.end, hints, err)
	})
}

// inlayHintsFor shows the hints answered for lines [first, end) of text,
// the file at version.
func (s *State) inlayHintsFor(svc *languageService, f *openFile, version int32, text buffer.Text, first, end int, hints []lsp.InlayHint, err error) {
	if s.files[f.path] != f {
		return
	}
	switch {
	case errors.Is(err, lsp.ErrInlayHintsUnsupported):
		if s.inlay.unsupported == nil {
			s.inlay.unsupported = map[*languageService]bool{}
		}
		s.inlay.unsupported[svc] = true
		return
	case err != nil, f.lspVersion != version:
		return // failed (asked again when something else is wanted) or typed since (a newer request follows)
	}
	f.inlays.set(hints, text, first, end)
}

// set replaces lines [first, end)'s hints with those answered for text.
func (h *inlayHints) set(hints []lsp.InlayHint, text buffer.Text, first, end int) {
	if h.lines == nil {
		h.lines = map[int]inlayLine{}
	}
	for i := first; i < end; i++ {
		delete(h.lines, i)
	}
	for _, hint := range hints {
		i := int(hint.At.Line)
		if i < first || i >= end || i >= text.Lines() {
			continue
		}
		line := text.Line(i)
		l := h.lines[i]
		l.text = line
		l.hints = append(l.hints, inlayHint{col: lsp.ByteColumn(line, hint.At.Character), label: hint.Label, kind: hint.Kind, padL: hint.PaddingLeft, padR: hint.PaddingRight})
		h.lines[i] = l
	}
	for i, l := range h.lines {
		slices.SortStableFunc(l.hints, func(a, b inlayHint) int { return a.col - b.col })
		h.lines[i] = l
	}
}

// refreshInlayHints is a server saying its hints changed: its files are
// asked again.
func (s *State) refreshInlayHints(svc *languageService) {
	for _, doc := range s.servers.docs {
		if doc.key == svc.key {
			doc.file.inlays.asked = ""
		}
	}
	delete(s.inlay.unsupported, svc)
}

// inlayHintsNow is the hint requests without the loop's async, for the
// offscreen snapshot.
func (s *State) inlayHintsNow(ctx context.Context) {
	for _, w := range s.inlaysWanted() {
		f := w.f
		f.inlays.asked = w.key
		hints, err := w.svc.service.InlayHints(ctx, lsp.RangeQuery{URI: s.fileURI(f.path), Version: f.lspVersion, Range: w.r})
		s.inlayHintsFor(w.svc, f, f.lspVersion, f.doc.Text(), w.first, w.end, hints, err)
	}
}

// hintSpans resolves a line's syntax spans' styles, as renderRange does.
func hintSpans(spans []syntax.Span, st codeStyle) []hintSpan {
	out := make([]hintSpan, 0, len(spans))
	pos := 0
	for _, sp := range spans {
		if sp.Start < pos || sp.Start >= sp.End {
			continue
		}
		pos = sp.End
		style, styled := st.kinds[sp.Kind]
		out = append(out, hintSpan{sp.Start, sp.End, style, styled})
	}
	return out
}
