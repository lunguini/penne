package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/restore"
)

// onboarding is the welcome screen in the editor area: shown on a first
// launch (no settings file and no recent projects) and from View ▸ Show
// Welcome, with the ways to open a project and three quick choices that
// take effect as they are made. Dismissing it (Skip, Get Started, Esc, or
// opening a project from it) sets Welcomed in the settings, so a launch
// shows it no more. The recent projects it reads also fill the "No folder
// open" state.
type onboarding struct {
	shown  bool
	recent []string     // project folders, most recent first
	agents []agent.Kind // the agents whose program is on PATH
	// open is the choice (its key) shown as a popup, its options too wide
	// for the page; index its highlighted option.
	open  string
	index int
	// scroll is where the page is scrolled.
	scroll glide
}

// Welcome node IDs.
const (
	onboardPrefix     = "onboard:"
	idOnboardOpen     = onboardPrefix + "open"
	idOnboardSkip     = onboardPrefix + "skip"
	idOnboardStart    = onboardPrefix + "start"
	idOnboardAgents   = onboardPrefix + "agents"
	idOnboardView     = onboardPrefix + "view" // the page's scrolled window
	idOnboardContent  = onboardPrefix + "content"
	onboardRecent     = onboardPrefix + "recent:"
	onboardChoice     = onboardPrefix + "choice:"
	onboardRecentRows = 5 // the recent projects listed
)

// welcomeRead is what the welcome lists, read off the loop.
type welcomeRead struct {
	firstRun bool // no settings file and no recent project
	recent   []string
	agents   []agent.Kind
}

// readWelcome reads the recent projects and the agents on PATH, and shows
// the welcome when show is set or on a first launch. A launch with no
// folder to reopen (askFolder) that shows no welcome then asks for one —
// after the launch's first events, so a file the system asked Penne to
// open with the launch (openFiles) opens its project instead.
func (s *State) readWelcome(show, askFolder bool, fx flatte.Effects[State]) {
	cfgPath := s.settings.path // resolved once, by loadSettings
	stateDir, _ := s.deps.stateDir()
	find := s.deps.findProgram
	flatte.Go(fx, "welcome.read",
		func(context.Context) (welcomeRead, error) {
			var r welcomeRead
			if cfgPath != "" {
				_, err := os.Stat(cfgPath)
				r.firstRun = errors.Is(err, fs.ErrNotExist)
			}
			if stateDir != "" {
				for _, root := range restore.RecentRoots(stateDir) {
					if st, err := os.Stat(root); err == nil && st.IsDir() {
						r.recent = append(r.recent, root)
					}
				}
			}
			r.firstRun = r.firstRun && len(r.recent) == 0
			for _, a := range agent.Adapters {
				if find != nil && find(a.Program) {
					r.agents = append(r.agents, a.Kind)
				}
			}
			return r, nil
		},
		func(s *State, r welcomeRead, _ error) {
			o := &s.onboard
			o.recent, o.agents = r.recent, r.agents
			if show || s.deps.welcome && r.firstRun && !s.settings.cfg.Welcomed {
				s.showWelcome()
			}
			if askFolder && s.noFolder && !o.shown {
				s.openDialog(true, fx)
			}
		})
}

// showWelcome puts the welcome in the editor area, with focus.
func (s *State) showWelcome() {
	s.onboard.shown, s.onboard.open, s.onboard.scroll = true, "", glide{}
	s.focus.Select(int(PaneEditor))
}

// dismissWelcome takes the welcome away for good: Welcomed is saved.
func (s *State) dismissWelcome(fx flatte.Effects[State]) {
	s.onboard.shown, s.onboard.open = false, ""
	if !s.settings.cfg.Welcomed {
		s.settings.cfg.Welcomed = true
		s.saveSettings(fx)
	}
}

// welcomeShownIn reports whether pane i shows the welcome: the active one.
func (s *State) welcomeShownIn(i int) bool { return s.onboard.shown && i == s.pane }

// onboardKey handles a key while the welcome shows: Esc closes an open
// choice, else skips. It reports whether the key was the welcome's.
func (s *State) onboardKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	if !s.onboard.shown || s.focused() != PaneEditor || k.Key != flatte.KeyEscape || k.Mod != 0 {
		return false
	}
	if s.onboard.open != "" {
		s.onboard.open = ""
		return true
	}
	s.dismissWelcome(fx)
	return true
}

