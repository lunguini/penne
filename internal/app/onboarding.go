package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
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
	recent []restore.Info // workspaces kept, most recent first
	agents []agent.Kind   // the agents whose program is on PATH
	// open is the choice (its key) shown as a popup, its options too wide
	// for the page; index its highlighted option.
	open  string
	index int
	// scroll is where the page is scrolled.
	scroll glide
	// pick is the recent workspace (its index in recent) a new tab's keys
	// are on.
	pick int
}

// Welcome node IDs.
const (
	onboardPrefix      = "onboard:"
	idOnboardOpen      = onboardPrefix + "open"
	idOnboardWorkspace = onboardPrefix + "workspace" // a new tab's Open Workspace…
	idOnboardSkip      = onboardPrefix + "skip"
	idOnboardStart     = onboardPrefix + "start"
	idOnboardAgents    = onboardPrefix + "agents"
	idOnboardConnect   = onboardPrefix + "connect"
	idOnboardView      = onboardPrefix + "view" // the page's scrolled window
	idOnboardContent   = onboardPrefix + "content"
	onboardRecent      = onboardPrefix + "recent:"
	onboardChoice      = onboardPrefix + "choice:"
	onboardRecentRows  = 5 // the recent projects listed
)

// welcomeRead is what the welcome lists, read off the loop.
type welcomeRead struct {
	firstRun bool // no settings file and no recent project
	recent   []restore.Info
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
				r.recent = keptWorkspaces(stateDir)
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
			if s.noFolder { // no workspace read them: the launcher lists them as the picker does
				s.switcher.list = r.recent
			}
			if s.light || len(s.opening) > 0 {
				return // files opened meanwhile (or being looked at): they choose the window
			}
			if show || s.deps.welcome && r.firstRun && !s.settings.cfg.Welcomed && !s.newTab {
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
	if !s.settings.cfg.Welcomed && !s.newTab { // a window tab's picker is no welcome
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
	if (s.onboard.shown || s.onNewTab()) && isWheel(m.Button) && s.rects[idOnboardView].Contains(m.X, m.Y) {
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
	case m.Target == idOnboardWorkspace:
		s.dismissWelcome(fx)
		s.openWorkspaceDialog(fx)
	case m.Target == idOnboardConnect:
		s.menu(mConnectClaude, fx) // asks; the page stays
	case m.Target == idOnboardAgents:
		s.dismissWelcome(fx)
		s.openSettings(fx)
		s.showGroup("agents", fx)
	case strings.HasPrefix(m.Target, onboardRecent):
		i, ok := listRowOf(m.Target, onboardRecent) // the row, or its detail column
		if !ok || i < 0 || i >= len(o.recent) {
			return true
		}
		s.dismissWelcome(fx)
		s.openWorkspace(o.recent[i], fx) // keeps this workspace's state, or asks
	case strings.HasPrefix(m.Target, onboardChoice):
		key, option, _ := strings.Cut(strings.TrimPrefix(m.Target, onboardChoice), ":") // a kit.Segmented option: key:index
		if option == "" {                                                               // a popup choice's button
			if o.open == key {
				o.open = ""
			} else {
				o.open, o.index = key, max(s.choiceSelected(key), 0)
			}
			return true
		}
		o.open = ""
		if i, err := strconv.Atoi(option); err == nil && s.chooseSetting(key, i) {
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

// onboardingPage is the welcome, width cells wide.
func (s *State) onboardingPage(g bool, width int) layout.Node {
	o := &s.onboard
	var setup []layout.Node
	for _, c := range onboardChoices {
		_, opts := s.settingChoice(c.key)
		seg := segmentedOf(onboardChoice+c.key, s.choiceSelected(c.key), opts)
		seg.Open, seg.Highlighted = o.open == c.key, o.index
		setup = append(setup, kit.Setting{Name: c.name, Description: c.about, Control: seg.Layout(), ControlW: 420}.Layout())
	}
	agents := layout.Button{NodeBase: layout.NodeBase{ID: idOnboardAgents}, Label: "Agent Settings…"}
	if a := &s.agents; slices.Contains(o.agents, agent.Claude) && a.url != "" && a.checked && (!a.installed || a.outdated) {
		agents = layout.Button{NodeBase: layout.NodeBase{ID: idOnboardConnect}, Label: commandOf(mConnectClaude).label}
	}
	setup = append(setup, kit.Setting{Name: "Coding agents", Description: s.agentsFound(), Control: agents, ControlW: 420}.Layout())
	page := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 2, Pad: 2}, Children: []layout.Node{
		layout.Label{Text: "Welcome to Penne", Style: layout.TextStyle{Role: layout.TextPageTitle}},
		layout.Label{Text: "Open a project, and choose how Penne looks and which shortcuts it speaks. Each choice shows at once; change any of it later in Settings.", Style: layout.TextStyle{Role: layout.TextMeta}, Wrap: true},
		s.startSection(),
		s.recentSection(onboardRecentRows),
		kit.Section{Title: "Set up", Card: true, Gutter: true, Children: setup}.Layout(),
		layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
			layout.NewSpacer(),
			layout.Button{NodeBase: layout.NodeBase{ID: idOnboardSkip, Tooltip: "Close the welcome (Esc); View ▸ Show Welcome brings it back"}, Label: "Skip", Plain: true},
			layout.Button{NodeBase: layout.NodeBase{ID: idOnboardStart}, Label: "Get Started", Default: true},
		}},
	}}
	return s.startPage(g, width, page)
}

// startPage is page, a column of a start screen (the welcome, a new tab's
// picker), in the editor area: centred at a column's width, with the pane's
// ground either side when the pane is wider, and scrolled.
func (s *State) startPage(g bool, width int, page layout.Col) layout.Node {
	if !g {
		page.Pad = 1
	}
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
	}, s.onboard.scroll)
}

