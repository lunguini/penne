package app

import (
	"cmp"
	"context"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/workspace"
)

// settingsTab is the Settings page's tab "path": no file can have it.
const settingsTab = "\x00settings"

// Layout IDs on the Settings page: set:<key> for a control,
// set:<key>=<value> for one of a choice's options.
const (
	setPrefix            = "set:"
	idOpenSettings       = "settings.open"
	idSettingsView       = "settings.view"    // the page's scrolled window
	idSettingsContent    = "settings.content" // all of the page
	idSettingsGroups     = "settings.groups"  // the list of groups
	idSettingsOpenFile   = "settings.openFile"
	idSettingsRevealFile = "settings.revealFile"
	setGroupPrefix       = "setgroup:" // a group in the list: setgroup:<id>
)

// settingsGroup is one entry of the page's list: its settings show beside
// it.
type settingsGroup struct {
	id, title string
	icon      layout.IconName
}

// settingsGroups are the page's groups, in the list's order.
var settingsGroups = []settingsGroup{
	{"appearance", "Appearance", layout.IconEqualizer},
	{"editor", "Editor", layout.IconFile},
	{"files", "Files", layout.IconFolder},
	{"languages", "Languages", layout.IconLibrary},
	{"terminal", "Terminal", layout.IconTerminal},
	{"agents", "Agents", layout.IconSparkle},
	{"extensions", "Extensions", layout.IconPuzzle},
	{"keyboard", "Shortcuts", layout.IconGear},
}

// settingsGroupWidth is the list's width, in columns, unless dragged
// (between minSettingsGroupW and maxSettingsGroupW).
const (
	settingsGroupWidth                   = 22
	minSettingsGroupW, maxSettingsGroupW = 16, 40
)

// settingsGroupW is the group list's width now.
func (s *State) settingsGroupW() int {
	if w := s.sizes.settingsW; w > 0 {
		return clamp(w, minSettingsGroupW, maxSettingsGroupW)
	}
	return settingsGroupWidth
}

// Setting keys.
const (
	keyTranslucent       = "appearance.translucent"
	keyDensity           = "appearance.density"
	keyTheme             = "appearance.theme"
	keyTextSize          = "appearance.textSize"
	keyCodeSize          = "appearance.codeSize"
	keyFont              = "appearance.font"
	keyCodeFont          = "appearance.codeFont"
	smallerSuffix        = ".smaller" // a size's − button: key + suffix
	largerSuffix         = ".larger"
	keySpacesForTab      = "editor.spacesForTab"
	keyStepScroll        = "editor.stepScroll"
	keySoftWrap          = "editor.softWrap"
	keyMarkdownSource    = "editor.markdownSource"
	keyShell             = "terminal.shell"
	keyScrollback        = "terminal.scrollback"
	keyWorktree          = "agents.worktree"
	keyTermsOnDemand     = "agents.terminalsOnDemand"
	keyAgentCommand      = "agents.command"
	keyLanguageExtension = "languageExtension"
	keyLanguageAdd       = "languageAdd"     // the extension to add an override for
	keySettingsSearch    = "settings.search" // the filter at the top of the groups
	addPickSuffix        = ".pick"           // Add's Language… button: keyLanguageAdd + suffix
	resetSuffix          = ".reset"          // a changed setting's reset: key + suffix
)

// settingsState is the settings and the page's own state: its text
// fields, and which one has focus ("": none).
type settingsState struct {
	cfg  config.Settings
	path string // the settings file, for the page ("" unknown)
	// disk is the file's settings as Penne last read or wrote them, and
	// stamp the file then: a change is merged onto the file as it is now
	// (settingsfile.go). fileErr is why the file is not written ("": it
	// is), and saves the writes on their way.
	disk    config.Settings
	stamp   workspace.FileStamp
	fileErr string
	saves   int
	// loaded: the file was read at startup; checking: it is being read
	// again.
	loaded, checking bool
	shell, cmd       flatui.TextField
	// size and codeSize are the text sizes in points; font and codeFont
	// the families.
	size, codeSize, font, codeFont flatui.TextField
	field                          string
	choiceOpen                     string
	choiceIndex                    int
	scroll                         glide // where the page is scrolled
	fonts                          fontList
	fontPick                       fontPicker
	group                          string           // the group shown ("": the first)
	query, addExt                  flatui.TextField // the search, and the extension to add
	termFont, termSize             flatui.TextField // the terminal's family and size
	hideAdd                        flatui.TextField // a Files pattern to hide
	defs                           []settingDef     // the settings as last drawn
	// keys is every command's chords of one stroke as the keymap has them,
	// and bindings its chords and sequences, both made by resolveKeys
	// alone. terminalKeys are extra terminal-only fallbacks, not part of
	// an editor's keymap. keyErr is the first invalid chord in settings.
	keys         map[string][]flatte.KeyEvent
	bindings     map[string][]keyBinding
	terminalKeys map[string][]flatte.KeyEvent
	// sequences is every command's two-stroke bindings, in the registry's
	// order (resolveKeys too): what a first stroke may begin.
	sequences []commandSequence
	// taps is every command's double taps of a modifier (⇧⇧), in the
	// registry's order (resolveKeys too).
	taps   []commandSequence
	keyErr string
	// templates is every language's live templates, the built-in ones
	// with the settings' over them, and templateErr the first the file
	// wrote wrong ("" none); both made by resolveTemplates alone.
	templates   map[string][]codeTemplate
	templateErr string
	// recording is the shortcut being recorded: a command's id, or
	// keyShortcutFind for the search; "" when none. conflict is the chord
	// just recorded that another command has too, and that command.
	recording  string
	recordWait recordWait
	conflict   *shortcutConflict
	// keymap is the preset's dropdown; shortcuts the commands' tree, built
	// (treeBuilt) when the Shortcuts group first shows.
	keymap flatui.Select
	// themeChoice is the theme's dropdown, searchable (syncThemeChoice).
	themeChoice flatui.Select
	shortcuts   flatui.Tree
	// exts is the installed extension packs and the Extensions group's
	// search (extensions.go).
	exts      extensionsState
	treeBuilt bool
}

