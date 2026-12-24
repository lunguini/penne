package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/diff"
)

// Every command is one, every chord parses, and no chord is two commands'
// (in the editor both scopes apply, so none may share at all).
func TestCommandsAreDistinct(t *testing.T) {
	t.Parallel()
	ids := map[string]bool{}
	var bound []command // those with chords so far: a chord is theirs only within their scope
	var all []keyBinding
	for _, c := range commands {
		if ids[c.id] {
			t.Errorf("command %s twice", c.id)
		}
		ids[c.id] = true
		if c.label == "" || strings.HasSuffix(c.label, " ") {
			t.Errorf("%s: label %q", c.id, c.label)
		}
		for _, chord := range c.keys {
			k, err := parseBinding(chord)
			if err != nil {
				t.Errorf("%s: %s: %v", c.id, chord, err)
				continue
			}
			for i, other := range all {
				if k.overlaps(other) && c.sharesScope(bound[i]) {
					t.Errorf("%s: chord %s is %s's", c.id, chord, bound[i].id)
				}
			}
			bound, all = append(bound, c), append(all, k)
		}
	}
	withChords := 0
	for _, c := range commands {
		if len(c.keys) > 0 {
			withChords++
		}
	}
	if len(keyTable) != withChords {
		t.Errorf("%d commands with chords parsed of %d", len(keyTable), withChords)
	}
	for _, id := range []string{mGoToFile, mGoToDefinition, mFindUsages, mGoBack, mShowChanges, mNextMatch, mSettings, mCloseTab, mFindNext} {
		if !ids[id] {
			t.Errorf("no command %s", id)
		}
	}
}

func TestParseChord(t *testing.T) {
	t.Parallel()
	for chord, want := range map[string]flatte.KeyEvent{
		"cmd+s":          cmdKey('s'),
		"cmd+shift+d":    cmdKey('d', flatte.ModShift),
		"cmd+alt+]":      cmdKey(']', flatte.ModAlt),
		"ctrl+`":         {Key: flatte.KeyCharacter, Rune: '`', Mod: flatte.ModCtrl},
		"ctrl+shift+tab": {Key: flatte.KeyTab, Mod: flatte.ModCtrl | flatte.ModShift},
		"alt+z":          altZ,
		"f7":             {Key: flatte.KeyF7},
		"shift+f3":       {Key: flatte.KeyF3, Mod: flatte.ModShift},
		"cmd+,":          cmdKey(','),
		"cmd+D":          cmdKey('d'), // a letter's case is the shift's to say
		"super+x":        cmdKey('x'),
		"meta+c":         cmdKey('c'),
		"opt+g":          {Key: flatte.KeyCharacter, Rune: 'g', Mod: flatte.ModAlt},
		"cmd+space":      cmdKey(' '),
		"cmd+plus":       cmdKey('+'),
		"escape":         {Key: flatte.KeyEscape},
		"cmd+\\":         cmdKey('\\'),
		"cmd+shift+|":    cmdKey('|', flatte.ModShift),
	} {
		got, err := parseChord(chord)
		if err != nil {
			t.Errorf("%s: %v", chord, err)
			continue
		}
		if got != want {
			t.Errorf("%s = %+v, want %+v", chord, got, want)
		}
	}
	for _, chord := range []string{"", "cmd", "cmd+", "hyper+x", "cmd+foo", "f13", "cmd+ab"} {
		if _, err := parseChord(chord); err == nil {
			t.Errorf("%q parsed", chord)
		}
	}
}

// A chord is matched exactly: another modifier makes it no command's, and a
// terminal's Ctrl+C is its own key.
func TestChordsMatchExactly(t *testing.T) {
	t.Parallel()
	s := testState(t, "testdata/project")
	if !s.is(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'D', Mod: flatte.ModSuper}, mShowChanges) {
		t.Error("⌘D is not Show Changes")
	}
	if s.is(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'D', Mod: flatte.ModShift | flatte.ModSuper}, mShowChanges) {
		t.Error("⇧⌘D is Show Changes too")
	}
	if !s.is(flatte.KeyEvent{Key: flatte.KeyCtrlC, Mod: flatte.ModCtrl}, mCopy) || !s.is(flatte.KeyEvent{Key: flatte.KeyCtrlC}, mCopy) {
		t.Error("Ctrl+C is not Copy")
	}
	if s.is(flatte.KeyEvent{Key: flatte.KeyCtrlC, Mod: flatte.ModCtrl | flatte.ModShift}, mCopy) {
		t.Error("Ctrl+Shift+C is Copy")
	}
}

