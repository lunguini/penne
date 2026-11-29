package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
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
