package app

import (
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

// Keys of the Shortcuts group's rows: the keymap, the search by chord, a
// recorded chord's conflict (conflict.<choice>), and every command's chords
// (shortcut.<id>).
const (
	keyShortcutPrefix = "shortcut." // a command's row: shortcut.<id>
	keyKeymap         = "keymap"
	keyShortcutFind   = "shortcut.find"
	conflictPrefix    = "conflict."
	unboundLabel      = "Not bound"
)

// keymapOptions are the presets as a choice.
var keymapOptions = func() []appearanceOption {
	var opts []appearanceOption
	for _, p := range presets {
		opts = append(opts, appearanceOption{p.label, p.id})
	}
	return opts
}()

// shortcutSettings are the Shortcuts group's rows: the keymap, the search
// by chord, a conflict to settle, then every command with its chords, by
// menu.
func (s *State) shortcutSettings() []settingDef {
	st := &s.settings
	c := &st.cfg.Keymap
	defs := []settingDef{
		{key: keyKeymap, group: "keyboard", section: "Keymap", name: "Keymap",
			about:   "Whose shortcuts Penne uses. A chord you change below stays yours when you switch.",
			control: func() layout.Node { return s.keymapChoice() },
			changed: c.Preset != "", reset: func() { c.Preset = ""; st.conflict = nil; s.resolveKeys() }},
		{key: keyShortcutFind, group: "keyboard", section: "Keymap", name: "Find by shortcut",
			about:   "Press a chord to see every command that has it.",
			control: func() layout.Node { return s.recordButton(keyShortcutFind, "Press keys…") }},
	}
	if st.conflict != nil {
		cf := st.conflict
		defs = append(defs, settingDef{key: conflictPrefix + "row", group: "keyboard", section: "Keymap", inline: true,
			name: keyLabel(cf.chord) + " is " + commandOf(cf.other).label + "'s too",
			control: func() layout.Node {
				return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Children: []layout.Node{
					layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + conflictPrefix + "remove"}, Label: "Remove it there"},
					layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + conflictPrefix + "keep"}, Label: "Keep both"},
				}}
			}})
	}
	for _, c := range commands {
		defs = append(defs, s.shortcutRow(c.id))
	}
	return defs
}

// shortcutRow is command id's: its chords as a button that records a new
// one, marked when the file has its own, with a reset to the keymap's.
func (s *State) shortcutRow(id string) settingDef {
	st := &s.settings
	_, own := st.cfg.Keymap.Bindings[id]
	var chords []string
	ks := s.keys(id)
	if first, ok := s.surfaceKey(id); ok { // the chord that works here shows first
		chords = append(chords, keyLabel(first))
		for _, k := range ks {
			if !chordEq(k, first) {
				chords = append(chords, keyLabel(k))
			}
		}
	}
	d := settingDef{key: keyShortcutPrefix + id, group: "keyboard", section: menuOf(id), name: strings.TrimSuffix(commandOf(id).label, "…"),
		also: strings.Join(chords, "  ") + " keyboard", inline: true, chords: chords, changed: own,
		reset: func() { delete(st.cfg.Keymap.Bindings, id); s.resolveKeys() }}
	d.control = func() layout.Node { return s.recordButton(keyShortcutPrefix+id, strings.Join(chords, "  ")) }
	return d
}

// menuOf is the menu a command id's prefix names (file., edit., view…);
// one outside the bar is Other's.
func menuOf(id string) string {
	menu, _, _ := strings.Cut(id, ".")
	if title := map[string]string{"file": "File", "edit": "Edit", "view": "View", "review": "Review", "agents": "Agents", "term": "Terminal"}[menu]; title != "" {
		return title
	}
	return "Other"
}

// keymapChoice is the presets, the current one chosen.
func (s *State) keymapChoice() layout.Node {
	st := &s.settings
	seg := kit.Segmented{ID: setPrefix + keyKeymap, Open: st.choiceOpen == keyKeymap, Highlighted: st.choiceIndex}
	for i, o := range keymapOptions {
		seg.Options = append(seg.Options, o.label)
		if o.value == st.cfg.Keymap.Preset {
			seg.Selected = i
		}
	}
	return seg.Layout()
}

// recordButton is the control of row key: its label, or that keys are
// being recorded for it. Clicking it starts (or, while recording, ends) it.
func (s *State) recordButton(key, label string) layout.Node {
	if s.settings.recording == key {
		return layout.Label{Text: "Press keys…  (Esc cancels, ⌫ unbinds)", Style: layout.TextStyle{Color: layout.ColorSecondary}}
	}
	if label == "" {
		label = unboundLabel
	}
	return layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + key}, Label: label}
}

// keymapClick handles a press on one of the Shortcuts group's controls
// (keymapClick is moreSettingClick's for them); it reports whether a
// setting changed and is to be saved.
func (s *State) keymapClick(key, option string, fx flatte.Effects[State]) bool {
	st := &s.settings
	switch {
	case key == keyKeymap:
		v, ok := optionValue(option, keymapOptions)
		if !ok || v == st.cfg.Keymap.Preset {
			return false
		}
		st.cfg.Keymap.Preset, st.conflict = v, nil
		s.resolveKeys()
	case key == keyShortcutFind, strings.HasPrefix(key, keyShortcutPrefix):
		if st.recording == key {
			st.recording = "" // again: never mind
			return false
		}
		if st.recording == "" {
			st.recording = key
			s.focus.Select(int(PaneEditor))
		}
	case key == conflictPrefix+"remove":
		cf := st.conflict
		if cf == nil {
			return false
		}
		var keep []string
		for _, ch := range st.chordStrings(commandOf(cf.other)) {
			if k, err := parseChord(ch); err != nil || !chordEq(k, cf.chord) {
				keep = append(keep, ch)
			}
		}
		st.conflict = nil
		s.setChords(cf.other, keep, fx)
	case key == conflictPrefix+"keep":
		st.conflict = nil
	default:
		return false
	}
	return key == keyKeymap
}

