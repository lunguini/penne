//go:build !windows

package app

import (
	"testing"
)

// The new commands are in the Edit menu, with their chord where the menu
// bar shows one, and off where they have no language server to run on.
func TestIntelliJCommandsInTheEditMenu(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	s.line = 16
	for _, tc := range []struct {
		id, label string
		chord     string
	}{
		{mDuplicate, "Duplicate Line or Selection", "⌘D"},
		{mDeleteLine, "Delete Line", "⌘⌫"},
		{mBlockComment, "Toggle Block Comment", "⌥⌘/"},
		{mGoToImplementation, "Go to Implementation", "⌥⌘B"},
		{mParameterInfo, "Parameter Info", "⌘P"},
		{mQuickDoc, "Quick Documentation", "F1"}, // a terminal's chord: the menu shows none, a tooltip does
		{mRename, "Rename…", "⇧F6"},
		{mGoForward, "Go Forward", "⌘]"},
	} {
		it := menuItem(t, s, tc.id)
		if it.Label != tc.label {
			t.Errorf("%s is labelled %q, want %q", tc.id, it.Label, tc.label)
		}
		if got := s.chord(tc.id); got != tc.chord {
			t.Errorf("%s shows %q, want %q", tc.id, got, tc.chord)
		}
		wantOff := true // what needs a language server, or a history to go forward through
		switch tc.id {
		case mDuplicate, mDeleteLine, mBlockComment:
			wantOff = false
		}
		if it.Disabled != wantOff {
			t.Errorf("%s disabled = %v, want %v", tc.id, it.Disabled, wantOff)
		}
	}
	for _, id := range []string{mReformat, mOptimizeImports} {
		if it := menuItem(t, s, id); !it.Disabled {
			t.Errorf("%s is on without a language server", id)
		}
	}
	for _, id := range []string{mGoToLine, mGoToSymbol, mRecentFiles, mRecentLocations} {
		if it := menuItem(t, s, id); it.Disabled {
			t.Errorf("%s is off with a project open", id)
		}
	}
}

func TestBookmarkAndSurroundCommandsShowTheirKeymaps(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	s.line = 16
	for _, tc := range []struct {
		id, label, chord string
	}{
		{mBookmarkToggle, "Toggle Bookmark  F3", "F3"},
		{mBookmarkMnemonic, "Toggle Mnemonic Bookmark…  ⌥F3", "⌥F3"},
		{mShowBookmarks, "Show Bookmarks…", "⌘F3"},
		{mGoToBookmark0, "Go to Bookmark 0  ⌃0", "⌃0"},
		{mSurround, "Surround With…", "⌥⌘T"},
	} {
		item := menuItem(t, s, tc.id)
		if item.Label != tc.label || s.chord(tc.id) != tc.chord {
			t.Errorf("%s: item %+v, chord %q", tc.id, item, s.chord(tc.id))
		}
	}
	if menuItem(t, s, mSurround).Disabled {
		t.Fatal("local Surround With is disabled without a language server")
	}
}
