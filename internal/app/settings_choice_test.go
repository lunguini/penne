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
	s.setCurrentFile(&openFile{path: settingsTab})
	fx := flatte.Effects[State]{}
	button := flatte.MouseEvent{Target: setPrefix + keyDensity, Button: flatte.MouseLeft, Action: flatte.MousePress}

	if !s.settingsClick(button, fx) || s.settings.choiceOpen != keyDensity {
		t.Fatal("density popup did not open")
	}
	s.settingsClick(flatte.MouseEvent{Target: setPrefix + keyDensity + ":0", Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
	if s.settings.cfg.Appearance.Density != "compact" || s.settings.choiceOpen != "" {
		t.Fatalf("mouse choice: density %q, open %q", s.settings.cfg.Appearance.Density, s.settings.choiceOpen)
	}

	s.settingsClick(button, fx)
	s.mouse(flatte.MouseEvent{Target: "outside", Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
	if s.settings.choiceOpen != "" {
		t.Fatal("clicking outside did not close the popup")
	}

	s.settingsClick(button, fx)
	if !s.settingsKey(key(flatte.KeyEscape), fx) || s.settings.choiceOpen != "" || s.settings.cfg.Appearance.Density != "compact" {
		t.Fatal("Escape did not dismiss the popup without choosing")
	}

	s.settingsClick(button, fx)
	first := s.settingsKey(key(flatte.KeyDown), fx)
	second := s.settingsKey(key(flatte.KeyDown), fx)
	if !first || !second || s.settings.choiceIndex != 2 {
		t.Fatalf("down moved highlight to %d, want 2", s.settings.choiceIndex)
	}
	if !s.settingsKey(key(flatte.KeyEnter), fx) || s.settings.choiceOpen != "" || s.settings.cfg.Appearance.Density != config.DensityComfortable {
		t.Fatalf("keyboard choice: density %q, open %q", s.settings.cfg.Appearance.Density, s.settings.choiceOpen)
	}
	s.settingsClick(button, fx)
	Handle(s, flatte.ResizeEvent{Width: 42, Height: 24}, fx)
	if s.settings.choiceOpen != "" {
		t.Fatal("resize left the popup open")
	}
}

// Kept serial: it changes a process-wide environment variable.
func TestNarrowSettingsChoiceShowsPopupOptions(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s := testState(t, t.TempDir())
	s.setCurrentFile(&openFile{path: settingsTab})
	s.frameW = 40
	s.settings.choiceOpen, s.settings.choiceIndex = keyDensity, 1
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
		if s.settings.choiceOpen != keyAutoSave {
			t.Fatalf("auto save's button did not open its popup (option %d)", i)
		}
		option := (i + 1) % len(autoSaveOptions)
		clickID(t, d, kit.OptionID(button, option))
		if s.settings.cfg.Editor.AutoSave != want || saved(t, path).Editor.AutoSave != want || s.settings.choiceOpen != "" {
			t.Fatalf("option %d: set %q saved %q open %q", option, s.settings.cfg.Editor.AutoSave, saved(t, path).Editor.AutoSave, s.settings.choiceOpen)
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
		return s.settings.choiceOpen != "" || s.settings.fontPick.key != ""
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
			s.settings.choiceOpen = ""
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
