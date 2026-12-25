package app

import (
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"
)

// A stop is a control, identified by its layout ID so that resizing or
// editing a setting never transfers focus to an unrelated control.
type settingsStop struct {
	id    string
	field bool
}

func (s *State) settingsFocused(id string) bool {
	return id != "" && s.settings.tabTarget == id && s.settingsShown() && s.focused() == PaneEditor && s.activeOverlay() == overlayNone
}

// settingsControl visits the individual controls of a setting's compound
// row (a size stepper, for example). Selects are handled as single stops
// by the caller, regardless of which layout branch fits.
func settingsControl(n layout.Node, focused string, visit func(settingsStop)) layout.Node {
	add := func(id string, disabled, field bool) bool {
		if id == "" || disabled {
			return false
		}
		if visit != nil {
			visit(settingsStop{id, field})
		}
		return id == focused
	}
	children := func(nodes []layout.Node) []layout.Node {
		kids := make([]layout.Node, len(nodes))
		for i, child := range nodes {
			kids[i] = settingsControl(child, focused, visit)
		}
		return kids
	}
	switch c := n.(type) {
	case layout.Button:
		c.Focused = add(c.ID, c.Disabled, false) || c.Focused
		return c
	case layout.Toggle:
		c.Focused = add(c.ID, c.Disabled, false) || c.Focused
		return c
	case layout.Slider:
		c.Focused = add(c.ID, c.Disabled, false) || c.Focused
		return c
	case layout.Input:
		c.Focused = add(c.ID, false, true) || c.Focused
		return c
	case layout.Row:
		c.Children = children(c.Children)
		return c
	case layout.Col:
		c.Children = children(c.Children)
		return c
	}
	return n
}

func (s *State) settingSelect(d settingDef) bool {
	_, _, choice := s.choiceLabels(d.key)
	return choice || d.key == keyKeymap || d.key == keyTheme
}

// settingsStops follows the form's section order and includes only controls
// that are present and enabled. The group list and shortcuts outline each
// take one stop: arrows navigate inside them. What a search found comes
// right after it.
func (s *State) settingsStops() []settingsStop {
	st := &s.settings
	search, rest := settingsStop{keySettingsSearch, true}, []settingsStop{{idSettingsGroups, false}}
	if _, ok := s.rects[idSettingsOpenFile]; ok {
		rest = append(rest, settingsStop{idSettingsOpenFile, false}, settingsStop{idSettingsRevealFile, false})
	}
	stops, searching := []settingsStop{search}, strings.TrimSpace(st.query.Value) != ""
	if !searching {
		stops = append(stops, rest...)
	}
	for _, section := range st.shownSections(s.settingDefinitions()) {
		for _, d := range section.defs {
			id := setPrefix + d.key
			if s.settingSelect(d) {
				stops = append(stops, settingsStop{id, false})
			} else if d.control != nil {
				settingsControl(d.control(), "", func(stop settingsStop) { stops = append(stops, stop) })
			}
			if d.changed {
				stops = append(stops, settingsStop{id + resetSuffix, false})
			}
		}
	}
	if st.showShortcutTree() {
		s.ensureShortcutTree()
		stops = append(stops, settingsStop{idShortcutTree, false})
		for _, row := range st.shortcuts.VisibleRows() {
			if _, ok := st.cfg.Keymap.Bindings[strings.TrimPrefix(row.ID, keyShortcutPrefix)]; ok {
				stops = append(stops, settingsStop{setPrefix + row.ID + resetSuffix, false})
			}
		}
	}
	if searching {
		stops = append(stops, rest...)
	}
	return stops
}

func (s *State) tabSettings(back bool, fx flatte.Effects[State]) {
	st := &s.settings
	at := st.tabTarget
	if st.field != "" {
		at = setPrefix + st.field
		if st.field == keySettingsSearch {
			at = keySettingsSearch
		}
	} else if st.control != "" {
		at = setPrefix + st.control
	}
	s.commitField(fx)
	st.control = ""
	st.choice.Close()
	st.keymap.Close()
	st.themeChoice.Close()
	stops := s.settingsStops()
	var ring flatui.FocusRing
	ring.SetCount(len(stops))
	i := slices.IndexFunc(stops, func(stop settingsStop) bool { return stop.id == at })
	if i >= 0 {
		ring.Select(i)
		if back {
			ring.Prev()
		} else {
			ring.Next()
		}
	} else if back {
		ring.Prev() // start at the last control
	}
	s.takeSettingsStop(stops[ring.Index()], fx)
}