// shortcutConflict is a chord recorded for id that other has too, until
// the person chooses: remove it from other, or keep both.
type shortcutConflict struct {
	other        string
	mine, theirs keyBinding
}

// name is how the page says it: the same binding, or one that starts with the other.
func (cf *shortcutConflict) name() string {
	other := strings.TrimSuffix(commandOf(cf.other).label, "…")
	if cf.mine.eq(cf.theirs) {
		return cf.mine.label() + " is " + other + "'s too"
	}
	if cf.mine.two() {
		return cf.mine.label() + " starts with " + other + "'s " + cf.theirs.label()
	}
	return other + "'s " + cf.theirs.label() + " starts with " + cf.mine.label()
}

// settingDef is one setting on the page: where it is, what it says, its
// control, and whether it differs from its default and how to put that
// back (no reset: it has no default, like an extension override). Also
// is more for the search to find (a shortcut's keys).
type settingDef struct {
	key, group, section, name, about string
	control                          func() layout.Node
	changed                          bool
	reset                            func()
	also                             string
	inline                           bool     // one line at any width: a name and a short value (a shortcut)
	stacked                          bool     // the control under the name at any width: one wider than a column (two buttons)
	chords                           []string // a shortcut row's chords, as they show: found as whole chords
}

// settingInputAction lays a setting's add field beside its action button.
func settingInputAction(input layout.Node, key, suffix, label string) layout.Node {
	return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		input, layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + key + suffix}, Label: label},
	}}
}

// matches reports whether a search for q (lower case) finds d.
func (d settingDef) matches(q string) bool {
	if label := chordQuery(q); label != "" && len(d.chords) > 0 {
		return slices.Contains(d.chords, label)
	}
	for _, w := range strings.Fields(q) {
		if !strings.Contains(strings.ToLower(d.name+" "+d.about+" "+d.also+" "+d.section+" "+groupTitle(d.group)), w) {
			return false
		}
	}
	return true
}

// groupTitle is group id's name in the list.
func groupTitle(id string) string {
	for _, g := range settingsGroups {
		if g.id == id {
			return g.title
		}
	}
	return id
}

// shownGroup is the group whose settings show.
func (st *settingsState) shownGroup() string {
	for _, g := range settingsGroups {
		if g.id == st.group {
			return g.id
		}
	}
	return settingsGroups[0].id
}

// showGroup shows group id's settings from their top.
func (s *State) showGroup(id string, fx flatte.Effects[State]) {
	st := &s.settings
	s.commitField(fx)
	s.closeFontPicker()
	st.recording = ""
	if st.shownGroup() != id || st.query.Value != "" {
		st.group, st.scroll = id, glide{}
	}
	s.cancelFieldPaste(&st.query)
	st.query = flatui.TextField{} // a group chosen ends a search
	if id == "keyboard" {
		s.ensureShortcutTree()
	}
	if id == "languages" {
		s.refreshServerList(fx)
	}
	if id == "extensions" {
		s.loadExtensions(fx) // what another Penne installed meanwhile
	}
}

// focusSettingsSearch puts the typing in the settings' search (⌘F).
func (s *State) focusSettingsSearch(fx flatte.Effects[State]) {
	st := &s.settings
	if st.field != keySettingsSearch {
		s.commitField(fx)
	}
	st.field = keySettingsSearch
	s.focus.Select(int(PaneEditor))
}

