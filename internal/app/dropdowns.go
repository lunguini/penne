package app

import (
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
)

// settingDropdown is a flatui.Select drawn in a pane: a setting's (its
// ID setPrefix and its key) or the Git log's filters. chosen is what
// choosing option i does, reporting whether it changed the settings (they
// are saved then); a click on it focuses pane.
type settingDropdown struct {
	id     string
	sel    *flatui.Select
	chosen func(i int, fx flatte.Effects[State]) bool
	pane   Pane
}

// syncDropdown supplies one options list and selection policy for a setting
// dropdown; callers own normalization, fallback and searchability.
func syncDropdown(sel *flatui.Select, options []appearanceOption, value string, normalize func(string) string, fallback int, searchable bool) {
	if normalize != nil {
		value = normalize(value)
	}
	labels := make([]string, len(options))
	at := fallback
	if at < 0 || at >= len(options) {
		at = 0
	}
	for i, option := range options {
		labels[i] = option.label
		if option.value == value {
			at = i
		}
	}
	sel.SetOptions(labels)
	sel.SetSearchable(searchable)
	if len(options) > 0 {
		sel.Select(at)
	}
}

// dropdowns are the selects of the settings page and the Git log: one
// place handles their clicks, keys and dismissal.
func (s *State) dropdowns() []settingDropdown {
	st := &s.settings
	setting := func(key string, sel *flatui.Select, chosen func(int) bool) settingDropdown {
		return settingDropdown{setPrefix + key, sel, func(i int, _ flatte.Effects[State]) bool { return chosen(i) }, PaneEditor}
	}
	return append([]settingDropdown{
		setting(keyKeymap, &st.keymap, s.keymapChosen),
		setting(keyTheme, &st.themeChoice, s.themeChosen),
	}, s.logDropdowns()...)
}

// layoutSelects supplies popup geometry to the open control. Layout events
// are frequent, so avoid building the dropdown list with its callbacks when
// none is open.
func (s *State) layoutSelects(e flatte.LayoutEvent) {
	st, log := &s.settings, &s.gitLog
	if st.choice.IsOpen() {
		st.choice.Handle(setPrefix+st.control, e)
	}
	if !st.keymap.IsOpen() && !st.themeChoice.IsOpen() && !log.branch.IsOpen() && !log.author.IsOpen() && !log.date.IsOpen() {
		return
	}
	for _, d := range s.dropdowns() {
		if d.sel.IsOpen() {
			d.sel.Handle(d.id, e)
		}
	}
}

// closeHiddenSelects closes the popups of a page no longer shown: open
// unseen, one would take the next press (capturedSelect). It runs after
// every event, so it names the selects rather than building dropdowns.
func (s *State) closeHiddenSelects() {
	st, log := &s.settings, &s.gitLog
	if !s.settingsShown() {
		st.choice.Close()
		st.keymap.Close()
		st.themeChoice.Close()
	}
	if !log.open {
		log.author.Close()
		log.date.Close()
	}
	if !log.open || log.tree.shown { // the tree is there in its place
		log.branch.Close()
	}
}

// dropdownEvent gives the dropdowns keyboard and window focus events.
// Pointer routing uses capturedSelect and mouseSelect so an open dropdown
// always gets its events before a closed control.
func (s *State) dropdownEvent(ev flatte.Event, fx flatte.Effects[State]) bool {
	_, isKey := ev.(flatte.KeyEvent)
	for _, d := range s.dropdowns() {
		if isKey && !d.sel.IsOpen() {
			continue // a closed one has no keyboard focus
		}
		if s.handleDropdown(d, ev, fx) {
			return true
		}
	}
	return false
}

