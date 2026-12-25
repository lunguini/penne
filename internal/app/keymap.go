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
			about: "Whose shortcuts Penne uses. A chord you change below stays yours when you switch.",
			control: func() layout.Node {
				return st.keymap.Layout(setPrefix+keyKeymap, st.keymap.IsOpen() || s.settingsFocused(setPrefix+keyKeymap))
			},
			changed: c.Preset != "", reset: func() { c.Preset = ""; st.conflict = nil; s.resolveKeys(); s.syncKeymapChoice() }},
		{key: keyShortcutFind, group: "keyboard", section: "Keymap", name: "Find by shortcut",
			about:   "Press a chord to see every command that has it.",
			control: func() layout.Node { return s.recordButton(keyShortcutFind, "Press keys…") }},
	}
	if st.conflict != nil {
		cf := st.conflict
		defs = append(defs, settingDef{key: conflictPrefix + "row", group: "keyboard", section: "Keymap", inline: true, stacked: true, // its two buttons are wider than the column
			name: cf.name(),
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
	chords := s.shortcutChordList(id)
	d := settingDef{key: keyShortcutPrefix + id, group: "keyboard", section: menuOf(id), name: strings.TrimSuffix(commandOf(id).label, "…"),
		also: strings.Join(chords, "  ") + " keyboard", inline: true, chords: chords, changed: own,
		reset: func() { delete(st.cfg.Keymap.Bindings, id); s.resolveKeys() }}
	d.control = func() layout.Node { return s.recordButton(keyShortcutPrefix+id, strings.Join(chords, "  ")) }
	return d
}

// menuOf is the title of the menu command id is in; "Other" for the rest.
func menuOf(id string) string { return menuTitle(menuPrefix(id)) }

// syncKeymapChoice keeps the dropdown on the settings' preset.
func (s *State) syncKeymapChoice() {
	st := &s.settings
	syncDropdown(&st.keymap, keymapOptions, st.cfg.Keymap.Preset, nil, 0, false)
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
	rows := st.shortcuts.VisibleRows()
	cursor := st.shortcuts.CursorID()
	focused := s.settingsListActive() && st.tabTarget != idSettingsGroups
	first, end := s.shortcutsInView(len(rows))
	nodes := make([]layout.Node, 0, end-first+2)
	if first > 0 {
		nodes = append(nodes, s.listSpacer(first, st.shortcutsRow))
	}
	for _, row := range rows[first:end] {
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
			resetID := setPrefix + keyShortcutPrefix + id + resetSuffix
			r.Trailing = append(r.Trailing, kit.Action{ID: resetID, Focused: s.settingsFocused(resetID), Icon: layout.IconRepeat, Glyph: "↺", Tooltip: "Reset to the keymap's"}.Layout())
		}
		if st.recording == keyShortcutPrefix+id {
			r.Trailing = append([]layout.Node{s.recordingNode()}, r.Trailing...)
		} else {
			reset := r.Trailing
			r.Trailing = append([]layout.Node{s.shortcutKeys(id)}, reset...)
			if chords := s.shortcutChordList(id); len(chords) > 1 { // the first alone where the name needs the room
				short := r
				short.Trailing = append([]layout.Node{kit.Keys{Chords: chords[:1]}.Layout()}, reset...)
				name := layout.Label{NodeBase: layout.NodeBase{PadLeft: 6}, Text: row.Label, Style: body}
				nodes = append(nodes, layout.Fit{Preferred: r.Layout(), Measure: layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Children: append([]layout.Node{name}, r.Trailing...)}, Fallback: short.Layout()})
				continue
			}
		}
		nodes = append(nodes, r.Layout())
	}
	if end < len(rows) {
		nodes = append(nodes, s.listSpacer(len(rows)-end, st.shortcutsRow))
	}
	// No padding of its own: a row pads itself a step, as the Setting rows
	// above it do, so the tree's text lines up with theirs on the card.
	return layout.Col{NodeBase: layout.NodeBase{ID: idShortcutTree, W: layout.Grow(1)}, Children: nodes}
}

// ensureShortcutTree prepares the settings tree before its first view.
func (s *State) ensureShortcutTree() {
	st := &s.settings
	if !st.treeBuilt {
		st.shortcuts, st.treeBuilt = shortcutTreeNodes(), true
	}
}

