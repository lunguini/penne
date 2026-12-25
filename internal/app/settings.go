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
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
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

// Setting keys.
const (
	keyTranslucency      = "appearance.translucency"
	keySelectionEdge     = "appearance.selectionEdge"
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
	allServers bool // the page lists the language servers that are not installed too
	cfg        config.Settings
	path       string // the settings file, for the page ("" unknown)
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
	languages        languagesRead // the user's own languages (languagefolders.go)
	shell, cmd       flatui.TextField
	// size and codeSize are the text sizes in points; font and codeFont
	// the families.
	size, codeSize, font, codeFont flatui.TextField
	field                          string
	tabTarget                      string // the keyboard ring's focused control ID
	focusPoints                    map[string]layout.PointRect
	// viewLines is the page's height in lines as last laid out, and
	// revealDue that the focused control was not laid out yet when it was
	// to be scrolled into view (settingswindow.go).
	viewLines float64
	// shortcutsTop and shortcutsRow are where the Shortcuts tree starts on
	// the page and a row's height, in lines, as last laid out (0: not yet).
	shortcutsTop, shortcutsRow float64
	revealDue                  bool
	// control is the setting whose control has the keyboard, the
	// Translucency slider or a choice, from a press on it ("": none);
	// choice is that choice's Select (choiceEvent). glassDrag holds the
	// slider while it is pressed, over glassRect.
	control            string
	choice             flatui.Select
	glassDrag          pointerHold
	glassRect          layout.Rect
	scroll             glide // where the page is scrolled
	fonts              fontList
	fontPick           fontPicker
	group              string           // the group shown ("": the first)
	query, addExt      flatui.TextField // the search, and the extension to add
	termFont, termSize flatui.TextField // the terminal's family and size
	hideAdd            flatui.TextField // a Files pattern to hide
	defs               []settingDef     // the settings as last drawn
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
	if st.tabTarget == keySettingsSearch {
		st.tabTarget = "" // the page has the keyboard
	}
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

// focusSettingsSearch puts the typing in the settings' search (⌘F, and as the
// page opens).
func (s *State) focusSettingsSearch(fx flatte.Effects[State]) {
	st := &s.settings
	if st.field != keySettingsSearch {
		s.commitField(fx)
	}
	st.field, st.tabTarget, st.control = keySettingsSearch, keySettingsSearch, ""
	s.focus.Select(int(PaneEditor))
}

// closeSettings closes the page and shows what it was opened over.
func (s *State) closeSettings(fx flatte.Effects[State]) {
	s.commitField(fx)
	s.settings.tabTarget, s.settings.control = "", ""
	if i := s.tabIndex(s.navigationWatch.at.path); i >= 0 {
		s.showPaneTab(s.pane, i, fx)
	}
	s.closeTab(settingsTab, fx)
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
			s.settings.fileErr, s.settings.languages = peer.fileErr, peer.languages
			s.settings.languages.reading = false // that is the peer's
			return
		}
	}
	type read struct {
		settings  settingsRead
		languages languagesRead
	}
	flatte.Go(fx, "settings.load",
		func(context.Context) (read, error) {
			if pathErr != nil {
				return read{}, pathErr
			}
			r, err := readSettingsFile(p)
			return read{r, readLanguages(p)}, err
		},
		func(s *State, r read, err error) {
			if r.languages.loaded { // before any file is opened
				s.useLanguages(r.languages, fx)
			}
			s.settingsLoaded(r.settings, err, fx)
		})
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
	wrap, mdSource, files := st.cfg.Editor.SoftWrap, st.cfg.Editor.MarkdownSource, st.cfg.Files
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
	if c.Editor.MarkdownSource != mdSource { // set in another window, or in the file
		s.markdownDefaultChanged()
	}
	s.tabsChanged()
	if !sameFiles(files, c.Files) {
		s.rebuildTree()
	}
}

// resetSize shows the settings' text sizes and fonts in their fields.
func (st *settingsState) resetSize() {
	for _, key := range []string{keyTextSize, keyCodeSize, keyFont, keyCodeFont, keyTermFont, keyTermSize} {
		f := st.fieldOf(key)
		*f = flatui.TextField{}
		f.InsertText(st.fieldText(key))
	}
}