// resetSetting puts setting key back to its default.
func (s *State) resetSetting(key string, fx flatte.Effects[State]) {
	st := &s.settings
	for _, d := range st.defs {
		if d.key == key && d.reset != nil {
			s.commitField(fx)
			d.reset()
			if lang, ok := strings.CutPrefix(d.key, keyServerChoice); ok {
				s.restartLanguage(lang)
			}
			st.resetSize()
			st.shell, st.cmd = flatui.TextField{}, flatui.TextField{}
			st.shell.InsertText(st.cfg.Terminal.Shell)
			st.cmd.InsertText(st.cfg.Agents.Command)
			s.saveSettings(fx)
			return
		}
	}
}

// addExtensionLanguage makes files ending in ext open in lang.
func (s *State) addExtensionLanguage(ext, lang string, fx flatte.Effects[State]) {
	canonical, ok := syntax.ResolveLanguage(lang)
	if !ok {
		return
	}
	lang = canonical
	c := &s.settings.cfg
	c.LanguageExtensions = cloneStringMap(c.LanguageExtensions)
	if c.LanguageExtensions == nil {
		c.LanguageExtensions = map[string]string{}
	}
	c.LanguageExtensions[ext] = lang
	s.settings.addExt = flatui.TextField{}
	s.refreshLanguages(fx)
	s.saveSettings(fx)
}

// normalExt is an extension as typed ("rs", ".RS") as the settings keep
// it (".rs"); ok is false for one that cannot be.
func normalExt(v string) (string, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	v = "." + strings.TrimLeft(v, ".")
	if v == "." || strings.ContainsAny(v, " /\\\t*?") || strings.Count(v, ".") > 1 {
		return "", false
	}
	return v, true
}

// scrollSettings scrolls the page by the wheel, within its content.
func (s *State) scrollSettings(m flatte.MouseEvent) {
	s.glideBy(&s.settings.scroll, m, idSettingsView, idSettingsContent)
}

// loadSettings reads the settings off the loop at startup.
func (s *State) loadSettings(fx flatte.Effects[State]) {
	p, pathErr := s.deps.configPath()
	if pathErr == nil {
		s.settings.path = p
		if peer := s.settingsPeer(); peer != nil { // another window read it: one load (sharedsettings.go)
			s.settingsLoaded(settingsRead{cfg: peer.disk, stamp: peer.stamp}, nil, fx)
			s.settings.fileErr = peer.fileErr
			return
		}
	}
	flatte.Go(fx, "settings.load",
		func(context.Context) (settingsRead, error) {
			if pathErr != nil {
				return settingsRead{}, pathErr
			}
			return readSettingsFile(p)
		},
		func(s *State, r settingsRead, err error) { s.settingsLoaded(r, err, fx) })
}

// settingsLoaded applies the settings file as first read.
func (s *State) settingsLoaded(r settingsRead, err error, fx flatte.Effects[State]) {
	st := &s.settings
	if err == nil {
		err = r.bad
	}
	if err != nil {
		s.notice = "Settings file not read (using defaults): " + err.Error()
	}
	st.disk, st.stamp, st.fileErr, st.loaded = r.cfg, r.stamp, r.unwritable(), true
	s.useSettings(s.layered(r.cfg), fx)
	if st := s.settings.keyErr; err == nil && st != "" {
		s.notice = "A shortcut in the settings file is not a chord (" + st + ")"
	}
	if st := s.settings.templateErr; err == nil && st != "" {
		s.notice = "A template in the settings file is left out (" + st + ")"
	}
	if !s.restore.started { // after the settings: restored terminals use the shell set
		s.restore.started = true
		s.startRestore(true, fx)
	}
}

// applySettings makes c the settings, the page's fields included.
func (s *State) applySettings(c config.Settings) {
	st := &s.settings
	wrap, files := st.cfg.Editor.SoftWrap, st.cfg.Files
	st.cfg = c
	if len(c.LanguageExtensions) > 0 {
		st.cfg.LanguageExtensions = map[string]string{}
		for ext, lang := range c.LanguageExtensions {
			st.cfg.LanguageExtensions[strings.ToLower(strings.TrimSpace(ext))] = lang
		}
	}
	st.shell, st.cmd = flatui.TextField{}, flatui.TextField{}
	st.shell.InsertText(c.Terminal.Shell)
	st.cmd.InsertText(c.Agents.Command)
	st.resetSize()
	s.resolveKeys()
	st.resolveTemplates()
	s.syncKeymapChoice()
	s.syncThemeChoice()
	if c.Editor.SoftWrap != wrap {
		s.wrapChanged()
	}
	s.tabsChanged()
	if !sameFiles(files, c.Files) {
		s.rebuildTree()
	}
}

