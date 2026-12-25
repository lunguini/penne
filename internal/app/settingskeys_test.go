package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/config"
)

// Settings opens with the keyboard in its search; Escape clears the search,
// then closes the page and shows what was there before.
func TestSettingsOpensInItsSearch(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	d.Resize(140, 50)
	s := d.State()
	openAll(t, d, "README.md")
	s.openTab("long.txt", true, firstFx(s))
	d.Settle()
	d.Send(cmdKey(','))
	d.Settle()
	typeText(d, "indent")
	d.Settle()
	if got := s.settings.query.Value; got != "indent" || !strings.Contains(frameText(d.Frame()), "Indent guides") {
		t.Fatalf("typed into %q:\n%s", got, frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyTab))
	if stop := s.settings.tabTarget; !strings.HasPrefix(stop, setPrefix) {
		t.Fatalf("Tab after a search goes to %q, not to what it found", stop)
	}
	d.Send(key(flatte.KeyEscape))
	if s.settings.query.Value != "" || s.settings.field != keySettingsSearch || !s.settingsShown() {
		t.Fatalf("Escape: query %q, field %q, shown %v", s.settings.query.Value, s.settings.field, s.settingsShown())
	}
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if s.tabbed(settingsTab) || s.currentPath() != "long.txt" || s.focused() != PaneEditor {
		t.Fatalf("Escape again: tabs %q, shows %q", tabPaths(s), s.currentPath())
	}
	// From a control: the page closes at once, nothing being searched.
	d.Send(cmdKey(','))
	d.Send(key(flatte.KeyTab))
	d.Send(key(flatte.KeyTab))
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if s.tabbed(settingsTab) {
		t.Fatal("Escape from a control leaves Settings open")
	}
	// Down goes on from the search: through the groups, or to what it found.
	d.Send(cmdKey(','))
	d.Send(key(flatte.KeyDown))
	if s.settings.shownGroup() != settingsGroups[1].id {
		t.Fatalf("Down shows %q", s.settings.shownGroup())
	}
}

// Tab reaches every control of every group, each in view and drawn focused.
func TestEverySettingByKeyboard(t *testing.T) {
	t.Parallel()
	for _, group := range settingsGroups {
		t.Run(group.id, func(t *testing.T) {
			t.Parallel()
			d, _ := onSettings(t, group.id)
			d.Resize(120, 30)
			d.Settle()
			s := d.State()
			first, seen := "", map[string]bool{}
			for range 200 {
				d.Send(key(flatte.KeyTab))
				d.Settle()
				d.Frame()
				id := s.settings.tabTarget
				if id == first {
					break
				}
				if first == "" {
					first = id
				}
				if seen[id] {
					t.Fatalf("Tab comes to %q twice", id)
				}
				seen[id] = true
				at := id
				if id == idShortcutTree {
					at = s.settings.shortcuts.CursorID()
				}
				r, view := onScreen(d)[at], onScreen(d)[idSettingsView]
				if _, ok := onScreen(d)[at+":track"]; ok {
					r = onScreen(d)[at+":track"]
				}
				if r.W == 0 || r.X >= view.X && (r.Y < view.Y || r.Y+min(r.H, view.H) > view.Y+view.H) {
					t.Errorf("%q is out of view: %+v in %+v", id, r, view)
				}
				if id == idSettingsGroups || id == idShortcutTree {
					continue // the page's own when nothing on it has the keyboard
				}
				with, st := d.Frame().Content, &s.settings
				target, field, control := st.tabTarget, st.field, st.control
				st.tabTarget, st.field, st.control = "", "", ""
				if d.Frame().Content == with {
					t.Errorf("%q takes the keyboard without a sign", id)
				}
				st.tabTarget, st.field, st.control = target, field, control
			}
			if len(seen) < 5 {
				t.Errorf("only %v", seen)
			}
		})
	}
}

// Ten settings, by a press where a user would press and by keyboard.
func TestTenSettingsByMouseAndKeyboard(t *testing.T) {
	t.Parallel()
	changes := []struct {
		search, key, option string // option "": a switch
		keys                []flatte.Key
		done                func(config.Settings) bool
	}{
		{"insert spaces", keySpacesForTab, "", nil, func(c config.Settings) bool { return c.Editor.SpacesForTab }},
		{"line numbers", keyLineNumbers, "", nil, func(c config.Settings) bool { return c.Editor.HideLineNumbers }},
		{"indent guides", keyIndentGuides, "", nil, func(c config.Settings) bool { return c.Editor.NoIndentGuides }},
		{"trailing", keyTrimSpace, "", nil, func(c config.Settings) bool { return c.Editor.TrimTrailingWhitespace }},
		{"final newline", keyFinalNewline, "", nil, func(c config.Settings) bool { return c.Editor.FinalNewline }},
		{"ignored", keyShowIgnored, "", nil, func(c config.Settings) bool { return c.Files.HideIgnored }},
		{"tab width", keyTabWidth, ":2", []flatte.Key{flatte.KeyEnd}, func(c config.Settings) bool { return c.Editor.TabWidth == 8 }},
		{"bell", keyBell, ":1", []flatte.Key{flatte.KeyRight}, func(c config.Settings) bool { return c.Terminal.Bell == config.BellVisual }},
		{"fold arrows", keyFoldArrows, ":1", []flatte.Key{flatte.KeyRight}, func(c config.Settings) bool { return c.Editor.FoldArrows == config.FoldArrowsHover }},
		{"suggest", keySuggest, ":1", []flatte.Key{flatte.KeyRight}, func(c config.Settings) bool { return c.Editor.Suggest == config.SuggestAsked }},
	}
	begin := func(t *testing.T) (*flatest.Driver[State], string) {
		path := freshSettings(t)
		d, _ := editing(t, "long.txt", settingsAt(path))
		d.Resize(160, 45)
		return d, path
	}
	search := func(d *flatest.Driver[State], text string) {
		d.Send(cmdKey(','))
		d.State().settings.query.SelectAll()
		typeText(d, text)
		d.Settle()
	}
	t.Run("mouse", func(t *testing.T) {
		t.Parallel()
		d, path := begin(t)
		for _, c := range changes {
			search(d, c.search)
			clickID(t, d, setPrefix+c.key+c.option)
			if !c.done(saved(t, path)) {
				t.Errorf("a press on %s did not change it", c.key)
			}
			if c.option == "" { // and back, on its name
				r := onScreen(d)[setPrefix+"row:"+c.key]
				clickXY(d, r.X+3, r.Y)
				if c.done(saved(t, path)) {
					t.Errorf("a press on the name of %s did not change it", c.key)
				}
			}
		}
	})
	t.Run("keyboard", func(t *testing.T) {
		t.Parallel()
		d, path := begin(t)
		s := d.State()
		for _, c := range changes {
			search(d, c.search)
			for range 30 {
				d.Send(key(flatte.KeyTab))
				if s.settings.tabTarget == setPrefix+c.key {
					break
				}
			}
			if s.settings.tabTarget != setPrefix+c.key {
				t.Errorf("Tab never came to %s", c.key)
				continue
			}
			if c.keys == nil {
				d.Send(char(' '))
			}
			for _, k := range c.keys {
				d.Send(key(k))
			}
			d.Settle()
			if !c.done(saved(t, path)) {
				t.Errorf("%s did not change by keyboard", c.key)
			}
			if !slices.ContainsFunc(s.settingsStops(), func(stop settingsStop) bool { return stop.id == s.settings.tabTarget }) {
				t.Errorf("%s changed, the keyboard is at %q", c.key, s.settings.tabTarget)
			}
		}
	})
}
