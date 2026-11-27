package app

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
)

// Keys of the settings in this file.
const (
	keyMode           = "appearance.mode"
	keyTabWidth       = "editor.tabWidth"
	keyLineNumbers    = "editor.lineNumbers"
	keyLineHighlight  = "editor.lineHighlight"
	keyCursor         = "editor.cursor"
	keyCursorBlink    = "editor.cursorBlink"
	keyTrimSpace      = "editor.trimTrailingWhitespace"
	keyFinalNewline   = "editor.finalNewline"
	keyAutoSave       = "editor.autoSave"
	keyShowIgnored    = "files.showIgnored"
	keyGitColors      = "files.gitColors"
	keyHidePattern    = "files.hide"    // a pattern's Remove: key:index
	keyHideAdd        = "files.hideAdd" // the pattern to add
	addSuffix         = ".add"          // a field's Add button: key + suffix
	keyTermCursor     = "terminal.cursor"
	keyTermBlink      = "terminal.cursorBlink"
	keyBell           = "terminal.bell"
	keyStartIn        = "terminal.startIn"
	keyShortcutPrefix = "shortcut:" // a shortcut's row: shortcut:<menu>/<item>
)

// The choices of the settings in this file, in order; the first of each
// is the default and saves nothing.
var (
	modeOptions     = []appearanceOption{{"Match System", ""}, {"Light", config.ModeLight}, {"Dark", config.ModeDark}}
	cursorOptions   = []appearanceOption{{"Bar", ""}, {"Block", config.CursorBlock}, {"Underline", config.CursorUnderline}}
	autoSaveOptions = []appearanceOption{{"Off", ""}, {"After a Delay", config.AutoSaveDelay}, {"On Focus Change", config.AutoSaveFocus}}
	bellOptions     = []appearanceOption{{"None", ""}, {"Flash", config.BellVisual}, {"Sound", config.BellSound}}
	startInOptions  = []appearanceOption{{"Project", ""}, {"File's Folder", config.StartFileFolder}, {"Home", config.StartHome}}
	tabWidthOptions = []int{2, 4, 8}
)

// choiceOf is a choice's control, cur selected (none for a value only the
// file has).
func choiceOf(key, cur string, opts []appearanceOption) layout.Node {
	seg := kit.Segmented{ID: setPrefix + key, Selected: -1}
	for i, o := range opts {
		seg.Options = append(seg.Options, o.label)
		if o.value == cur {
			seg.Selected = i
		}
	}
	return seg.Layout()
}

// optionValue is option (an index, as kit.Segmented IDs carry it) of
// opts; ok is false for none.
func optionValue(option string, opts []appearanceOption) (string, bool) {
	i, err := strconv.Atoi(option)
	if err != nil || i < 0 || i >= len(opts) {
		return "", false
	}
	return opts[i].value, true
}

func switchOf(key string, on bool) layout.Node {
	return layout.Toggle{NodeBase: layout.NodeBase{ID: setPrefix + key}, Kind: layout.ToggleSwitch, Checked: on}
}