// resetSize shows the settings' text sizes and fonts in their fields.
func (st *settingsState) resetSize() {
	a := st.cfg.Appearance
	st.size, st.codeSize, st.font, st.codeFont = flatui.TextField{}, flatui.TextField{}, flatui.TextField{}, flatui.TextField{}
	st.size.InsertText(formatPoints(uiSize.shown(a)))
	st.codeSize.InsertText(formatPoints(codeSize.shown(a)))
	st.font.InsertText(a.Font)
	st.codeFont.InsertText(a.CodeFont)
	st.termFont, st.termSize = flatui.TextField{}, flatui.TextField{}
	st.termFont.InsertText(st.cfg.Terminal.Font)
	st.termSize.InsertText(formatPoints(st.termPointsShown()))
}

// sizeOf is the text size a key sets.
func sizeOf(key string) textSize {
	if key == keyCodeSize {
		return codeSize
	}
	return uiSize
}

// openSettings shows the Settings page in a tab (⌘,).
func (s *State) openSettings(fx flatte.Effects[State]) {
	s.openTab(settingsTab, true, fx)
	s.loadFonts(fx)
	s.refreshServerList(fx)
}

// settingsShown reports whether the Settings page is the editor's.
func (s *State) settingsShown() bool { return s.currentFile().path == settingsTab }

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

// flipSetting turns switch setting key on or off, and what follows from
// it; it reports false for a key that is not a switch. The Settings page
// and the launcher flip a switch through here.
func (s *State) flipSetting(key string) bool {
	on := switchField(&s.settings.cfg, key)
	if on == nil {
		return false
	}
	*on = !*on
	switch key {
	case keySoftWrap:
		s.wrapChanged()
	case keyShowIgnored:
		s.rebuildTree()
	}
	return true
}

// switchField is the setting a switch turns on or off (nil: key is no
// switch).
func switchField(c *config.Settings, key string) *bool {
	switch key {
	case keyTranslucent:
		return &c.Appearance.Translucent
	case keySpacesForTab:
		return &c.Editor.SpacesForTab
	case keyStepScroll:
		return &c.Editor.StepScroll
	case keySoftWrap:
		return &c.Editor.SoftWrap
	case keyMarkdownSource:
		return &c.Editor.MarkdownSource
	case keyWorktree:
		return &c.Agents.Worktree
	case keyTermsOnDemand:
		return &c.Agents.TerminalsOnDemand
	case keyLineNumbers:
		return &c.Editor.HideLineNumbers
	case keyDownloads:
		return &c.NoServerDownloads
	case keyZmx:
		return &c.Terminal.NoZmx
	case keyTermConfirm:
		return &c.Terminal.NoCloseConfirm
	case keyShellMarks:
		return &c.Terminal.NoShellIntegration
	case keyLineHighlight:
		return &c.Editor.NoLineHighlight
	case keyCursorBlink:
		return &c.Editor.SteadyCursor
	case keyAutoClose:
		return &c.Editor.NoAutoClose
	case keySmartIndent:
		return &c.Editor.NoSmartIndent
	case keyIndentGuides:
		return &c.Editor.NoIndentGuides
	case keyFormatOnSave:
		return &c.Editor.FormatOnSave
	case keyTrimSpace:
		return &c.Editor.TrimTrailingWhitespace
	case keyFinalNewline:
		return &c.Editor.FinalNewline
	case keyShowIgnored:
		return &c.Files.HideIgnored
	case keyGitColors:
		return &c.Files.NoGitColors
	case keyLineBlame:
		return &c.Files.LineBlame
	case keyTermBlink:
		return &c.Terminal.SteadyCursor
	}
	return nil
}