func (s *State) takeSettingsStop(stop settingsStop, fx flatte.Effects[State]) {
	st := &s.settings
	st.tabTarget = stop.id
	if stop.field {
		st.field = strings.TrimPrefix(stop.id, setPrefix)
	} else if key, ok := s.choiceAt(stop.id); ok {
		s.takeChoice(key, fx)
	} else if stop.id == setPrefix+keyTranslucency {
		st.control = keyTranslucency
	}
	s.revealSettingsFocus()
}

// Reveal the focused control using the solved scroll geometry (including
// controls outside the viewport). A segmented select has a track ID in
// its wide layout and the button's ID in its narrow layout.
func (s *State) revealSettingsFocus() {
	st := &s.settings
	id := st.tabTarget
	if id == idShortcutTree {
		id = st.shortcuts.CursorID()
	}
	if _, ok := s.rects[id+":track"]; ok {
		id += ":track"
	}
	if top, bottom, ok := s.shortcutSpan(id); ok { // its row may be out of view, so not laid out
		st.revealDue = false
		st.scroll.at = s.clampGlide(revealSpan(st.scroll.at, top, bottom, st.viewLines, false), idSettingsView, idSettingsContent)
		return
	}
	view, haveView := s.rects[idSettingsView]
	content := s.rects[idSettingsContent]
	r, ok := s.rects[id]
	st.revealDue = haveView && !ok && id != ""
	if !haveView || !ok || view.H <= 0 || r.X < view.X {
		return
	}
	if s.line > 0 {
		if p, ok := st.focusPoints[id]; ok {
			v, c := st.focusPoints[idSettingsView], st.focusPoints[idSettingsContent]
			st.scroll.at = s.clampGlide(revealSpan(st.scroll.at, (p.Y-c.Y)/s.line, (p.Y+p.H-c.Y)/s.line, v.H/s.line, false), idSettingsView, idSettingsContent)
			return
		}
	}
	st.scroll.at = s.clampGlide(revealSpan(st.scroll.at, float64(r.Y-content.Y), float64(r.Y+r.H-content.Y), float64(view.H), true), idSettingsView, idSettingsContent)
}

// settingsEscape is Escape on the page: it leaves the field of a setting,
// clears the search, then closes the page.
func (s *State) settingsEscape(fx flatte.Effects[State]) {
	st := &s.settings
	switch {
	case st.field != "" && st.field != keySettingsSearch:
		s.commitField(fx)
		st.tabTarget = ""
	case st.query.Value != "":
		s.cancelFieldPaste(&st.query)
		st.query = flatui.TextField{}
		s.focusSettingsSearch(fx)
	default:
		s.closeSettings(fx)
	}
}

// settingsTabKey handles the non-text controls whose focus was given by
// Tab. An open Select retains its own keys and Escape.
func (s *State) settingsTabKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	st := &s.settings
	if k.Key == flatte.KeyTab && k.Mod&^flatte.ModShift == 0 {
		s.tabSettings(k.Mod == flatte.ModShift, fx)
		return true
	}
	if st.tabTarget == "" || k.Mod != 0 {
		return false
	}
	if k.Key == flatte.KeyEscape {
		return false // settingsEscape's
	}
	if st.field != "" {
		return false
	}
	if st.tabTarget == idShortcutTree {
		used := s.shortcutTreeKey(k)
		if used {
			s.revealSettingsFocus()
		}
		return used
	}
	for _, d := range s.dropdowns() {
		if d.id == st.tabTarget {
			return s.handleDropdown(d, k, fx)
		}
	}
	if k.Key != flatte.KeyEnter && (k.Key != flatte.KeyCharacter || k.Rune != ' ') {
		return false
	}
	if st.tabTarget == idSettingsGroups || st.control == keyTranslucency {
		return true
	}
	if st.control != "" {
		// The segmented control's popup is the same Select as its track.
		// Enter/Space opens it only when the options are collapsed.
		if _, wide := s.rects[st.tabTarget+":track"]; !wide {
			st.choice.Open()
		}
		return true
	}
	for i, stop := range s.settingsStops() {
		if stop.id == st.tabTarget {
			if stop.field {
				st.field = strings.TrimPrefix(stop.id, setPrefix)
			} else {
				s.settingsClick(flatte.MouseEvent{Target: stop.id, Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
				// Reset and Remove may make their own stop disappear. Keep
				// focus with the neighboring control on the current page.
				if s.settingsShown() && s.activeOverlay() == overlayNone {
					stops := s.settingsStops()
					if !slices.ContainsFunc(stops, func(next settingsStop) bool { return next.id == stop.id }) {
						s.takeSettingsStop(stops[max(0, min(i-1, len(stops)-1))], fx)
					}
				}
			}
			return true
		}
	}
	return false
}
