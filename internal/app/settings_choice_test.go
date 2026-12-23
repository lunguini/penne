package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
)

func TestSettingsChoicePopupMouseAndKeyboard(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.setCurrentFile(fileAt(settingsTab))
	fx := flatte.Effects[State]{}
	press := func(target string) {
		s.mouse(flatte.MouseEvent{Target: target, Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
		s.mouse(flatte.MouseEvent{Target: target, Button: flatte.MouseLeft, Action: flatte.MouseRelease}, fx)
	}
	button := setPrefix + keyDensity
	open := func() bool { return s.settings.control == keyDensity && s.settings.choice.IsOpen() }

	press(button)
	if !open() {
		t.Fatal("density popup did not open")
	}
	press(button + ":0")
	if s.settings.cfg.Appearance.Density != "compact" || s.settings.choice.IsOpen() {
		t.Fatalf("mouse choice: density %q, open %v", s.settings.cfg.Appearance.Density, s.settings.choice.IsOpen())
	}

	// A press outside closes it and goes no further: the group under it
	// is not shown.
	press(button)
	group := s.settings.shownGroup()
	press(setGroupPrefix + "terminal")
	if s.settings.choice.IsOpen() || s.settings.shownGroup() != group {
		t.Fatalf("a press outside: open %v, group %q (was %q)", s.settings.choice.IsOpen(), s.settings.shownGroup(), group)
	}

	// A different type of selector is still outside the open popup.
	press(button)
	press(setPrefix + keyTheme)
	if s.settings.choice.IsOpen() || s.settings.themeChoice.IsOpen() {
		t.Fatal("press on theme did not solely dismiss the open choice")
	}
	press(setPrefix + keyTheme)
	press(button)
	if s.settings.choice.IsOpen() || s.settings.themeChoice.IsOpen() {
		t.Fatal("press on the choice did not solely dismiss the open theme")
	}

	press(button)
	if !s.settingsKey(key(flatte.KeyEscape), fx) || s.settings.choice.IsOpen() || s.settings.cfg.Appearance.Density != "compact" {
		t.Fatal("Escape did not dismiss the popup without choosing")
	}

	press(button)
	first := s.settingsKey(key(flatte.KeyDown), fx)
	second := s.settingsKey(key(flatte.KeyDown), fx)
	if !first || !second || s.settings.choice.Highlighted() != 2 {
		t.Fatalf("down moved highlight to %d, want 2", s.settings.choice.Highlighted())
	}
	if !s.settingsKey(key(flatte.KeyEnter), fx) || s.settings.choice.IsOpen() || s.settings.cfg.Appearance.Density != config.DensityComfortable {
		t.Fatalf("keyboard choice: density %q, open %v", s.settings.cfg.Appearance.Density, s.settings.choice.IsOpen())
	}
	press(button)
	Handle(s, flatte.ResizeEvent{Width: 42, Height: 24}, fx)
	if s.settings.choice.IsOpen() {
		t.Fatal("resize left the popup open")
	}
	press(button)
	Handle(s, flatte.FocusEvent{Focused: false}, fx)
	if s.settings.choice.IsOpen() {
		t.Fatal("the window going to the back left the popup open")
	}
}

// A choice whose options sit side by side takes ← and → after a press on
// it, as a native segmented control does, with no focus ring for the
// press; a press elsewhere lets it go.
func TestSegmentedChoiceStepsWithArrows(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.setCurrentFile(fileAt(settingsTab))
	fx := flatte.Effects[State]{}
	id := setPrefix + keyCursor
	s.mouse(flatte.MouseEvent{Target: kit.OptionID(id, 0), Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
	if s.settings.control != keyCursor || s.settings.cfg.Editor.Cursor != "" {
		t.Fatalf("a press on Bar: control %q, cursor %q", s.settings.control, s.settings.cfg.Editor.Cursor)
	}
	// Drawn from its Select with all its options, none of them lost.
	frame := layout.Compose(s.choiceOf(keyCursor), 60, 3).Frame
	for _, o := range cursorOptions {
		if !strings.Contains(frame, o.label) {
			t.Fatalf("the taken choice does not show %q:\n%s", o.label, frame)
		}
	}
	for _, want := range []string{config.CursorBlock, config.CursorUnderline, config.CursorUnderline} {
		if !s.settingsKey(key(flatte.KeyRight), fx) || s.settings.cfg.Editor.Cursor != want {
			t.Fatalf("→: cursor %q, want %q", s.settings.cfg.Editor.Cursor, want)
		}
	}
	if !s.settingsKey(key(flatte.KeyHome), fx) || s.settings.cfg.Editor.Cursor != "" {
		t.Fatalf("Home: cursor %q", s.settings.cfg.Editor.Cursor)
	}
	s.settingsKey(key(flatte.KeyRight), fx)
	if !s.settingsKey(key(flatte.KeyLeft), fx) || s.settings.cfg.Editor.Cursor != "" {
		t.Fatalf("←: cursor %q", s.settings.cfg.Editor.Cursor)
	}
	s.mouse(flatte.MouseEvent{Target: setGroupPrefix + "editor", Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
	if s.settings.control != "" {
		t.Fatal("a press elsewhere kept the choice's keyboard")
	}
	if s.settingsKey(key(flatte.KeyRight), fx) && s.settings.cfg.Editor.Cursor != "" {
		t.Fatal("→ stepped a choice that has let go")
	}
}

// A press on the Translucency slider gives it ← and → but draws no focus
// ring: a native control rings for keyboard focus alone.
func TestSliderPressDrawsNoRing(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.setCurrentFile(fileAt(settingsTab))
	fx := flatte.Effects[State]{}
	id := setPrefix + keyTranslucency
	s.mouse(flatte.MouseEvent{Target: id, Button: flatte.MouseLeft, Action: flatte.MousePress, TargetRect: layout.Rect{W: glassSliderCols, H: 1}}, fx)
	s.mouse(flatte.MouseEvent{Target: id, Button: flatte.MouseLeft, Action: flatte.MouseRelease}, fx)
	if s.settings.control != keyTranslucency {
		t.Fatalf("the press did not give the slider the keyboard (%q)", s.settings.control)
	}
	was := glassStop(s.settings.cfg.Appearance)
	if !s.settingsKey(key(flatte.KeyRight), fx) || glassStop(s.settings.cfg.Appearance) != min(was+1, len(glassOptions)-1) {
		t.Fatalf("→ after the press: stop %d (was %d)", glassStop(s.settings.cfg.Appearance), was)
	}
	slider := s.glassSlider().(layout.Row).Children[0].(layout.Slider)
	if slider.Focused {
		t.Fatal("a press drew the slider's focus ring")
	}
}

// Kept serial: it changes a process-wide environment variable.
func TestNarrowSettingsChoiceShowsPopupOptions(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s := testState(t, t.TempDir())
	s.setCurrentFile(fileAt(settingsTab))
	s.frameW = 40
	s.settings.control = keyDensity
	s.settings.choice.SetOptions([]string{"Compact", "Regular", "Comfortable"})
	s.settings.choice.Select(1)
	s.settings.choice.Open()
	s.rects = map[string]layout.Rect{
		idSettingsGroups: {W: settingsCompactWidth},
		idSettingsView:   {W: 26},
	}

	frame := layout.Compose(s.settingsPage(false), 40, 80)
	if _, ok := frame.Rects[setPrefix+keyDensity+":menu"]; !ok {
		t.Fatal("narrow density control did not open its popup")
	}
	for _, option := range []string{"Compact", "Regular", "Comfortable"} {
		if !strings.Contains(frame.Frame, option) {
			t.Errorf("popup is missing %q:\n%s", option, frame.Frame)
		}
	}
}

// Auto save's choice where it is too narrow for its options side by side
// is a popup: its button opens it, an option is chosen and saved, the
// button then shows it, and auto save does what it says.
func TestAutoSavePopupChooses(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d, _ := onSettings(t, "editor", settingsAt(path))
	d.Resize(100, settingsH)
	d.Settle()
	s := d.State()
	button := setPrefix + keyAutoSave
	if _, wide := onScreen(d)[kit.OptionID(button, 0)]; wide {
		t.Fatal("auto save's options fit side by side: the test needs the popup")
	}
	scrollToShow(t, d, button) // the page is taller than the window at this width
	for i, want := range []string{config.AutoSaveDelay, config.AutoSaveFocus, ""} {
		clickID(t, d, button)
		if s.settings.control != keyAutoSave || !s.settings.choice.IsOpen() {
			t.Fatalf("auto save's button did not open its popup (option %d)", i)
		}
		option := (i + 1) % len(autoSaveOptions)
		clickID(t, d, kit.OptionID(button, option))
		if s.settings.cfg.Editor.AutoSave != want || saved(t, path).Editor.AutoSave != want || s.settings.choice.IsOpen() {
			t.Fatalf("option %d: set %q saved %q open %v", option, s.settings.cfg.Editor.AutoSave, saved(t, path).Editor.AutoSave, s.settings.choice.IsOpen())
		}
		label := autoSaveOptions[option].label + " ▾"
		if !strings.Contains(frameText(d.Frame()), label) {
			t.Fatalf("the button does not show %q:\n%s", label, frameText(d.Frame()))
		}
	}
	// The keyboard chooses too.
	clickID(t, d, button)
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.settings.cfg.Editor.AutoSave != config.AutoSaveDelay {
		t.Fatalf("↓ Enter chose %q", s.settings.cfg.Editor.AutoSave)
	}
}

// Every popup button on the page opens something: a choice too narrow
// for its options side by side, a dropdown, a font list.
func TestEveryPopupButtonOpens(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "editor")
	s := d.State()
	opened := func() bool {
		for _, dd := range s.dropdowns() {
			if dd.sel.IsOpen() {
				return true
			}
		}
		return s.settings.choice.IsOpen() || s.settings.fontPick.key != ""
	}
	tried := 0
	for _, group := range []string{"appearance", "editor", "files", "terminal", "agents", "keyboard"} {
		s.showGroup(group, flatte.Effects[State]{})
		d.Resize(70, settingsH)
		d.Settle()
		rects := onScreen(d)
		lines := strings.Split(frameText(d.Frame()), "\n")
		for _, def := range s.settings.defs {
			id := setPrefix + def.key
			r := rects[id]
			if def.group != group || r.W == 0 || r.Y >= len(lines) || !strings.Contains(string([]rune(lines[r.Y])[r.X:min(r.X+r.W, len([]rune(lines[r.Y])))]), "▾") {
				continue
			}
			tried++
			clickID(t, d, id)
			if !opened() {
				t.Errorf("%s: its button opened nothing", def.key)
			}
			s.settings.choice.Close()
			s.closeFontPicker()
			for _, dd := range s.dropdowns() {
				dd.sel.Close()
			}
		}
	}
	if tried < 5 {
		t.Fatalf("only %d popup buttons on the page", tried)
	}
}

func TestUnknownDensityShowsRegular(t *testing.T) {
	if i := optionIndex(keyDensity, "roomy", densityOptions); densityOptions[i].label != "Regular" {
		t.Fatalf("unknown density selects %d", i)
	}
	if i := optionIndex(keyMode, "sepia", modeOptions); i != -1 {
		t.Fatalf("unknown mode selects %d, want none", i)
	}
}

func TestCustomScrollbackPopupKeepsValueUntilChosen(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	writeSettings(t, path, `{"terminal":{"scrollback":5000}}`)
	d, _ := onSettings(t, "terminal", settingsAt(path))
	d.Resize(67, 120)
	d.Settle()
	s := d.State()
	button := setPrefix + keyScrollback
	assertCustom := func() {
		t.Helper()
		if n := s.settings.cfg.Terminal.Scrollback; n != 5000 {
			t.Fatalf("current scrollback %d, want custom 5000", n)
		}
		if n := saved(t, path).Terminal.Scrollback; n != 5000 {
			t.Fatalf("saved scrollback %d, want custom 5000", n)
		}
	}
	clickID(t, d, button)
	if !s.settings.choice.IsOpen() {
		t.Fatal("custom scrollback popup did not open")
	}
	assertCustom()
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	assertCustom()
	clickID(t, d, button)
	clickID(t, d, kit.OptionID(button, 0))
	if n := saved(t, path).Terminal.Scrollback; n != 1000 {
		t.Fatalf("explicit first choice saved %d, want 1000", n)
	}
}

// A settings reload while a menu is open must survive the dismissing gesture.
func TestDismissChoiceAfterReload(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.setCurrentFile(fileAt(settingsTab))
	s.settings.cfg.Terminal.Scrollback = 10000
	fx := flatte.Effects[State]{}
	click := func(target string) {
		for _, a := range []flatte.MouseAction{flatte.MousePress, flatte.MouseRelease} {
			s.mouse(flatte.MouseEvent{Action: a, Button: flatte.MouseLeft, Target: target}, fx)
		}
	}
	click(setPrefix + keyScrollback)
	if !s.settings.choice.IsOpen() {
		t.Fatal("menu did not open")
	}
	s.settings.cfg.Terminal.Scrollback = 5000
	click(idSettingsContent)
	if s.settings.choice.IsOpen() || s.settings.cfg.Terminal.Scrollback != 5000 {
		t.Fatal("dismissal overwrote reloaded value")
	}
}

// A popup left open as the Settings tab closes goes with it: the next
// press is the editor's.
func TestClosingSettingsClosesItsPopups(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "editor")
	s := d.State()
	d.Resize(100, settingsH)
	d.Settle()
	scrollToShow(t, d, setPrefix+keyAutoSave)
	clickID(t, d, setPrefix+keyAutoSave)
	if !s.settings.choice.IsOpen() {
		t.Fatal("the popup did not open")
	}
	s.settings.keymap.Open()
	s.settings.themeChoice.Open()
	d.Send(flatte.MenuEvent{ID: mCloseTab})
	if s.settingsShown() {
		t.Fatal("Settings still shows")
	}
	if s.settings.choice.IsOpen() || s.settings.keymap.IsOpen() || s.settings.themeChoice.IsOpen() {
		t.Fatal("a popup stayed open unseen")
	}
	press := flatte.MouseEvent{Action: flatte.MousePress, Button: flatte.MouseLeft, Target: idEditorBody}
	if s.capturedSelect(press, flatte.Effects[State]{}) {
		t.Fatal("the hidden popup took the editor's press")
	}
}