func (s *State) handleDropdown(d settingDropdown, ev flatte.Event, fx flatte.Effects[State]) bool {
	was := d.sel.Selected()
	if !d.sel.Handle(d.id, ev) {
		return false
	}
	if m, ok := ev.(flatte.MouseEvent); ok && m.Action == flatte.MousePress && overID(d.id, m.Target) {
		s.focus.Select(int(d.pane))
		if d.pane == PaneGitLog {
			s.gitLog.field = "" // the log's text filters lose the keyboard
		}
	}
	if d.id == idLogAuthor && d.sel.IsOpen() {
		s.readLogAuthors(fx)
	}
	if d.sel.Selected() != was && d.chosen(d.sel.Selected(), fx) {
		s.saveSettings(fx)
	}
	return true
}

// capturedSelect gives an open selector and the rest of a gesture the
// selector began priority over the controls behind it.
func (s *State) capturedSelect(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if s.settings.choice.Captures(m) {
		s.choiceEvent(m, fx)
		return true
	}
	for _, d := range s.dropdowns() {
		if d.sel.Captures(m) {
			s.handleDropdown(d, m, fx)
			return true
		}
	}
	return false
}

// mouseSelect gives a closed selector a fresh press once an overlay or
// held pointer gesture has had its events.
func (s *State) mouseSelect(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Action != flatte.MousePress || isWheel(m.Button) {
		return false
	}
	if m.Button == flatte.MouseLeft {
		s.settings.tabTarget = ""
	}
	if m.Button == flatte.MouseLeft && strings.HasPrefix(m.Target, setPrefix) {
		if i, on := s.settingsPaneAt(m); on {
			s.activatePane(i)
		}
	}
	for _, d := range s.dropdowns() {
		if overID(d.id, m.Target) && (d.pane != PaneEditor || s.settingsShown()) {
			if s.handleDropdown(d, m, fx) {
				return true
			}
		}
	}
	return s.choiceEvent(m, fx)
}

// overID reports whether target is the control laid out with id or one
// of its parts ("id:…"), as Flatte's widgets name them.
func overID(id, target string) bool {
	return target == id || strings.HasPrefix(target, id+":")
}

// syncThemeChoice keeps the theme's dropdown on the settings' theme.
func (s *State) syncThemeChoice() {
	st := &s.settings
	syncDropdown(&st.themeChoice, st.themeChoices(), st.cfg.Appearance.Theme, themeKey, 0, true)
}

// settingChoice is choice key's value as set and its options: the
// keymap's and theme's dropdowns, or a choice of optionChoice's (nil
// options for another key). The welcome and the launcher choose through
// it, as the settings page does.
func (s *State) settingChoice(key string) (string, []appearanceOption) {
	c := &s.settings.cfg
	switch key {
	case keyKeymap:
		return c.Keymap.Preset, keymapOptions
	case keyTheme:
		return themeKey(c.Appearance.Theme), s.settings.themeChoices()
	}
	if cur, opts := s.optionChoice(key); cur != nil {
		return *cur, opts
	}
	return "", nil
}

// choiceSelected is choice key's option as set (-1: one it does not
// offer).
func (s *State) choiceSelected(key string) int {
	cur, opts := s.settingChoice(key)
	return optionIndex(key, cur, opts)
}

// chooseSetting sets choice key to option i, its dropdown following, as
// the settings page does; it reports whether a setting changed (the
// caller saves).
func (s *State) chooseSetting(key string, i int) bool {
	switch key {
	case keyKeymap:
		changed := s.keymapChosen(i)
		s.syncKeymapChoice()
		return changed
	case keyTheme:
		changed := s.themeChosen(i)
		s.syncThemeChoice()
		return changed
	}
	dst, opts := s.optionChoice(key)
	if v, ok := optionValue(strconv.Itoa(i), opts); ok && dst != nil && v != *dst {
		*dst = v
		return true
	}
	return false
}

// themeChosen applies the theme dropdown's choice when it is a change.
func (s *State) themeChosen(i int) bool {
	options := s.settings.themeChoices()
	if i < 0 || i >= len(options) {
		return false
	}
	a := &s.settings.cfg.Appearance
	if v := options[i].value; v != themeKey(a.Theme) {
		a.Theme = v
		return true
	}
	return false
}
