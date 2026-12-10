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

// dropdownClick handles a press on a dropdown's button or option, and
// closes an open one a press elsewhere misses; it reports whether the
// press was a dropdown's.
func (s *State) dropdownClick(target string, fx flatte.Effects[State]) bool {
	for _, d := range s.dropdowns() {
		wasOpen := d.sel.IsOpen()
		if d.sel.Click(target, d.id) {
			if wasOpen && !d.sel.IsOpen() && d.chosen(d.sel.Selected(), fx) {
				s.saveSettings(fx)
			}
			s.focus.Select(int(d.pane))
			return true
		}
		if d.sel.IsOpen() && !strings.HasPrefix(target, d.id+":") { // its search field keeps it open
			d.sel.Close()
		}
	}
	return false
}

// dropdownKey handles a key while a dropdown is open: Escape and Tab close
// it, ↑ ↓ move, Enter chooses, typing searches a searchable one.
func (s *State) dropdownKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	for _, d := range s.dropdowns() {
		if !d.sel.IsOpen() {
			continue
		}
		switch k.Key {
		case flatte.KeyEscape, flatte.KeyTab:
			d.sel.Close()
		case flatte.KeyUp:
			d.sel.MoveUp()
		case flatte.KeyDown:
			d.sel.MoveDown()
		case flatte.KeyEnter:
			d.sel.Confirm()
			if !d.sel.IsOpen() && d.chosen(d.sel.Selected(), fx) {
				s.saveSettings(fx)
			}
		default:
			return d.sel.Edit(k)
		}
		return true
	}
	return false
}

// dismissDropdowns closes the open dropdowns a press on target misses.
func (s *State) dismissDropdowns(target string) {
	for _, d := range s.dropdowns() {
		if d.sel.IsOpen() && target != d.id && !strings.HasPrefix(target, d.id+":") {
			d.sel.Close()
		}
	}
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
