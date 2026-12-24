package app

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
)

// realMetrics are a window's metrics in the design th, with its real text
// widths: code cells as wl has them, the interface's type as CoreText sets
// it.
func realMetrics(wl flatte.LayoutEvent, th theme.Theme) layout.Metrics {
	size := func(st layout.TextStyle) float64 {
		if st.Size > 0 {
			return st.Size
		}
		switch st.Role {
		case layout.TextTitle:
			return th.Type.Title.Size
		case layout.TextPageTitle:
			return th.Type.PageTitle.Size
		case layout.TextMeta:
			return th.Type.Meta.Size
		case layout.TextCaption:
			return th.Type.Caption.Size
		case layout.TextCode:
			return th.Type.Code.Size
		}
		return th.Type.Body.Size
	}
	pitch := func(st layout.TextStyle) float64 {
		leading := st.Leading
		if leading == 0 {
			leading = 1.25 // the host's LineSpacing
		}
		return math.Round(size(st) * 1.17 * leading)
	}
	code := theme.Default().Type.Code.Size // wl's
	width := func(runs []layout.Run) (w float64) {
		for _, r := range runs {
			st, text, track := r.Style, r.Text, 0.0
			if st.Role == layout.TextCaption {
				text, track = strings.ToUpper(text), th.Type.Caption.Tracking*size(st)
			}
			st.Bold = st.Bold || st.Role == layout.TextCaption || st.Role == layout.TextStrong || st.Role == layout.TextTitle || st.Role == layout.TextPageTitle
			xs := wl.MeasureProse([]layout.Run{{Text: text, Style: st}}, size(r.Style)/code)
			w += xs[len(xs)-1] + track*float64(len([]rune(text)))
		}
		return w
	}
	measure := func(runs []layout.Run, maxWidth float64) (float64, float64) {
		w, h, line, tall := 0.0, 0.0, 0.0, 0.0
		space := 0.0 // at the line's end, where it takes no room
		end := func() { w, h, line, tall, space = max(w, line-space), h+tall, 0, 0, 0 }
		for _, r := range runs {
			for i, par := range strings.Split(r.Text, "\n") {
				if i > 0 {
					end()
				}
				tall = max(tall, pitch(r.Style))
				words := []string{par}
				if maxWidth > 0 {
					words = nil
					for _, word := range strings.SplitAfter(par, " ") {
						words = append(words, strings.SplitAfter(word, "-")...)
					}
				}
				for _, word := range words {
					at, bare := width([]layout.Run{{Text: word, Style: r.Style}}), width([]layout.Run{{Text: strings.TrimRight(word, " "), Style: r.Style}})
					if maxWidth > 0 && line > 0 && line+bare > maxWidth+0.01 {
						end()
						tall = pitch(r.Style)
					}
					line += at
					if space = 0; maxWidth > 0 {
						space = at - bare
					}
				}
			}
		}
		end()
		return w, h
	}
	return layout.Metrics{
		Column: windowMetrics.Column, Line: wl.Line, Step: th.Space[1], DefaultPadding: true, Sizes: th.Size, Faces: wl.Faces,
		Insets:        layout.Insets{Vertical: th.Space[0], Horizontal: th.Size.ControlInset, Panel: th.Space[2]},
		ControlHeight: th.Size.Control,
		MeasureProse:  wl.MeasureProse,
		MeasureRuns:   measure,
		MeasureText: func(text string, st layout.TextStyle, maxWidth float64) (float64, float64) {
			return measure([]layout.Run{{Text: text, Style: st}}, maxWidth)
		},
	}
}

// settledScene is s's frame at cols by rows cells as a window shows it.
func settledScene(s *State, wl flatte.LayoutEvent, m layout.Metrics, cols, rows int) layout.Scene {
	windowFrame(s, wl, m, nil) // a window knows its line before it is resized
	Handle(s, flatte.ResizeEvent{Width: cols, Height: rows}, flatte.Effects[State]{})
	windowFrame(s, wl, m, nil)
	windowFrame(s, wl, m, nil)
	return layout.LayoutScene(View(s, flatte.RenderContext{Width: cols, Height: rows, Graphical: true}).Root, float64(cols)*m.Column, float64(rows)*m.Line, m)
}