// The menu bar shows the registry's chord for each item, and in a terminal
// no ⌥ chord (a shell's Alt is its own).
func TestMenusShowTheRegistryChords(t *testing.T) {
	t.Parallel()
	s := testState(t, "testdata/project")
	s.line = 16 // a window
	seen := 0
	var check func(items []flatte.MenuItem)
	check = func(items []flatte.MenuItem) {
		for _, it := range items {
			check(it.Items)
			if len(it.Keys) == 0 {
				continue
			}
			k, ok := s.menuKey(it.ID)
			if !ok || !chordEq(k, it.Keys[0]) || len(it.Keys) != 1 {
				t.Errorf("%s shows %v, the registry %v", it.ID, it.Keys, k)
			}
			seen++
		}
	}
	check(flatten(Menus(s)))
	if seen < 20 {
		t.Errorf("%d menu items with a chord", seen)
	}
	s.line = 0 // a terminal
	for _, m := range Menus(s) {
		for _, it := range m.Items {
			for _, k := range it.Keys {
				if k.Mod.Contains(flatte.ModAlt) && !k.Mod.Contains(flatte.ModSuper) {
					t.Errorf("%s: a terminal's menu takes %s", it.ID, keyLabel(k))
				}
			}
		}
	}
	if _, ok := s.menuKey(mSoftWrap); ok {
		t.Error("a terminal's menu takes ⌥Z")
	}
}

func flatten(menus []flatte.Menu) []flatte.MenuItem {
	var items []flatte.MenuItem
	for _, m := range menus {
		items = append(items, m.Items...)
	}
	return items
}

// What shows is what works there: a window the menu's chord, a terminal the
// chord it can send.
func TestChordFollowsTheSurface(t *testing.T) {
	t.Parallel()
	s := testState(t, "testdata/project")
	for id, window := range map[string]string{mGoToFile: "⌘P", mShowChanges: "⌘D", mNextChange: "⌥⇧⌘]", mSettings: "⌘,", mFindPrev: "⇧⌘G"} {
		term := map[string]string{mGoToFile: "⌃P", mShowChanges: "⌥D", mNextChange: "F7", mSettings: "⌃,", mFindPrev: "⇧F3"}[id]
		s.line = 16
		if got := s.chord(id); got != window {
			t.Errorf("window: %s shows %q, want %q", id, got, window)
		}
		s.line = 0
		if got := s.chord(id); got != term {
			t.Errorf("terminal: %s shows %q, want %q", id, got, term)
		}
	}
	s.line = 0
	if got := s.termChord(mGoToFile) + " " + s.termChord(mSave) + " " + s.termChord(mShowChanges) + " " + s.termChord(mLanguage); got != "^P ^S M-d F6" {
		t.Errorf("terminal hints: %q", got)
	}
	if got := s.chord(mAddFolder); got != "" {
		t.Errorf("a command without a chord shows %q", got)
	}
}

// The lookup finds each chord in its scope, and only there: an editor's
// chord is no command of the panes at large, so it is not taken from the
// files; one of theirs is not the editor's own.
func TestLookupFindsEachChordInItsScope(t *testing.T) {
	t.Parallel()
	s := testState(t, "testdata/project")
	for _, c := range commands {
		other := anywhere
		if c.scope == anywhere {
			other = inEditor
		}
		for _, k := range s.keys(c.id) {
			if got := s.lookup(k, c.scope); got != c.id {
				t.Errorf("%s: %s is %s's in its scope", c.id, keyLabel(k), got)
			}
			if got := s.lookup(k, other); got != "" {
				t.Errorf("%s: %s is also %s's in the other scope", c.id, keyLabel(k), got)
			}
		}
	}
	if s.lookup(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'x', Mod: flatte.ModSuper | flatte.ModAlt}, anywhere) != "" {
		t.Error("⌥⌘X is a command")
	}
}

// The dispatcher takes a chord where its scope says: Alt+D (any pane Penne
// owns) shows the changes from the files too; F7 (the editor's own) does
// nothing there, and steps with the editor focused.
func TestShortcutTakesAChordWhereItsScopeSays(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"a.txt": numbered(300, nil)},
		map[string]string{"a.txt": numbered(300, map[int]string{5: "c1", 50: "c2", 100: "c3", 150: "c4", 200: "c5", 290: "c6"})})
	d := openWorkspace(t, root, 140)
	dv := openForDiff(t, d, "a.txt")
	s := d.State()
	stops := diff.Changes(s.diffRows(dv))
	s.focus.Select(int(PaneTree))
	d.Send(key(flatte.KeyF7))
	d.Settle()
	if dv.pos != float64(max(stops[0]-diffContext, 0)) {
		t.Fatalf("F7 from the files stepped to row %v", dv.pos)
	}
	s.focus.Select(int(PaneEditor))
	d.Send(key(flatte.KeyF7))
	if dv.pos != float64(stops[1]-diffContext) {
		t.Fatalf("F7 from the editor: row %v, want %d", dv.pos, stops[1]-diffContext)
	}
	s.focus.Select(int(PaneTree))
	d.Send(showChangesKey) // Show File (⇧⌘D again: the menu's)
	d.Settle()
	if s.shownDiff() != nil {
		t.Fatalf("still showing %q", s.currentFile().path)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'd', Mod: flatte.ModAlt})
	d.Settle()
	if s.shownDiff() == nil {
		t.Fatal("Alt+D from the files showed no diff")
	}
}
