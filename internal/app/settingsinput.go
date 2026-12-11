package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/lsp"
)

// settingsClick handles a press on the page; it reports whether it was
// the page's.
func (s *State) settingsClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Target == idOpenSettings {
		s.openSettings(fx)
		return true
	}
	if !s.settingsShown() {
		return false
	}
	st := &s.settings
	if st.choiceOpen != "" && m.Target != setPrefix+st.choiceOpen && !strings.HasPrefix(m.Target, setPrefix+st.choiceOpen+":") {
		st.choiceOpen = ""
	}
	if m.Button == flatte.MouseLeft && m.Action == flatte.MousePress {
		if m.Target != setPrefix+keyTranslucency {
			st.slider = "" // a press elsewhere takes the keyboard from the slider
		}
		// The commands' tree: a menu's row folds it, a command's records.
		if st.treeBuilt {
			rows := st.shortcuts.VisibleRows()
			if menu, ok := strings.CutPrefix(m.Target, keyShortcutGroup); ok {
				st.shortcuts.Toggle(m.Target)
				st.shortcuts.SelectVisible(slices.IndexFunc(rows, func(r flatui.TreeRow) bool { return r.ID == keyShortcutGroup+menu }))
				s.focus.Select(int(PaneEditor))
				return true
			}
			if id, ok := strings.CutPrefix(m.Target, keyShortcutPrefix); ok {
				st.shortcuts.SelectVisible(slices.IndexFunc(rows, func(r flatui.TreeRow) bool { return r.ID == m.Target }))
				s.startRecording(keyShortcutPrefix + id)
				return true
			}
		}
		// A dropdown's button opens it, an option chooses.
		if s.dropdownClick(m.Target, fx) {
			return true
		}
	}
	if m.Target == idSettingsOpenFile || m.Target == idSettingsRevealFile {
		s.openSettingsFile(m.Target == idSettingsRevealFile, fx)
		return true
	}
	if key, ok := strings.CutPrefix(m.Target, setPrefix); ok {
		if st.recording != "" && key != st.recording {
			st.recording = ""
		}
		if k, reset := strings.CutSuffix(key, resetSuffix); reset {
			s.resetSetting(k, fx)
			return true
		}
		if key == keyLanguageAdd+addPickSuffix {
			s.commitField(fx)
			ext, ok := normalExt(st.addExt.Value)
			if !ok {
				s.notice = "Type an extension first, like .rs"
				return true
			}
			s.openLanguageForExt(ext, m.Target)
			return true
		}
	}
	if m.Target == keySettingsSearch {
		if st.field != keySettingsSearch {
			s.commitField(fx)
		}
		st.field = keySettingsSearch
		s.focus.Select(int(PaneEditor))
		s.inputEvent(m, fx)
		return true
	}
	if id, ok := strings.CutPrefix(m.Target, setGroupPrefix); ok {
		s.showGroup(id, fx)
		s.focus.Select(int(PaneEditor))
		return true
	}
	key, ok := strings.CutPrefix(m.Target, setPrefix)
	if !ok {
		s.commitField(fx) // a press elsewhere leaves a field
		return false
	}
	key, option, _ := strings.Cut(key, ":") // a kit.Segmented option: key:index
	if option == "" {
		if _, selected, ok := s.choiceSelection(key); ok {
			if st.field != "" {
				s.commitField(fx)
			}
			if st.choiceOpen == key {
				st.choiceOpen = ""
			} else {
				st.choiceOpen, st.choiceIndex = key, selected
			}
			s.focus.Select(int(PaneEditor))
			return true
		}
	} else if st.choiceOpen == key {
		st.choiceOpen = ""
	}
	if (option != "" || !s.flipSetting(key)) && !s.valueSettingClick(key, option, m, fx) {
		return true
	}
	s.commitField(fx)
	s.saveSettings(fx)
	return true
}

