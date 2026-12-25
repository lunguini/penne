package app

import (
	"strings"

	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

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

// settingsPage draws the settings, grouped. A page too narrow for the
// group list's names keeps its room for the settings: the groups shrink to
// their icons, and the search moves onto the page.
func (s *State) settingsPage(g bool) layout.Node {
	return layout.Fit{Preferred: s.settingsLayout(g, false), Fallback: s.settingsLayout(g, true), MinWidth: layout.Fixed(settingsCompactBelow)}
}

// settingsLayout is the settings page, with the group list as icons alone
// (compact) or named.
func (s *State) settingsLayout(g, compact bool) layout.Node {
	st := &s.settings
	// kit.Setting rows in kit.Sections: the name and what it does on the
	// left, the control right-aligned in a column of its own (a row too
	// narrow for both stacks them by itself).
	row := func(d settingDef) layout.Node {
		var control layout.Node
		if d.control != nil {
			control = d.control()
			if s.settingsFocused(st.tabTarget) && !s.settingSelect(d) {
				control = settingsControl(control, st.tabTarget, nil)
			}
		}
		w := 0        // one column for all (switches too), so every text ends at one edge
		if d.inline { // a short value (a shortcut), in a group of its own
			w = settingInlineW
		}
		// A changed setting says so (its name in the accent) and can go back
		// to its default; the reset's slot is kept either way, so nothing
		// moves when it shows (and a release never lands on the control).
		var reset layout.Node
		if d.changed {
			id := setPrefix + d.key + resetSuffix
			reset = kit.Action{ID: id, Tooltip: "Reset to default", Focused: s.settingsFocused(id)}.LayoutReset()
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
	found, rest := s.foundSections(st.shownSections(defs))
	for _, section := range found {
		var rows []layout.Node
		for _, d := range section.defs {
			rows = append(rows, row(d))
		}
		sections = append(sections, kit.Section{Title: section.title, Children: rows, Card: true, Gutter: true}.Layout())
	}
	if st.showShortcutTree() {
		sections = append(sections, kit.Section{Title: shortcutsSectionName, Children: []layout.Node{kit.WithGutter(s.shortcutTree())}, Card: true, Gutter: true}.Layout())
	}
	if rest > 0 {
		sections = append(sections, s.spacerLines(rest))
	}
	if len(sections) == 0 {
		sections = append(sections, stepIn(layout.Label{NodeBase: layout.NodeBase{PadLeft: 1}, Text: "No settings match “" + strings.TrimSpace(st.query.Value) + "”", Style: subtle}))
	}
	kids := []layout.Node{stepIn(layout.Label{NodeBase: layout.NodeBase{PadLeft: 1}, Text: title, Style: layout.TextStyle{Role: layout.TextPageTitle}})} // in line with the cards' text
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

// Only the list that receives navigation keys shows an active selection.
func (s *State) settingsListActive() bool {
	st := &s.settings
	return (st.tabTarget == "" || st.tabTarget == idSettingsGroups || st.tabTarget == idShortcutTree) && s.settingsShown() && s.focused() == PaneEditor && st.field == "" && st.control == "" && st.recording == "" && !st.keymap.IsOpen() && !st.themeChoice.IsOpen() && s.activeOverlay() == overlayNone
}

// settingsGroupList is the list of groups at the page's left, the shown
// one selected.
func (s *State) settingsGroupList(compact bool) layout.Node {
	st := &s.settings
	shown := st.shownGroup()
	active := s.settingsFocused(idSettingsGroups) || shown != "keyboard" && s.settingsListActive() && st.tabTarget != idShortcutTree
	var rows []layout.Node
	if !compact {
		rows = append(rows, s.settingsSearch())
	}
	for _, g := range settingsGroups {
		r := kit.ListRow{ID: setGroupPrefix + g.id, Title: g.title, Icon: g.icon, Selected: g.id == shown && (st.query.Value == "" || s.settingsFocused(idSettingsGroups)), Active: active, Plain: true}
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
		r := kit.ListRow{ID: id, Title: label, Icon: icon, Plain: true, TitleColor: layout.ColorSecondary, Selected: s.settingsFocused(id), Active: s.settingsFocused(id)}.Layout().(layout.Row)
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
	return hairSplit(idSplitSettings, g)
}

// stepIn is n a step in from the left in a window, none in a terminal: from
// a page's edge, where its cards start, toward their text.
func stepIn(n layout.Node) layout.Node {
	return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), NoPadding: true}, Children: []layout.Node{
		layout.Col{NodeBase: layout.NodeBase{W: layout.Steps(1).Cells(0), NoPadding: true}},
		layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), NoPadding: true}, Children: []layout.Node{n}},
	}}
}

// pageHead is a start page's title and what it says under it, in line with
// the text of the sections below.
func pageHead(title, about string) layout.Node {
	return stepIn(stepIn(layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Children: []layout.Node{
		layout.Label{Text: title, Style: layout.TextStyle{Role: layout.TextPageTitle}},
		layout.Label{Text: about, Style: layout.TextStyle{Role: layout.TextMeta}, Wrap: true},
	}}))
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

// A single projection of visible sections serves both layout and focus.
type settingsSection struct {
	title string
	defs  []settingDef
}

func (st *settingsState) showShortcutTree() bool {
	return strings.TrimSpace(st.query.Value) == "" && st.shownGroup() == "keyboard"
}

func (st *settingsState) shownSections(defs []settingDef) []settingsSection {
	query := strings.ToLower(strings.TrimSpace(st.query.Value))
	var sections []settingsSection
	bySection := map[string]int{}
	for _, d := range defs {
		head := d.section
		switch {
		case query == "" && d.group != st.shownGroup():
			continue
		case st.showShortcutTree() && d.group == "keyboard" && strings.HasPrefix(d.key, keyShortcutPrefix) && d.key != keyShortcutFind:
			continue
		case query != "" && !d.matches(query):
			continue
		case query != "":
			head = groupTitle(d.group) + " ▸ " + d.section
		}
		i, ok := bySection[head]
		if !ok {
			i = len(sections)
			bySection[head] = i
			sections = append(sections, settingsSection{title: head})
		}
		sections[i].defs = append(sections[i].defs, d)
	}
	return sections
}
