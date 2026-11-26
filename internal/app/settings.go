package app

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/syntax"
)

// settingsTab is the Settings page's tab "path": no file can have it.
const settingsTab = "\x00settings"

// Layout IDs on the Settings page: set:<key> for a control,
// set:<key>=<value> for one of a choice's options.
const (
	setPrefix         = "set:"
	idOpenSettings    = "settings.open"
	idSettingsView    = "settings.view"    // the page's scrolled window
	idSettingsContent = "settings.content" // all of the page
)

// Setting keys.
const (
	keyTranslucent       = "appearance.translucent"
	keyDensity           = "appearance.density"
	keyTextSize          = "appearance.textSize"
	keyCodeSize          = "appearance.codeSize"
	keyFont              = "appearance.font"
	keyCodeFont          = "appearance.codeFont"
	smallerSuffix        = ".smaller" // a size's − button: key + suffix
	largerSuffix         = ".larger"
	keySpacesForTab      = "editor.spacesForTab"
	keyStepScroll        = "editor.stepScroll"
	keySoftWrap          = "editor.softWrap"
	keyShell             = "terminal.shell"
	keyScrollback        = "terminal.scrollback"
	keyWorktree          = "agents.worktree"
	keyAgentCommand      = "agents.command"
	keyLanguageExtension = "languageExtension"
)

// settingsState is the settings and the page's own state: its text
// fields, and which one has focus ("": none).
type settingsState struct {
	cfg        config.Settings
	path       string // the settings file, for the page ("" unknown)
	shell, cmd flatui.TextField
	// size and codeSize are the text sizes in points; font and codeFont
	// the families.
	size, codeSize, font, codeFont flatui.TextField
	field                          string
	scroll                         glide // where the page is scrolled
	fonts                          fontList
	fontPick                       fontPicker
}

// scrollSettings scrolls the page by the wheel, within its content.
func (s *State) scrollSettings(m flatte.MouseEvent) {
	s.glideBy(&s.settings.scroll, m, idSettingsView, idSettingsContent)
}

// configPath is where settings live; tests point it elsewhere.
var configPath = config.Path

// loadSettings reads the settings off the loop at startup.
func (s *State) loadSettings(fx flatte.Effects[State]) {
	if p, err := configPath(); err == nil {
		s.settings.path = p
	}
	flatte.Go(fx, "settings.load",
		func(context.Context) (config.Settings, error) {
			p, err := configPath()
			if err != nil {
				return config.Settings{}, err
			}
			return config.Load(p)
		},
		func(s *State, c config.Settings, err error) {
			if err != nil {
				s.notice = "Settings file not read (using defaults): " + err.Error()
			}
			s.applySettings(c)
			s.refreshLanguages(fx)
			if !s.restore.started { // after the settings: restored terminals use the shell set
				s.restore.started = true
				s.startRestore(true, fx)
			}
			if c.Appearance.Font != "" || c.Appearance.CodeFont != "" {
				s.loadFonts(fx) // the window falls back for a missing family
			}
		})
}

