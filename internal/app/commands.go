package app

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/flatte"
)

// Command IDs: a menu item's, which a context menu, a toolbar button or a
// shortcut may share.
const (
	mGoToFile      = "file.goto"
	mOpen          = "file.open"
	mOpenFolder    = "file.openFolder"
	mAddFolder     = "file.addFolder"
	mSave          = "file.save"
	mSaveAll       = "file.saveAll"
	mUndo          = "edit.undo"
	mRedo          = "edit.redo"
	mCut           = "edit.cut"
	mCopy          = "edit.copy"
	mPaste         = "edit.paste"
	mSelectAll     = "edit.selectAll"
	mFind          = "edit.find"
	mReplace       = "edit.replace"
	mFindNext      = "edit.findNext"
	mFindPrev      = "edit.findPrev"
	mNextMatch     = "edit.addNext"
	mCopyPath      = "edit.copyPath"
	mToggleFiles   = "view.files"
	mToggleAgents  = "view.agents"
	mToggleTerm    = "view.terminal"
	mTerminalFocus = "view.terminalFocus"
	mLanguage      = "view.language"
	mSoftWrap      = "view.softWrap"
	mNewTerm       = "term.new"
	mClearTerm     = "term.clear"
	mNextTerm      = "term.next"
	mPrevTerm      = "term.prev"
	mCloseTerminal = "term.close"
	mCloseTab      = "file.closeTab"
	mSplit         = "view.split"
	mSplitDown     = "view.splitDown"
	mSplitLeft     = "view.splitLeft"
	mSplitUp       = "view.splitUp"
	mConnectClaude = "agents.connect"
	mSettings      = "file.settings"
	mNewAgent      = "agents.new"
	mDisconnect    = "agents.disconnect"
	mRenameAgent   = "agents.rename"
	mNextTab       = "view.nextTab"
	mPrevTab       = "view.prevTab"
	mShowChanges   = "review.changes"
	mChangedFiles  = "review.files"
	mSemanticDiff  = "review.semantic"
	mNextChange    = "review.next"
	mPrevChange    = "review.prev"
	mBranches      = "view.branches"
	mQuit          = "app.quit"
)

// scope is where a command's chords are keys the dispatcher takes (a menu
// bar takes a ⌘ chord everywhere).
type scope uint8

const (
	anywhere scope = iota // in the panes Penne owns, whatever has focus
	inEditor              // only with the editor focused
)

// command is one thing Penne can do. keys are its chords as the settings
// file writes them (parseChord), the menu's first: the first ⌘ chord (⌥
// with a character in a window) is the menu item's, and a host delivers
// it as the item's MenuEvent; the others (a terminal's Ctrl for ⌘, Alt+D,
// F7) reach the dispatcher as keys, which takes them where scope says.
type command struct {
	id, label string
	keys      []string
	scope     scope
}