// fieldText is what field key shows for its setting before any typing: a
// size as the page rounds and limits it, whatever the file says.
func (st *settingsState) fieldText(key string) string {
	c := &st.cfg
	switch key {
	case keyTextSize, keyCodeSize:
		return formatPoints(sizeOf(key).shown(c.Appearance))
	case keyTermSize:
		return formatPoints(st.termPointsShown())
	case keyFont:
		return c.Appearance.Font
	case keyCodeFont:
		return c.Appearance.CodeFont
	case keyTermFont:
		return c.Terminal.Font
	case keyShell:
		return c.Terminal.Shell
	case keyAgentCommand:
		return c.Agents.Command
	}
	return ""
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
	s.focusSettingsSearch(fx)
	s.loadFonts(fx)
	s.refreshServerList(fx)
}

// settingsShown reports whether the Settings page is the editor's.
func (s *State) settingsShown() bool { return s.currentPath() == settingsTab }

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
	case keyProjectStyle:
		s.tabsChanged()
	case keyMarkdownSource:
		s.markdownDefaultChanged()
	case keyShowIgnored, keyJoinFolders:
		s.rebuildTree()
	case keyFollowOpened:
		s.treeShown = "" // at once, when turned on
	}
	return true
}

// switchField is the setting a switch turns on or off (nil: key is no
// switch).
func switchField(c *config.Settings, key string) *bool {
	switch key {
	case keySelectionEdge:
		return &c.Appearance.HideSelectionEdge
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
	case keyTagRename:
		return &c.Editor.NoTagRename
	case keyProjectStyle:
		return &c.Editor.NoProjectStyle
	case keyIndentGuides:
		return &c.Editor.NoIndentGuides
	case keyNameMarks:
		return &c.Editor.NoNameMarks
	case keySwatches:
		return &c.Editor.NoSwatches
	case keyHoverDocs:
		return &c.Editor.NoHoverDocs
	case keyFormatOnSave:
		return &c.Editor.FormatOnSave
	case keyFixOnSave:
		return &c.Editor.FixOnSave
	case keyTrimSpace:
		return &c.Editor.TrimTrailingWhitespace
	case keyFinalNewline:
		return &c.Editor.FinalNewline
	case keyShowIgnored:
		return &c.Files.HideIgnored
	case keyGitColors:
		return &c.Files.NoGitColors
	case keyFollowOpened:
		return &c.Files.NoFollow
	case keyJoinFolders:
		return &c.Files.NoJoinFolders
	case keyLineBlame:
		return &c.Files.LineBlame
	case keyTermBlink:
		return &c.Terminal.SteadyCursor
	}
	return nil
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
		{key: keyTheme, group: "appearance", section: "Window", name: "Theme", also: "colors window scheme light dark Flatte",
			control: func() layout.Node {
				return st.themeChoice.Layout(setPrefix+keyTheme, st.themeChoice.IsOpen() || s.settingsFocused(setPrefix+keyTheme))
			},
			changed: a.Theme != "", reset: func() { a.Theme = ""; s.syncThemeChoice() }},
		{key: keyTranslucency, group: "appearance", section: "Window", name: "Translucency", about: "Blur behind the side panes and header on macOS.", also: "translucent transparency transparent blur glass sidebars files agents faint strong window",
			control: s.glassSlider, changed: glassStop(*a) != 0, reset: func() { a.Translucency, a.Translucent = "", false }},
		{key: keyDensity, group: "appearance", section: "Window", name: "Density", also: "spacing panes rows controls window compact regular comfortable",
			control: func() layout.Node { return s.choiceOf(keyDensity) }, changed: a.Density != "", reset: func() { a.Density = "" }},
		{key: keySelectionEdge, group: "appearance", section: "Window", name: "Show selection edge", about: "Mark the left edge of selected rows in lists and trees.", also: "highlight sidebar files outline",
			control: func() layout.Node { return toggle(keySelectionEdge, !a.HideSelectionEdge) }, changed: a.HideSelectionEdge, reset: func() { a.HideSelectionEdge = false }},
		{key: keyFont, group: "appearance", section: "Text", name: "Interface font", about: "Leave blank to use the system font.",
			control: func() layout.Node { return fontField(keyFont, st.font) }, changed: a.Font != "", reset: func() { a.Font = "" }},
		{key: keyTextSize, group: "appearance", section: "Text", name: "Interface text size", about: "Menus, panes, tabs and settings. " + sizes + formatPoints(defaultTextPoints()) + " by default, window).",
			control: func() layout.Node { return sizer(keyTextSize, "interface text", 13) }, changed: a.FontSize > 0, reset: func() { a.FontSize = 0 }},
		{key: keyCodeFont, group: "editor", section: "Font", name: "Code font", about: "A fixed-width font family, e.g. JetBrains Mono. Empty: Fira Code, which Penne ships.",
			control: func() layout.Node { return fontField(keyCodeFont, st.codeFont) }, changed: a.CodeFont != "", reset: func() { a.CodeFont = "" }},
		{key: keyCodeSize, group: "editor", section: "Font", name: "Code text size", about: "The editor and diffs. " + sizes + formatPoints(defaultCodePoints()) + " by default, window).",
			control: func() layout.Node { return sizer(keyCodeSize, "code text", 13) }, changed: a.CodeFontSize > 0, reset: func() { a.CodeFontSize = 0 }},
		{key: keySpacesForTab, group: "editor", section: "Editing", name: "Insert spaces for Tab", about: "Tab inserts spaces up to the next tab stop instead of a tab character. The file's own lines and .editorconfig go first.",
			control: func() layout.Node { return toggle(keySpacesForTab, e.SpacesForTab) }, changed: e.SpacesForTab, reset: func() { e.SpacesForTab = false }},
		{key: keySoftWrap, group: "editor", section: "Editing", name: "Soft wrap", about: "Long lines wrap at the pane's width instead of scrolling sideways (" + s.chord(mSoftWrap) + ", or the editor's context menu).",
			control: func() layout.Node { return toggle(keySoftWrap, e.SoftWrap) }, changed: e.SoftWrap, reset: func() { e.SoftWrap = false; s.wrapChanged() }},
		{key: keyMarkdownSource, group: "editor", section: "Editing", name: "Open Markdown as source", about: "Markdown files show as plain source instead of rendered live as they are edited, the tabs already open included; " + s.chord(mMarkdownPreview) + " or the tab's M↓ button switches one tab between the two.", also: "preview rendered live",
			control: func() layout.Node { return toggle(keyMarkdownSource, e.MarkdownSource) }, changed: e.MarkdownSource, reset: func() { e.MarkdownSource = false; s.markdownDefaultChanged() }},
		{key: keyStepScroll, group: "editor", section: "Scrolling", name: "Line-by-line scrolling", about: "A trackpad scrolls whole lines instead of smoothly.",
			control: func() layout.Node { return toggle(keyStepScroll, e.StepScroll) }, changed: e.StepScroll, reset: func() { e.StepScroll = false }},
		{key: keyTermFont, group: "terminal", section: "Font", name: "Terminal font", about: "A fixed-width font family for terminals. Empty: the code font.",
			control: func() layout.Node { return fontField(keyTermFont, st.termFont) }, changed: tm.Font != "", reset: func() { tm.Font = "" }},
		{key: keyTermSize, group: "terminal", section: "Font", name: "Terminal text size", about: "Terminals' text. " + sizes + "the code size by default, window).",
			control: func() layout.Node { return sizer(keyTermSize, "terminal text", int(cmp.Or(a.CodeFontSize, 13))) }, changed: tm.FontSize > 0, reset: func() { tm.FontSize = 0 }},
		{key: keyTermSpacing, group: "terminal", section: "Font", name: "Line spacing", about: "The height of a terminal's lines over the code's (window).",
			control: func() layout.Node { return s.choiceOf(keyTermSpacing) }, changed: tm.Spacing() != 1, reset: func() { tm.LineSpacing = 0 }},
		{key: keyShell, group: "terminal", section: "Shell", name: "Shell", about: "The program new terminals run (login shell). Empty: " + shellHint + ".",
			control: func() layout.Node { return field(keyShell, st.shell, shellHint) }, changed: tm.Shell != "", reset: func() { tm.Shell = "" }},
		{key: keyScrollback, group: "terminal", section: "Shell", name: "Scrollback", about: "Lines a terminal keeps above the screen (new terminals).",
			control: func() layout.Node { return s.choiceOf(keyScrollback) },
			changed: tm.Scrollback != 0 && tm.Scrollback != config.DefaultScrollback, reset: func() { tm.Scrollback = 0 }},
		{key: keyAgentCommand, group: "agents", section: "Sessions", name: "Agent command", about: "What a new Claude Code session runs in its terminal. Other agents use their own program.",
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
	return append(append(append(defs, s.languageFolderSettings()...), s.serverSettings()...), slices.Concat(s.formatterSettings(), s.formatSettings())...)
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
	return s.tildePath(s.settings.path)
}