func (s *State) mouseSettings(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown {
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

func (st *settingsState) fieldOf(key string) *flatui.TextField {
	switch key {
	case keySettingsSearch:
		return &st.query
	case keyLanguageAdd:
		return &st.addExt
	case keyHideAdd:
		return &st.hideAdd
	case keyExtQuery:
		return &st.exts.query
	case keyShell:
		return &st.shell
	case keyTextSize:
		return &st.size
	case keyCodeSize:
		return &st.codeSize
	case keyFont:
		return &st.font
	case keyCodeFont:
		return &st.codeFont
	case keyTermFont:
		return &st.termFont
	case keyTermSize:
		return &st.termSize
	}
	return &st.cmd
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

// settingsPage draws the settings, grouped. A page too narrow for the
// group list's names keeps its room for the settings: the groups shrink to
// their icons, and the search moves onto the page.
func (s *State) settingsPage(g bool) layout.Node {
	return layout.Fit{Preferred: s.settingsLayout(g, false), Fallback: s.settingsLayout(g, true), MinWidth: layout.Fixed(settingsCompactBelow)}
}

// settingDefinitions is the Settings page's one catalogue, shared by its
// view and the project launcher.
func (s *State) settingDefinitions() []settingDef {
	st := &s.settings
	c := st.cfg
	toggle := func(key string, on bool) layout.Node {
		return layout.Toggle{NodeBase: layout.NodeBase{ID: setPrefix + key}, Kind: layout.ToggleSwitch, Checked: on}
	}
	field := func(key string, f flatui.TextField, placeholder string) layout.Node {
		in := f.Layout(setPrefix+key, st.field == key && s.focused() == PaneEditor)
		in.Placeholder, in.W = placeholder, layout.Fixed(28)
		return in
	}
	choice := func(key string, cur int, opts []int) layout.Node {
		seg := kit.Segmented{ID: setPrefix + key, Selected: -1, Open: st.choiceOpen == key, Highlighted: st.choiceIndex}
		for i, o := range opts {
			seg.Options = append(seg.Options, groupDigits(o))
			if o == cur {
				seg.Selected = i
			}
		}
		return seg.Layout()
	}
	// sizer is a text size: smaller, the points to type over, larger.
	sizer := func(key, what string, def int) layout.Node {
		in := st.fieldOf(key).Layout(setPrefix+key, st.field == key && s.focused() == PaneEditor)
		in.W, in.Placeholder = layout.Fixed(6), strconv.Itoa(def) // the default, kept as no value
		step := func(id, label, tip string) layout.Node {
			return layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + id, Tooltip: tip}, Label: label}
		}
		return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
			step(key+smallerSuffix, "−", "Smaller "+what), in, step(key+largerSuffix, "+", "Larger "+what),
		}}
	}
	// fontField picks from the installed families, or is typed where they
	// cannot be listed.
	fontField := func(key string, f flatui.TextField) layout.Node {
		if st.fontPicking() {
			return s.fontControl(key)
		}
		return field(key, f, systemFontName(key))
	}
	sizes := "In points (" + formatPoints(config.MinFontSize) + "–" + formatPoints(config.MaxFontSize) + "; "
	extensions := make([]string, 0, len(c.LanguageExtensions))
	for ext := range c.LanguageExtensions {
		extensions = append(extensions, ext)
	}
	sort.Strings(extensions)
	shellHint := "$SHELL"
	if sh := shell()[0]; sh != "" {
		shellHint = sh
	}
	// The live settings, not c's copy: a reset writes through them.
	a, e, tm, ag := &st.cfg.Appearance, &st.cfg.Editor, &st.cfg.Terminal, &st.cfg.Agents
	lead, rest := s.moreSettings()
	defs := append(slices.Clip(lead), []settingDef{ // never into lead's spare room
		{key: keyTheme, group: "appearance", section: "Window", name: "Theme", about: "The colors of the whole window: Flatte's own, or a well-known scheme, each in light and dark.",
			control: func() layout.Node { return st.themeChoice.Layout(setPrefix+keyTheme, st.themeChoice.IsOpen()) },
			changed: a.Theme != "", reset: func() { a.Theme = ""; s.syncThemeChoice() }},
		{key: keyTranslucent, group: "appearance", section: "Window", name: "Translucent sidebars", about: "The files and agents panes and the header show what is behind the window, blurred (macOS window).",
			control: func() layout.Node { return toggle(keyTranslucent, a.Translucent) }, changed: a.Translucent, reset: func() { a.Translucent = false }},
		{key: keyDensity, group: "appearance", section: "Window", name: "Density", about: "How much room the panes, rows and controls take (window).",
			control: func() layout.Node { return s.choiceOf(keyDensity) }, changed: a.Density != "", reset: func() { a.Density = "" }},
		{key: keyFont, group: "appearance", section: "Text", name: "Interface font", about: "A font family installed on this Mac. Empty: the system font.",
			control: func() layout.Node { return fontField(keyFont, st.font) }, changed: a.Font != "", reset: func() { a.Font = "" }},
		{key: keyTextSize, group: "appearance", section: "Text", name: "Interface text size", about: "Menus, panes, tabs and settings. " + sizes + formatPoints(defaultTextPoints()) + " by default, window).",
			control: func() layout.Node { return sizer(keyTextSize, "interface text", 13) }, changed: a.FontSize > 0, reset: func() { a.FontSize = 0 }},
		{key: keyCodeFont, group: "editor", section: "Font", name: "Code font", about: "A fixed-width font family, e.g. JetBrains Mono. Empty: Fira Code, which Penne ships.",
			control: func() layout.Node { return fontField(keyCodeFont, st.codeFont) }, changed: a.CodeFont != "", reset: func() { a.CodeFont = "" }},
		{key: keyCodeSize, group: "editor", section: "Font", name: "Code text size", about: "The editor and diffs. " + sizes + formatPoints(defaultCodePoints()) + " by default, window).",
			control: func() layout.Node { return sizer(keyCodeSize, "code text", 13) }, changed: a.CodeFontSize > 0, reset: func() { a.CodeFontSize = 0 }},
		{key: keySpacesForTab, group: "editor", section: "Editing", name: "Insert spaces for Tab", about: "Tab inserts spaces up to the next tab stop instead of a tab character.",
			control: func() layout.Node { return toggle(keySpacesForTab, e.SpacesForTab) }, changed: e.SpacesForTab, reset: func() { e.SpacesForTab = false }},
		{key: keySoftWrap, group: "editor", section: "Editing", name: "Soft wrap", about: "Long lines wrap at the pane's width instead of scrolling sideways (" + s.chord(mSoftWrap) + ", or the editor's context menu).",
			control: func() layout.Node { return toggle(keySoftWrap, e.SoftWrap) }, changed: e.SoftWrap, reset: func() { e.SoftWrap = false; s.wrapChanged() }},
		{key: keyMarkdownSource, group: "editor", section: "Editing", name: "Open Markdown as source", about: "Markdown files open as plain source instead of rendered live as they are edited; " + s.chord(mMarkdownPreview) + " or the tab's M↓ button switches a tab between the two.",
			control: func() layout.Node { return toggle(keyMarkdownSource, e.MarkdownSource) }, changed: e.MarkdownSource, reset: func() { e.MarkdownSource = false }},
		{key: keyStepScroll, group: "editor", section: "Scrolling", name: "Line-by-line scrolling", about: "A trackpad scrolls whole lines instead of smoothly.",
			control: func() layout.Node { return toggle(keyStepScroll, e.StepScroll) }, changed: e.StepScroll, reset: func() { e.StepScroll = false }},
		{key: keyTermFont, group: "terminal", section: "Font", name: "Terminal font", about: "A fixed-width font family for terminals. Empty: the code font.",
			control: func() layout.Node { return fontField(keyTermFont, st.termFont) }, changed: tm.Font != "", reset: func() { tm.Font = "" }},
		{key: keyTermSize, group: "terminal", section: "Font", name: "Terminal text size", about: "Terminals' text. " + sizes + "the code size by default, window).",
			control: func() layout.Node { return sizer(keyTermSize, "terminal text", int(cmp.Or(a.CodeFontSize, 13))) }, changed: tm.FontSize > 0, reset: func() { tm.FontSize = 0 }},
		{key: keyTermSpacing, group: "terminal", section: "Font", name: "Line spacing", about: "The height of a terminal's lines over the code's (window).",
			control: func() layout.Node {
				return spacingChoice(tm.Spacing(), st.choiceOpen == keyTermSpacing, st.choiceIndex)
			}, changed: tm.Spacing() != 1, reset: func() { tm.LineSpacing = 0 }},
		{key: keyShell, group: "terminal", section: "Shell", name: "Shell", about: "The program new terminals run (login shell). Empty: " + shellHint + ".",
			control: func() layout.Node { return field(keyShell, st.shell, shellHint) }, changed: tm.Shell != "", reset: func() { tm.Shell = "" }},
		{key: keyScrollback, group: "terminal", section: "Shell", name: "Scrollback", about: "Lines a terminal keeps above the screen (new terminals).",
			control: func() layout.Node { return choice(keyScrollback, tm.ScrollbackLines(), scrollbackOptions) },
			changed: tm.Scrollback != 0 && tm.Scrollback != config.DefaultScrollback, reset: func() { tm.Scrollback = 0 }},
		{key: keyAgentCommand, group: "agents", section: "Sessions", name: "Agent command", about: "What Agents ▸ New Agent Session runs in its terminal.",
			control: func() layout.Node { return field(keyAgentCommand, st.cmd, config.DefaultAgentCommand) }, changed: ag.Command != "", reset: func() { ag.Command = "" }},
		{key: keyWorktree, group: "agents", section: "Sessions", name: "Worktree per session", about: "Give each new agent session its own git worktree and branch, so sessions never edit the same files. Leave off when one agent orchestrates the others in a single checkout.",
			control: func() layout.Node { return toggle(keyWorktree, ag.Worktree) }, changed: ag.Worktree, reset: func() { ag.Worktree = false }},
		{key: keyTermsOnDemand, group: "agents", section: "Sessions", name: "Agent terminals on demand", about: "An agent's terminal leaves the terminal tabs when another tab shows in front of it, and comes back when you click its session in Agents. Its shell keeps running.",
			control: func() layout.Node { return toggle(keyTermsOnDemand, ag.TerminalsOnDemand) }, changed: ag.TerminalsOnDemand, reset: func() { ag.TerminalsOnDemand = false }},
	}...)
	defs = append(defs, rest...)
	for _, ext := range extensions {
		lang := c.LanguageExtensions[ext]
		remove := layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + keyLanguageExtension + ":" + ext}, Label: "Remove"}
		defs = append(defs, settingDef{key: keyLanguageExtension + ":" + ext, group: "languages", section: "File extensions",
			name: "Always use " + syntax.DisplayName(lang) + " for " + ext, about: "Used when a file has no language choice.",
			control: func() layout.Node { return remove }})
	}
	addExt := st.addExt.Layout(setPrefix+keyLanguageAdd, st.field == keyLanguageAdd && s.focused() == PaneEditor)
	addExt.Placeholder, addExt.W = ".ext", layout.Fixed(8)
	defs = append(defs, settingDef{key: keyLanguageAdd, group: "languages", section: "File extensions", name: "Add an extension",
		about:   "Files ending in it open in the language you choose, unless a file has its own choice.",
		control: func() layout.Node { return settingInputAction(addExt, keyLanguageAdd, addPickSuffix, "Language…") }})
	defs = append(defs, s.extensionSettings()...)
	return append(append(defs, s.serverSettings()...), s.formatSettings()...)
}

