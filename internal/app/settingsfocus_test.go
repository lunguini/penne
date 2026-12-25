package app

import (
	"os"
	"reflect"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

func TestSettingsTabFocusAndActivate(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "agents")
	s := d.State()
	st := &s.settings
	advance := func(id string) {
		t.Helper()
		d.Send(key(flatte.KeyTab))
		if st.tabTarget != id {
			t.Fatalf("Tab focused %q, want %q", st.tabTarget, id)
		}
	}
	advance(keySettingsSearch)
	advance(idSettingsGroups)
	advance(idSettingsOpenFile)
	advance(idSettingsRevealFile)
	advance(setPrefix + keyAgentCommand)
	if st.field != keyAgentCommand {
		t.Fatal("the command field did not take typing")
	}
	typeText(d, "codex")
	advance(setPrefix + keyAgentCommand + resetSuffix)
	advance(setPrefix + keyWorktree)
	if st.cfg.Agents.Command != "codex" || st.field != "" {
		t.Fatalf("Tab didn't commit the command field: %q, field %q", st.cfg.Agents.Command, st.field)
	}
	m := windowMetrics
	scene := layout.LayoutScene(s.settingsPage(true), 140*m.Column, 80*m.Line, m)
	focused := false
	for _, op := range scene.Ops {
		if control, ok := op.(layout.ControlOp); ok && control.ID == st.tabTarget {
			focused = control.Focused
		}
	}
	if !focused {
		t.Fatal("the switch has no native focus ring")
	}
	was := st.cfg.Agents.Worktree
	d.Send(key(flatte.KeyEnter))
	if st.cfg.Agents.Worktree == was {
		t.Fatal("Enter didn't activate the switch")
	}
	reset := setPrefix + keyWorktree + resetSuffix
	advance(reset)
	d.Send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift})
	if st.tabTarget != setPrefix+keyWorktree {
		t.Fatalf("Shift-Tab focused %q", st.tabTarget)
	}
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if s.tabbed(settingsTab) || s.focused() != PaneEditor {
		t.Fatal("Escape didn't close the page")
	}
}

func TestSettingsTabRevealAndCompactChoice(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "appearance")
	s := d.State()
	st := &s.settings
	d.Resize(45, 16)
	d.Send(key(flatte.KeyTab)) // search
	d.Send(key(flatte.KeyTab)) // groups
	d.Send(key(flatte.KeyTab)) // mode
	if st.tabTarget != setPrefix+keyMode || st.control != keyMode {
		t.Fatalf("compact mode focus %q, control %q", st.tabTarget, st.control)
	}
	d.Send(key(flatte.KeyEnter))
	if !st.choice.IsOpen() {
		t.Fatal("Enter didn't open the compact choice")
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	if st.choice.IsOpen() || st.cfg.Appearance.Mode == "" {
		t.Fatal("the popup did not choose a value")
	}
	for range 12 {
		if st.tabTarget == setPrefix+keyTextSize+largerSuffix {
			break
		}
		d.Send(key(flatte.KeyTab))
	}
	if st.tabTarget != setPrefix+keyTextSize+largerSuffix || st.scroll.at <= 0 {
		t.Fatalf("last stepper focus %q, scroll %v", st.tabTarget, st.scroll.at)
	}
	r, view := s.rects[st.tabTarget], s.rects[idSettingsView]
	if r.Y < view.Y || r.Y+r.H > view.Y+view.H {
		t.Fatalf("focused stepper wasn't revealed: %v in %v", r, view)
	}
	d.Send(key(flatte.KeyTab))
	r = s.rects[keySettingsSearch]
	if st.tabTarget != keySettingsSearch || r.Y < view.Y || r.Y+r.H > view.Y+view.H {
		t.Fatalf("wrap didn't reveal search: %q, scroll %v", st.tabTarget, st.scroll.at)
	}
}

// Going through fields without typing leaves the settings file as it was
// written, sizes the page rounds or limits included.
func TestUntouchedFieldsKeepHandWrittenValues(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		`{"appearance":{"fontSize":13.3,"codeFontSize":99},"terminal":{"fontSize":13.3}}`,
		`{"appearance":{"textSize":"large"}}`,
	} {
		path := freshSettings(t)
		writeSettings(t, path, text)
		d, _ := onSettings(t, "appearance", settingsAt(path))
		s := d.State()
		cfg := s.settings.cfg
		check := func(how string) {
			t.Helper()
			d.Settle()
			b, err := os.ReadFile(path)
			if err != nil || string(b) != text {
				t.Fatalf("%s rewrote the file: %s (%v)", how, b, err)
			}
			if !reflect.DeepEqual(s.settings.cfg, cfg) {
				t.Fatalf("%s changed the settings: %+v", how, s.settings.cfg)
			}
		}
		for _, group := range []string{"appearance", "terminal"} {
			s.showGroup(group, flatte.Effects[State]{})
			d.Settle()
			for range 40 {
				d.Send(key(flatte.KeyTab))
			}
			check("tabbing through " + group)
			for _, field := range []string{keyTextSize, keyCodeSize, keyTermSize} {
				if _, ok := onScreen(d)[setPrefix+field]; ok {
					clickID(t, d, setPrefix+field)
					if s.settings.field != field {
						t.Fatalf("a click did not focus %s", field)
					}
					clickID(t, d, keySettingsSearch)
					check("clicking in and out of " + field)
				}
			}
		}
	}
}