// shortcutChordList is command id's chords as its row shows them, the
// one that works here first; none when it has none.
func (s *State) shortcutChordList(id string) []string {
	var chords []string
	first, ok := s.surfaceKey(id)
	if ok {
		chords = append(chords, first.label())
	}
	for _, b := range s.bindings(id) {
		if !ok || !b.eq(first) {
			chords = append(chords, b.label())
		}
	}
	return chords
}

// shortcutKeys is command id's chords on their keycaps, or "Not bound"
// dimmed.
func (s *State) shortcutKeys(id string) layout.Node {
	if chords := s.shortcutChordList(id); len(chords) > 0 {
		return kit.Keys{Chords: chords}.Layout()
	}
	return layout.Label{Text: unboundLabel, Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorDisabled}}
}

// shortcutTreeNodes is every command under its menu, the catalog's menus
// and their commands in the registry's order, the menus expanded.
func shortcutTreeNodes() flatui.Tree {
	var nodes []flatui.TreeNode
	byMenu := make(map[string][]flatui.TreeNode, len(menuCatalog)+1)
	for _, c := range commands {
		menu := menuOf(c.id)
		byMenu[menu] = append(byMenu[menu], flatui.TreeNode{ID: keyShortcutPrefix + c.id, Label: strings.TrimSuffix(c.label, "…")})
	}
	for _, menu := range menuCatalog {
		if children := byMenu[menu.title]; len(children) > 0 {
			nodes = append(nodes, flatui.TreeNode{ID: keyShortcutGroup + menu.title, Label: menu.title, Children: children})
		}
	}
	other := byMenu[otherMenuTitle]
	if len(other) > 0 {
		nodes = append(nodes, flatui.TreeNode{ID: keyShortcutGroup + otherMenuTitle, Label: otherMenuTitle, Children: other})
	}
	t := flatui.NewTree(nodes)
	for _, n := range nodes {
		t.Toggle(n.ID)
	}
	return t
}

// shortcutTreeKey handles a key over the commands' tree: ↑ and ↓ move
// (running off either end is the groups', and reports false), Enter
// records the row's chords, and the tree has the rest as a native outline
// does (flatui.Tree.Handle: → expands or steps in, ← collapses or steps
// out, Home End, a letter goes to the next command named so).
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
	case flatte.KeyEnter:
		if !rows[at].Expandable {
			s.settings.recording = rows[at].ID
			s.focus.Select(int(PaneEditor))
		}
	case flatte.KeyLeft, flatte.KeyRight, flatte.KeyHome, flatte.KeyEnd, flatte.KeyCharacter:
		return t.Handle(idShortcutTree, k)
	default:
		return false // the pages scroll the page
	}
	return true
}

// recordButton is the control of row key: its label, or that keys are
// being recorded for it. Clicking it starts (or, while recording, ends) it.
func (s *State) recordButton(key, label string) layout.Node {
	if s.settings.recording == key {
		return s.recordingNode()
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
			if b, err := parseBinding(ch); err != nil || !b.eq(cf.theirs) {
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
		s.endRecordWait()
		s.focus.Select(int(PaneEditor))
	}
}

// endRecordingAway ends a recording once the Settings page is no longer
// shown (its tab closed, or another shown): its keys would otherwise
// take every chord, the menu bar's too.
func (s *State) endRecordingAway() {
	if s.settings.recording != "" && !s.settingsShown() {
		s.endRecordWait()
		s.settings.recording = ""
	}
}

// recordShortcut takes the key pressed while a chord is recorded for
// st.recording: Escape ends it, ⌫ unbinds, a chord is bound (or, for the
// search, searched), a plain key keeps waiting. A chord bound waits a
// moment for a second key, which makes the two a sequence (⌘K M).
func (s *State) recordShortcut(k flatte.KeyEvent, fx flatte.Effects[State]) {
	st := &s.settings
	key := st.recording
	if w := st.recordWait; w.on && w.key == key {
		s.endRecordWait()
		st.recording = ""
		if (k.Key != flatte.KeyEscape || k.Mod != 0) && keyName(k) != "?" {
			s.bindChord(strings.TrimPrefix(key, keyShortcutPrefix), keyBinding{first: w.first, then: k}, w.before, fx)
		}
		return
	}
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
		before := st.chordStrings(commandOf(id))
		s.bindChord(id, keyBinding{first: k}, before, fx)
		st.recording = key
		s.startRecordWait(key, k, before, fx)
	default:
		st.recording = key
	}
}

