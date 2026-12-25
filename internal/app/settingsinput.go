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
	if m.Button == flatte.MouseLeft && m.Action == flatte.MousePress {
		if st.control == keyTranslucency && m.Target != setPrefix+keyTranslucency {
			st.control = "" // a press elsewhere takes the keyboard from the slider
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
		st.field, st.tabTarget = keySettingsSearch, keySettingsSearch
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
	key, option, _ := strings.Cut(key, ":") // a control's part: key:part
	if key == "row" && switchField(&st.cfg, option) != nil {
		key, option = option, "" // a switch's name and description are its label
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
	if lang, ok := strings.CutPrefix(key, keyFormatter); ok {
		options := formatterOptions(lang)
		i, err := strconv.Atoi(option)
		if err != nil || i < 0 || i >= len(options) {
			return false
		}
		s.setFormatter(lang, options[i].ID)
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
// leaves the field. Text not changed changes no setting: a field may show
// a rounded or limited size, or one an older setting gives.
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
	case keyHideAdd:
		st.field = ""
		if s.addHidePattern(v) {
			s.cancelFieldPaste(&st.hideAdd)
			st.hideAdd = flatui.TextField{}
			s.saveSettings(fx)
		}
		return
	}
	if v == strings.TrimSpace(st.fieldText(st.field)) {
		st.field = ""
		return
	}
	switch st.field {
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
	if s.dropdownEvent(k, fx) || st.choice.IsOpen() && s.choiceEvent(k, fx) {
		return true
	}
	if s.settingsTabKey(k, fx) || s.choiceEvent(k, fx) || s.glassKey(k, fx) {
		return true
	}
	if k.Key == flatte.KeyEscape && k.Mod == 0 && s.activeOverlay() == overlayNone {
		s.settingsEscape(fx)
		return true
	}
	if st.field == keySettingsSearch && k.Mod == 0 && (k.Key == flatte.KeyDown || k.Key == flatte.KeyUp) && s.activeOverlay() == overlayNone {
		// On from the search: to what it found, or through the groups.
		if strings.TrimSpace(st.query.Value) != "" {
			if k.Key == flatte.KeyDown {
				s.tabSettings(false, fx)
			}
			return true
		}
		s.takeSettingsStop(settingsStop{id: idSettingsGroups}, fx)
		st.field = ""
	}
	if st.tabTarget == "" && st.field == "" && st.query.Value == "" && st.shownGroup() == "keyboard" && k.Mod == 0 && s.activeOverlay() == overlayNone {
		s.ensureShortcutTree()
		if s.shortcutTreeKey(k) { // over the commands, ↑ ↓ ← → Enter are the tree's
			return true
		}
	}
	if st.field == "" {
		// ↑ and ↓ move through the groups (off the ends of the commands).
		if (st.tabTarget == "" || st.tabTarget == idSettingsGroups) && (k.Key == flatte.KeyUp || k.Key == flatte.KeyDown) && k.Mod == 0 && s.activeOverlay() == overlayNone {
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
	switch {
	case k.Key == flatte.KeyEnter, k.Key == flatte.KeyTab:
		field := st.field
		s.commitField(fx)
		if k.Key == flatte.KeyEnter && st.tabTarget != "" {
			st.field = field
		}
	case s.inputEvent(k, fx):
	default:
		return false
	}
	return true
}

// choiceEvent gives ev to the choice with the keyboard
// (settingsState.control), as a native segmented control or pop-up button
// takes it (flatui.Select.Handle, inline): a press on a choice gives it
// the keyboard; then ← → Home End step it, a press on an option chooses
// it, its pop-up button opens its list (whose keys and outside presses are
// the list's), Esc lets it go, and another key or a press elsewhere lets
// it go and goes on. A new option is set and saved. It reports whether ev
// was the choice's.
func (s *State) choiceEvent(ev flatte.Event, fx flatte.Effects[State]) bool {
	st := &s.settings
	m, isMouse := ev.(flatte.MouseEvent)
	if !s.settingsShown() && !st.choice.IsOpen() && (!isMouse || !st.choice.Captures(m)) {
		return false
	}
	press := isMouse && m.Action == flatte.MousePress && m.Button == flatte.MouseLeft
	if press && !st.choice.IsOpen() {
		if key, ok := s.choiceAt(m.Target); ok {
			s.takeChoice(key, fx)
		}
	}
	key := st.control
	labels, was, ok := s.choiceLabels(key)
	id := setPrefix + key
	if !ok {
		if isMouse && st.choice.Captures(m) {
			st.choice.Handle(id, ev) // finish the gesture even if the keyboard focus left
		}
		return false // the slider's, or none
	}
	if k, isKey := ev.(flatte.KeyEvent); isKey && !st.choice.IsOpen() {
		if st.field != "" || s.focused() != PaneEditor {
			return false
		}
		switch {
		case k.Key == flatte.KeyEscape:
			st.control = ""
			return true
		case k.Mod != 0 || k.Key != flatte.KeyLeft && k.Key != flatte.KeyRight && k.Key != flatte.KeyHome && k.Key != flatte.KeyEnd:
			if st.tabTarget == "" {
				st.control = "" // a mouse-focused choice lets it go
			}
			return false
		}
	}
	if !st.choice.IsOpen() && (press || !isMouse) {
		syncChoice(&st.choice, labels, was) // the settings may have changed meanwhile
	}
	// A settings reload may have changed the value since opening. A
	// dismissing click or release must never write the old value back.
	before := st.choice.Selected()
	used := st.choice.Handle(id, ev)
	if at := st.choice.Selected(); used && at != before && at != was {
		if s.valueSettingClick(key, strconv.Itoa(at), m, fx) {
			s.commitField(fx)
			s.saveSettings(fx)
		}
	}
	if press && !used && !overID(id, m.Target) {
		st.control = "" // a press elsewhere takes the keyboard
		return false
	}
	return used || press // the track between segments is the control's too
}

// takeChoice gives choice key the keyboard, its Select made from the
// settings.
func (s *State) takeChoice(key string, fx flatte.Effects[State]) {
	st := &s.settings
	if st.field != "" {
		s.commitField(fx)
	}
	if st.control != key {
		labels, selected, _ := s.choiceLabels(key)
		st.choice = flatui.Select{}
		st.choice.SetInline(true)
		syncChoice(&st.choice, labels, selected)
	}
	st.control = key
	s.focus.Select(int(PaneEditor))
}

// syncChoice keeps the select in step with the configuration, including a
// custom value that the control does not offer.
func syncChoice(sel *flatui.Select, labels []string, selected int) {
	sel.SetOptions(labels)
	if selected < 0 {
		sel.ClearSelection()
	} else {
		sel.Select(selected)
	}
}

// choiceAt is the choice a press on target is on: its pop-up button
// (setPrefix+key), an option ("…:2"), its track or its menu.
func (s *State) choiceAt(target string) (string, bool) {
	rest, ok := strings.CutPrefix(target, setPrefix)
	if !ok {
		return "", false
	}
	key, part, _ := strings.Cut(rest, ":")
	if _, err := strconv.Atoi(part); err != nil && part != "" && part != "track" && !strings.HasPrefix(part, "menu") {
		return "", false
	}
	_, _, ok = s.choiceLabels(key)
	return key, ok
}

// overSettings reports a target on the Settings page (its window, its
// content, or one of its controls).
func (s *State) overSettings(target string) bool {
	return target == idSettingsView || target == idSettingsContent || strings.HasPrefix(target, setPrefix) ||
		target == idEditorBody || target == idEditorPane
}