// startSection is the ways to open a project: Open Folder…, and the
// buttons more of them (the new tab's) add.
func (s *State) startSection(more ...layout.Node) layout.Node {
	open := layout.Button{NodeBase: layout.NodeBase{ID: idOnboardOpen}, Label: s.tip("Open Folder…", mOpenFolder), Default: true}
	row := layout.Row{NodeBase: layout.NodeBase{Gap: 1, PadLeft: 1}, Children: append([]layout.Node{open}, more...)} // level with the captions and the rows
	return kit.Section{Title: "Start", Children: []layout.Node{row}}.Layout()
}

// recentSection lists up to n recent workspaces to open by.
func (s *State) recentSection(n int) layout.Node {
	rows := s.recentRowsUpTo(n)
	if len(rows) == 0 {
		rows = []layout.Node{layout.Label{Text: "None yet: a folder you open shows here next time.", Style: layout.TextStyle{Role: layout.TextMeta}, Wrap: true}}
	}
	return kit.Section{Title: "Recent workspaces", Children: rows}.Layout()
}

// recentRows are up to onboardRecentRows of the recent workspaces as rows
// to open them by, the open one left out.
func (s *State) recentRows() []layout.Node { return s.recentRowsUpTo(onboardRecentRows) }

// recentRowsUpTo is recentRows for n rows; a new tab's picker marks the one
// its keys are on.
func (s *State) recentRowsUpTo(n int) []layout.Node {
	var rows []layout.Node
	for i, info := range s.onboard.recent {
		if !s.noFolder && info.ID == s.workspaceID() {
			continue
		}
		if len(rows) == n {
			break
		}
		rows = append(rows, kit.ListRow{ID: onboardRecent + strconv.Itoa(i), Icon: workspaceIcon(info), Glyph: "▸", Title: info.Title(),
			Detail: s.workspaceDetail(info), DetailKeepEnd: workspaceDetailEnd(info), Tooltip: "Open " + s.workspaceDetail(info),
			Selected: s.onNewTab() && i == s.onboard.pick, Active: s.onNewTab()}.Layout())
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