// recordShortcut takes the key pressed while a chord is recorded for
// st.recording: Escape ends it, ⌫ unbinds, a chord is bound (or, for the
// search, searched), a plain key keeps waiting.
func (s *State) recordShortcut(k flatte.KeyEvent, fx flatte.Effects[State]) {
	st := &s.settings
	key := st.recording
	st.recording = ""
	if key == keyShortcutFind {
		switch {
		case k.Key == flatte.KeyEscape && k.Mod == 0:
		case shortcutKey(k):
			st.query = flatui.TextField{}
			st.query.InsertText(keyLabel(k))
			st.field = keySettingsSearch
			s.focus.Select(int(PaneEditor))
		default:
			st.recording = key
		}
		return
	}
	id := strings.TrimPrefix(key, keyShortcutPrefix)
	switch {
	case k.Key == flatte.KeyEscape && k.Mod == 0:
	case (k.Key == flatte.KeyBackspace || k.Key == flatte.KeyDelete) && k.Mod == 0:
		s.setChords(id, nil, fx)
	case shortcutKey(k):
		s.bindChord(id, k, fx)
	default:
		st.recording = key
	}
}

// bindChord makes k a chord of id: it replaces the command's chords of its
// kind (⌘, Ctrl, or other: a window's, a terminal's, and the rest), and
// keeps its others. A chord another command has is the conflict to settle.
func (s *State) bindChord(id string, k flatte.KeyEvent, fx flatte.Effects[State]) {
	st := &s.settings
	var chords []string
	for _, ch := range st.chordStrings(commandOf(id)) {
		if p, err := parseChord(ch); err != nil || chordKind(p) != chordKind(k) {
			chords = append(chords, ch)
		}
	}
	s.setChords(id, append(chords, formatChord(k)), fx)
	st.conflict = nil
	if other, ok := s.chordOwner(k, id); ok {
		st.conflict = &shortcutConflict{id: id, other: other, chord: k}
	}
}

// setChords makes chords id's own (none: unbound), as the file writes
// them, and saves.
func (s *State) setChords(id string, chords []string, fx flatte.Effects[State]) {
	st := &s.settings
	c := &st.cfg.Keymap
	bindings := make(map[string][]string, len(c.Bindings)+1)
	for k, v := range c.Bindings {
		bindings[k] = v
	}
	if chords == nil {
		chords = []string{}
	}
	bindings[id] = chords
	c.Bindings = bindings
	s.resolveKeys()
	s.saveSettings(fx)
}

// chordOwner is the first command other than except whose chord k is.
func (s *State) chordOwner(k flatte.KeyEvent, except string) (string, bool) {
	for _, c := range commands {
		if c.id == except {
			continue
		}
		if s.is(k, c.id) {
			return c.id, true
		}
	}
	return "", false
}

// shortcutKey reports whether k can be a chord: a modifier or an F key,
// and a key a chord can write.
func shortcutKey(k flatte.KeyEvent) bool {
	if k.Key == flatte.KeyUnknown || keyName(k) == "?" {
		return false
	}
	return k.Mod != 0 || k.Key >= flatte.KeyF1 && k.Key <= flatte.KeyF12
}

// chordKind is which of a command's chords k is: a window's (⌘), a
// terminal's (Ctrl), or another (Alt, an F key).
func chordKind(k flatte.KeyEvent) string {
	switch {
	case k.Mod.Contains(flatte.ModSuper):
		return "cmd"
	case k.Mod.Contains(flatte.ModCtrl):
		return "ctrl"
	}
	return "other"
}

// chordStrings is command c's chords as the file writes them, before a
// preset's swap: the preset's over the defaults, the user's over those.
func (st *settingsState) chordStrings(c command) []string {
	chords := c.keys
	if own, ok := presetOf(st.cfg.Keymap.Preset).chords[c.id]; ok {
		chords = own
	}
	if own, ok := st.cfg.Keymap.Bindings[c.id]; ok {
		chords = own
	}
	return chords
}

// chordQuery is q as a chord's label when it names one ("cmd+d", "⌘D",
// "command shift d"), else "": a bare key is a word to find, not a chord.
func chordQuery(q string) string {
	q = strings.NewReplacer("command", "cmd", "control", "ctrl", "option", "alt",
		"⌘", "cmd+", "⌃", "ctrl+", "⌥", "alt+", "⇧", "shift+", " ", "+", "-", "+").Replace(strings.ToLower(strings.TrimSpace(q)))
	for strings.Contains(q, "++") {
		q = strings.ReplaceAll(q, "++", "+")
	}
	k, err := parseChord(q)
	if err != nil || k.Mod == 0 && (k.Key < flatte.KeyF1 || k.Key > flatte.KeyF12) {
		return ""
	}
	return keyLabel(k)
}
