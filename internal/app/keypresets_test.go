package app

import (
	"slices"
	"testing"

	"github.com/lunguini/flatte"
)

// bindingLabels are id's bindings as they show, in the keymap's order.
func bindingLabels(s *State, id string) []string {
	var out []string
	for _, b := range s.bindings(id) {
		out = append(out, b.label())
	}
	return out
}

// TestPresetsMatchTheirEditors pins the presets to IntelliJ IDEA's and VS
// Code's own macOS keymaps for the commands Penne has (with the terminal's
// fallbacks after the editors' chords).
func TestPresetsMatchTheirEditors(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	for _, tc := range []struct {
		preset, id string
		want       []string
	}{
		{"intellij", mCommandPalette, []string{"⇧⌘A", "⌃⇧A"}},
		{"intellij", mGoToFile, []string{"⇧⌘O", "⌃⇧O"}},
		{"intellij", mReplace, []string{"⌘R", "⌃R"}},
		{"intellij", mNextMatch, []string{"⌃G"}},
		{"intellij", mFindNext, []string{"⌘G", "F3"}},
		{"intellij", mCopyPath, []string{"⇧⌘C"}},
		{"intellij", mNextChange, []string{"⌃⌥⇧↓", "F7"}},
		{"intellij", mPrevChange, []string{"⌃⌥⇧↑", "⇧F7"}},
		{"intellij", mNextTerm, []string{"⌘]"}},
		{"intellij", mToggleFiles, []string{"⌘1"}},
		{"intellij", mToggleTerm, []string{"⌥F12"}},
		{"intellij", mChangedFiles, []string{"⌘9"}},
		{"intellij", mShowChanges, []string{"⌘D", "⌥D", "⌃D"}},
		{"vscode", mCommandPalette, []string{"⇧⌘P", "F1", "⌃⇧P"}},
		{"vscode", mLanguage, []string{"⌘K M", "F6"}},
		{"vscode", mKeyboardShortcuts, []string{"⌘K ⌘S"}},
		{"vscode", mSplitDown, []string{"⌘K ⌘\\", "⌃⇧\\"}},
		{"vscode", mNewTerm, []string{"⌃⇧`"}},
		{"vscode", mChangedFiles, []string{"⌃⇧G", "⌥C"}},
		{"vscode", mFindPrev, []string{"⇧⌘G", "⇧F3"}},
		{"vscode", mNextChange, []string{"⌥F5", "F7"}},
		{"vscode", mPrevChange, []string{"⌥⇧F5", "⇧F7"}},
		{"vscode", mCopyPath, []string{"⌥⌘C"}},
		{"vscode", mNextMatch, []string{"⌘D", "⌃D"}},
	} {
		s.settings.cfg.Keymap.Preset = tc.preset
		s.resolveKeys()
		if got := bindingLabels(s, tc.id); !slices.Equal(got, tc.want) {
			t.Errorf("%s %s: %v, want %v", tc.preset, tc.id, got, tc.want)
		}
	}
	for _, p := range presets {
		if p.id == "intellij" && p.label != "IntelliJ IDEA (macOS)" || p.id == "vscode" && p.label != "VS Code (macOS)" {
			t.Errorf("preset %s is called %q", p.id, p.label)
		}
	}
}

// No preset gives two commands bindings that overlap, but for the chord a
// terminal keeps for itself while elsewhere it begins a sequence (VS Code's
// ⌘K clears the terminal and begins ⌘K M).
func TestPresetsHaveNoClashes(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	allowed := map[string]string{"vscode": mClearTerm}
	for _, p := range presets {
		s.settings.cfg.Keymap.Preset = p.id
		s.resolveKeys()
		for i, a := range commands {
			for _, b := range commands[i+1:] {
				for _, x := range s.bindings(a.id) {
					for _, y := range s.bindings(b.id) {
						if !x.overlaps(y) {
							continue
						}
						if own := allowed[p.id]; !x.eq(y) && (own == a.id || own == b.id) {
							continue
						}
						t.Errorf("preset %q: %s %s and %s %s overlap", p.id, a.id, x.label(), b.id, y.label())
					}
				}
			}
		}
	}
}

func TestKeyboardShortcutsOpensTheKeymap(t *testing.T) {
	t.Parallel()
	d := launch(t, t.TempDir())
	d.Send(flatte.MenuEvent{ID: mKeyboardShortcuts})
	d.Settle()
	s := d.State()
	if !s.settingsShown() || s.settings.shownGroup() != "keyboard" {
		t.Fatalf("Settings %v, group %q", s.settingsShown(), s.settings.shownGroup())
	}
}
