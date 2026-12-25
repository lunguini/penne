package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
)

// chordLabels are id's chords as they show.
func chordLabels(s *State, id string) []string {
	var out []string
	for _, k := range s.keys(id) {
		out = append(out, keyLabel(k))
	}
	return out
}

func TestKeymapPresetsResolve(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	labels := func(id string) []string {
		var out []string
		for _, k := range s.keys(id) {
			out = append(out, keyLabel(k))
		}
		return out
	}
	for _, tc := range []struct {
		preset string
		id     string
		want   []string
	}{
		{"", mShowChanges, []string{"⌘D", "⌥D", "⌃D"}},
		{"", mNextMatch, []string{"⌥J"}},
		{"", mSave, []string{"⌘S", "⌃S"}},
		{"intellij", mGoToFile, []string{"⇧⌘O", "⌥⇧O", "⌃⇧O"}},
		{"intellij", mToggleFiles, []string{"⌘1", "⌥1"}},
		{"intellij", mPane1, nil},
		{"intellij", mNextChange, []string{"⌃⌥⇧↓", "F7"}},
		{"intellij", mToggleTerm, []string{"⌥F12"}},
		{"intellij", mSave, []string{"⌘S", "⌃S"}},
		{"intellij", mNextMatch, []string{"⌃G"}},
		{"vscode", mShowChanges, []string{"⇧⌘D", "⌥D", "⌃⇧D"}},
		{"vscode", mNextMatch, []string{"⌘D", "⌃D"}},
		{"winlinux", mSave, []string{"⌃S"}},
		{"winlinux", mSaveAll, []string{"⌃⌥S"}},
		{"winlinux", mNextTab, []string{"⌃⇧]", "⌃⇟", "⌃⇥"}},
		{"winlinux", mNextMatch, []string{"⌥J"}},
		{"winlinux", mRedo, []string{"⌃⇧Z", "⌃Y"}},
		{"winlinux", mTerminalFocus, []string{"F4", "⌃`"}},
		{"intellij", mNextTerm, []string{"⌥."}},
		{"nonsense", mSave, []string{"⌘S", "⌃S"}},
	} {
		s.settings.cfg.Keymap.Preset = tc.preset
		s.resolveKeys()
		if got := labels(tc.id); !slices.Equal(got, tc.want) {
			t.Errorf("%s %s: %v, want %v", tc.preset, tc.id, got, tc.want)
		}
	}
	// Every preset keeps every command conflict-free, as the defaults are.
	for _, p := range presets {
		s.settings.cfg.Keymap.Preset = p.id
		s.resolveKeys()
		var bound []command // those with chords so far: a chord is theirs only within their scope
		var all []flatte.KeyEvent
		for _, c := range commands {
			for _, k := range s.keys(c.id) {
				for i, other := range all {
					if chordEq(k, other) && c.sharesScope(bound[i]) {
						t.Errorf("preset %s: %s has %s's chord %s", p.id, c.id, bound[i].id, keyLabel(k))
					}
				}
				bound, all = append(bound, c), append(all, k)
			}
		}
	}
}

func TestShortcutTreeIsInitializedOutsideView(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	if s.settings.treeBuilt {
		t.Fatal("shortcut tree already built")
	}
	s.shortcutTree()
	if s.settings.treeBuilt {
		t.Fatal("View initialized the shortcut tree")
	}
	s.showGroup("keyboard", flatte.Effects[State]{})
	if !s.settings.treeBuilt || len(s.settings.shortcuts.VisibleRows()) == 0 {
		t.Fatal("entering Shortcuts did not initialize its tree")
	}
	cursor, rows := s.settings.shortcuts.CursorID(), len(s.settings.shortcuts.VisibleRows())
	s.shortcutTree()
	if s.settings.shortcuts.CursorID() != cursor || len(s.settings.shortcuts.VisibleRows()) != rows {
		t.Fatal("View changed the shortcut tree")
	}
}