// settingsLayout is the settings page, with the group list as icons alone
// (compact) or named.
func (s *State) settingsLayout(g, compact bool) layout.Node {
	st := &s.settings
	// kit.Setting rows in kit.Sections: the name and what it does on the
	// left, the control right-aligned in a column of its own (a row too
	// narrow for both stacks them by itself).
	row := func(d settingDef) layout.Node {
		control := d.control()
		w := 0        // one column for all (switches too), so every text ends at one edge
		if d.inline { // a short value (a shortcut), in a group of its own
			w = settingInlineW
		}
		// A changed setting says so (its name in the accent) and can go back
		// to its default; the reset's slot is kept either way, so nothing
		// moves when it shows (and a release never lands on the control).
		var reset layout.Node
		if d.changed {
			reset = kit.ResetAction(setPrefix+d.key+resetSuffix, "Reset to default")
		}
		return kit.Setting{ID: setPrefix + "row:" + d.key, Name: d.name, NameTip: "Changed from the default", Description: d.about, Control: control,
			Modified: d.changed, Reset: reset, ControlW: w, Stacked: d.stacked}.Layout()
	}
	defs := s.settingDefinitions()
	st.defs = defs

	// The rows: the shown group's, or, while searching, every match with
	// its group in its section's title.
	query := strings.ToLower(strings.TrimSpace(st.query.Value))
	title := groupTitle(st.shownGroup())
	if query != "" {
		title = "Search"
	}
	var sections []layout.Node
	var order []string
	bySection := map[string][]layout.Node{}
	tree := query == "" && st.shownGroup() == "keyboard" // the commands are the tree's, not rows
	for _, d := range defs {
		head := d.section
		switch {
		case query == "" && d.group != st.shownGroup():
			continue
		case tree && d.group == "keyboard" && strings.HasPrefix(d.key, keyShortcutPrefix) && d.key != keyShortcutFind:
			continue
		case query != "" && !d.matches(query):
			continue
		case query != "":
			head = groupTitle(d.group) + " ▸ " + d.section
		}
		if _, ok := bySection[head]; !ok {
			order = append(order, head)
		}
		bySection[head] = append(bySection[head], row(d))
	}
	for _, head := range order {
		sections = append(sections, kit.Section{Title: head, Children: bySection[head], Card: true, Gutter: true}.Layout())
	}
	if tree {
		sections = append(sections, kit.Section{Title: shortcutsSectionName, Children: []layout.Node{kit.WithGutter(s.shortcutTree())}, Card: true, Gutter: true}.Layout())
	}
	if len(sections) == 0 {
		sections = append(sections, layout.Label{NodeBase: layout.NodeBase{PadLeft: 1}, Text: "No settings match “" + strings.TrimSpace(st.query.Value) + "”", Style: subtle})
	}
	kids := []layout.Node{layout.Label{NodeBase: layout.NodeBase{PadLeft: 1}, Text: title, Style: layout.TextStyle{Role: layout.TextPageTitle}}} // in line with the rows
	if compact {
		kids = append([]layout.Node{s.settingsSearch()}, kids...)
	}
	kids = append(kids, sections...)
	// The page's inset, as the design system's pages: two steps at the
	// sides and one above (a terminal keeps it).
	pad, top := 2, 1
	// The form's width is capped so descriptions stay close to their
	// names on a wide window.
	form := func(width layout.Size) layout.Node {
		return layout.Col{NodeBase: layout.NodeBase{W: width, Gap: 1}, Children: kids}
	}
	page := layout.Fit{
		Preferred: layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{
			form(layout.Fixed(settingsMaxCols)), layout.NewSpacer(),
		}},
		Fallback: form(layout.Grow(1)),
		// This Fit sits inside the content's two-column inset, so the fixed
		// form is worthwhile only when one extra column remains beside it.
		MinWidth: layout.Fixed(settingsMaxCols + 1),
	}
	// The content's ID is on the padded row, so the scroll's end counts the
	// padding below the last setting.
	body := s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: idSettingsView, W: layout.Grow(1), H: layout.Grow(1)},
		Child:    layout.Row{NodeBase: layout.NodeBase{ID: idSettingsContent, W: layout.Grow(1), PadLeft: pad, PadRight: pad, PadTop: top, PadBottom: top}, Children: []layout.Node{page}},
	}, st.scroll)
	return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{
		s.settingsGroupList(compact), s.settingsDivider(compact, g), body,
	}}
}