// moreSettings are the settings of this file, as settingDefs: lead go
// before the page's others (the top of their groups), rest after.
func (s *State) moreSettings() (lead, rest []settingDef) {
	st := &s.settings
	a, e, tm, fc := &st.cfg.Appearance, &st.cfg.Editor, &st.cfg.Terminal, &st.cfg.Files
	lead = []settingDef{
		{key: keyMode, group: "appearance", section: "Window", name: "Appearance", about: "Light or dark, or as the system is set (window).",
			control: func() layout.Node { return choiceOf(keyMode, a.Mode, modeOptions) }, changed: a.Mode != "", reset: func() { a.Mode = "" }},
	}
	tabs := func() layout.Node {
		seg := kit.Segmented{ID: setPrefix + keyTabWidth, Selected: -1}
		for i, n := range tabWidthOptions {
			seg.Options = append(seg.Options, strconv.Itoa(n))
			if n == e.Tabs() {
				seg.Selected = i
			}
		}
		return seg.Layout()
	}
	rest = []settingDef{
		{key: keyTabWidth, group: "editor", section: "Editing", name: "Tab width", about: "How many columns a tab takes, and Insert spaces for Tab inserts.",
			control: tabs, changed: e.Tabs() != config.DefaultTabWidth, reset: func() { e.TabWidth = 0; s.tabsChanged() }},
		{key: keyLineNumbers, group: "editor", section: "Display", name: "Line numbers", about: "Each line's number in the gutter beside the code.",
			control: func() layout.Node { return switchOf(keyLineNumbers, !e.HideLineNumbers) }, changed: e.HideLineNumbers, reset: func() { e.HideLineNumbers = false }},
		{key: keyLineHighlight, group: "editor", section: "Display", name: "Highlight current line", about: "Shade the line the cursor is on.",
			control: func() layout.Node { return switchOf(keyLineHighlight, !e.NoLineHighlight) }, changed: e.NoLineHighlight, reset: func() { e.NoLineHighlight = false }},
		{key: keyCursor, group: "editor", section: "Display", name: "Cursor style", about: "The text cursor's shape.",
			control: func() layout.Node { return choiceOf(keyCursor, e.Cursor, cursorOptions) }, changed: e.Cursor != "", reset: func() { e.Cursor = "" }},
		{key: keyCursorBlink, group: "editor", section: "Display", name: "Blinking cursor", about: "The text cursor blinks (window).",
			control: func() layout.Node { return switchOf(keyCursorBlink, !e.SteadyCursor) }, changed: e.SteadyCursor, reset: func() { e.SteadyCursor = false }},
		{key: keyTrimSpace, group: "editor", section: "Saving", name: "Trim trailing whitespace", about: "Remove spaces and tabs at the ends of lines when a file is saved.",
			control: func() layout.Node { return switchOf(keyTrimSpace, e.TrimTrailingWhitespace) }, changed: e.TrimTrailingWhitespace, reset: func() { e.TrimTrailingWhitespace = false }},
		{key: keyFinalNewline, group: "editor", section: "Saving", name: "Insert final newline", about: "End a file with a line break when it is saved.",
			control: func() layout.Node { return switchOf(keyFinalNewline, e.FinalNewline) }, changed: e.FinalNewline, reset: func() { e.FinalNewline = false }},
		{key: keyAutoSave, group: "editor", section: "Saving", name: "Auto save", about: "Save edited files a second after typing stops, or when the editor or window loses focus.",
			control: func() layout.Node { return choiceOf(keyAutoSave, e.AutoSave, autoSaveOptions) }, changed: e.AutoSave != "", reset: func() { e.AutoSave = ""; s.stopAutoSave() }},
		{key: keyShowIgnored, group: "files", section: "Shown", name: "Show gitignored files", about: "Files and folders gitignore rules exclude, dimmed.",
			control: func() layout.Node { return switchOf(keyShowIgnored, !fc.HideIgnored) }, changed: fc.HideIgnored, reset: func() { fc.HideIgnored = false; s.rebuildTree() }},
	}
	for i, p := range fc.Hide {
		remove := layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + keyHidePattern + ":" + strconv.Itoa(i)}, Label: "Remove"}
		rest = append(rest, settingDef{key: keyHidePattern + ":" + strconv.Itoa(i), group: "files", section: "Hidden",
			name: "Hide " + p, about: "Names matching it, or paths ending in it.", control: func() layout.Node { return remove }})
	}
	add := s.settings.hideAdd.Layout(setPrefix+keyHideAdd, st.field == keyHideAdd && s.focused() == PaneEditor)
	add.Placeholder, add.W = "*.log", layout.Fixed(16)
	rest = append(rest,
		settingDef{key: keyHideAdd, group: "files", section: "Hidden", name: "Hide files and folders",
			about: "A name pattern, like *.log or .DS_Store, or a path's end, like build/out.",
			control: func() layout.Node {
				return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
					add, layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + keyHideAdd + addSuffix}, Label: "Add"},
				}}
			}},
		settingDef{key: keyGitColors, group: "files", section: "Git", name: "Git status colors", about: "Changed files' names in their change's color. Off: the letter after a name still says it.",
			control: func() layout.Node { return switchOf(keyGitColors, !fc.NoGitColors) }, changed: fc.NoGitColors, reset: func() { fc.NoGitColors = false }},
		settingDef{key: keyTermCursor, group: "terminal", section: "Cursor", name: "Cursor style", about: "The terminal cursor's shape.",
			control: func() layout.Node { return choiceOf(keyTermCursor, tm.Cursor, cursorOptions) }, changed: tm.Cursor != "", reset: func() { tm.Cursor = "" }},
		settingDef{key: keyTermBlink, group: "terminal", section: "Cursor", name: "Blinking cursor", about: "The terminal cursor blinks (window).",
			control: func() layout.Node { return switchOf(keyTermBlink, !tm.SteadyCursor) }, changed: tm.SteadyCursor, reset: func() { tm.SteadyCursor = false }},
		settingDef{key: keyStartIn, group: "terminal", section: "Shell", name: "Start in", about: "The folder Terminal ▸ New Terminal starts in: the project's, the shown file's, or your home folder.",
			control: func() layout.Node { return choiceOf(keyStartIn, tm.StartIn, startInOptions) }, changed: tm.StartIn != "", reset: func() { tm.StartIn = "" }},
		settingDef{key: keyBell, group: "terminal", section: "Shell", name: "Bell", about: "What a program's bell does: nothing, flash its terminal, or play the alert sound.",
			control: func() layout.Node { return choiceOf(keyBell, tm.Bell, bellOptions) }, changed: tm.Bell != "", reset: func() { tm.Bell = "" }},
	)
	return lead, append(rest, s.shortcutSettings()...)
}