// recordTap takes a double tap (⇧⇧) made while a command's chord is
// recorded: it becomes one of its bindings, beside its chords. The
// search keeps waiting for a chord.
func (s *State) recordTap(b keyBinding, fx flatte.Effects[State]) {
	st := &s.settings
	if st.recording == keyShortcutFind {
		return
	}
	id := strings.TrimPrefix(st.recording, keyShortcutPrefix)
	s.endRecordWait()
	st.recording = ""
	s.bindChord(id, b, st.chordStrings(commandOf(id)), fx)
}

// recordWait is a chord just recorded for key, waiting a moment for a
// second key to make it a sequence; before is the command's chords from
// before it.
type recordWait struct {
	chordWait
	key    string
	before []string
}

// startRecordWait waits chordTimeout for a second key after first.
func (s *State) startRecordWait(key string, first flatte.KeyEvent, before []string, fx flatte.Effects[State]) {
	s.endRecordWait()
	w := &s.settings.recordWait
	*w = recordWait{chordWait: chordWait{on: true, first: first}, key: key, before: before}
	w.timer = waitChord(fx, "keys.record", func(s *State, scope *flatte.Scope) {
		if s.settings.recordWait.timer == scope {
			s.endRecordWait()
			if s.settings.recording == key {
				s.settings.recording = ""
			}
		}
	})
}

// endRecordWait stops waiting for a recorded chord's second key.
func (s *State) endRecordWait() {
	if t := s.settings.recordWait.timer; t != nil {
		t.Cancel()
	}
	s.settings.recordWait = recordWait{}
}

// recordingPrompt is what a row being recorded says.
// recordingNode is the recording row's chords: the first key of a
// sequence on its keycap with what comes next, or the prompt.
func (s *State) recordingNode() layout.Node {
	meta := layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorSecondary}
	if w := s.settings.recordWait; w.on && w.key == s.settings.recording {
		first := keyLabel(w.first)
		return layout.Row{NodeBase: layout.NodeBase{Gap: 1, NoPadding: true, Tooltip: s.recordingPrompt()}, Align: layout.AlignCenter, Children: []layout.Node{
			kit.Keys{Chords: []string{first}}.Layout(),
			layout.Label{Text: "then…", Style: meta},
		}}
	}
	return layout.Label{Text: s.recordingPrompt(), Style: meta}
}

func (s *State) recordingPrompt() string {
	if w := s.settings.recordWait; w.on && w.key == s.settings.recording {
		return keyLabel(w.first) + ", then…  (Esc keeps " + keyLabel(w.first) + ")" // a second key makes a sequence
	}
	return "Press keys…  (Esc cancels, ⌫ unbinds)"
}

// bindChord makes b a binding of id, over from (the command's chords as
// the file writes them): it replaces the ones of its kind (⌘, Ctrl, or
// other: a window's, a terminal's, and the rest) and keeps the others. A
// binding another command's overlaps is the conflict to settle.
func (s *State) bindChord(id string, b keyBinding, from []string, fx flatte.Effects[State]) {
	st := &s.settings
	var chords []string
	for _, ch := range from {
		if p, err := parseBinding(ch); err != nil || chordKind(p.first) != chordKind(b.first) {
			chords = append(chords, ch)
		}
	}
	s.setChords(id, append(chords, b.format()), fx)
	st.conflict = nil
	if other, theirs, ok := s.bindingOwner(b, id); ok {
		st.conflict = &shortcutConflict{other: other, mine: b, theirs: theirs}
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

// bindingOwner is the first command other than except with a binding
// that overlaps b (the same, or one's first stroke the other's chord), and
// that binding.
func (s *State) bindingOwner(b keyBinding, except string) (string, keyBinding, bool) {
	for _, c := range commands {
		if c.id == except {
			continue
		}
		for _, theirs := range s.bindings(c.id) {
			if b.overlaps(theirs) {
				return c.id, theirs, true
			}
		}
		for _, k := range s.settings.terminalKeys[c.id] {
			theirs := keyBinding{first: k}
			if b.overlaps(theirs) {
				return c.id, theirs, true
			}
		}
	}
	return "", keyBinding{}, false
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
// terminal's (Ctrl), a double tap's (a modifier alone), or another (Alt,
// an F key).
func chordKind(k flatte.KeyEvent) string {
	switch {
	case k.Key == flatte.KeyUnknown:
		return "tap"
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