// valueSettingClick handles a press on a setting's control that is not a
// switch (flipSetting has those); it reports whether the settings changed
// and are to be saved.
func (s *State) valueSettingClick(key, option string, m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	st := &s.settings
	c := &st.cfg
	if lang, ok := strings.CutPrefix(key, keyServerChoice); ok {
		options := lsp.ServerOptions(lang)
		i, err := strconv.Atoi(option)
		if err != nil || i < 0 || i >= len(options) {
			return false
		}
		choice := options[i].ID
		if choice == s.serverChoice(lang) {
			return true
		}
		c.LanguageServerChoices = cloneStringMap(c.LanguageServerChoices)
		if c.LanguageServerChoices == nil {
			c.LanguageServerChoices = map[string]string{}
		}
		c.LanguageServerChoices[lang] = choice
		s.restartLanguage(lang)
		return true
	}
	switch key {
	case keyTranslucency:
		s.pressGlass(m) // saved on the release
		return false
	case keyTextSize + smallerSuffix, keyTextSize + largerSuffix, keyCodeSize + smallerSuffix, keyCodeSize + largerSuffix:
		if st.field != "" {
			s.commitField(fx)
		}
		size, down := strings.CutSuffix(key, smallerSuffix)
		size = strings.TrimSuffix(size, largerSuffix)
		step := 1.0
		if down {
			step = -1
		}
		ts := sizeOf(size)
		ts.set(&c.Appearance, ts.shown(c.Appearance)+step)
		st.resetSize()
	case keyTermSize + smallerSuffix, keyTermSize + largerSuffix:
		if st.field != "" {
			s.commitField(fx)
		}
		step := 1.0
		if strings.HasSuffix(key, smallerSuffix) {
			step = -1
		}
		st.setTermPoints(st.termPointsShown() + step)
		st.resetSize()
	case keyTermSpacing:
		if !st.setSpacing(option) {
			return false
		}
	case keyScrollback:
		i, err := strconv.Atoi(option)
		if err != nil || i < 0 || i >= len(scrollbackOptions) {
			return false
		}
		c.Terminal.Scrollback = scrollbackOptions[i]
	case keyLanguageExtension:
		c.LanguageExtensions = cloneStringMap(c.LanguageExtensions)
		delete(c.LanguageExtensions, option)
		s.refreshLanguages(fx)
	case keyFont, keyCodeFont, keyTermFont:
		if st.fontPicking() {
			s.commitField(fx)
			s.openFontPicker(key, fx)
			return false
		}
		fallthrough
	case keyShell, keyAgentCommand, keyTextSize, keyCodeSize, keyTermSize, keyLanguageAdd, keyHideAdd, keyExtQuery:
		if st.field != key {
			s.commitField(fx)
		}
		st.field = key
		s.focus.Select(int(PaneEditor))
		s.inputEvent(m, fx)
		return false
	default:
		return s.moreSettingClick(key, option, fx)
	}
	return true
}

func (s *State) mouseSettings(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if isWheel(m.Button) {
		// Anywhere over the page's window, whatever is under the pointer
		// (the Shortcuts' rows too), and in whichever pane it is.
		if s.rects[idSettingsView].Contains(m.X, m.Y) && s.settingsPaneOpen() || s.settingsShown() && s.overSettings(m.Target) {
			s.scrollSettings(m)
			return true
		}
		return false
	}
	if m.Button == flatte.MouseLeft && m.Action == flatte.MousePress && s.settingsShown() {
		if _, on := s.settingsPaneAt(m); on {
			s.focus.Select(int(PaneEditor)) // as a press in a file's text gives it the keyboard
		}
	}
	return m.Button == flatte.MouseLeft && s.settingsClick(m, fx)
}

// settingsPaneAt is the pane whose Settings page is under the pointer.
func (s *State) settingsPaneAt(m flatte.MouseEvent) (int, bool) {
	for i := range s.panes {
		if s.panes[i].shownPath() == settingsTab && s.rects[s.paneLayoutID(i, idEditorBody)].Contains(m.X, m.Y) {
			return i, true
		}
	}
	return 0, false
}

// settingsPaneOpen reports whether a pane shows the Settings page.
func (s *State) settingsPaneOpen() bool {
	return slices.ContainsFunc(s.panes, func(p paneState) bool { return p.shownPath() == settingsTab })
}

// commitField takes the focused field's text into the settings and
// leaves the field.
func (s *State) commitField(fx flatte.Effects[State]) {
	st := &s.settings
	if st.field == "" {
		return
	}
	v := strings.TrimSpace(st.fieldOf(st.field).Value)
	switch st.field {
	case keySettingsSearch, keyLanguageAdd:
		st.field = "" // they keep their text; nothing to save
		return
	case keyExtQuery:
		st.field = "" // it keeps its text and searches
		s.searchExtensions(fx)
		return
	case keyShell:
		st.cfg.Terminal.Shell = v
	case keyAgentCommand:
		st.cfg.Agents.Command = v
	case keyTextSize, keyCodeSize:
		// A number of points (a trailing "pt" is fine); anything else keeps
		// the size it had.
		if pt, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(v, "pt")), 64); err == nil && pt > 0 {
			sizeOf(st.field).set(&st.cfg.Appearance, pt)
		}
		st.resetSize()
	case keyFont:
		st.cfg.Appearance.Font = v
	case keyCodeFont:
		st.cfg.Appearance.CodeFont = v
	case keyTermSize:
		if pt, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(v, "pt")), 64); err == nil && pt > 0 {
			st.setTermPoints(pt)
		}
		st.resetSize()
	case keyTermFont:
		st.cfg.Terminal.Font = v
	case keyHideAdd:
		st.field = ""
		if s.addHidePattern(v) {
			s.cancelFieldPaste(&st.hideAdd)
			st.hideAdd = flatui.TextField{}
			s.saveSettings(fx)
		}
		return
	}
	st.field = ""
	s.saveSettings(fx)
}

