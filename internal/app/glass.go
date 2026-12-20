package app

import (
	"slices"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
)

// glassOptions are the Translucency setting's stops, from opaque to the
// most see-through: the slider's positions, their names beside it, and
// the values saved. Strong is Flatte's most see-through readable tint
// (flatte.DefaultTranslucency), which the old switch turned on.
var glassOptions = []appearanceOption{
	{"Off", ""}, {"Faint", config.TranslucencyFaint}, {"Subtle", config.TranslucencySubtle},
	{"Medium", config.TranslucencyMedium}, {"Strong", config.TranslucencyStrong},
}

// glassSliderCols is the slider's width in cells: room for its five stops
// at an easy aim, as wide as the row can be with the level's name and the
// reset button beside it in a 120-column window (TestTranslucencyRowShowsItsLevel).
const glassSliderCols = 24

// glassStop is a's translucency as a stop of glassOptions (0: Off, also
// for a value only the file has).
func glassStop(a config.Appearance) int {
	return max(slices.IndexFunc(glassOptions, func(o appearanceOption) bool { return o.value == a.TranslucencyLevel() }), 0)
}

// glassAmount is a's translucency as the frame asks for it: 0 (opaque) to
// 1, even steps between the stops.
func glassAmount(a config.Appearance) float64 {
	return float64(glassStop(a)) / float64(len(glassOptions)-1)
}

// setGlass makes stop i (clamped) the translucency; the old switch goes,
// so the file keeps one key for it. It reports whether that changed it.
func (st *settingsState) setGlass(i int) bool {
	a := &st.cfg.Appearance
	i = min(max(i, 0), len(glassOptions)-1)
	was := *a
	a.Translucency, a.Translucent = glassOptions[i].value, false
	return *a != was
}

// glassSlider is the Translucency setting's control: a slider with a stop
// per level, the level's name beside it in body text, so the setting
// reads without the slider.
func (s *State) glassSlider() layout.Node {
	st := &s.settings
	i := glassStop(st.cfg.Appearance)
	return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Slider{NodeBase: layout.NodeBase{ID: setPrefix + keyTranslucency, W: layout.Fixed(glassSliderCols), Tooltip: "← → step through the levels"},
			// No focus ring: only a press gives it the keyboard, and a
			// native control rings for keyboard focus alone.
			Value: glassAmount(st.cfg.Appearance), Steps: len(glassOptions)},
		layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(6)}, Text: glassOptions[i].label},
	}}
}

// pressGlass starts a press on the slider: it takes the keyboard, the
// level under the pointer shows at once, and a drag follows it until the
// release saves it (dragGlass, releaseGlass).
func (s *State) pressGlass(m flatte.MouseEvent) {
	st := &s.settings
	st.control = keyTranslucency
	st.glassDrag.press(m, 0)
	st.glassRect = m.TargetRect
	s.focus.Select(int(PaneEditor))
	s.dragGlass(m)
}

// dragGlass moves the held slider to the stop under the pointer: the
// window shows each level as the pointer passes it.
func (s *State) dragGlass(m flatte.MouseEvent) {
	st := &s.settings
	r := st.glassRect
	knob := layout.Slider{Steps: len(glassOptions)}
	st.setGlass(knob.Stop(knob.ValueAt(m.X-r.X, r.W)))
}

// releaseGlass ends a press on the slider and saves the level it left.
func (s *State) releaseGlass(fx flatte.Effects[State]) {
	if s.settings.glassDrag.held {
		s.settings.glassDrag.release()
		s.saveSettings(fx)
	}
}

// glassKey steps the focused slider with ← and →, saving each step; Esc
// leaves it. It reports whether it used the key.
func (s *State) glassKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	st := &s.settings
	if st.control != keyTranslucency || st.field != "" || k.Mod != 0 {
		return false
	}
	switch k.Key {
	case flatte.KeyLeft, flatte.KeyRight:
		step := 1
		if k.Key == flatte.KeyLeft {
			step = -1
		}
		if st.setGlass(glassStop(st.cfg.Appearance) + step) {
			s.saveSettings(fx)
		}
		return true
	case flatte.KeyEscape:
		st.control = ""
		return true
	}
	if st.tabTarget == "" {
		st.control = "" // a mouse-focused slider lets it go
	}
	return false
}