// onboardClick handles a press on the welcome (or on a recent project in
// the "No folder open" state); it reports whether it was one.
func (s *State) onboardClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if s.onboard.shown && (m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown) && s.rects[idOnboardView].Contains(m.X, m.Y) {
		s.glideBy(&s.onboard.scroll, m, idOnboardView, idOnboardContent)
		return true
	}
	if m.Button != flatte.MouseLeft || !strings.HasPrefix(m.Target, onboardPrefix) || m.Action != flatte.MousePress {
		return false
	}
	o := &s.onboard
	switch {
	case m.Target == idOnboardSkip, m.Target == idOnboardStart:
		s.dismissWelcome(fx)
	case m.Target == idOnboardOpen:
		s.dismissWelcome(fx)
		s.openDialog(true, fx)
	case m.Target == idOnboardAgents:
		s.dismissWelcome(fx)
		s.openSettings(fx)
		s.showGroup("agents", fx)
	case strings.HasPrefix(m.Target, onboardRecent):
		i, ok := listRowOf(m.Target, onboardRecent) // the row, or its detail column
		if !ok || i < 0 || i >= len(o.recent) {
			return true
		}
		root := o.recent[i]
		s.dismissWelcome(fx)
		if root != s.root || s.noFolder {
			s.requestSwitch(root, "", fx) // keeps this project's state, or asks
		}
	case strings.HasPrefix(m.Target, onboardChoice):
		key, option, _ := strings.Cut(strings.TrimPrefix(m.Target, onboardChoice), ":") // a kit.Segmented option: key:index
		if option == "" {                                                               // a popup choice's button
			if o.open == key {
				o.open = ""
			} else {
				o.open, o.index = key, max(s.onboardSelected(key), 0)
			}
			return true
		}
		o.open = ""
		if i, err := strconv.Atoi(option); err == nil && s.onboardChoose(key, i) {
			s.saveSettings(fx)
		}
	default:
		o.open = ""
	}
	return true
}

// The welcome's choices, by key: the settings page's own.
var onboardChoices = []struct{ key, name, about string }{
	{keyKeymap, "Keymap", "Shortcuts from the editor your hands know."},
	{keyTheme, "Theme", "The colors of code and interface."},
	{keyMode, "Appearance", "Light, dark, or as the system is."},
}

// onboardOptions are choice key's options.
func onboardOptions(key string) []appearanceOption {
	switch key {
	case keyKeymap:
		return keymapOptions
	case keyTheme:
		return themeOptions
	case keyMode:
		return modeOptions
	}
	return nil
}

// onboardSelected is choice key's option as set (-1: one the welcome
// does not offer).
func (s *State) onboardSelected(key string) int {
	a := s.settings.cfg.Appearance
	cur := map[string]string{keyKeymap: s.settings.cfg.Keymap.Preset, keyTheme: strings.ToLower(strings.TrimSpace(a.Theme)), keyMode: a.Mode}[key]
	return optionIndex(key, cur, onboardOptions(key))
}

// onboardChoose sets choice key to option i, as the settings page would;
// it reports whether a setting changed.
func (s *State) onboardChoose(key string, i int) bool {
	changed := false
	switch key {
	case keyKeymap:
		changed = s.keymapChosen(i)
		s.syncKeymapChoice()
	case keyTheme:
		changed = s.themeChosen(i)
		s.syncThemeChoice()
	case keyMode:
		if v, ok := optionValue(strconv.Itoa(i), modeOptions); ok && v != s.settings.cfg.Appearance.Mode {
			s.settings.cfg.Appearance.Mode, changed = v, true
		}
	}
	return changed
}

