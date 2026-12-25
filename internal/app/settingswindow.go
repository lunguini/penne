package app

import "strings"

// A search of the settings can match them all, every command's shortcut
// too: some three hundred rows, of which a window shows twenty. Each letter
// typed lays the page out again and each row's texts are measured, so a
// window lays out the sections down to the view's bottom and holds the room
// of the rest. The ones above are always laid out: nothing in view moves as
// others come in, only the scroll bar's length is a guess until its end.

const (
	// The least height of a setting's row in lines, and the usual heights of
	// one without and with a description, for those not laid out.
	settingRowLeast, settingRowPlain, settingRowAbout = 2, 3.7, 4.8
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
				rest += settingRowAbout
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