// cutText is what sc shows cut: text with no room for its height or its
// width, and controls squeezed out or past the window's edge.
//
// Not in it, as they are Flatte's own sizes that do not follow the text: a
// list row (theme.Sizes.Row), a kit.Chip and a popover's bare field, a line
// of code tall.
func cutText(sc layout.Scene, m layout.Metrics, w, h float64, covered bool) (out []string) {
	tall := func(th, room float64) bool { return th > room+0.5 && room != m.Sizes.Row }
	say := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	shown := func(r, clip layout.PointRect) bool { // not scrolled out of view
		return r.X < clip.X+clip.W && r.X+r.W > clip.X && r.Y < clip.Y+clip.H && r.Y+r.H > clip.Y
	}
	least := func(st layout.TextStyle, text string) float64 {
		r := []rune(text)
		if len(r) <= 4 {
			w, _ := m.MeasureText(text, st, 0)
			return w
		}
		w, _ := m.MeasureText(string(r[:3])+"…", st, 0)
		return w
	}
	for _, op := range sc.Ops {
		switch op := op.(type) {
		case layout.TextOp:
			if strings.TrimSpace(op.Text) == "" || !shown(op.Rect, op.Clip) && op.Rect.W > 0 && op.Rect.H > 0 {
				continue
			}
			room := 0.0
			if op.Wrap {
				room = op.Rect.W
			}
			runs := op.Runs
			if len(runs) == 0 {
				runs = []layout.Run{{Text: op.Text, Style: op.Style}}
			}
			tw, th := m.MeasureRuns(runs, room)
			if chip := op.Style.Role == layout.TextMeta && op.Rect.H == m.Line; tall(th, op.Rect.H) && !chip {
				say("%q (%s) is %.0fpt tall in %.0fpt", op.Text, op.ID, th, op.Rect.H)
			}
			switch {
			case op.Truncate && op.Rect.W+0.5 < min(tw, least(runs[0].Style, op.Text)):
				say("%q (%s) shows next to nothing in %.0fpt", op.Text, op.ID, op.Rect.W)
			case !op.Truncate && tw > op.Rect.W+0.5:
				say("%q (%s) is %.0fpt wide in %.0fpt", op.Text, op.ID, tw, op.Rect.W)
			}
		case layout.ControlOp:
			if !shown(op.Rect, op.Clip) && op.Rect.W > 0 && op.Rect.H > 0 {
				continue
			}
			room := op.Content
			if room == (layout.PointRect{}) {
				room = op.Rect
			}
			if op.Icon == layout.IconNone && op.Label != "" {
				tw, th := m.MeasureText(op.Label, op.Style, 0)
				if op.Kind != layout.ControlButton {
					mark, _ := layout.ToggleIndicator(m.Sizes, layout.ToggleCheckbox)
					tw += mark
				}
				edge := 2.0 // of its bezel
				if op.Plain {
					edge = -0.5
				}
				if tw > op.Rect.W-edge || tall(th, op.Rect.H) && !op.Plain { // a plain button's text is not clipped to it
					say("control %q (%s), %.0f×%.0fpt, in %.0f×%.0fpt", op.Label, op.ID, tw, th, room.W, op.Rect.H)
				}
			}
			if op.Rect.W < 8 || op.Rect.H < 8 || op.Rect.X < -0.5 || op.Rect.Y < -0.5 || op.Rect.X+op.Rect.W > w+0.5 || op.Rect.Y+op.Rect.H > h+0.5 && op.Clip.H > h-1 {
				say("control %q (%s) at %+v", op.Label, op.ID, op.Rect)
			}
		case layout.InputOp:
			if !shown(op.Rect, op.Clip) && op.Rect.W > 0 && op.Rect.H > 0 {
				continue
			}
			field := op.Field
			if field == (layout.PointRect{}) {
				field = op.Rect
			}
			if _, th := m.MeasureText("M", op.Style, 0); tall(th, field.H) && !(op.Bare && field.H == m.Line) || op.Rect.W < 24 {
				say("field %s is %.0f×%.0fpt", op.ID, op.Rect.W, field.H)
			}
		}
	}
	view := layout.PointRect{W: w, H: h}
	for id, r := range sc.Rects {
		_, base, _ := paneOf(id)
		if strings.HasSuffix(base, ".view") && base != idTabs+".view" && r.H < 1.5*m.Sizes.Row {
			say("the list %s has %.0fpt", id, r.H)
		}
	}
	// What starts in a pane ends in it.
	for _, id := range []string{idRailLeft, idRailRight, idSideLeft, idSideRight, idBottomArea, idTreePane, idCommitPane, idSessionsPane, idOutlinePane, idSearchPane, idProblemsPane} {
		pane, ok := sc.Rects[id]
		if !ok || covered { // an overlay is drawn over the panes
			continue
		}
		for _, op := range sc.Ops {
			var r layout.PointRect
			var name string
			switch op := op.(type) {
			case layout.TextOp:
				r, name = op.Rect, op.Text
				if tw, _ := m.MeasureText(op.Text, op.Style, 0); !op.Wrap && !op.Truncate && len(op.Runs) == 0 {
					r.W = max(r.W, tw)
				}
				if op.Clip != view {
					continue
				}
			case layout.ControlOp:
				if r, name = op.Rect, op.ID; op.Clip != view {
					continue
				}
			default:
				continue
			}
			inside := r.X >= pane.X && r.X < pane.X+pane.W && r.Y >= pane.Y && r.Y < pane.Y+pane.H
			if inside && (r.X+r.W > pane.X+pane.W+0.5 || r.Y+r.H > pane.Y+pane.H+0.5) {
				say("%q leaves %s: %+v in %+v", name, id, r, pane)
			}
		}
	}
	return out
}

