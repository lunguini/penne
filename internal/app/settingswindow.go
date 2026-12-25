package app

import (
	"slices"
	"strings"

	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"
)

// A search of the settings can match them all, every command's shortcut
// too: some three hundred rows, of which a window shows twenty. Each letter
// typed lays the page out again and each row's texts are measured, so a
// window lays out the sections down to the view's bottom and holds the room
// of the rest. The ones above are always laid out: nothing in view moves as
// others come in, only the scroll bar's length is a guess until its end.

const (
	// The least height of a setting's row in lines, and the usual heights of
	// one without and with a description of one line, for those not laid out;
	// settingAboutLine is a line of it, about settingAboutText letters.
	settingRowLeast, settingRowPlain, settingRowAbout = 2, 3.7, 4.8
	settingAboutLine, settingAboutText                = 1.1, 110
	// settingsAhead is how far below the view sections are laid out, and
	// settingsUnseen the view's height before the first layout, in lines.
	settingsAhead, settingsUnseen = 12, 100
)

// foundSections is the sections of a search to lay out, and the lines of the
// rest below them (none in a terminal, whose texts cost nothing to measure).
func (s *State) foundSections(all []settingsSection) (shown []settingsSection, rest float64) {
	st := &s.settings
	if s.line <= 0 || strings.TrimSpace(st.query.Value) == "" {
		return all, 0
	}
	view := st.viewLines
	if view <= 0 {
		view = settingsUnseen
	}
	end, n, y := st.scroll.at+view+settingsAhead, 0, 0.0
	for i, sec := range all {
		if y <= end || sec.has(st.tabTarget) || sec.has(setPrefix+st.field) {
			n = i + 1
		}
		y += settingRowLeast * float64(len(sec.defs))
	}
	for _, sec := range all[n:] {
		rest += settingRowPlain // its title
		for _, d := range sec.defs {
			if d.about != "" {
				rest += settingRowAbout + settingAboutLine*float64((len(d.about)-1)/settingAboutText)
			} else {
				rest += settingRowPlain
			}
		}
	}
	return all[:n], rest
}

// has reports whether control id (setPrefix+key, or a part of it) is one of
// the section's.
func (sec settingsSection) has(id string) bool {
	for _, d := range sec.defs {
		if overID(setPrefix+d.key, id) || strings.HasPrefix(id, setPrefix+d.key+".") {
			return true
		}
	}
	return false
}

// measureShortcuts records where the Shortcuts tree starts on the page and
// the height of its rows, all one, from one that was laid out.
func (s *State) measureShortcuts(points map[string]layout.PointRect) {
	st := &s.settings
	tree, ok := points[idShortcutTree]
	if !ok {
		return
	}
	st.shortcutsTop = (tree.Y - points[idSettingsContent].Y) / s.line
	for _, row := range st.shortcuts.VisibleRows() {
		if r, ok := points[row.ID]; ok && r.H > 0 {
			st.shortcutsRow = r.H / s.line
			return
		}
	}
}

// shortcutsInView is the rows of the Shortcuts tree's n to lay out: those in
// view (listLines.window), all of them in a terminal and before the first
// layout.
func (s *State) shortcutsInView(n int) (first, end int) {
	st := &s.settings
	if s.line <= 0 || st.shortcutsRow <= 0 || st.viewLines <= 0 {
		return 0, n
	}
	l := listLines{view: st.viewLines, row: st.shortcutsRow}
	first, end, _ = l.window(n, max(st.scroll.at-st.shortcutsTop, 0))
	return first, end
}

// shortcutSpan is where the Shortcuts tree's row id, or the one whose reset
// is id, stands on the page, in lines, laid out or not.
func (s *State) shortcutSpan(id string) (top, bottom float64, ok bool) {
	st := &s.settings
	if s.line <= 0 || st.shortcutsRow <= 0 || st.viewLines <= 0 || !st.showShortcutTree() {
		return 0, 0, false
	}
	i := slices.IndexFunc(st.shortcuts.VisibleRows(), func(row flatui.TreeRow) bool {
		return row.ID == id || setPrefix+row.ID+resetSuffix == id
	})
	top = st.shortcutsTop + float64(i)*st.shortcutsRow
	return top, top + st.shortcutsRow, i >= 0
}
