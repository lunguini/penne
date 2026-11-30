package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

// Keys of the Shortcuts group: the keymap (a dropdown), the search by chord,
// a recorded chord's conflict (conflict.<choice>), and every command's
// chords (shortcut.<id>: a row of the tree, grouped by menu under
// shortcutgroup.<menu>).
const (
	keyShortcutPrefix    = "shortcut."      // a command's row: shortcut.<id>
	keyShortcutGroup     = "shortcutgroup." // a menu's row in the tree
	keyKeymap            = "keymap"         // the preset's dropdown
	keyShortcutFind      = "shortcut.find"  // the search by chord
	conflictPrefix       = "conflict."      // a conflict's choices
	unboundLabel         = "Not bound"
	idShortcutTree       = "settings.shortcuts"
	shortcutsSectionName = "Commands"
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
			control: func() layout.Node { return st.keymap.Layout(setPrefix+keyKeymap, st.keymap.IsOpen()) },
			changed: c.Preset != "", reset: func() { c.Preset = ""; st.conflict = nil; s.resolveKeys(); s.syncKeymapChoice() }},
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
	if text := s.shortcutChords(id); text != unboundLabel {
		chords = strings.Split(text, "  ")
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

// syncKeymapChoice keeps the dropdown on the settings' preset.
func (s *State) syncKeymapChoice() {
	st := &s.settings
	var labels []string
	for _, o := range keymapOptions {
		labels = append(labels, o.label)
	}
	st.keymap.SetOptions(labels)
	for i, o := range keymapOptions {
		if o.value == st.cfg.Keymap.Preset {
			st.keymap.Select(i)
		}
	}
}

// keymapChosen applies the dropdown's choice (a preset's index) when it
// is a change; it reports whether it was.
func (s *State) keymapChosen(i int) bool {
	st := &s.settings
	v, ok := optionValue(strconv.Itoa(i), keymapOptions)
	if !ok || v == st.cfg.Keymap.Preset {
		return false
	}
	st.cfg.Keymap.Preset, st.conflict = v, nil
	s.resolveKeys()
	return true
}

// shortcutTree is the commands as a tree, grouped by menu: every command
// with its chords at the right (a click on the row records a new one), the
// cursor row selected while the page has the keyboard.
func (s *State) shortcutTree() layout.Node {
	st := &s.settings
	if !st.treeBuilt {
		st.shortcuts, st.treeBuilt = shortcutTreeNodes(), true
	}
	rows := st.shortcuts.VisibleRows()
	cursor := st.shortcuts.CursorID()
	focused := s.focused() == PaneEditor && st.field == ""
	nodes := make([]layout.Node, 0, len(rows))
	for _, row := range rows {
		r := kit.ListRow{ID: row.ID, Title: row.Label, Selected: row.ID == cursor, Active: focused, Plain: true}
		if row.Expandable {
			r.Disclosure = kit.DisclosureClosed
			if row.Expanded {
				r.Disclosure = kit.DisclosureOpen
			}
			r.Strong = true
			nodes = append(nodes, r.Layout())
			continue
		}
		id := strings.TrimPrefix(row.ID, keyShortcutPrefix)
		r.Indent, r.Disclosure = 1, kit.DisclosureLeaf
		if _, own := st.cfg.Keymap.Bindings[id]; own {
			r.Trailing = append(r.Trailing, kit.Action{ID: setPrefix + keyShortcutPrefix + id + resetSuffix, Icon: layout.IconRepeat, Glyph: "↺", Tooltip: "Reset to the keymap's"}.Layout())
		}
		if st.recording == keyShortcutPrefix+id {
			r.Trailing = append([]layout.Node{layout.Label{Text: "Press keys…  (Esc cancels, ⌫ unbinds)", Style: layout.TextStyle{Color: layout.ColorSecondary}}}, r.Trailing...)
		} else {
			r.Trailing = append([]layout.Node{layout.Label{Text: s.shortcutChords(id), Style: layout.TextStyle{Color: chordColor(s, id)}}}, r.Trailing...)
		}
		nodes = append(nodes, r.Layout())
	}
	// No padding of its own: a row pads itself a step, as the Setting rows
	// above it do, so the tree's text lines up with theirs on the card.
	return layout.Col{NodeBase: layout.NodeBase{ID: idShortcutTree, W: layout.Grow(1)}, Children: nodes}
}

// shortcutChords is command id's chords as its row shows them: the one
// that works here first, "  " between them; "Not bound" with none.
func (s *State) shortcutChords(id string) string {
	var chords []string
	if first, ok := s.surfaceKey(id); ok {
		chords = append(chords, keyLabel(first))
		for _, k := range s.keys(id) {
			if !chordEq(k, first) {
				chords = append(chords, keyLabel(k))
			}
		}
	}
	if len(chords) == 0 {
		return unboundLabel
	}
	return strings.Join(chords, "  ")
}

// chordColor is a row's chords': dimmed when the command has none.
func chordColor(s *State, id string) layout.TextColor {
	if len(s.keys(id)) == 0 {
		return layout.ColorDisabled
	}
	return layout.ColorSecondary
}

// menuOrder is the tree's order of menus; menuOf names the rest Other.
var menuOrder = []string{"File", "Edit", "View", "Review", "Agents", "Terminal", "Other"}

// shortcutTreeNodes is every command under its menu, the menus in menuOrder
// and their commands in the registry's order, the menus expanded.
func shortcutTreeNodes() flatui.Tree {
	var nodes []flatui.TreeNode
	for _, menu := range menuOrder {
		var children []flatui.TreeNode
		for _, c := range commands {
			if menuOf(c.id) == menu {
				children = append(children, flatui.TreeNode{ID: keyShortcutPrefix + c.id, Label: strings.TrimSuffix(c.label, "…")})
			}
		}
		if len(children) > 0 {
			nodes = append(nodes, flatui.TreeNode{ID: keyShortcutGroup + menu, Label: menu, Children: children})
		}
	}
	t := flatui.NewTree(nodes)
	for _, n := range nodes {
		t.Toggle(n.ID)
	}
	return t
}

// shortcutTreeKey handles a key over the commands' tree: ↑ and ↓ move
// (running off either end is the groups', and reports false), → expands
// or steps in, ← collapses or steps out, Enter records the row's chords.
func (s *State) shortcutTreeKey(k flatte.KeyEvent) bool {
	t := &s.settings.shortcuts
	rows := t.VisibleRows()
	if len(rows) == 0 {
		return false
	}
	at := slices.IndexFunc(rows, func(r flatui.TreeRow) bool { return r.ID == t.CursorID() })
	if at < 0 {
		return false
	}
	switch k.Key {
	case flatte.KeyUp:
		if at == 0 {
			return false
		}
		t.MoveUp()
	case flatte.KeyDown:
		if at == len(rows)-1 {
			return false
		}
		t.MoveDown()
	case flatte.KeyRight:
		if rows[at].Expandable && !rows[at].Expanded {
			t.Toggle(rows[at].ID)
		} else if at < len(rows)-1 {
			t.MoveDown()
		}
	case flatte.KeyLeft:
		if rows[at].Expandable && rows[at].Expanded {
			t.Toggle(rows[at].ID)
		} else {
			for i := at - 1; i >= 0; i-- {
				if rows[i].Expandable && rows[i].Depth < rows[at].Depth {
					t.SelectVisible(i)
					break
				}
			}
		}
	case flatte.KeyEnter:
		if !rows[at].Expandable {
			s.settings.recording = rows[at].ID
			s.focus.Select(int(PaneEditor))
		}
	default:
		return false
	}
	return true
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
		i, err := strconv.Atoi(option)
		if err != nil {
			return false
		}
		return s.keymapChosen(i)
	case key == keyShortcutFind, strings.HasPrefix(key, keyShortcutPrefix):
		s.startRecording(key)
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

// startRecording records a chord for row key (a command's, or the
// search's) unless one is being recorded for it already.
func (s *State) startRecording(key string) {
	st := &s.settings
	if st.recording == key {
		st.recording = "" // again: never mind
		return
	}
	if st.recording == "" {
		st.recording = key
		s.focus.Select(int(PaneEditor))
	}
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