// commands is every command, in the menu bar's order: a chord of two runs
// the first that can act where it was pressed.
var commands = []command{
	{id: mGoToFile, label: "Go to File…", keys: []string{"cmd+p", "ctrl+p"}},
	{id: mOpen, label: "Open…", keys: []string{"cmd+o", "ctrl+o"}},
	{id: mOpenFolder, label: "Open Folder…", keys: []string{"cmd+shift+o", "ctrl+shift+o"}},
	{id: mAddFolder, label: "Add Folder to Projects…"},
	{id: mSave, label: "Save", keys: []string{"cmd+s", "ctrl+s"}},
	{id: mSaveAll, label: "Save All", keys: []string{"cmd+alt+s"}},
	{id: mSettings, label: "Settings…", keys: []string{"cmd+,", "ctrl+,"}},
	{id: mCloseTab, label: "Close Tab", keys: []string{"cmd+w", "ctrl+w"}},
	{id: mQuit, label: "Quit", keys: []string{"ctrl+q"}},

	{id: mUndo, label: "Undo", keys: []string{"cmd+z", "ctrl+z"}},
	{id: mRedo, label: "Redo", keys: []string{"cmd+shift+z", "ctrl+shift+z", "cmd+y", "ctrl+y"}},
	{id: mCut, label: "Cut", keys: []string{"cmd+x", "ctrl+x"}},
	{id: mCopy, label: "Copy", keys: []string{"cmd+c", "ctrl+c"}},
	{id: mPaste, label: "Paste", keys: []string{"cmd+v"}},
	{id: mSelectAll, label: "Select All", keys: []string{"cmd+a", "ctrl+a"}},
	{id: mFind, label: "Find…", keys: []string{"cmd+f", "ctrl+f"}},
	{id: mReplace, label: "Replace…", keys: []string{"cmd+alt+f", "ctrl+alt+f"}},
	{id: mFindNext, label: "Find Next", keys: []string{"cmd+g", "ctrl+g", "f3"}},
	{id: mFindPrev, label: "Find Previous", keys: []string{"cmd+shift+g", "ctrl+shift+g", "shift+f3"}},
	{id: mNextMatch, label: "Add Next Occurrence", keys: []string{"cmd+d", "ctrl+d"}},
	{id: mCopyPath, label: "Copy Path"},

	{id: mToggleFiles, label: "Files", keys: []string{"cmd+b"}},
	{id: mToggleAgents, label: "Agents", keys: []string{"cmd+alt+b"}},
	{id: mToggleTerm, label: "Terminal", keys: []string{"cmd+j"}},
	{id: mTerminalFocus, label: "Toggle Terminal Focus", keys: []string{"ctrl+`"}},
	{id: mLanguage, label: "Language…", keys: []string{"cmd+shift+l", "f6", "ctrl+shift+l"}},
	{id: mSoftWrap, label: "Soft Wrap", keys: []string{"alt+z"}, scope: inEditor},
	{id: mBranches, label: "Branches…"},
	{id: mNextTab, label: "Next Tab", keys: []string{"cmd+shift+]", "ctrl+tab", "cmd+shift+}"}},
	{id: mPrevTab, label: "Previous Tab", keys: []string{"cmd+shift+[", "ctrl+shift+tab", "cmd+shift+{"}},
	{id: mSplit, label: "Split Right", keys: []string{`cmd+\`, `ctrl+\`}},
	{id: mSplitDown, label: "Split Down", keys: []string{`cmd+shift+\`, `ctrl+shift+\`, "cmd+shift+|", "ctrl+shift+|"}},
	{id: mSplitLeft, label: "Split Left"},
	{id: mSplitUp, label: "Split Up"},

	{id: mChangedFiles, label: "Changed Files", keys: []string{"cmd+alt+shift+d", "alt+c", "ctrl+alt+shift+d"}},
	{id: mShowChanges, label: "Show Changes", keys: []string{"cmd+shift+d", "alt+d", "ctrl+shift+d"}},
	{id: mSemanticDiff, label: "Semantic Diff"},
	{id: mNextChange, label: "Next Change", keys: []string{"cmd+alt+]", "f7"}, scope: inEditor},
	{id: mPrevChange, label: "Previous Change", keys: []string{"cmd+alt+[", "shift+f7"}, scope: inEditor},

	{id: mNewAgent, label: "New Agent Session", keys: []string{"cmd+alt+n"}},
	{id: mRenameAgent, label: "Rename Session…"},
	{id: mConnectClaude, label: "Connect Claude Code…"},
	{id: mDisconnect, label: "Disconnect Claude Code"},

	{id: mNewTerm, label: "New Terminal", keys: []string{"cmd+t"}},
	{id: mCloseTerminal, label: "Close Terminal"},
	{id: mClearTerm, label: "Clear", keys: []string{"cmd+k"}},
	{id: mNextTerm, label: "Next Terminal", keys: []string{"cmd+]"}},
	{id: mPrevTerm, label: "Previous Terminal", keys: []string{"cmd+["}},
}

// keyTable is every command's chords, parsed. A chord that does not parse
// is a typo in the table: it fails at once, where a test sees it.
var keyTable = func() map[string][]flatte.KeyEvent {
	t := make(map[string][]flatte.KeyEvent, len(commands))
	for _, c := range commands {
		for _, k := range c.keys {
			ev, err := parseChord(k)
			if err != nil {
				panic("penne: command " + c.id + ": " + err.Error())
			}
			t[c.id] = append(t[c.id], ev)
		}
	}
	return t
}()

// keys is command id's chords, its menu's first.
func keys(id string) []flatte.KeyEvent { return keyTable[id] }

// commandOf is the command with id.
func commandOf(id string) command {
	for _, c := range commands {
		if c.id == id {
			return c
		}
	}
	return command{id: id, label: id}
}

// menuKey is the chord a menu bar shows and takes for id: its first ⌘
// chord, or ⌥ with a character in a window (a menu takes it there; a
// terminal's Alt is its own). None: ok is false.
func (s *State) menuKey(id string) (flatte.KeyEvent, bool) {
	for _, k := range keys(id) {
		option := s.line > 0 && k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModAlt) && !k.Mod.Contains(flatte.ModCtrl)
		if k.Mod.Contains(flatte.ModSuper) || option {
			return k, true
		}
	}
	return flatte.KeyEvent{}, false
}

// commandItem is id's menu item: its label and chord from the registry.
func (s *State) commandItem(id string) flatte.MenuItem {
	it := flatte.MenuItem{ID: id, Label: commandOf(id).label}
	if k, ok := s.menuKey(id); ok {
		it.Keys = []flatte.KeyEvent{k}
	}
	return it
}

// chord is how id's shortcut shows here (keyLabel): surfaceKey as macOS
// writes it.
func (s *State) chord(id string) string {
	if k, ok := s.surfaceKey(id); ok {
		return keyLabel(k)
	}
	return ""
}

// termChord is chord as a terminal's hints write it (termLabel).
func (s *State) termChord(id string) string {
	if k, ok := s.surfaceKey(id); ok {
		return termLabel(k)
	}
	return ""
}

// surfaceKey is the chord of id that works here: in a window the menu's
// (the first); in a terminal, which cannot send ⌘, the first without one,
// else the menu's.
func (s *State) surfaceKey(id string) (flatte.KeyEvent, bool) {
	ks := keys(id)
	if len(ks) == 0 {
		return flatte.KeyEvent{}, false
	}
	if s.line > 0 {
		return ks[0], true
	}
	for _, k := range ks {
		if !k.Mod.Contains(flatte.ModSuper) {
			return k, true
		}
	}
	return ks[0], true
}

// is reports whether k is one of id's chords (a letter in either case; a
// terminal's Ctrl+C arrives as its own key).
func (s *State) is(k flatte.KeyEvent, id string) bool {
	for _, key := range keys(id) {
		if chordEq(key, k) {
			return true
		}
	}
	return false
}

// shortcut runs the command k is a chord of, in the registry's order, where
// its scope allows; the chords a menu bar takes never reach it (a host
// makes them the item's MenuEvent). It reports whether k was one.
func (s *State) shortcut(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	return s.shortcutIn(k, fx, anywhere)
}

// editorShortcut is shortcut for the chords that need the editor focused.
func (s *State) editorShortcut(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	return s.shortcutIn(k, fx, inEditor)
}

func (s *State) shortcutIn(k flatte.KeyEvent, fx flatte.Effects[State], where scope) bool {
	id := s.lookup(k, where)
	if id == "" {
		return false
	}
	s.menu(id, fx)
	return true
}

// lookup is the first command of scope where whose chord k is ("" none).
func (s *State) lookup(k flatte.KeyEvent, where scope) string {
	for _, c := range commands {
		if c.scope == where && s.is(k, c.id) {
			return c.id
		}
	}
	return ""
}

// chordEq is whether a and b are the same chord: the key, the letter in
// either case, and exactly the modifiers.
func chordEq(a, b flatte.KeyEvent) bool {
	if a.Key == flatte.KeyCharacter && a.Rune == 'c' && a.Mod == flatte.ModCtrl && b.Key == flatte.KeyCtrlC && b.Mod&^flatte.ModCtrl == 0 {
		return true
	}
	return a.Key == b.Key && unicode.ToLower(a.Rune) == unicode.ToLower(b.Rune) && a.Mod == b.Mod
}

// parseChord reads a chord as the settings file writes it: modifiers
// joined by "+" to a key, as "cmd+shift+d". A modifier is cmd (super,
// meta), alt (opt, option), ctrl (control) or shift, in any order; a key
// is a character, f1–f12, or a name of keyNames.
func parseChord(chord string) (flatte.KeyEvent, error) {
	var ev flatte.KeyEvent
	parts := strings.Split(chord, "+")
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToLower(p) {
		case "cmd", "super", "meta":
			ev.Mod |= flatte.ModSuper
		case "alt", "opt", "option":
			ev.Mod |= flatte.ModAlt
		case "ctrl", "control":
			ev.Mod |= flatte.ModCtrl
		case "shift":
			ev.Mod |= flatte.ModShift
		default:
			return ev, fmt.Errorf("not a modifier: %q", p)
		}
	}
	last := strings.ToLower(parts[len(parts)-1])
	if n, ok := strings.CutPrefix(last, "f"); ok {
		if i, err := strconv.Atoi(n); err == nil && i >= 1 && i <= 12 {
			ev.Key = flatte.KeyF1 + flatte.Key(i-1)
			return ev, nil
		}
	}
	if r, ok := keyNames[last]; ok {
		ev.Key, ev.Rune = flatte.KeyCharacter, r
		return ev, nil
	}
	if k, ok := specialKeys[last]; ok {
		ev.Key = k
		return ev, nil
	}
	r, size := utf8.DecodeRuneInString(last)
	if size != len(last) || r == utf8.RuneError {
		return ev, fmt.Errorf("not a key: %q", parts[len(parts)-1])
	}
	ev.Key, ev.Rune = flatte.KeyCharacter, r
	return ev, nil
}

// keyNames are the characters a chord names (space, plus); specialKeys its
// other keys (f1–f12 are read by their number).
var (
	keyNames    = map[string]rune{"space": ' ', "plus": '+'}
	specialKeys = map[string]flatte.Key{
		"tab": flatte.KeyTab, "enter": flatte.KeyEnter, "return": flatte.KeyEnter,
		"escape": flatte.KeyEscape, "esc": flatte.KeyEscape,
		"backspace": flatte.KeyBackspace, "delete": flatte.KeyDelete, "del": flatte.KeyDelete,
		"up": flatte.KeyUp, "down": flatte.KeyDown, "left": flatte.KeyLeft, "right": flatte.KeyRight,
		"home": flatte.KeyHome, "end": flatte.KeyEnd, "pageup": flatte.KeyPageUp, "pagedown": flatte.KeyPageDown,
	}
)

// termLabel is k as a terminal's hints write it, in the emacs way: ^X for
// Ctrl and a letter, M-x for Alt (uppercase with Shift), C-M-x for both,
// F6 as is.
func termLabel(k flatte.KeyEvent) string {
	ctrl, alt := k.Mod.Contains(flatte.ModCtrl), k.Mod.Contains(flatte.ModAlt)
	shift := k.Mod.Contains(flatte.ModShift)
	if k.Key >= flatte.KeyF1 && k.Key <= flatte.KeyF12 {
		return keyLabel(flatte.KeyEvent{Key: k.Key})
	}
	if k.Key != flatte.KeyCharacter || k.Rune == ' ' {
		return keyLabel(k)
	}
	r := unicode.ToLower(k.Rune)
	switch {
	case ctrl && alt:
		return "C-M-" + string(r)
	case ctrl:
		return "^" + string(unicode.ToUpper(r))
	case alt:
		if shift {
			return "M-" + string(unicode.ToUpper(r))
		}
		return "M-" + string(r)
	}
	return keyLabel(k)
}

// keyLabel is k as macOS menus write it: its modifiers (⌃⌥⇧⌘), then the
// key.
func keyLabel(k flatte.KeyEvent) string {
	var b strings.Builder
	for _, m := range []struct {
		mod   flatte.Mod
		glyph string
	}{{flatte.ModCtrl, "⌃"}, {flatte.ModAlt, "⌥"}, {flatte.ModShift, "⇧"}, {flatte.ModSuper, "⌘"}} {
		if k.Mod.Contains(m.mod) {
			b.WriteString(m.glyph)
		}
	}
	names := map[flatte.Key]string{
		flatte.KeyUp: "↑", flatte.KeyDown: "↓", flatte.KeyLeft: "←", flatte.KeyRight: "→",
		flatte.KeyEnter: "↩", flatte.KeyTab: "⇥", flatte.KeyEscape: "⎋", flatte.KeyBackspace: "⌫", flatte.KeyDelete: "⌦",
		flatte.KeyHome: "↖", flatte.KeyEnd: "↘", flatte.KeyPageUp: "⇞", flatte.KeyPageDown: "⇟",
	}
	switch {
	case k.Key == flatte.KeyCharacter && k.Rune == ' ':
		b.WriteString("Space")
	case k.Key == flatte.KeyCharacter:
		b.WriteRune(unicode.ToUpper(k.Rune))
	case k.Key >= flatte.KeyF1 && k.Key <= flatte.KeyF12:
		b.WriteString("F" + strconv.Itoa(int(k.Key-flatte.KeyF1)+1))
	case names[k.Key] != "":
		b.WriteString(names[k.Key])
	default:
		b.WriteString("?")
	}
	return b.String()
}