// applySettings makes c the settings, the page's fields included.
func (s *State) applySettings(c config.Settings) {
	st := &s.settings
	wrap := st.cfg.Editor.SoftWrap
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
	if c.Editor.SoftWrap != wrap {
		s.wrapChanged()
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
}

// sizeOf is the text size a key sets.
func sizeOf(key string) textSize {
	if key == keyCodeSize {
		return codeSize
	}
	return uiSize
}

// saveSettings writes the settings off the loop.
func (s *State) saveSettings(fx flatte.Effects[State]) {
	c := s.settings.cfg
	c.LanguageExtensions = cloneStringMap(c.LanguageExtensions)
	ticket := writes.ticket()
	flatte.Go(fx, "settings.save",
		func(context.Context) (struct{}, error) {
			p, err := configPath()
			if err != nil {
				return struct{}{}, err
			}
			return struct{}{}, writes.write(p, ticket, func() error { return config.Save(p, c) })
		},
		func(s *State, _ struct{}, err error) {
			if err != nil {
				s.notice = "Settings not saved: " + err.Error()
			}
		})
}

// openSettings shows the Settings page in a tab (⌘,).
func (s *State) openSettings(fx flatte.Effects[State]) {
	s.openTab(settingsTab, true, fx)
	s.loadFonts(fx)
}

// settingsShown reports whether the Settings page is the editor's.
func (s *State) settingsShown() bool { return s.file.path == settingsTab }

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
	key, ok := strings.CutPrefix(m.Target, setPrefix)
	if !ok {
		s.commitField(fx) // a press elsewhere leaves a field
		return false
	}
	key, option, _ := strings.Cut(key, ":") // a kit.Segmented option: key:index
	c := &st.cfg
	switch key {
	case keyTranslucent:
		c.Appearance.Translucent = !c.Appearance.Translucent
	case keySpacesForTab:
		c.Editor.SpacesForTab = !c.Editor.SpacesForTab
	case keyStepScroll:
		c.Editor.StepScroll = !c.Editor.StepScroll
	case keySoftWrap:
		c.Editor.SoftWrap = !c.Editor.SoftWrap
		s.wrapChanged()
	case keyWorktree:
		c.Agents.Worktree = !c.Agents.Worktree
	case keyDensity:
		i, err := strconv.Atoi(option)
		if err != nil || i < 0 || i >= len(densityOptions) {
			return true
		}
		c.Appearance.Density = densityOptions[i].value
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
	case keyScrollback:
		i, err := strconv.Atoi(option)
		if err != nil || i < 0 || i >= len(scrollbackOptions) {
			return true
		}
		c.Terminal.Scrollback = scrollbackOptions[i]
	case keyLanguageExtension:
		c.LanguageExtensions = cloneStringMap(c.LanguageExtensions)
		delete(c.LanguageExtensions, option)
		s.refreshLanguages(fx)
	case keyFont, keyCodeFont:
		if st.fontPicking() {
			s.commitField(fx)
			s.openFontPicker(key, fx)
			return true
		}
		fallthrough
	case keyShell, keyAgentCommand, keyTextSize, keyCodeSize:
		if st.field != key {
			s.commitField(fx)
		}
		st.field = key
		s.focus.Select(int(PaneEditor))
		s.inputEvent(m, fx)
		return true
	default:
		return true
	}
	s.commitField(fx)
	s.saveSettings(fx)
	return true
}

func (st *settingsState) fieldOf(key string) *flatui.TextField {
	switch key {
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
	}
	st.field = ""
	s.saveSettings(fx)
}