// moreSettingClick handles a press on one of this file's controls (key,
// and a choice's option); it reports whether a setting changed.
func (s *State) moreSettingClick(key, option string, fx flatte.Effects[State]) bool {
	st := &s.settings
	c := &st.cfg
	pick := func(dst *string, opts []appearanceOption) bool {
		v, ok := optionValue(option, opts)
		if ok {
			*dst = v
		}
		return ok
	}
	switch key {
	case keyMode:
		return pick(&c.Appearance.Mode, modeOptions)
	case keyTabWidth:
		i, err := strconv.Atoi(option)
		if err != nil || i < 0 || i >= len(tabWidthOptions) {
			return false
		}
		c.Editor.TabWidth = tabWidthOptions[i]
		if c.Editor.TabWidth == config.DefaultTabWidth {
			c.Editor.TabWidth = 0
		}
		s.tabsChanged()
	case keyLineNumbers:
		c.Editor.HideLineNumbers = !c.Editor.HideLineNumbers
	case keyLineHighlight:
		c.Editor.NoLineHighlight = !c.Editor.NoLineHighlight
	case keyCursor:
		return pick(&c.Editor.Cursor, cursorOptions)
	case keyCursorBlink:
		c.Editor.SteadyCursor = !c.Editor.SteadyCursor
	case keyTrimSpace:
		c.Editor.TrimTrailingWhitespace = !c.Editor.TrimTrailingWhitespace
	case keyFinalNewline:
		c.Editor.FinalNewline = !c.Editor.FinalNewline
	case keyAutoSave:
		if !pick(&c.Editor.AutoSave, autoSaveOptions) {
			return false
		}
		if c.Editor.AutoSave != config.AutoSaveDelay {
			s.stopAutoSave()
		}
	case keyShowIgnored:
		c.Files.HideIgnored = !c.Files.HideIgnored
		s.rebuildTree()
	case keyGitColors:
		c.Files.NoGitColors = !c.Files.NoGitColors
	case keyHidePattern:
		i, err := strconv.Atoi(option)
		if err != nil || i < 0 || i >= len(c.Files.Hide) {
			return false
		}
		c.Files.Hide = slices.Delete(slices.Clone(c.Files.Hide), i, i+1)
		s.rebuildTree()
	case keyHideAdd + addSuffix:
		if st.field != keyHideAdd {
			s.commitField(fx) // another field's text first
		}
		st.field = keyHideAdd
		s.commitField(fx) // adds it, and saves
		return false
	case keyTermCursor:
		return pick(&c.Terminal.Cursor, cursorOptions)
	case keyTermBlink:
		c.Terminal.SteadyCursor = !c.Terminal.SteadyCursor
	case keyBell:
		return pick(&c.Terminal.Bell, bellOptions)
	case keyStartIn:
		return pick(&c.Terminal.StartIn, startInOptions)
	default:
		return false
	}
	return true
}