// settingsKey handles a key while the page has focus: typing in its
// focused field (Enter or Esc leaves it, keeping the text). It reports
// whether it used the key.
func (s *State) settingsKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	st := &s.settings
	if !s.settingsShown() {
		return false
	}
	if st.recording != "" {
		s.recordShortcut(k, fx)
		return true
	}
	if s.dropdownKey(k, fx) {
		return true
	}
	if st.choiceOpen != "" {
		count, _, ok := s.choiceSelection(st.choiceOpen)
		if !ok || count == 0 {
			st.choiceOpen = ""
		} else {
			switch {
			case k.Key == flatte.KeyEscape:
				st.choiceOpen = ""
				return true
			case k.Key == flatte.KeyUp && k.Mod == 0:
				st.choiceIndex = (st.choiceIndex + count - 1) % count
				return true
			case k.Key == flatte.KeyDown && k.Mod == 0:
				st.choiceIndex = (st.choiceIndex + 1) % count
				return true
			case k.Key == flatte.KeyEnter:
				s.settingsClick(flatte.MouseEvent{Target: setPrefix + st.choiceOpen + ":" + strconv.Itoa(st.choiceIndex), Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
				return true
			case k.Key == flatte.KeyTab:
				st.choiceOpen = ""
				return false
			}
		}
	}
	if s.glassKey(k, fx) {
		return true
	}
	if st.field == "" && st.query.Value == "" && st.shownGroup() == "keyboard" && k.Mod == 0 && s.activeOverlay() == overlayNone {
		s.ensureShortcutTree()
		if s.shortcutTreeKey(k) { // over the commands, ↑ ↓ ← → Enter are the tree's
			return true
		}
	}
	if st.field == "" {
		// ↑ and ↓ move through the groups (off the ends of the commands).
		if (k.Key == flatte.KeyUp || k.Key == flatte.KeyDown) && k.Mod == 0 && s.activeOverlay() == overlayNone {
			i := 0
			for j, g := range settingsGroups {
				if g.id == st.shownGroup() {
					i = j
				}
			}
			if k.Key == flatte.KeyUp {
				i = max(i-1, 0)
			} else {
				i = min(i+1, len(settingsGroups)-1)
			}
			s.showGroup(settingsGroups[i].id, fx)
			return true
		}
		return false
	}
	if st.field == keySettingsSearch && k.Key == flatte.KeyEscape {
		s.cancelFieldPaste(&st.query)
		st.query, st.field = flatui.TextField{}, "" // Esc ends the search
		return true
	}
	switch {
	case k.Key == flatte.KeyEnter, k.Key == flatte.KeyEscape, k.Key == flatte.KeyTab:
		s.commitField(fx)
	case s.inputEvent(k, fx):
	default:
		return false
	}
	return true
}

func (s *State) choiceSelection(key string) (count, selected int, ok bool) {
	if lang, ok := strings.CutPrefix(key, keyServerChoice); ok {
		options := lsp.ServerOptions(lang)
		if len(options) == 0 {
			return 0, 0, false
		}
		selected = slices.IndexFunc(options, func(option lsp.ServerOption) bool { return option.ID == s.serverChoice(lang) })
		if selected < 0 {
			selected = 0
		}
		return len(options), selected, true
	}
	switch key {
	case keyTermSpacing:
		count, selected = len(lineSpacingOptions), -1
		for i, option := range lineSpacingOptions {
			if option == s.settings.cfg.Terminal.Spacing() {
				selected = i
				break
			}
		}
	case keyScrollback:
		count, selected = len(scrollbackOptions), -1
		for i, option := range scrollbackOptions {
			if option == s.settings.cfg.Terminal.ScrollbackLines() {
				selected = i
				break
			}
		}
	case keyTabWidth:
		count, selected = len(tabWidthOptions), slices.Index(tabWidthOptions, s.settings.cfg.Editor.Tabs())
	default:
		cur, opts := s.optionChoice(key)
		if cur == nil {
			return 0, 0, false
		}
		count, selected = len(opts), optionIndex(key, *cur, opts)
	}
	if selected < 0 {
		selected = 0
	}
	return count, selected, true
}

// overSettings reports a target on the Settings page (its window, its
// content, or one of its controls).
func (s *State) overSettings(target string) bool {
	return target == idSettingsView || target == idSettingsContent || strings.HasPrefix(target, setPrefix) ||
		target == idEditorBody || target == idEditorPane
}
