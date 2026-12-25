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
// Code's own macOS keymaps for the commands Penne has. Terminal-only
// fallbacks are tested separately.
func TestPresetsMatchTheirEditors(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	for _, tc := range []struct {
		preset, id string
		want       []string
	}{
		{"", mGoToDefinition, []string{"⌘B", "⌃⌥B"}},
		{"", mFindUsages, []string{"⌥⌘F7", "⌥F7", "⌃⌥F7"}},
		{"", mGoBack, []string{"⌘[", "⌥⌘←", "⌃-", "⌃⌥←"}},
		{"", mGoForward, []string{"⌘]", "⌥⌘→", "⌃⌥→", "⌥]"}},
		{"", mNextTerm, []string{"⌥."}},
		{"intellij", mGoBack, []string{"⌘[", "⌥⌘←", "⌃-", "⌃⌥←"}},
		{"", mZoomOut, []string{"⌘-", "⌥-", "⌃⇧-"}},
		{"intellij", mCommandPalette, []string{"⇧⌘A", "⌥⇧A", "⌃⇧A"}},
		{"intellij", mGoToFile, []string{"⇧⌘O", "⌥⇧O", "⌃⇧O", "⇧⇧"}}, // ⇧⇧: Search Everywhere
		{"intellij", mReplace, []string{"⌘R", "⌃R"}},
		{"intellij", mNextMatch, []string{"⌃G"}},
		{"intellij", mGoToDefinition, []string{"⌘B", "⌃⌥B"}},
		{"intellij", mFindUsages, []string{"⌥F7", "⌃⌥F7"}},
		{"intellij", mFindNext, []string{"⌘G"}},
		{"intellij", mBookmarkToggle, []string{"F3"}},
		{"intellij", mBookmarkMnemonic, []string{"⌥F3"}},
		{"intellij", mShowBookmarks, []string{"⌘F3"}},
		{"intellij", mGoToBookmark0, []string{"⌃0"}},
		{"intellij", mGoToBookmark1, []string{"⌃1"}},
		{"intellij", mGoToBookmark2, []string{"⌃2"}},
		{"intellij", mGoToBookmark3, []string{"⌃3"}},
		{"intellij", mGoToBookmark4, []string{"⌃4"}},
		{"intellij", mGoToBookmark5, []string{"⌃5"}},
		{"intellij", mGoToBookmark6, []string{"⌃6"}},
		{"intellij", mGoToBookmark7, []string{"⌃7"}},
		{"intellij", mGoToBookmark8, []string{"⌃8"}},
		{"intellij", mGoToBookmark9, []string{"⌃9"}},
		{"intellij", mSurround, []string{"⌥⌘T"}},
		{"intellij", mCopyPath, []string{"⇧⌘C", "⌥⇧C"}},
		{"intellij", mNextChange, []string{"⌃⌥⇧↓", "F7"}},
		{"intellij", mPrevChange, []string{"⌃⌥⇧↑", "⇧F7"}},
		{"intellij", mNextTerm, []string{"⌥."}},
		{"intellij", mGoForward, []string{"⌘]", "⌥⌘→", "⌃⌥→", "⌥]"}},
		{"intellij", mGoToSymbol, []string{"⌘O", "⌥⌘O", "⌥⇧S"}},
		{"intellij", mOpen, []string{"⌃O"}},
		{"intellij", mOpenFolder, []string{"⌥⇧⌘O", "⌥O"}},
		{"intellij", mGoToLine, []string{"⌘L", "⌥L"}},
		{"intellij", mRecentFiles, []string{"⌘E"}},
		{"intellij", mRecentLocations, []string{"⇧⌘E", "⌥⇧E"}},
		{"intellij", mToggleFiles, []string{"⌘1", "⌥1"}},
		{"intellij", mToggleTerm, []string{"⌥F12"}},
		{"intellij", mChangedFiles, []string{"⌘9", "⌥9"}},
		{"intellij", mShowChanges, []string{"⌥D"}},
		{"intellij", mDuplicate, []string{"⌘D", "⌃D"}},
		{"intellij", mDeleteLine, []string{"⌘⌫", "⌥⇧K"}},
		{"intellij", mMoveLineUp, []string{"⌥⇧↑"}},
		{"intellij", mMoveLineDown, []string{"⌥⇧↓"}},
		{"intellij", mSelectAllOccurrences, []string{"⌃⌘G", "⌥⇧G"}},
		{"intellij", mExtendSelection, []string{"⌥↑"}},
		{"intellij", mShrinkSelection, []string{"⌥↓"}},
		{"intellij", mMoveStatementUp, []string{"⇧⌘↑", "⌃⇧↑"}},
		{"intellij", mMoveStatementDown, []string{"⇧⌘↓", "⌃⇧↓"}},
		{"intellij", mGoToImplementation, []string{"⌥⌘B", "⌥⇧B"}},
		{"intellij", mReformat, []string{"⌥⌘L", "⌥⇧L"}},
		{"intellij", mOptimizeImports, []string{"⌃⌥O"}},
		{"intellij", mParameterInfo, []string{"⌘P", "⌥P"}},
		{"intellij", mQuickDoc, []string{"F1"}},
		{"intellij", mRename, []string{"⇧F6"}},
		{"intellij", mToggleAgents, []string{"⌥⇧⌘B", "⌃⌥A"}},
		{"", mGoToImplementation, []string{"⌘F12", "⌃⌥F12"}},
		{"", mDuplicate, []string{"⌥⇧↓"}},
		{"", mDeleteLine, []string{"⇧⌘K", "⌥⇧K"}},
		{"", mMoveLineUp, []string{"⌥↑"}},
		{"", mMoveLineDown, []string{"⌥↓"}},
		{"", mBlockComment, []string{"⌥⌘/", "⌃⌥_"}},
		{"intellij", mFold, []string{"⌥⌘[", "⌃⌥["}},
		{"intellij", mUnfold, []string{"⌥⌘]", "⌃⌥]"}},
		{"intellij", mFoldAll, []string{"⌥⇧⌘[", "⌥⇧-"}},
		{"intellij", mUnfoldAll, []string{"⌥⇧⌘]", "⌥⇧="}},
		{"intellij", mToggleOutline, []string{"⌘7", "⌥7"}},
		{"intellij", mZoomIn, []string{"⌘=", "⇧⌘=", "⌃="}},
		{"", mNextChange, []string{"⌥⇧⌘]", "F7"}},
		{"", mFold, []string{"⌥⌘[", "⌃⌥["}},
		{"vscode", mFold, []string{"⌥⌘[", "⌃⌥["}},
		{"vscode", mFoldAll, []string{"⌘K, ⌘0", "⌃K, ⌃0", "⌃K, 0"}},
		{"vscode", mUnfoldAll, []string{"⌘K, ⌘J", "⌃K, ⌃J"}},
		{"vscode", mCommandPalette, []string{"⇧⌘P", "F1", "⌥⇧P", "⌃⇧P"}},
		{"vscode", mLanguage, []string{"⌘K, M", "F6"}},
		{"vscode", mRename, []string{"F2"}},
		{"vscode", mRefactorThis, []string{"⌃⇧R", "⌃T"}},
		{"vscode", mFileSymbols, []string{"⇧⌘O", "⌃⇧O", "⌃F12"}},
		{"vscode", mOpenFolder, []string{"⌘K, ⌘O", "⌃K, ⌃O", "⌥⇧O"}},
		{"intellij", mLanguage, []string{"⇧⌘L"}},
		{"vscode", mKeyboardShortcuts, []string{"⌘K, ⌘S", "⌃K, ⌃S"}},
		{"vscode", mSplitDown, []string{"⌘K, ⌘\\", "⌥\\", "⌃⇧\\"}},
		{"vscode", mNewTerm, []string{"⌃⇧`", "⌥T"}},
		{"vscode", mChangedFiles, []string{"⌃⇧G", "⌥C"}},
		{"vscode", mFindPrev, []string{"⇧⌘G", "⇧F3"}},
		{"vscode", mNextChange, []string{"⌥F5"}},
		{"vscode", mPrevChange, []string{"⌥⇧F5"}},
		{"vscode", mNextUse, []string{"F7"}},
		{"intellij", mNextUse, []string{"⌃⌥↓"}},
		{"vscode", mCopyPath, []string{"⌥⌘C", "⌥⇧C"}},
		{"vscode", mNextMatch, []string{"⌘D", "⌃D"}},
		{"vscode", mQuickDoc, []string{"⌘K, ⌘I", "⌃K, ⌃I", "⌃K, I"}},
		{"vscode", mGoToDefinition, []string{"F12", "⌃⌥B"}},
		{"vscode", mFindUsages, []string{"⇧F12", "⌃⌥F7"}},
		{"winlinux", mGoToDefinition, []string{"F12"}}, // not ⌃⌥B: Agents once ⌘ becomes ⌃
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

// A terminal has chords it can send for going places, and shows those.
func TestWaysAroundInATerminal(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	for _, tc := range []struct{ preset, line, recent, back, forward, reopen string }{
		{"", "⌃G", "⌃E", "⌃⌥←", "⌃⌥→", "⌥⇧W"},
		{"vscode", "⌃G", "⌃E", "⌃⌥←", "⌃⌥→", "⌥⇧W"},
		{"intellij", "⌥L", "⌃E", "⌃⌥←", "⌃⌥→", "⌥⇧W"}, // ⌃G adds the next occurrence
		{"winlinux", "⌃L", "⌃E", "⌃⌥←", "⌃⌥→", "⌥⇧W"},
	} {
		s.settings.cfg.Keymap.Preset = tc.preset
		s.resolveKeys()
		for id, want := range map[string]string{mGoToLine: tc.line, mRecentFiles: tc.recent, mGoBack: tc.back, mGoForward: tc.forward, mReopenTab: tc.reopen} {
			if got := s.chord(id); got != want {
				t.Errorf("%s: %s is at %s, not %s", tc.preset, id, got, want)
			}
		}
	}
}

// No preset gives two commands bindings that overlap, but for the chord a
// terminal keeps for itself while elsewhere it begins a sequence (VS Code's
// ⌘K clears the terminal and begins ⌘K, M).
func TestPresetsHaveNoClashes(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	allowed := map[string]string{"vscode": mClearTerm}
	for _, p := range presets {
		s.settings.cfg.Keymap.Preset = p.id
		s.resolveKeys()
		for i, a := range commands {
			for _, b := range commands[i+1:] {
				if !a.sharesScope(b) {
					continue // each acts only with its own pane focused, as the tree's and the editor's ⇧F6
				}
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
		for _, a := range commands {
			for _, fallback := range s.settings.terminalKeys[a.id] {
				b := keyBinding{first: fallback}
				for _, other := range commands {
					if other.id == a.id || !a.sharesScope(other) {
						continue
					}
					for _, binding := range s.bindings(other.id) {
						if b.overlaps(binding) {
							t.Errorf("preset %q: terminal fallback %s for %s overlaps %s %s", p.id, b.label(), a.id, other.id, binding.label())
						}
					}
					for _, terminal := range s.settings.terminalKeys[other.id] {
						if b.overlaps(keyBinding{first: terminal}) {
							t.Errorf("preset %q: terminal fallbacks for %s and %s overlap at %s", p.id, a.id, other.id, b.label())
						}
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

// A terminal cannot send ⌘: every bound command has a chord a plain
// terminal can send (no ⌘, Ctrl+Shift+character, Ctrl+` or Ctrl+Tab). Paste
// belongs to the terminal, and Clear uses the shell's ⌃L. A terminal's own
// commands (inTerminal) are ⌘ chords: there every other key is the
// program's, and the palette and the Terminal menu reach them.
func TestEveryBindingHasATerminalFallback(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	exempt := map[string]bool{mPaste: true, mClearTerm: true, mNewTab: true, mNextWorkTab: true, mPrevWorkTab: true, mCloseWorkTab: true} // a new window tab is a window host's: the TUI has no windows, ⌥T is its new terminal
	for _, p := range presets {
		s.settings.cfg.Keymap.Preset = p.id
		s.resolveKeys()
		for _, c := range commands {
			bs := s.bindings(c.id)
			fallback := s.settings.terminalKeys[c.id]
			hasSendable := slices.ContainsFunc(bs, func(b keyBinding) bool { return b.sendable() })
			hasTerminalFallback := slices.ContainsFunc(fallback, func(k flatte.KeyEvent) bool {
				return keyBinding{first: k}.sendable()
			})
			if len(bs) == 0 || exempt[c.id] || c.scope == inTerminal || hasSendable || hasTerminalFallback {
				continue
			}
			t.Errorf("preset %q: %s has only %v (terminal fallback %v)", p.id, c.id, bindingLabels(s, c.id), fallback)
		}
	}
	s.settings.cfg.Keymap.Preset = ""
	s.resolveKeys()
	if got := s.chord(mToggleFiles); got != "⌃⌥E" {
		t.Errorf("the files' hint in a terminal is %q", got)
	}
}

func TestIntelliJTerminalOnlyFallbacks(t *testing.T) {
	t.Parallel()
	d := launch(t, t.TempDir())
	s := d.State()
	s.line = 0
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	for _, tc := range []struct {
		id, chord, label string
		where            scope
	}{
		{mFindNext, "ctrl+alt+g", "⌃⌥G", anywhere},
		{mShowBookmarks, "ctrl+alt+q", "⌃⌥Q", anywhere},
		{mSurround, "ctrl+alt+t", "⌃⌥T", inEditor},
	} {
		if got := s.chord(tc.id); got != tc.label {
			t.Errorf("%s terminal fallback %q, want %q", tc.id, got, tc.label)
		}
		fallback, err := parseChord(tc.chord)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.lookup(fallback, tc.where); got != tc.id {
			t.Errorf("%s terminal fallback runs %q", tc.id, got)
		}
		s.line = 16
		if s.is(fallback, tc.id) {
			t.Errorf("%s terminal-only fallback is active in the IntelliJ editor", tc.id)
		}
		s.line = 0
	}
}

// A terminal's fallback runs the command: ⌃⌥E shows and hides the files.
func TestTerminalFallbackRunsTheCommand(t *testing.T) {
	t.Parallel()
	d := launch(t, t.TempDir())
	s := d.State()
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'e', Mod: flatte.ModCtrl | flatte.ModAlt})
	if s.toolOn(toolFiles) {
		t.Fatal("⌃⌥E did not hide the files")
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'a', Mod: flatte.ModCtrl | flatte.ModAlt})
	if s.focused() != PaneSessions && s.notice == "" { // too narrow for them says so
		t.Fatal("⌃⌥A did not go to the agents")
	}
}

// A tooltip names its command's chord when it has one, and nothing then.
func TestTooltipsShowTheBoundChord(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.line = 16 // a window shows tooltips
	if got := s.tip("New Terminal Here", mNewTerm); got != "New Terminal Here  ⌥T" {
		t.Errorf("tip %q", got)
	}
	if got := s.tip("Branches", mBranches); got != "Branches" {
		t.Errorf("an unbound command's tip %q", got)
	}
	if got := s.splitTip(); got != "Split right  ⌘\\  (down: ⇧⌘\\)" {
		t.Errorf("split tip %q", got)
	}
	s.settings.cfg.Keymap.Bindings = map[string][]string{mSplitDown: {}, mLanguage: {"cmd+k m"}}
	s.resolveKeys()
	if got := s.splitTip(); got != "Split right  ⌘\\" {
		t.Errorf("split tip, down unbound: %q", got)
	}
	if got := s.tip("Choose language", mLanguage); got != "Choose language  ⌘K, M" {
		t.Errorf("a sequence's tip %q", got)
	}
}

// The user zooms the code text with ⌘= (⌘+) and ⌘- in every keymap: a
// preset may add chords but never takes these (IntelliJ's ⌘- and ⌘= fold
// there; Penne keeps them for the zoom).
func TestEveryKeymapZoomsWithCmdPlusAndMinus(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	for _, p := range presets {
		s.settings.cfg.Keymap.Preset = p.id
		s.resolveKeys()
		zoomIn, zoomOut, reset := cmdKey('='), cmdKey('-'), cmdKey('0')
		if p.swap { // a keyboard without ⌘ zooms with Ctrl
			for _, k := range []*flatte.KeyEvent{&zoomIn, &zoomOut} {
				k.Mod = flatte.ModCtrl
			}
			zoomOut.Mod |= flatte.ModShift
			reset = flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '0', Mod: flatte.ModAlt}
		}
		for id, k := range map[string]flatte.KeyEvent{mZoomIn: zoomIn, mZoomOut: zoomOut, mZoomReset: reset} {
			if got := s.lookup(k, anywhere); got != id {
				t.Errorf("preset %q: %s runs %q, want %s", p.id, keyLabel(k), got, id)
			}
		}
		if p.swap {
			continue
		}
		if got := s.lookup(cmdKey('+', flatte.ModShift), anywhere); got != mZoomIn {
			t.Errorf("preset %q: ⇧⌘+ runs %q", p.id, got)
		}
	}
}

// A terminal's fallbacks run their commands, and the hints show what arrives.
func TestTerminalOnlyChordsRunTheCommand(t *testing.T) {
	t.Parallel()
	d := launch(t, t.TempDir())
	s := d.State()
	s.line = 0
	for chord, id := range map[string]string{
		"alt+shift+p": mCommandPalette, "alt+shift+o": mOpenFolder, "alt+shift+f": mFindInFiles,
		"alt+shift+h": mReplaceInFiles, "f4": mTerminalFocus, "alt+-": mZoomOut,
		"ctrl+pagedown": mNextTab, "ctrl+pageup": mPrevTab, `alt+\`: mSplitDown,
		"ctrl+g": mGoToLine, "ctrl+alt+g": mFindNext, "ctrl+alt+left": mGoBack, "ctrl+alt+right": mGoForward, "ctrl+alt+q": mShowBookmarks, "ctrl+alt+t": mSurround,
	} {
		k, err := parseChord(chord)
		if err != nil {
			t.Fatalf("%s: %v", chord, err)
		}
		if !s.is(k, id) {
			t.Errorf("%s is not %s's chord", chord, id)
		}
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'p', Mod: flatte.ModAlt | flatte.ModShift})
	if s.activeOverlay() != overlayQuick {
		t.Errorf("⌥⇧P did not open the command palette (overlay %v)", s.activeOverlay())
	}
	if got := s.chord(mCommandPalette); got != "⌥⇧P" {
		t.Errorf("palette hint %q", got)
	}
}

func TestWhatATerminalCanSend(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		key      flatte.KeyEvent
		sendable bool
	}{
		{"ctrl tab", flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModCtrl}, false},
		{"ctrl shift tab", flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModCtrl | flatte.ModShift}, false},
		{"ctrl shift character", flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'a', Mod: flatte.ModCtrl | flatte.ModShift}, false},
		{"ctrl grave", flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '`', Mod: flatte.ModCtrl}, false},
		{"ctrl alt grave", flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '`', Mod: flatte.ModCtrl | flatte.ModAlt}, false},
		{"ctrl minus", flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '-', Mod: flatte.ModCtrl}, false},
		{"ctrl character", flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'a', Mod: flatte.ModCtrl}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := terminalStrokeSendable(tc.key); got != tc.sendable {
				t.Errorf("terminalStrokeSendable = %v, want %v", got, tc.sendable)
			}
		})
	}
}

// Every chord of IntelliJ IDEA's macOS keymap for the common tools runs
// that tool in the IntelliJ preset, and reaches it in a window: the menu
// takes the chord, or it arrives as a key (anything with ⌘ or ⌃, a key
// that is no character). The rows are the audit of the preset against the
// keymap; a tool Penne has not is left out here and listed in the tracker.
func TestIntelliJChordsRunTheirTools(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.settings.cfg.Keymap.Preset = "intellij"
	s.line = 16 // a window: its menus take ⌘ chords and ⌥ with a character
	s.resolveKeys()
	for _, tc := range []struct{ action, chord, want string }{
		{"Go to File", "cmd+shift+o", mGoToFile},
		{"Go to Class", "cmd+o", mGoToSymbol},
		{"Go to Symbol", "alt+cmd+o", mGoToSymbol},
		{"Find Action", "cmd+shift+a", mCommandPalette},
		{"Recent Files", "cmd+e", mRecentFiles},
		{"Recent Locations", "cmd+shift+e", mRecentLocations},
		{"Find", "cmd+f", mFind},
		{"Replace", "cmd+r", mReplace},
		{"Find in Files", "cmd+shift+f", mFindInFiles},
		{"Replace in Files", "cmd+shift+r", mReplaceInFiles},
		{"Find Next", "cmd+g", mFindNext},
		{"Find Previous", "cmd+shift+g", mFindPrev},
		{"Go to Line", "cmd+l", mGoToLine},
		{"Go to Declaration", "cmd+b", mGoToDefinition},
		{"Go to Implementation", "alt+cmd+b", mGoToImplementation},
		{"Go to Type Declaration", "cmd+shift+b", mGoToTypeDefinition},
		{"Find Usages", "alt+f7", mFindUsages},
		{"Rename", "shift+f6", mRename},
		{"Reformat Code", "alt+cmd+l", mReformat},
		{"Optimize Imports", "ctrl+alt+o", mOptimizeImports},
		{"Comment with Line Comment", "cmd+/", mLineComment},
		{"Comment with Block Comment", "alt+cmd+/", mBlockComment},
		{"Duplicate Lines", "cmd+d", mDuplicate},
		{"Delete Line", "cmd+backspace", mDeleteLine},
		{"Move Line Up", "alt+shift+up", mMoveLineUp},
		{"Move Line Down", "alt+shift+down", mMoveLineDown},
		{"Move Statement Up", "cmd+shift+up", mMoveStatementUp},
		{"Move Statement Down", "cmd+shift+down", mMoveStatementDown},
		{"Extend Selection", "alt+up", mExtendSelection},
		{"Shrink Selection", "alt+down", mShrinkSelection},
		{"Add Selection for Next Occurrence", "ctrl+g", mNextMatch},
		{"Select All Occurrences", "ctrl+cmd+g", mSelectAllOccurrences},
		{"Back", "cmd+[", mGoBack},
		{"Forward", "cmd+]", mGoForward},
		{"Back", "alt+cmd+left", mGoBack},
		{"Forward", "alt+cmd+right", mGoForward},
		{"Terminal", "alt+f12", mToggleTerm},
		{"Project", "cmd+1", mToggleFiles},
		{"Settings", "cmd+,", mSettings},
		{"Close Tab", "cmd+w", mCloseTab},
		{"Show Context Actions", "alt+enter", mQuickFix},
		{"Parameter Info", "cmd+p", mParameterInfo},
		{"Quick Documentation", "f1", mQuickDoc},
		{"Refactor This", "ctrl+t", mRefactorThis},
		{"Extract Variable", "alt+cmd+v", mExtractVariable},
		{"Extract Method", "alt+cmd+m", mExtractFunction},
		{"Inline", "alt+cmd+n", mInline},
		{"Move", "f6", mMoveRefactor},
		{"File Structure", "cmd+f12", mFileSymbols},
		{"Start New Line", "shift+enter", mStartLine},
		{"Start New Line Before", "alt+cmd+enter", mStartLineBefore},
	} {
		k, err := parseChord(tc.chord)
		if err != nil {
			t.Errorf("%s: %v", tc.action, err)
			continue
		}
		if got := s.lookup(k, commandOf(tc.want).scope); got != tc.want {
			t.Errorf("%s (%s) runs %q, want %s", tc.action, tc.chord, got, tc.want)
		}
		menu, inMenu := s.menuKey(tc.want)
		if taken := inMenu && chordEq(menu, k); !taken && k.Key == flatte.KeyCharacter && !k.Mod.Contains(flatte.ModSuper) && !k.Mod.Contains(flatte.ModCtrl) {
			t.Errorf("%s (%s) types a character in a window: the menu shows %v", tc.action, tc.chord, menu)
		}
	}
}