// addHidePattern hides what pattern p matches in the files pane; it
// reports whether p was added (a new pattern path.Match can read).
func (s *State) addHidePattern(p string) bool {
	p = strings.Trim(strings.TrimSpace(p), "/")
	fc := &s.settings.cfg.Files
	if !validPattern(p) {
		if p != "" {
			s.notice = "Not a pattern: " + p
		}
		return false
	}
	if slices.Contains(fc.Hide, p) {
		return false
	}
	fc.Hide = append(slices.Clone(fc.Hide), p)
	s.rebuildTree()
	return true
}

// shortcutSettings are the Shortcuts group's rows: every menu
// item with a shortcut, by menu, read from the menus themselves.
func (s *State) shortcutSettings() []settingDef {
	var defs []settingDef
	seen := map[flatte.KeyEvent]bool{}
	var walk func(menu, prefix string, items []flatte.MenuItem)
	walk = func(menu, prefix string, items []flatte.MenuItem) {
		for _, it := range items {
			if len(it.Items) > 0 {
				walk(menu, prefix+it.Label+" ▸ ", it.Items)
				continue
			}
			var keys []string
			for _, k := range it.Keys {
				if !seen[k] {
					seen[k] = true
					keys = append(keys, keyLabel(k))
				}
			}
			if it.Separator || len(keys) == 0 {
				continue
			}
			chord := strings.Join(keys, "  ")
			defs = append(defs, settingDef{key: keyShortcutPrefix + menu + "/" + it.ID, group: "keyboard", section: menu,
				name: prefix + strings.TrimSuffix(it.Label, "…"), also: chord + " keyboard", inline: true,
				control: func() layout.Node {
					return layout.Label{Text: chord, Style: layout.TextStyle{Color: layout.ColorSecondary}}
				}})
		}
	}
	for _, m := range Menus(s) {
		walk(m.Title, "", m.Items)
	}
	return defs
}

// keyLabel is k as macOS menus write it: its modifiers (⌃⌥⇧⌘), then the
// key.
func keyLabel(k flatte.KeyEvent) string {
	var b strings.Builder
	for _, m := range []struct {
		mod   flatte.Mod
		glyph string
	}{{flatte.ModCtrl, "⌃"}, {flatte.ModAlt, "⌥"}, {flatte.ModShift, "⇧"}, {flatte.ModSuper, "⌘"}} {
		if k.Mod.Contains(m.mod) {
			b.WriteString(m.glyph)
		}
	}
	names := map[flatte.Key]string{
		flatte.KeyUp: "↑", flatte.KeyDown: "↓", flatte.KeyLeft: "←", flatte.KeyRight: "→",
		flatte.KeyEnter: "↩", flatte.KeyTab: "⇥", flatte.KeyEscape: "⎋", flatte.KeyBackspace: "⌫", flatte.KeyDelete: "⌦",
		flatte.KeyHome: "↖", flatte.KeyEnd: "↘", flatte.KeyPageUp: "⇞", flatte.KeyPageDown: "⇟",
	}
	switch {
	case k.Key == flatte.KeyCharacter && k.Rune == ' ':
		b.WriteString("Space")
	case k.Key == flatte.KeyCharacter:
		b.WriteRune(unicode.ToUpper(k.Rune))
	case k.Key >= flatte.KeyF1 && k.Key <= flatte.KeyF12:
		b.WriteString("F" + strconv.Itoa(int(k.Key-flatte.KeyF1)+1))
	case names[k.Key] != "":
		b.WriteString(names[k.Key])
	default:
		b.WriteString("?")
	}
	return b.String()
}