func TestMenuCatalogDrivesTheMenuBarAndShortcutTree(t *testing.T) {
	t.Parallel()
	if n := len(Menus(testState(t, t.TempDir()))); n != len(menuCatalog)-1 { // no Window without windows
		t.Fatalf("a terminal's menu bar has %d menus", n)
	}
	menus := Menus(NewShell(testState(t, t.TempDir())).keyWindow().s)
	if len(menus) != len(menuCatalog) {
		t.Fatalf("menu bar has %d menus, catalog has %d", len(menus), len(menuCatalog))
	}
	for i, menu := range menuCatalog {
		if menus[i].Title != menu.title {
			t.Errorf("menu %d is %q, want %q", i, menus[i].Title, menu.title)
		}
	}

	// Each command is in one menu, the one the launcher and the shortcuts
	// name.
	in := map[string]string{}
	var each func(menu string, items []flatte.MenuItem)
	each = func(menu string, items []flatte.MenuItem) {
		for _, it := range items {
			each(menu, it.Items)
			if it.ID == "" || strings.Contains(it.ID, actSep) {
				continue
			}
			if was := in[it.ID]; was != "" {
				t.Errorf("%s is in %s and %s", it.ID, was, menu)
			}
			in[it.ID] = menu
			if got := menuOf(it.ID); got != menu {
				t.Errorf("%s is said to be in %s, and is in %s", it.ID, got, menu)
			}
		}
	}
	for _, m := range menus {
		each(m.Title, m.Items)
	}
	for _, c := range commands {
		if menuOf(c.id) == otherMenuTitle && c.id != mCommandPalette && c.id != mQuit {
			t.Errorf("%s has no menu", c.id)
		}
	}

	var got []string
	for _, row := range shortcutTreeNodes().VisibleRows() {
		if row.Expandable {
			got = append(got, row.Label)
		}
	}
	var want []string
	for _, menu := range menuCatalog {
		for _, c := range commands {
			if menuOf(c.id) == menu.title {
				want = append(want, menu.title)
				break
			}
		}
	}
	for _, c := range commands {
		if menuOf(c.id) == otherMenuTitle {
			want = append(want, otherMenuTitle)
			break
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("shortcut tree groups %v, want %v", got, want)
	}
}

func TestKeymapBindingsOverrideThePreset(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.settings.cfg.Keymap = config.Keymap{Preset: "intellij", Bindings: map[string][]string{
		mSave:      {"cmd+e", "ctrl+e"},
		mGoToFile:  {}, // unbound, whatever the preset says
		mNextMatch: {"not a chord", "cmd+j"},
	}}
	s.resolveKeys()
	if got := keyLabel(s.keys(mSave)[0]); got != "⌘E" {
		t.Errorf("Save shows %s, want ⌘E", got)
	}
	if len(s.keys(mGoToFile)) != 0 {
		t.Errorf("Go to File has %v, want none", s.keys(mGoToFile))
	}
	if got := keyLabel(s.keys(mNextMatch)[0]); got != "⌘J" || len(s.keys(mNextMatch)) != 1 {
		t.Errorf("Add Next Occurrence has %v, want ⌘J alone", s.keys(mNextMatch))
	}
	if s.settings.keyErr != mNextMatch+": not a chord" {
		t.Errorf("keyErr %q", s.settings.keyErr)
	}
	// The menu bar shows the file's chord, not the preset's.
	s.line = 16
	for _, m := range Menus(s) {
		for _, it := range m.Items {
			if it.ID == mSave && (len(it.Keys) != 1 || keyLabel(it.Keys[0]) != "⌘E") {
				t.Errorf("the menu shows %v for Save, want ⌘E", it.Keys)
			}
		}
	}
}

// Recording a chord replaces the command's chord of that kind (⌘, Ctrl or
// other) and keeps its others; ⌫ unbinds; Escape ends it; while a chord is
// recorded the menu bar has none, so a window lets ⌘ chords through.
func TestRecordingBindsAChord(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.setCurrentFile(fileAt(settingsTab))
	s.focus.Select(int(PaneEditor))
	s.line = 16
	fx := flatte.Effects[State]{}
	press := func(target string) {
		s.settingsClick(flatte.MouseEvent{Target: target, Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
	}
	press(setPrefix + keyShortcutPrefix + mSave)
	if s.settings.recording != keyShortcutPrefix+mSave {
		t.Fatalf("recording %q", s.settings.recording)
	}
	if _, ok := s.menuKey(mSave); ok {
		t.Fatal("the menu has Save's chord while one is recorded")
	}
	Handle(s, modKey('e', flatte.ModSuper), fx)
	if !slices.Equal(s.settings.cfg.Keymap.Bindings[mSave], []string{"ctrl+s", "cmd+e"}) {
		t.Fatalf("Save's chords %v", s.settings.cfg.Keymap.Bindings[mSave])
	}
	// The chord is bound at once; a second key could still make it a
	// sequence's first, and Escape keeps it as it is.
	if s.settings.recording != keyShortcutPrefix+mSave {
		t.Fatalf("recording %q after the first chord", s.settings.recording)
	}
	Handle(s, key(flatte.KeyEscape), fx)
	if s.settings.recording != "" || !slices.Equal(s.settings.cfg.Keymap.Bindings[mSave], []string{"ctrl+s", "cmd+e"}) {
		t.Fatalf("Escape: Save's chords %v (recording %q)", s.settings.cfg.Keymap.Bindings[mSave], s.settings.recording)
	}
	if k, ok := s.menuKey(mSave); !ok || keyLabel(k) != "⌘E" {
		t.Fatalf("the menu shows %v for Save", k)
	}
	// A plain key keeps waiting; Escape ends it without a change.
	press(setPrefix + keyShortcutPrefix + mFind)
	Handle(s, modKey('x', 0), fx)
	if s.settings.recording != keyShortcutPrefix+mFind {
		t.Fatal("a plain key ended the recording")
	}
	Handle(s, key(flatte.KeyEscape), fx)
	if _, own := s.settings.cfg.Keymap.Bindings[mFind]; s.settings.recording != "" || own {
		t.Fatal("Escape bound something")
	}
	// ⌫ unbinds; the row says so; the reset puts the keymap's back.
	press(setPrefix + keyShortcutPrefix + mFind)
	Handle(s, key(flatte.KeyBackspace), fx)
	if len(s.keys(mFind)) != 0 || !slices.Equal(s.settings.cfg.Keymap.Bindings[mFind], []string{}) {
		t.Fatalf("⌫ left Find %v", s.keys(mFind))
	}
	if label := s.recordButton(keyShortcutPrefix+mFind, strings.Join(chordLabels(s, mFind), "  ")).(layout.Button).Label; label != unboundLabel {
		t.Errorf("an unbound command's button says %q", label)
	}
	row := s.shortcutRow(mFind)
	if !row.changed || row.reset == nil {
		t.Fatal("an unbound command is not marked changed with a reset")
	}
	row.reset()
	if len(s.keys(mFind)) != 2 {
		t.Fatalf("reset left Find %v", s.keys(mFind))
	}
}

// A chord another command has is a conflict to settle: remove it there, or
// keep both (the first command in the registry's order then runs).
func TestRecordingAChordOfAnotherCommandConflicts(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "keyboard")
	s := d.State()
	fx := flatte.Effects[State]{}
	press := func(target string) {
		s.settingsClick(flatte.MouseEvent{Target: target, Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
	}
	press(setPrefix + keyShortcutPrefix + mOpen)
	Handle(s, cmdKey('s'), fx)
	d.Settle()
	cf := s.settings.conflict
	if cf == nil || cf.other != mSave || s.lookup(cmdKey('s'), anywhere) != mOpen {
		t.Fatalf("conflict %+v (⌘S is %s's)", cf, s.lookup(cmdKey('s'), anywhere))
	}
	if !strings.Contains(frameText(d.Frame()), "is Save's too") {
		t.Fatalf("no conflict row:\n%s", frameText(d.Frame()))
	}
	press(setPrefix + conflictPrefix + "keep")
	if s.settings.conflict != nil || !s.is(cmdKey('s'), mSave) || !s.is(cmdKey('s'), mOpen) {
		t.Fatal("keeping both lost one")
	}
	// Now remove: ⌘S leaves Open again, as Save's twin ⌃S stays.
	press(setPrefix + keyShortcutPrefix + mOpen)
	Handle(s, cmdKey('s'), fx)
	press(setPrefix + conflictPrefix + "remove")
	if !s.is(cmdKey('s'), mOpen) || s.is(cmdKey('s'), mSave) || !s.is(modKey('s', flatte.ModCtrl), mSave) {
		t.Fatalf("Open %v, Save %v: ⌘S should be Open's alone, Save keeping ⌃S", s.keys(mOpen), s.keys(mSave))
	}
}

// The search finds a chord as typed, as glyphs, or in words, and exactly:
// ⌘D is not ⇧⌘D.
func TestChordQuery(t *testing.T) {
	t.Parallel()
	for q, want := range map[string]string{
		"cmd+d": "⌘D", "⌘d": "⌘D", "⌘D": "⌘D", "command d": "⌘D", "cmd+shift+d": "⇧⌘D", "⇧⌘o": "⇧⌘O",
		"ctrl+`": "⌃`", "control shift tab": "⌃⇧⇥", "alt+j": "⌥J", "f7": "F7", "opt+f12": "⌥F12", "cmd+\\": "⌘\\",
		"save": "", "f": "", "d": "", "cmd": "", "ctrl+alt+shift+q": "⌃⌥⇧Q",
	} {
		if got := chordQuery(q); got != want {
			t.Errorf("chordQuery(%q) = %q, want %q", q, got, want)
		}
	}
	s := testState(t, t.TempDir())
	s.setCurrentFile(fileAt(settingsTab))
	row := s.shortcutRow(mShowChanges)
	if !row.matches("cmd+d") || !row.matches("⌘D") || row.matches("cmd+shift+d") {
		t.Errorf("Show Changes' chords %v match ⌘D only", row.chords)
	}
	if !row.matches("show") || !row.matches("review") {
		t.Error("a word no longer finds the row")
	}
}

// Find by shortcut: the chord pressed becomes the search, listing every
// command that has it.
func TestFindByShortcut(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "keyboard")
	s := d.State()
	s.settingsClick(flatte.MouseEvent{Target: setPrefix + keyShortcutFind, Button: flatte.MouseLeft, Action: flatte.MousePress}, flatte.Effects[State]{})
	if s.settings.recording != keyShortcutFind {
		t.Fatalf("recording %q", s.settings.recording)
	}
	d.Send(cmdKey('d'))
	d.Settle()
	if s.settings.recording != "" || s.settings.query.Value != "⌘D" {
		t.Fatalf("query %q (recording %q)", s.settings.query.Value, s.settings.recording)
	}
	screen := frameText(d.Frame())
	for _, want := range []string{"Show Changes"} {
		if !strings.Contains(screen, want) {
			t.Errorf("no %q in the search:\n%s", want, screen)
		}
	}
	for _, not := range []string{"Add Next Occurrence", "Save All"} {
		if strings.Contains(screen, not) {
			t.Errorf("%s is listed for ⌘D:\n%s", not, screen)
		}
	}
}

// formatChord is parseChord's inverse.
func TestFormatChord(t *testing.T) {
	t.Parallel()
	for _, chord := range []string{"cmd+s", "cmd+shift+d", "ctrl+`", "cmd+,", "alt+f12", "ctrl+shift+tab", "cmd+\\", "f7", "cmd+space", "cmd+plus"} {
		k, err := parseChord(chord)
		if err != nil {
			t.Fatalf("%s: %v", chord, err)
		}
		if got := formatChord(k); got != chord {
			t.Errorf("formatChord(%s) = %q", chord, got)
		}
		if p, err := parseChord(formatChord(k)); err != nil || !chordEq(p, k) {
			t.Errorf("%s round trips to %+v (%v)", chord, p, err)
		}
	}
}

// A recording ends with the Settings page: closed mid-recording, the menu
// bar has its chords back, the next ⌘ chord runs its command instead of
// being bound, and the page shows no recording when it opens again.
func TestClosingSettingsEndsTheRecording(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d, _ := editing(t, "long.txt", settingsAt(path))
	s := d.State()
	d.Send(cmdKey(','))
	d.Resize(160, 60)
	clickText(t, d, "Shortcuts", treeCols, 0, flatte.MouseLeft, 1)
	clickText(t, d, "⌃S   ⌘S", treeCols, 0, flatte.MouseLeft, 1) // Save's chords, each on its cap
	if s.settings.recording != keyShortcutPrefix+mSave {
		t.Fatalf("recording %q", s.settings.recording)
	}
	x, y := textPos(t, d, "Settings ✕", 0, treeCols, 0)
	clickXY(d, x+len("Settings "), y) // its tab's ✕ (⌘W would be recorded)
	if s.settingsShown() || s.tabIndex(settingsTab) >= 0 {
		t.Fatal("Settings still shown")
	}
	if k, ok := s.menuKey(mSave); !ok || keyLabel(k) != "⌘S" {
		t.Fatalf("the menu has %v for Save", k)
	}
	d.Send(cmdKey('e'))
	d.Settle()
	if _, own := s.settings.cfg.Keymap.Bindings[mSave]; own {
		t.Fatalf("⌘E was bound to Save: %v", s.settings.cfg.Keymap.Bindings[mSave])
	}
	d.Send(cmdKey(','))
	if s.settings.recording != "" {
		t.Fatalf("still recording %q", s.settings.recording)
	}
}

// The Shortcuts page sets each of a command's chords on its own keycap;
// a command with none says so, dimmed.
func TestShortcutRowsShowKeycaps(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	chords := s.shortcutChordList(mOpenFolder)
	if len(chords) < 2 {
		t.Fatalf("Open Folder's chords %v: want a window's and a terminal's", chords)
	}
	row, ok := s.shortcutKeys(mOpenFolder).(layout.Row)
	if !ok || len(row.Children) != len(chords) {
		t.Fatalf("keycaps %#v for %v", s.shortcutKeys(mOpenFolder), chords)
	}
	for i, c := range row.Children {
		if l := c.(layout.Label); l.Text != chords[i] || l.Box.Fill != layout.FillPressed {
			t.Errorf("cap %d: %q on %v", i, l.Text, l.Box.Fill)
		}
	}
	var unbound string
	for _, c := range commands {
		if len(s.shortcutChordList(c.id)) == 0 {
			unbound = c.id
			break
		}
	}
	if unbound == "" {
		t.Skip("every command is bound")
	}
	if l, ok := s.shortcutKeys(unbound).(layout.Label); !ok || l.Text != unboundLabel || l.Style.Color != layout.ColorDisabled {
		t.Fatalf("unbound %s: %#v", unbound, s.shortcutKeys(unbound))
	}
}

// A chord conflict's two buttons sit under its sentence, side by side and
// apart, never over the sentence or each other.
func TestShortcutConflictButtonsStack(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.settings.group = "keyboard"
	s.settings.conflict = &shortcutConflict{other: mClearTerm,
		mine: keyBinding{first: cmdKey('k'), then: char('m')}, theirs: keyBinding{first: cmdKey('k')}}
	m := layout.Metrics{Column: 8, Line: 16, Step: 8, DefaultPadding: true, ControlHeight: 28,
		MeasureText: func(text string, _ layout.TextStyle, _ float64) (float64, float64) {
			return 7 * float64(len([]rune(text))), 16
		}}
	rects := layout.LayoutScene(s.settingsLayout(true, false), 900, 1400, m).Rects
	remove, keep := rects[setPrefix+conflictPrefix+"remove"], rects[setPrefix+conflictPrefix+"keep"]
	row := rects[setPrefix+"row:"+conflictPrefix+"row"]
	if remove.W == 0 || keep.X < remove.X+remove.W || remove.Y < row.Y+m.Line {
		t.Fatalf("remove %+v, keep %+v in row %+v", remove, keep, row)
	}
}

// While a sequence waits for its second key, the row shows the first on
// its keycap and what comes next.
func TestRecordingShowsTheFirstKeyOnACap(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.settings.recording = keyShortcutPrefix + mSaveAll
	s.settings.recordWait = recordWait{chordWait: chordWait{on: true, first: cmdKey('e')}, key: keyShortcutPrefix + mSaveAll}
	row, ok := s.recordingNode().(layout.Row)
	if !ok || len(row.Children) != 2 {
		t.Fatalf("recording %#v", s.recordingNode())
	}
	caps := row.Children[0].(layout.Row).Children
	if l := caps[0].(layout.Label); l.Text != "⌘E" || row.Children[1].(layout.Label).Text != "then…" || !strings.Contains(row.Tooltip, "Esc keeps ⌘E") {
		t.Fatalf("cap %q, next %#v, tip %q", l.Text, row.Children[1], row.Tooltip)
	}
	s.settings.recordWait = recordWait{}
	if l, ok := s.recordingNode().(layout.Label); !ok || !strings.HasPrefix(l.Text, "Press keys") {
		t.Fatalf("prompt %#v", s.recordingNode())
	}
}