func TestNothingIsCut(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	wl := realWindowLayout(t)
	for _, at := range []struct {
		name       string
		look       config.Appearance
		cols, rows int
	}{
		{"18pt compact", config.Appearance{Density: config.DensityCompact, FontSize: 18}, 140, 44},
		{"smallest", config.Appearance{}, WindowOptions().MinWidth, WindowOptions().MinHeight},
		{"smallest 18pt compact", config.Appearance{Density: config.DensityCompact, FontSize: 18}, WindowOptions().MinWidth, WindowOptions().MinHeight},
	} {
		for _, surface := range designSurfaces() {
			t.Run(at.name+"/"+surface.name, func(t *testing.T) {
				s := surface.show(t)
				s.settings.cfg.Appearance.Density, s.settings.cfg.Appearance.FontSize = at.look.Density, at.look.FontSize
				th := theme.Default()
				if d := themeFor(s.settings.cfg.Appearance); d != nil {
					th = *d
				}
				m := realMetrics(wl, th)
				sc := settledScene(s, wl, m, at.cols, at.rows)
				for _, cut := range cutText(sc, m, float64(at.cols)*m.Column, float64(at.rows)*m.Line, s.activeOverlay() != overlayNone || surface.name == "blame") {
					t.Error(cut)
				}
			})
		}
	}
}

// Every tool pane, overlay and page has a surface, so a new one is walked by
// the test above and drawn by TestDesignReviewSnapshots.
func TestEverySurfaceIsInTheTable(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	pages := map[string]func(paneView) bool{
		"the welcome page": func(v paneView) bool { return v.state.welcomeShownIn(v.index) },
		"Settings":         paneView.settingsShown,
		"a diff":           func(v paneView) bool { return v.shownDiff() != nil },
		"changes":          func(v paneView) bool { return v.shownChanges() != nil },
		"a branch review":  func(v paneView) bool { cl := v.shownChanges(); return cl != nil && cl.branch != nil },
		"history":          func(v paneView) bool { return v.shownHistory() != nil },
		"a merge":          func(v paneView) bool { return v.shownMerge() != nil },
	}
	tools, overlays, shown := map[string]bool{}, map[overlay]bool{}, map[string]bool{}
	for _, surface := range designSurfaces() {
		t.Run(surface.name, func(t *testing.T) {
			s := surface.show(t)
			for _, tool := range toolTable() {
				tools[tool.id] = tools[tool.id] || tool.isOpen(s)
			}
			overlays[s.activeOverlay()] = true
			for i := range s.panes {
				for name, shows := range pages {
					shown[name] = shown[name] || shows(s.paneView(i))
				}
			}
		})
	}
	for _, tool := range toolTable() {
		if !tools[tool.id] {
			t.Errorf("no surface shows the tool %s: add one to designSurfaces", tool.id)
		}
	}
	for _, o := range overlayTable {
		if !overlays[o.kind] {
			t.Errorf("no surface shows overlay %d: add one to designSurfaces", o.kind)
		}
	}
	for name := range pages {
		if !shown[name] {
			t.Errorf("no surface shows %s: add one to designSurfaces", name)
		}
	}
}
