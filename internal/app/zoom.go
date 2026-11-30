package app

import "github.com/lunguini/flatte"

// zoom steps the code text a point larger or smaller, or back to its
// default size: the Settings page's code size, saved like it. The
// terminal follows unless it has a size of its own.
func (s *State) zoom(id string, fx flatte.Effects[State]) {
	a := &s.settings.cfg.Appearance
	switch id {
	case mZoomIn:
		codeSize.set(a, codeSize.shown(*a)+1)
	case mZoomOut:
		codeSize.set(a, codeSize.shown(*a)-1)
	default:
		codeSize.set(a, defaultCodePoints())
	}
	s.settings.resetSize()
	s.saveSettings(fx)
}