// settingsKey handles a key while the page has focus: typing in its
// focused field (Enter or Esc leaves it, keeping the text). It reports
// whether it used the key.
func (s *State) settingsKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	st := &s.settings
	if !s.settingsShown() || st.field == "" {
		return false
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

// settingsPage draws the settings, grouped.
func (s *State) settingsPage(g bool) layout.Node {
	st := &s.settings
	c := st.cfg
	// kit.Setting rows in kit.Sections: the name and what it does on the
	// left, the control at the right.
	row := func(key, name, about string, control layout.Node) layout.Node {
		return kit.Setting{ID: setPrefix + "row:" + key, Name: name, Description: about, Control: control}.Layout()
	}
	toggle := func(key string, on bool) layout.Node {
		return layout.Toggle{NodeBase: layout.NodeBase{ID: setPrefix + key}, Kind: layout.ToggleSwitch, Checked: on}
	}
	field := func(key string, f flatui.TextField, placeholder string) layout.Node {
		in := f.Layout(setPrefix+key, st.field == key && s.focused() == PaneEditor)
		in.Placeholder, in.W = placeholder, layout.Fixed(28)
		return in
	}
	choice := func(key string, cur int, opts []int) layout.Node {
		seg := kit.Segmented{ID: setPrefix + key, Selected: -1}
		for i, o := range opts {
			seg.Options = append(seg.Options, groupDigits(o))
			if o == cur {
				seg.Selected = i
			}
		}
		return seg.Layout()
	}
	pick := func(key, cur string, opts []appearanceOption) layout.Node {
		seg := kit.Segmented{ID: setPrefix + key, Selected: 1} // unknown: regular
		for i, o := range opts {
			seg.Options = append(seg.Options, o.label)
			if o.value == cur {
				seg.Selected = i
			}
		}
		return seg.Layout()
	}
	// sizer is a text size: smaller, the points to type over, larger.
	sizer := func(key, what string) layout.Node {
		in := st.fieldOf(key).Layout(setPrefix+key, st.field == key && s.focused() == PaneEditor)
		in.W = layout.Fixed(6)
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
	section := func(title string, rows ...layout.Node) layout.Node {
		return kit.Section{Title: title, Children: rows}.Layout()
	}
	var extensionRows []layout.Node
	extensions := make([]string, 0, len(c.LanguageExtensions))
	for ext := range c.LanguageExtensions {
		extensions = append(extensions, ext)
	}
	sort.Strings(extensions)
	for _, ext := range extensions {
		lang := c.LanguageExtensions[ext]
		remove := layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + keyLanguageExtension + ":" + ext}, Label: "Remove"}
		extensionRows = append(extensionRows, row(keyLanguageExtension+":"+ext, "Always use "+syntax.DisplayName(lang)+" for "+ext, "Used when a file has no language choice.", remove))
	}
	if len(extensionRows) == 0 {
		extensionRows = append(extensionRows, layout.Label{NodeBase: layout.NodeBase{PadLeft: 1}, Text: "No extension overrides", Style: subtle})
	}
	shellHint := "$SHELL"
	if sh := shell()[0]; sh != "" {
		shellHint = sh
	}
	kids := []layout.Node{
		layout.Col{NodeBase: layout.NodeBase{PadLeft: 1}, Children: []layout.Node{ // in line with the rows
			layout.Label{Text: "Settings", Style: layout.TextStyle{Role: layout.TextPageTitle}},
			layout.Label{Text: "Saved as you change them, in " + s.tildeConfig() + ".", Style: subtle, Truncate: true},
		}},
		section("Appearance",
			row(keyTranslucent, "Translucent sidebars", "The files and agents panes and the header show what is behind the window, blurred (macOS window).", toggle(keyTranslucent, c.Appearance.Translucent)),
			row(keyDensity, "Density", "How much room the panes, rows and controls take (window).", pick(keyDensity, c.Appearance.Density, densityOptions)),
			row(keyTextSize, "Interface text size", "Menus, panes, tabs and settings. "+sizes+formatPoints(defaultTextPoints())+" by default, window).", sizer(keyTextSize, "interface text")),
			row(keyCodeSize, "Code text size", "The editor, diffs and terminals. "+sizes+formatPoints(defaultCodePoints())+" by default, window).", sizer(keyCodeSize, "code text")),
			row(keyFont, "Interface font", "A font family installed on this Mac. Empty: the system font.", fontField(keyFont, st.font)),
			row(keyCodeFont, "Code font", "A fixed-width font family, e.g. JetBrains Mono. Empty: the system's monospaced font.", fontField(keyCodeFont, st.codeFont))),
		section("Editor",
			row(keySpacesForTab, "Insert spaces for Tab", "Tab inserts spaces up to the next tab stop instead of a tab character.", toggle(keySpacesForTab, c.Editor.SpacesForTab)),
			row(keyStepScroll, "Line-by-line scrolling", "A trackpad scrolls whole lines instead of smoothly.", toggle(keyStepScroll, c.Editor.StepScroll)),
			row(keySoftWrap, "Soft wrap", "Long lines wrap at the pane's width instead of scrolling sideways (⌥Z).", toggle(keySoftWrap, c.Editor.SoftWrap))),
		section("Languages", extensionRows...),
		section("Terminal",
			row(keyShell, "Shell", "The program new terminals run (login shell). Empty: "+shellHint+".", field(keyShell, st.shell, shellHint)),
			row(keyScrollback, "Scrollback", "Lines a terminal keeps above the screen (new terminals).", choice(keyScrollback, c.Terminal.ScrollbackLines(), scrollbackOptions))),
		section("Agents",
			row(keyAgentCommand, "Agent command", "What Agents ▸ New Agent Session runs in its terminal.", field(keyAgentCommand, st.cmd, config.DefaultAgentCommand)),
			row(keyWorktree, "Worktree per session", "Give each new agent session its own git worktree and branch, so sessions never edit the same files. Leave off when one agent orchestrates the others in a single checkout.", toggle(keyWorktree, c.Agents.Worktree))),
	}
	pad := 2
	if g {
		pad = 4
	}
	// The form's width is capped so descriptions stay close to their
	// names on a wide window.
	form := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Children: kids}
	page := []layout.Node{form}
	if avail := s.rects[idSettingsView].W - 2*pad; avail > settingsMaxCols {
		form.W = layout.Fixed(settingsMaxCols)
		page = []layout.Node{form, layout.NewSpacer()}
	}
	// The content's ID is on the padded row, so the scroll's end counts the
	// padding below the last setting.
	return s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: idSettingsView, W: layout.Grow(1), H: layout.Grow(1)},
		Child:    layout.Row{NodeBase: layout.NodeBase{ID: idSettingsContent, W: layout.Grow(1), PadLeft: pad, PadRight: pad, PadTop: 1, PadBottom: 1}, Children: page},
	}, st.scroll)
}

// settingsMaxCols caps the Settings form's width, in columns.
const settingsMaxCols = 84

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