// onboardingPage is the welcome, width cells wide.
func (s *State) onboardingPage(g bool, width int) layout.Node {
	o := &s.onboard
	open := []layout.Node{layout.Button{NodeBase: layout.NodeBase{ID: idOnboardOpen}, Label: s.tip("Open Folder…", mOpenFolder), Default: true}}
	start := []layout.Node{layout.Row{NodeBase: layout.NodeBase{Gap: 1, PadLeft: 1}, Children: open}} // level with the captions and the rows
	recent := s.recentRows()
	if len(recent) == 0 {
		recent = []layout.Node{layout.Label{Text: "None yet: a folder you open shows here next time.", Style: layout.TextStyle{Role: layout.TextMeta}, Wrap: true}}
	}
	var setup []layout.Node
	for _, c := range onboardChoices {
		id := onboardChoice + c.key
		seg := kit.Segmented{ID: id, Selected: s.onboardSelected(c.key), Open: o.open == c.key, Highlighted: o.index}
		for _, opt := range onboardOptions(c.key) {
			seg.Options = append(seg.Options, opt.label)
		}
		setup = append(setup, kit.Setting{Name: c.name, Description: c.about, Control: seg.Layout(), ControlW: 420}.Layout())
	}
	setup = append(setup, kit.Setting{Name: "Coding agents", Description: s.agentsFound(),
		Control: layout.Button{NodeBase: layout.NodeBase{ID: idOnboardAgents}, Label: "Agent Settings…"}, ControlW: 420}.Layout())
	page := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 2, Pad: 2}, Children: []layout.Node{
		layout.Label{Text: "Welcome to Penne", Style: layout.TextStyle{Role: layout.TextPageTitle}},
		layout.Label{Text: "Open a project, and choose how Penne looks and which shortcuts it speaks. Each choice shows at once; change any of it later in Settings.", Style: layout.TextStyle{Role: layout.TextMeta}, Wrap: true},
		kit.Section{Title: "Start", Children: start}.Layout(),
		kit.Section{Title: "Recent projects", Children: recent}.Layout(),
		kit.Section{Title: "Set up", Card: true, Gutter: true, Children: setup}.Layout(),
		layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
			layout.NewSpacer(),
			layout.Button{NodeBase: layout.NodeBase{ID: idOnboardSkip, Tooltip: "Close the welcome (Esc); View ▸ Show Welcome brings it back"}, Label: "Skip", Plain: true},
			layout.Button{NodeBase: layout.NodeBase{ID: idOnboardStart}, Label: "Get Started", Default: true},
		}},
	}}
	if !g {
		page.Pad = 1
	}
	// The page reads best at a column's width: centred, with the pane's
	// ground either side when the pane is wider.
	const most = 100 // cells
	var body layout.Node = page
	if width > most {
		side := (width - most) / 2
		body = layout.Row{Children: []layout.Node{
			&layout.Spacer{NodeBase: layout.NodeBase{W: layout.Fixed(side)}},
			layout.Col{NodeBase: layout.NodeBase{W: layout.Fixed(most)}, Children: []layout.Node{page}},
			layout.NewSpacer(),
		}}
	}
	return s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: idOnboardView, W: layout.Grow(1), H: layout.Grow(1)},
		Child:    layout.Col{NodeBase: layout.NodeBase{ID: idOnboardContent, W: layout.Grow(1)}, Children: []layout.Node{body}},
	}, o.scroll)
}

// recentRows are the recent projects as rows to open them by, the open
// workspace left out.
func (s *State) recentRows() []layout.Node {
	var rows []layout.Node
	for i, root := range s.onboard.recent {
		if !s.noFolder && root == s.root {
			continue
		}
		if len(rows) == onboardRecentRows {
			break
		}
		rows = append(rows, kit.ListRow{ID: onboardRecent + strconv.Itoa(i), Icon: layout.IconFolder, Glyph: "▸", Title: baseName(root),
			Detail: tildePath(root), Tooltip: "Open " + tildePath(root)}.Layout())
	}
	return rows
}

// agentsFound says which coding agents are installed and what the Agents
// pane does with them.
func (s *State) agentsFound() string {
	var names []string
	for _, k := range s.onboard.agents {
		names = append(names, agent.AdapterOf(k).Name)
	}
	if len(names) == 0 {
		var all []string
		for _, a := range agent.Adapters {
			all = append(all, a.Name)
		}
		return "None found on PATH (" + strings.Join(all, ", ") + "). Install one and the Agents pane follows its sessions."
	}
	return joinWords(names, "and") + " found: the Agents pane lists their sessions and what each is doing, as you run them in a terminal."
}