// settingsGroupList is the list of groups at the page's left, the shown
// one selected.
func (s *State) settingsGroupList(compact bool) layout.Node {
	st := &s.settings
	shown := st.shownGroup()
	var rows []layout.Node
	if !compact {
		rows = append(rows, s.settingsSearch())
	}
	for _, g := range settingsGroups {
		r := kit.ListRow{ID: setGroupPrefix + g.id, Title: g.title, Icon: g.icon, Selected: g.id == shown && st.query.Value == "", Active: s.focused() == PaneEditor, Plain: true}
		if compact {
			r.Title = " " // keeps the row's line, which sizes its icon
			row := r.Layout().(layout.Row)
			row.Tooltip = g.title
			rows = append(rows, row)
			continue
		}
		rows = append(rows, r.Layout())
	}
	if compact {
		return layout.Col{NodeBase: layout.NodeBase{ID: idSettingsGroups, W: layout.Fixed(settingsCompactWidth), H: layout.Grow(1), PanePadding: true, PadTop: 1, PadBottom: 1}, Children: rows}
	}
	// At its foot, where the settings are kept, once for every group: rows
	// like the groups', quieter.
	file := func(id, label, tip string, icon layout.IconName) layout.Node {
		r := kit.ListRow{ID: id, Title: label, Icon: icon, Plain: true, TitleColor: layout.ColorSecondary}.Layout().(layout.Row)
		r.Tooltip = tip
		return r
	}
	rows = append(rows, layout.NewSpacer(),
		s.settingsSavedLabel(),
		file(idSettingsOpenFile, "Open settings.json", s.tildeConfig(), layout.IconFile),
		file(idSettingsRevealFile, "Reveal in Finder", "Show the settings file in Finder", layout.IconFolder),
	)
	return layout.Col{NodeBase: layout.NodeBase{ID: idSettingsGroups, W: layout.Fixed(s.settingsGroupW()), H: layout.Grow(1), PanePadding: true, PadTop: 1, PadBottom: 1}, Children: rows}
}

