package app

import (
	"context"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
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
	keyTranslucent  = "appearance.translucent"
	keyDensity      = "appearance.density"
	keyTextSize     = "appearance.textSize"
	keyTextSmaller  = "appearance.textSize.smaller"
	keyTextLarger   = "appearance.textSize.larger"
	keySpacesForTab = "editor.spacesForTab"
	keyStepScroll   = "editor.stepScroll"
	keyShell        = "terminal.shell"
	keyScrollback   = "terminal.scrollback"
	keyWorktree     = "agents.worktree"
	keyAgentCommand = "agents.command"
)

// settingsState is the settings and the page's own state: its text
// fields, and which one has focus ("": none).
type settingsState struct {
	cfg        config.Settings
	path       string // the settings file, for the page ("" unknown)
	shell, cmd flatui.TextField
	size       flatui.TextField // the text size, in points
	field      string
	scroll     int // the page's first shown line
}

// scrollSettings scrolls the page by the wheel, within its content.
func (s *State) scrollSettings(m flatte.MouseEvent) {
	lines := m.ScrollLines()
	if !m.HasPrecise {
		lines *= wheelLines
	}
	s.stepWheel += lines
	n := int(s.stepWheel)
	s.stepWheel -= float64(n)
	view, content := s.rects[idSettingsView], s.rects[idSettingsContent]
	s.settings.scroll = layout.ClampScroll(s.settings.scroll+n, view.H, content.H)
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
			if !s.restore.started { // after the settings: restored terminals use the shell set
				s.restore.started = true
				s.startRestore(true, fx)
			}
		})
}

// applySettings makes c the settings, the page's fields included.
func (s *State) applySettings(c config.Settings) {
	st := &s.settings
	st.cfg = c
	st.shell, st.cmd = flatui.TextField{}, flatui.TextField{}
	st.shell.InsertText(c.Terminal.Shell)
	st.cmd.InsertText(c.Agents.Command)
	st.resetSize()
}

// resetSize shows the settings' text size in its field.
func (st *settingsState) resetSize() {
	st.size = flatui.TextField{}
	st.size.InsertText(formatPoints(textPointsShown(st.cfg.Appearance)))
}

// saveSettings writes the settings off the loop.
func (s *State) saveSettings(fx flatte.Effects[State]) {
	c := s.settings.cfg
	flatte.Go(fx, "settings.save",
		func(context.Context) (struct{}, error) {
			p, err := configPath()
			if err != nil {
				return struct{}{}, err
			}
			return struct{}{}, config.Save(p, c)
		},
		func(s *State, _ struct{}, err error) {
			if err != nil {
				s.notice = "Settings not saved: " + err.Error()
			}
		})
}

// openSettings shows the Settings page in a tab (⌘,).
func (s *State) openSettings(fx flatte.Effects[State]) { s.openTab(settingsTab, true, fx) }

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
	case keyWorktree:
		c.Agents.Worktree = !c.Agents.Worktree
	case keyDensity:
		i, err := strconv.Atoi(option)
		if err != nil || i < 0 || i >= len(densityOptions) {
			return true
		}
		c.Appearance.Density = densityOptions[i].value
	case keyTextSmaller, keyTextLarger:
		if st.field == keyTextSize {
			s.commitField(fx)
		}
		step := 1.0
		if key == keyTextSmaller {
			step = -1
		}
		setTextPoints(&c.Appearance, textPointsShown(c.Appearance)+step)
		st.resetSize()
	case keyScrollback:
		i, err := strconv.Atoi(option)
		if err != nil || i < 0 || i >= len(scrollbackOptions) {
			return true
		}
		c.Terminal.Scrollback = scrollbackOptions[i]
	case keyShell, keyAgentCommand, keyTextSize:
		if st.field != key {
			s.commitField(fx)
		}
		st.field = key
		s.focus.Select(int(PaneEditor))
		st.fieldOf(key).HandleMouse(m.Target, m)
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
	case keyTextSize:
		// A number of points (a trailing "pt" is fine); anything else keeps
		// the size it had.
		if pt, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(v, "pt")), 64); err == nil && pt > 0 {
			setTextPoints(&st.cfg.Appearance, pt)
		}
		st.resetSize()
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
	case st.fieldOf(st.field).Edit(k):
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
	// sizer is the text size: smaller, the points to type over, larger.
	sizer := func() layout.Node {
		in := st.size.Layout(setPrefix+keyTextSize, st.field == keyTextSize && s.focused() == PaneEditor)
		in.W = layout.Fixed(6)
		step := func(key, label, tip string) layout.Node {
			return layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + key, Tooltip: tip}, Label: label}
		}
		return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
			step(keyTextSmaller, "−", "Smaller text"), in, step(keyTextLarger, "+", "Larger text"),
		}}
	}
	section := func(title string, rows ...layout.Node) layout.Node {
		return kit.Section{Title: title, Children: rows}.Layout()
	}
	shellHint := "$SHELL"
	if sh := shell()[0]; sh != "" {
		shellHint = sh
	}
	kids := []layout.Node{
		layout.Col{Children: []layout.Node{
			layout.Label{Text: "Settings", Style: layout.TextStyle{Role: layout.TextPageTitle}},
			layout.Label{Text: "Saved as you change them, in " + s.tildeConfig() + ".", Style: subtle, Truncate: true},
		}},
		section("Appearance",
			row(keyTranslucent, "Translucent sidebars", "The files and agents panes and the header show what is behind the window, blurred (macOS window).", toggle(keyTranslucent, c.Appearance.Translucent)),
			row(keyDensity, "Density", "How much room the panes, rows and controls take (window).", pick(keyDensity, c.Appearance.Density, densityOptions)),
			row(keyTextSize, "Text size", "The interface and editor text, in points ("+formatPoints(config.MinFontSize)+"–"+formatPoints(config.MaxFontSize)+"; "+formatPoints(defaultTextPoints())+" by default, window).", sizer())),
		section("Editor",
			row(keySpacesForTab, "Insert spaces for Tab", "Tab inserts spaces up to the next tab stop instead of a tab character.", toggle(keySpacesForTab, c.Editor.SpacesForTab)),
			row(keyStepScroll, "Line-by-line scrolling", "A trackpad scrolls whole lines instead of smoothly.", toggle(keyStepScroll, c.Editor.StepScroll))),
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
	form := layout.Col{NodeBase: layout.NodeBase{ID: idSettingsContent, W: layout.Grow(1), Gap: 1}, Children: kids}
	page := []layout.Node{form}
	if avail := s.rects[idSettingsView].W - 2*pad; avail > settingsMaxCols {
		form.W = layout.Fixed(settingsMaxCols)
		page = []layout.Node{form, layout.NewSpacer()}
	}
	return layout.Scroll{
		NodeBase: layout.NodeBase{ID: idSettingsView, W: layout.Grow(1), H: layout.Grow(1)},
		OffsetY:  st.scroll,
		Child:    layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: pad, PadRight: pad, PadTop: 1, PadBottom: 1}, Children: page},
	}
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