// settingsSavedLabel says, over the file's rows, whether changes are
// saved: not while the file has an error (fileErr).
func (s *State) settingsSavedLabel() layout.Node {
	text, style := "Saved as you change them", layout.TextStyle{Role: layout.TextMeta}
	if e := s.settings.fileErr; e != "" {
		text, style.Color = e, layout.ColorWarning
	}
	return layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadBottom: 1}, Text: text, Style: style, Truncate: true}
}

// settingsDivider is the line after the group list: a splitter that
// widens or narrows it, but for the icons alone (compact), which have
// their width.
func (s *State) settingsDivider(compact, g bool) layout.Node {
	if compact {
		return vrule(g)
	}
	return settingsSplit(g)
}

// openSettingsFile opens the settings file in the editor, or shows it in
// Finder (reveal); one not written yet is said so.
func (s *State) openSettingsFile(reveal bool, fx flatte.Effects[State]) {
	p := s.settings.path
	if p == "" {
		s.notice = "Settings are not saved to a file here"
		return
	}
	if _, err := os.Stat(p); err != nil {
		s.notice = "No settings file yet: it is written when a setting changes"
		return
	}
	if reveal {
		s.revealOnDisk(p, fx)
		return
	}
	s.openPath(p, fx)
}

// settingInlineW is the control column of an inline row (a shortcut's
// chord), in points.
const settingInlineW = 120

// settingsMaxCols caps the Settings form's width, in columns.
const settingsMaxCols = 84

// settingsCompactWidth is the group list's width as icons alone, and
// settingsCompactBelow the page's width (list, divider and form) under
// which it takes it.
const (
	settingsCompactWidth = 8
	settingsCompactBelow = 60
)

// settingsSearch is the field that searches every group.
func (s *State) settingsSearch() layout.Node {
	st := &s.settings
	search := st.query.Layout(keySettingsSearch, st.field == keySettingsSearch && s.focused() == PaneEditor)
	search.Placeholder, search.W = "Search settings", layout.Grow(1)
	return layout.Row{NodeBase: layout.NodeBase{PadBottom: 1}, Children: []layout.Node{search}}
}

// scrollbackOptions are the Scrollback choice's values, in order.
var scrollbackOptions = []int{1_000, 10_000, 100_000}

// groupDigits writes n with thousands separators (10,000).
func groupDigits(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// tildeConfig is the settings file's path for people.
func (s *State) tildeConfig() string {
	if s.settings.path == "" {
		return "the settings file"
	}
	return tildePath(s.settings.path)
}

// overSettings reports a target on the Settings page (its window, its
// content, or one of its controls).
func (s *State) overSettings(target string) bool {
	return target == idSettingsView || target == idSettingsContent || strings.HasPrefix(target, setPrefix) ||
		target == idEditorBody || target == idEditorPane
}
