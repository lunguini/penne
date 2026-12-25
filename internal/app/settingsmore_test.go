package app

import (
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/vcs"
)

// onSettings opens the Settings page on group, big enough to show it all.
func onSettings(t *testing.T, group string, options ...testOption) (*flatest.Driver[State], string) {
	t.Helper()
	d, root := editing(t, "long.txt", options...)
	d.Send(cmdKey(','))
	d.State().showGroup(group, flatte.Effects[State]{})
	d.Resize(settingsW, settingsH)
	d.Settle()
	return d, root
}

// settingsW and settingsH are the driver's size on the page (onSettings):
// read from the frame's text, a wide glyph would miscount it.
const settingsW, settingsH = 140, 240

// onScreen is where the frame's ID'd nodes are, at the driver's size.
func onScreen(d *flatest.Driver[State]) map[string]layout.Rect {
	return composed(d).Rects
}

// hitAt is the ID'd node a press at (x, y) lands on.
func hitAt(d *flatest.Driver[State], x, y int) string {
	id, _ := composed(d).HitTest(x, y)
	return id
}

// composed is the frame's layout at the driver's size.
func composed(d *flatest.Driver[State]) layout.Composition {
	d.Frame()
	s := d.State()
	return layout.Compose(View(s, flatte.RenderContext{Width: s.frameW, Height: s.frameH}).Root, s.frameW, s.frameH)
}

// clickID presses the node with id through the frame, at its middle.
func clickID(t *testing.T, d *flatest.Driver[State], id string) {
	t.Helper()
	r, ok := onScreen(d)[id]
	if !ok || r.W == 0 {
		t.Fatalf("no %q on screen:\n%s", id, frameText(d.Frame()))
	}
	if hit := hitAt(d, r.X+r.W/2, r.Y); hit != id {
		t.Fatalf("a press on %q (%+v) hits %q", id, r, hit)
	}
	// The pointer arrives first, as a real one does: the driver hit-tests
	// the last frame it drew, which may predate the latest update.
	d.Send(flatte.MouseEvent{X: r.X + r.W/2, Y: r.Y, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: r.X + r.W/2, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: r.X + r.W/2, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
}

// saved is the settings file's settings.
func saved(t *testing.T, path string) config.Settings {
	t.Helper()
	c, err := loadSettingsForTest(path)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A setting's control changes it, saves it, offers its reset, and the
// reset puts the default back and saves that too.
func TestMoreSettingsChangeSaveAndReset(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		group, key, click string
		want              func(config.Settings) bool
	}{
		{"appearance", keyMode, kit.OptionID(setPrefix+keyMode, 2), func(c config.Settings) bool { return c.Appearance.Mode == config.ModeDark }},
		{"editor", keyTabWidth, kit.OptionID(setPrefix+keyTabWidth, 2), func(c config.Settings) bool { return c.Editor.TabWidth == 8 }},
		{"editor", keyLineNumbers, setPrefix + keyLineNumbers, func(c config.Settings) bool { return c.Editor.HideLineNumbers }},
		{"editor", keyLineHighlight, setPrefix + keyLineHighlight, func(c config.Settings) bool { return c.Editor.NoLineHighlight }},
		{"editor", keyCursor, kit.OptionID(setPrefix+keyCursor, 1), func(c config.Settings) bool { return c.Editor.Cursor == config.CursorBlock }},
		{"editor", keyCursorBlink, setPrefix + keyCursorBlink, func(c config.Settings) bool { return c.Editor.SteadyCursor }},
		{"editor", keyTrimSpace, setPrefix + keyTrimSpace, func(c config.Settings) bool { return c.Editor.TrimTrailingWhitespace }},
		{"editor", keyFinalNewline, setPrefix + keyFinalNewline, func(c config.Settings) bool { return c.Editor.FinalNewline }},
		{"editor", keyFoldArrows, kit.OptionID(setPrefix+keyFoldArrows, 1), func(c config.Settings) bool { return c.Editor.FoldArrows == config.FoldArrowsHover }},
		{"editor", keyTagRename, setPrefix + keyTagRename, func(c config.Settings) bool { return c.Editor.NoTagRename }},
		{"editor", keyProjectStyle, setPrefix + keyProjectStyle, func(c config.Settings) bool { return c.Editor.NoProjectStyle }},
		{"editor", keyAutoClose, setPrefix + keyAutoClose, func(c config.Settings) bool { return c.Editor.NoAutoClose }},
		{"editor", keySmartIndent, setPrefix + keySmartIndent, func(c config.Settings) bool { return c.Editor.NoSmartIndent }},
		{"editor", keyHoverDocs, setPrefix + keyHoverDocs, func(c config.Settings) bool { return c.Editor.NoHoverDocs }},
		{"editor", keySwatches, setPrefix + keySwatches, func(c config.Settings) bool { return c.Editor.NoSwatches }},
		{"editor", keyNameMarks, setPrefix + keyNameMarks, func(c config.Settings) bool { return c.Editor.NoNameMarks }},
		{"editor", keyIndentGuides, setPrefix + keyIndentGuides, func(c config.Settings) bool { return c.Editor.NoIndentGuides }},
		{"editor", keyFormatOnSave, setPrefix + keyFormatOnSave, func(c config.Settings) bool { return c.Editor.FormatOnSave }},
		{"editor", keyAutoSave, kit.OptionID(setPrefix+keyAutoSave, 2), func(c config.Settings) bool { return c.Editor.AutoSave == config.AutoSaveFocus }},
		{"editor", keyDiskChanges, kit.OptionID(setPrefix+keyDiskChanges, 1), func(c config.Settings) bool { return c.Editor.DiskChanges == config.DiskChangesFollow }},
		{"editor", keySuggest, kit.OptionID(setPrefix+keySuggest, 1), func(c config.Settings) bool { return c.Editor.Suggest == config.SuggestAsked }},
		{"editor", keySuggestAccept, kit.OptionID(setPrefix+keySuggestAccept, 1), func(c config.Settings) bool { return c.Editor.SuggestAccept == config.SuggestAcceptTab }},
		{"editor", keyPreviewRename, kit.OptionID(setPrefix+keyPreviewRename, 1), func(c config.Settings) bool { return c.Editor.PreviewRename == config.RenamePreviewAlways }},
		{"files", keyShowIgnored, setPrefix + keyShowIgnored, func(c config.Settings) bool { return c.Files.HideIgnored }},
		{"files", keyGitColors, setPrefix + keyGitColors, func(c config.Settings) bool { return c.Files.NoGitColors }},
		{"terminal", keyTermCursor, kit.OptionID(setPrefix+keyTermCursor, 2), func(c config.Settings) bool { return c.Terminal.Cursor == config.CursorUnderline }},
		{"terminal", keyTermBlink, setPrefix + keyTermBlink, func(c config.Settings) bool { return c.Terminal.SteadyCursor }},
		{"terminal", keyBell, kit.OptionID(setPrefix+keyBell, 1), func(c config.Settings) bool { return c.Terminal.Bell == config.BellVisual }},
		{"terminal", keyStartIn, kit.OptionID(setPrefix+keyStartIn, 2), func(c config.Settings) bool { return c.Terminal.StartIn == config.StartHome }},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Parallel()
			path := freshSettings(t)
			d, _ := onSettings(t, tc.group, settingsAt(path))
			s := d.State()
			if _, ok := onScreen(d)[setPrefix+tc.key+resetSuffix]; ok {
				t.Fatal("a default setting offers a reset")
			}
			clickID(t, d, tc.click)
			if !tc.want(s.settings.cfg) || !tc.want(saved(t, path)) {
				t.Fatalf("not set and saved: %+v / %+v", s.settings.cfg, saved(t, path))
			}
			clickID(t, d, setPrefix+tc.key+resetSuffix)
			if !reflect.DeepEqual(s.settings.cfg, config.Settings{}) || !reflect.DeepEqual(saved(t, path), config.Settings{}) {
				t.Fatalf("not reset: %+v / %+v", s.settings.cfg, saved(t, path))
			}
		})
	}
}

func TestPythonDefaultsToTyAndSettingsSelectsPyright(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"main.py": "def answer() -> int:\n    return 42\n"})
	settingsPath := filepath.Join(root, "settings.json")
	fake := lsptest.New()
	var mu sync.Mutex
	allowPyright := false
	var started []string
	start := func(d *deps) {
		d.lspServer = builtinLanguageServer
		d.lspFind = func(name string) (string, bool) {
			if name == "ty" || name == "node" {
				return "/fake/" + name, true
			}
			if name == "pyright-langserver" {
				mu.Lock()
				defer mu.Unlock()
				return "/fake/" + name, allowPyright
			}
			return "", false
		}
		d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
			mu.Lock()
			started = append(started, filepath.Base(command))
			mu.Unlock()
			return fake.Start(command, args, root)
		}
	}
	d := launch(t, root, settingsAt(settingsPath), start)
	openAll(t, d, "main.py")
	s := d.State()
	pythonFile := s.currentFile().openFile
	waitFor(t, d, "the native Python server", func(*State) bool { return s.servingService(pythonFile) != nil })
	if got := s.servingService(pythonFile).server; got != "ty" {
		t.Fatalf("fresh Python server = %q, want ty", got)
	}

	d.Send(cmdKey(','))
	d.Resize(settingsW, settingsH)
	d.Settle()
	clickID(t, d, setGroupPrefix+"languages")
	mu.Lock()
	allowPyright = true
	mu.Unlock()
	clickID(t, d, kit.OptionID(setPrefix+serverChoiceKey("python"), 1))
	waitFor(t, d, "Pyright after choosing it in Settings", func(*State) bool {
		svc := s.servingService(pythonFile)
		return svc != nil && svc.server == "pyright-langserver"
	})
	if got := s.settings.cfg.LanguageServerChoices["python"]; got != "pyright-langserver" {
		t.Fatalf("saved Python server choice = %q", got)
	}
	if cfg, err := loadSettingsForTest(settingsPath); err != nil || cfg.LanguageServerChoices["python"] != "pyright-langserver" {
		t.Fatalf("Python choice was not persisted: %+v, %v", cfg.LanguageServerChoices, err)
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "Pyright (Node)") || !strings.Contains(frame, "ty (Rust)") {
		t.Fatalf("Python server choices are not shown:\n%s", frame)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(started, "ty") || !slices.Contains(started, "pyright-langserver") {
		t.Fatalf("server starts = %v", started)
	}
}

// Every setting here is found by the search, from any group.
func TestMoreSettingsSearch(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "agents")
	s := d.State()
	for query, want := range map[string]string{
		"appearance light":    keyMode,
		"tab width":           keyTabWidth,
		"line numbers":        keyLineNumbers,
		"highlight":           keyLineHighlight,
		"cursor style editor": keyCursor,
		"blinking editor":     keyCursorBlink,
		"trailing":            keyTrimSpace,
		"final newline":       keyFinalNewline,
		"auto save":           keyAutoSave,
		"gitignored":          keyShowIgnored,
		"git status colors":   keyGitColors,
		"hide files":          keyHideAdd,
		"terminal cursor":     keyTermCursor,
		"blinking terminal":   keyTermBlink,
		"bell":                keyBell,
		"suggestions":         keySuggest,
		"accept a suggestion": keySuggestAccept,
		"rename preview":      keyPreviewRename,
		"start in":            keyStartIn,
		"save all":            keyShortcutPrefix + mSaveAll,
		"⇧⌘o":                 keyShortcutPrefix + mOpenFolder,
		"cmd+alt+s":           keyShortcutPrefix + mSaveAll, // a chord as typed
		"command shift o":     keyShortcutPrefix + mOpenFolder,
	} {
		s.settings.query = flatui.TextField{}
		s.settings.query.InsertText(query)
		d.Settle()
		if _, ok := onScreen(d)[setPrefix+"row:"+want]; !ok {
			t.Errorf("%q does not find %s:\n%s", query, want, frameText(d.Frame()))
		}
	}
}

// The Shortcuts group is a tree of every command under its menu, each with
// its chords as the keymap has them, under the keymap's dropdown and the
// search by chord.
func TestKeyboardShortcutsListTheCommands(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "keyboard")
	s := d.State()
	text := frameText(d.Frame())
	for _, want := range []string{"Shortcuts", "COMMANDS", "▾ File", "Save All", "⌥⌘S", "Edit", "Find Previous", "⇧⌘G", "Toggle Bookmark", "Surround With", "Go to Bookmark 0", "Keymap", "Penne ▾", "Not bound"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q:\n%s", want, text)
		}
	}
	rows := map[string]flatui.TreeRow{}
	for _, row := range s.settings.shortcuts.VisibleRows() {
		rows[row.ID] = row
	}
	for _, c := range commands {
		row, ok := rows[keyShortcutPrefix+c.id]
		if !ok {
			t.Errorf("no row for %s", c.id)
			continue
		}
		if row.Label != strings.TrimSuffix(c.label, "…") || row.Depth != 1 || row.Expandable {
			t.Errorf("%s: %+v", c.id, row)
		}
	}
	for _, def := range s.settings.defs { // the search's rows, and the resets
		if def.group == "keyboard" && strings.HasPrefix(def.key, keyShortcutPrefix) && def.key != keyShortcutFind {
			if def.reset == nil && def.changed {
				t.Errorf("%s changed but cannot be reset", def.key)
			}
		}
	}
	terminal := false
	for _, def := range s.settings.defs {
		if def.key == keyShortcutPrefix+mNewTerm && def.section == "Terminal" && def.name == "New Terminal" && def.also == "⌥T keyboard" {
			terminal = true
		}
	}
	if !terminal {
		t.Error("no Terminal ▸ New Terminal ⌥T")
	}
}

// Over the commands, ↑ ↓ ← → and Enter are the tree's: rows move, groups
// fold and unfold, Enter records the row's chords; ↑ off the top row is
// the groups' again.
func TestShortcutTreeKeys(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "keyboard")
	s := d.State()
	tree := &s.settings.shortcuts
	d.Send(key(flatte.KeyDown))
	if tree.CursorID() != keyShortcutPrefix+mNewTab || !strings.Contains(frameText(d.Frame()), ">") {
		t.Fatalf("↓: cursor %q", tree.CursorID())
	}
	d.Send(key(flatte.KeyLeft)) // a leaf: out to its menu, and folding it
	if tree.CursorID() != keyShortcutGroup+"File" {
		t.Fatalf("←: cursor %q", tree.CursorID())
	}
	before := len(tree.VisibleRows())
	file := 0
	for _, c := range commands {
		if menuOf(c.id) == "File" {
			file++
		}
	}
	d.Send(key(flatte.KeyLeft))
	if rows := tree.VisibleRows(); len(rows) != before-file {
		t.Fatalf("← folded File: %d rows, want %d", len(rows), before-file)
	}
	d.Send(key(flatte.KeyRight))
	if rows := tree.VisibleRows(); len(rows) != before {
		t.Fatalf("→ unfolded File: %d rows, want %d", len(rows), before)
	}
	d.Send(key(flatte.KeyRight))
	d.Send(key(flatte.KeyDown))
	row := tree.CursorID() // a command's row (New File follows New Tab)
	d.Send(key(flatte.KeyEnter))
	if row != keyShortcutPrefix+mNewFile || s.settings.recording != row {
		t.Fatalf("Enter on %q: recording %q", row, s.settings.recording)
	}
	d.Send(key(flatte.KeyEscape))
	for range 3 {
		d.Send(key(flatte.KeyUp))
	}
	if s.settings.shownGroup() != "extensions" {
		t.Fatalf("↑ off the top: group %q", s.settings.shownGroup())
	}
}

// The keymap is a dropdown: its button opens the presets under it, an
// option chooses one (and the tree's chords follow), Escape closes it.
func TestKeymapDropdown(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "keyboard")
	s := d.State()
	fx := flatte.Effects[State]{}
	press := func(target string) {
		s.mouse(flatte.MouseEvent{Target: target, Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
		s.mouse(flatte.MouseEvent{Target: target, Button: flatte.MouseLeft, Action: flatte.MouseRelease}, fx)
		d.Settle()
	}
	press(setPrefix + keyKeymap)
	if !s.settings.keymap.IsOpen() || !strings.Contains(frameText(d.Frame()), "IntelliJ IDEA") {
		t.Fatalf("the dropdown did not open:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	if s.settings.keymap.IsOpen() || s.settings.cfg.Keymap.Preset != "intellij" || !s.is(cmdKey('d'), mDuplicate) || s.is(cmdKey('p'), mGoToFile) {
		t.Fatalf("choice: open %v preset %q", s.settings.keymap.IsOpen(), s.settings.cfg.Keymap.Preset)
	}
	if !strings.Contains(frameText(d.Frame()), "IntelliJ IDEA (macOS) ▾") || !strings.Contains(s.shortcutChords(mGoToFile), "⇧⌘O") {
		t.Fatalf("the page did not follow:\n%s", frameText(d.Frame()))
	}
	press(setPrefix + keyKeymap)
	press(setPrefix + keyKeymap + ":option:0")
	if s.settings.cfg.Keymap.Preset != "" || !s.is(cmdKey('p'), mGoToFile) {
		t.Fatal("an option's click did not choose")
	}
	press(setPrefix + keyKeymap)
	press(setGroupPrefix + "editor") // what is under it does not get the press
	if s.settings.keymap.IsOpen() || s.settings.shownGroup() != "keyboard" {
		t.Fatalf("a press outside: open %v, group %q", s.settings.keymap.IsOpen(), s.settings.shownGroup())
	}
	press(setPrefix + keyKeymap)
	d.Send(key(flatte.KeyEscape))
	if s.settings.keymap.IsOpen() || s.settings.cfg.Keymap.Preset != "" {
		t.Fatalf("Escape: open %v, preset %q", s.settings.keymap.IsOpen(), s.settings.cfg.Keymap.Preset)
	}
}

func TestKeyLabel(t *testing.T) {
	t.Parallel()
	for want, k := range map[string]flatte.KeyEvent{
		"⌘S":     cmdKey('s'),
		"⌥⇧⌘D":   cmdKey('d', flatte.ModShift, flatte.ModAlt),
		"⌃⇥":     {Key: flatte.KeyTab, Mod: flatte.ModCtrl},
		"⌥Z":     {Key: flatte.KeyCharacter, Rune: 'z', Mod: flatte.ModAlt},
		"F5":     {Key: flatte.KeyF5},
		"⌘Space": {Key: flatte.KeyCharacter, Rune: ' ', Mod: flatte.ModSuper},
		"↑":      {Key: flatte.KeyUp},
		"?":      {Key: flatte.KeyUnknown},
	} {
		if got := keyLabel(k); got != want {
			t.Errorf("keyLabel(%+v) = %q, want %q", k, got, want)
		}
	}
}

func TestAppearanceModeFixesTheWindow(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	for mode, want := range map[string]flatte.Appearance{"": flatte.AppearanceUnknown, config.ModeLight: flatte.AppearanceLight, config.ModeDark: flatte.AppearanceDark} {
		s.settings.cfg.Appearance.Mode = mode
		if got := d.Frame().Appearance; got != want {
			t.Errorf("mode %q: frame appearance %d, want %d", mode, got, want)
		}
	}
	// The window then reports it, and terminals follow.
	d.Send(flatte.AppearanceEvent{Appearance: flatte.AppearanceLight})
	if s.appearance != flatte.AppearanceLight {
		t.Fatalf("appearance %d", s.appearance)
	}
}

func TestTabWidthSetsTheStops(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "editor")
	s := d.State()
	stops := func() int { // the open file's
		for _, f := range s.files {
			if f.ready() {
				return f.doc.Tabs().Width()
			}
		}
		return 0
	}
	clickID(t, d, kit.OptionID(setPrefix+keyTabWidth, 2))
	if stops() != 8 {
		t.Fatalf("tab width %d", stops())
	}
	clickID(t, d, kit.OptionID(setPrefix+keyTabWidth, 0))
	if stops() != 2 || s.settings.cfg.Editor.TabWidth != 2 {
		t.Fatalf("tab width %d (%d)", stops(), s.settings.cfg.Editor.TabWidth)
	}
	clickID(t, d, kit.OptionID(setPrefix+keyTabWidth, 1))
	if stops() != 4 || s.settings.cfg.Editor.TabWidth != 0 {
		t.Fatalf("the default is saved as itself: %d", s.settings.cfg.Editor.TabWidth)
	}
	// Loading a file's setting applies it.
	s.applySettings(config.Settings{Editor: config.Editor{TabWidth: 3}})
	if stops() != 3 {
		t.Fatalf("loaded tab width %d", stops())
	}
}

func TestLineNumbersAndCurrentLineCanBeOff(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	first := func() string {
		for _, l := range strings.Split(frameText(d.Frame()), "\n") {
			if strings.Contains(l, "line 1") {
				return l
			}
		}
		return ""
	}
	if !strings.Contains(first(), "  1   line") {
		t.Fatalf("numbered: %q", first())
	}
	x, _, _ := s.caretCell()
	s.settings.cfg.Editor.HideLineNumbers = true
	d.Settle()
	if strings.Contains(first(), "  1   line") || !strings.Contains(first(), "│   line 1") {
		t.Fatalf("unnumbered: %q", first())
	}
	if x2, _, _ := s.caretCell(); x2 != x-gutterWidth(s.currentFile().doc.Lines())+lineNumbersGutter {
		t.Fatalf("caret at %d, was %d", x2, x)
	}
	// A click in the text lands where it shows.
	x2, y2 := textAt(t, d, "line 2")
	d.Send(flatte.MouseEvent{X: x2 + 2, Y: y2, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: x2 + 2, Y: y2, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	if c := s.currentFile().doc.Cursor(); c.Line != 1 || c.Col != 2 {
		t.Fatalf("clicked to %+v", c)
	}
	p := palette(flatte.RenderContext{})
	if s.currentLine(p) == nil {
		t.Fatal("no current line by default")
	}
	s.settings.cfg.Editor.NoLineHighlight = true
	if s.currentLine(p) != nil {
		t.Fatal("current line drawn with the highlight off")
	}
}

func TestCursorStyleFollowsFocus(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	if d.Frame().CursorStyle != nil {
		t.Fatal("a default cursor is styled (the terminal's own is kept)")
	}
	s.settings.cfg.Editor.Cursor, s.settings.cfg.Terminal.Cursor = config.CursorBlock, config.CursorUnderline
	s.settings.cfg.Terminal.SteadyCursor = true
	if got := d.Frame().CursorStyle; got == nil || *got != (flatte.CursorStyle{Shape: flatte.CursorShapeBlock, Blink: true}) {
		t.Fatalf("editor: %+v", got)
	}
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	d.Settle()
	if s.focused() != PaneTerminal {
		t.Fatalf("focus %v", s.focused())
	}
	if got := d.Frame().CursorStyle; got == nil || *got != (flatte.CursorStyle{Shape: flatte.CursorShapeUnderline}) {
		t.Fatalf("terminal: %+v", got)
	}
	d.Send(cmdKey(','))
	d.Settle()
	if got := d.Frame().CursorStyle; got != nil {
		t.Fatalf("settings page: %+v", got)
	}
	if got := cursorStyleOf("", true); got == nil || *got != (flatte.CursorStyle{Shape: flatte.CursorShapeBar}) {
		t.Fatalf("a steady bar: %+v", got)
	}
}

// saveText types at the end of the cursor's line in the open file, saves
// it, and reads it back.
func saveText(t *testing.T, d *flatest.Driver[State], root, path, typed string) string {
	t.Helper()
	d.Send(key(flatte.KeyEnd))
	typeText(d, typed)
	d.Send(cmdKey('s'))
	d.Settle()
	b, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSaveTidiesWhenSet(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "docs/notes.md")
	s := d.State()
	// Off: saved as typed, without a final line break added.
	s.currentFile().openFile.doc.ReplaceText(buffer.NewFile([]string{"a"}, false, false, nil))
	if got := saveText(t, d, root, "docs/notes.md", "x  "); got != "ax  " {
		t.Fatalf("off: saved %q", got)
	}
	s.settings.cfg.Editor.TrimTrailingWhitespace, s.settings.cfg.Editor.FinalNewline = true, true
	if got := saveText(t, d, root, "docs/notes.md", " "); got != "ax\n" {
		t.Fatalf("on: saved %q", got)
	}
	if s.currentFile().doc.Dirty() {
		t.Fatal("dirty after a tidied save")
	}
	// The tidy is undone as its own step.
	d.Send(cmdKey('z'))
	if got := s.currentFile().doc.Text().FileString(); got != "ax   " {
		t.Fatalf("undo: %q", got)
	}
}

func TestAutoSaveAfterADelay(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "docs/notes.md")
	s := d.State()
	s.settings.cfg.Editor.AutoSave = config.AutoSaveDelay
	s.settings.cfg.Editor.TrimTrailingWhitespace = true
	typeText(d, "ab ")
	d.Advance(autoSaveDelay / 2)
	typeText(d, "c ") // typing again waits again
	d.Advance(autoSaveDelay / 2)
	d.Settle()
	if !s.currentFile().doc.Dirty() {
		t.Fatal("saved while typing")
	}
	d.Advance(autoSaveDelay)
	d.Settle()
	b, _ := os.ReadFile(filepath.Join(root, "docs", "notes.md"))
	if s.currentFile().doc.Dirty() || !strings.HasPrefix(string(b), "ab c ") {
		t.Fatalf("not saved (or trimmed while typing): dirty %v %q", s.currentFile().doc.Dirty(), b)
	}
	// Off: nothing pending saves.
	typeText(d, "z")
	clickSettingsOption(t, d, keyAutoSave, 0)
	d.Advance(2 * autoSaveDelay)
	d.Settle()
	if !s.currentFile().doc.Dirty() {
		t.Fatal("saved after auto-save was turned off")
	}
}

// clickSettingsOption picks option i of choice key on the Settings page,
// and goes back to the file.
func clickSettingsOption(t *testing.T, d *flatest.Driver[State], key string, i int) {
	t.Helper()
	s := d.State()
	back := s.currentFile().path
	d.Send(cmdKey(','))
	s.settings.group = "editor"
	d.Resize(settingsW, settingsH)
	d.Settle()
	clickID(t, d, kit.OptionID(setPrefix+key, i))
	if _, ok := onScreen(d)[setPrefix+key+resetSuffix]; ok == (i == 0) {
		t.Fatalf("option %d of %s not taken", i, key)
	}
	s.open(back, flatte.Effects[State]{})
	d.Settle()
}

func TestAutoSaveOnFocusChange(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "docs/notes.md")
	s := d.State()
	s.settings.cfg.Editor.AutoSave = config.AutoSaveFocus
	disk := func() string { b, _ := os.ReadFile(filepath.Join(root, "docs", "notes.md")); return string(b) }
	typeText(d, "one")
	d.Advance(time.Minute)
	d.Settle()
	if !s.currentFile().doc.Dirty() {
		t.Fatal("saved without a focus change")
	}
	d.Send(flatte.FocusEvent{Focused: false}) // the window goes to the back
	d.Settle()
	if s.currentFile().doc.Dirty() || !strings.HasPrefix(disk(), "one") {
		t.Fatalf("window: dirty %v %q", s.currentFile().doc.Dirty(), disk())
	}
	typeText(d, "two")
	d.Send(flatte.MenuEvent{ID: mNewTerm}) // focus to a terminal
	d.Settle()
	if s.currentFile().doc.Dirty() || !strings.HasPrefix(disk(), "onetwo") {
		t.Fatalf("terminal: dirty %v %q", s.currentFile().doc.Dirty(), disk())
	}
	d.Send(flatte.MenuEvent{ID: mToggleTerm})
	s.focus.Select(int(PaneEditor))
	typeText(d, "three")
	f := s.currentFile()
	d.Send(cmdKey(',')) // another tab shows
	d.Settle()
	if f.doc.Dirty() || !strings.HasPrefix(disk(), "onetwothree") {
		t.Fatalf("tab: dirty %v %q", f.doc.Dirty(), disk())
	}
}

func TestHiddenFilesAndGitignored(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "files")
	s := d.State()
	visible := func(id string) bool {
		for _, r := range s.tree.VisibleRows() {
			if r.ID == id {
				return true
			}
		}
		return false
	}
	if !visible("logo.bin") || !visible("long.txt") {
		t.Fatal("the fixture's files are not in the tree")
	}
	// A pattern typed and added hides matching names, and is saved.
	clickID(t, d, setPrefix+keyHideAdd)
	typeText(d, "*.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if visible("long.txt") || !visible("logo.bin") || !sameStrings(s.settings.cfg.Files.Hide, "*.txt") {
		t.Fatalf("hide *.txt: %v", s.settings.cfg.Files.Hide)
	}
	for _, c := range s.quickFiles().all()() {
		if strings.HasSuffix(c.path, ".txt") {
			t.Fatalf("Go to File lists hidden %s", c.path)
		}
	}
	// A bad pattern is said so and not added.
	clickID(t, d, setPrefix+keyHideAdd)
	typeText(d, "[")
	clickID(t, d, setPrefix+keyHideAdd+addSuffix)
	if len(s.settings.cfg.Files.Hide) != 1 || !strings.Contains(s.notice, "Not a pattern") {
		t.Fatalf("bad pattern: %v %q", s.settings.cfg.Files.Hide, s.notice)
	}
	// Remove shows them again.
	clickID(t, d, setPrefix+keyHidePattern+":0")
	if !visible("long.txt") || len(s.settings.cfg.Files.Hide) != 0 {
		t.Fatalf("removed: %v", s.settings.cfg.Files.Hide)
	}
	// Gitignored files show, dimmed, unless turned off.
	clickID(t, d, setPrefix+keyShowIgnored)
	if visible("logo.bin") {
		t.Fatal("a gitignored file shows with them off")
	}
	clickID(t, d, setPrefix+keyShowIgnored)
	if !visible("logo.bin") {
		t.Fatal("gitignored files did not come back")
	}
}

func sameStrings(in []string, want ...string) bool { return reflect.DeepEqual(in, want) }

func TestHiddenBy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pats []string
		path string
		want bool
	}{
		{[]string{"*.log"}, "a/b/x.log", true},
		{[]string{"*.log"}, "a/x.log/y", false},
		{[]string{".DS_Store"}, ".DS_Store", true},
		{[]string{"build/out"}, "src/build/out", true},
		{[]string{"build/out"}, "out", false},
		{[]string{"/build/"}, "build", true},
		{[]string{" ", "["}, "x", false},
		{nil, "x", false},
	} {
		if got := hiddenBy(tc.pats, tc.path); got != tc.want {
			t.Errorf("hiddenBy(%q, %q) = %v", tc.pats, tc.path, got)
		}
	}
}

func TestGitColorsCanBeOff(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.gitStates = map[string]vcs.FileState{"long.txt": vcs.FileModified}
	c, _ := gitColor(vcs.FileModified)
	changed := layout.TextStyle{Color: c}
	if rows := s.treeRowNodes(false, true); !rowHasStyle(rows, "tree:long.txt", changed) {
		t.Fatal("a changed file is not in its change's color")
	}
	s.settings.cfg.Files.NoGitColors = true
	rows := s.treeRowNodes(false, true)
	if rowHasStyle(rows, "tree:long.txt", changed) {
		t.Fatal("in its change's color with the colors off")
	}
	if !rowHasStyle(rows, "tree:long.txt", layout.TextStyle{Color: layout.ColorSecondary}) {
		t.Fatal("no plain name and letter")
	}
}

func TestTerminalStartsWhereSet(t *testing.T) {
	t.Parallel()
	runs, start := fakeStart(t)
	home := t.TempDir()
	homeOption := func(d *deps) { d.homeDir = func() (string, error) { return home, nil } }
	d, root := editing(t, "docs/notes.md", start, homeOption)
	s := d.State()
	for _, tc := range []struct{ startIn, want string }{
		{"", s.project()},
		{config.StartFileFolder, filepath.Join(root, "docs")},
		{config.StartHome, home},
	} {
		s.settings.cfg.Terminal.StartIn = tc.startIn
		d.Send(flatte.MenuEvent{ID: mNewTerm})
		d.Settle()
		if got := (*runs)[len(*runs)-1][0]; got != tc.want {
			t.Errorf("start in %q: %s, want %s", tc.startIn, got, tc.want)
		}
	}
	// No file shown: the project's.
	s.settings.cfg.Terminal.StartIn = config.StartFileFolder
	d.Send(cmdKey(','))
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	d.Settle()
	if got := (*runs)[len(*runs)-1][0]; got != s.project() {
		t.Errorf("no file: %s", got)
	}
}

// A folder gone from disk (the shown file's, deleted meanwhile) starts
// the shell in the project instead: a program cannot start in a missing
// folder, and the error would name the shell, not the folder.
func TestTerminalStartsInTheProjectWhenTheFolderIsGone(t *testing.T) {
	t.Parallel()
	runs, start := fakeStart(t)
	d, root := editing(t, "docs/notes.md", start)
	s := d.State()
	s.settings.cfg.Terminal.StartIn = config.StartFileFolder
	if err := os.RemoveAll(filepath.Join(root, "docs")); err != nil {
		t.Fatal(err)
	}
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	d.Settle()
	if got := (*runs)[len(*runs)-1][0]; got != s.rootAbs() {
		t.Fatalf("started in %s, want %s", got, s.rootAbs())
	}
}

func TestTerminalBell(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	app := App(testState(t, root))
	var fx flatte.Effects[State] // the loop's, as a terminal's output fold has it
	handle := app.Handle
	app.Handle = func(s *State, ev flatte.Event, f flatte.Effects[State]) { fx = f; handle(s, ev, f) }
	d := flatest.Start(app, 120)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	d.Settle()
	tm := s.terms.current()
	output := func(b string) {
		if tm.feed([]byte(b)) {
			s.ring(tm, fx)
		}
	}
	output("x\a")
	if tm.flash != nil || d.Beeps() != 0 {
		t.Fatal("the bell did something while set to none")
	}
	s.settings.cfg.Terminal.Bell = config.BellSound
	output("\a")
	if d.Beeps() != 1 {
		t.Fatalf("beeps %d", d.Beeps())
	}
	if tm.feed([]byte("no bell")) {
		t.Fatal("a bell reported twice")
	}
	s.settings.cfg.Terminal.Bell = config.BellVisual
	output("\a")
	if tm.flash == nil || d.Beeps() != 1 {
		t.Fatal("no flash")
	}
	// The flash draws the whole screen as selected, and ends by itself.
	if !strings.Contains(tm.screen.RenderBack(0, term.Span{From: tm.screen.At(0, 0, 0), To: tm.screen.At(0, 1, 0)}, color.Black), "x") {
		t.Fatal("screen lost its text")
	}
	frame := frameText(d.Frame())
	d.Advance(bellFlash)
	d.Settle()
	if tm.flash != nil {
		t.Fatal("the flash did not end")
	}
	if frame == "" {
		t.Fatal("no frame while flashing")
	}
}

// scrollToShow wheels the settings page down, as a user would, until the
// node id lies inside the window, with room for a few rows under it (a
// choice's popup).
func scrollToShow(t *testing.T, d *flatest.Driver[State], id string) {
	t.Helper()
	for range 40 {
		if r, ok := onScreen(d)[id]; ok && r.Y >= 0 && r.Y+r.H+4 <= d.State().frameH {
			return
		}
		wheelOver(t, d, idSettingsView, flatte.MouseWheelDown)
		d.Settle()
	}
	t.Fatalf("%s did not scroll into view:\n%s", id, frameText(d.Frame()))
}

// Each language has its own Format on save switch under Languages: it
// shows what the setting makes of it, a press overrides it (saved), and a
// press that agrees with the setting again drops the override.
func TestFormatOnSaveSwitchPerLanguage(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d, _ := onSettings(t, "languages", settingsAt(path))
	s := d.State()
	goSwitch := setPrefix + keyFormatOnSave + ":go"
	d.Send(flatte.MenuEvent{ID: mFind})
	typeText(d, "format")
	d.Settle()
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Go") || !strings.Contains(frame, "Format on save") {
		t.Fatalf("the search for format lacks the rows:\n%s", frame)
	}
	d.Send(key(flatte.KeyEscape))
	s.settings.query.Value = ""
	d.Settle()
	scrollToShow(t, d, goSwitch)
	clickID(t, d, goSwitch)
	if got := s.settings.cfg.Editor.FormatOnSaveLanguages; !got["go"] || len(got) != 1 {
		t.Fatalf("overrides = %v, want Go on", got)
	}
	if got := saved(t, path).Editor.FormatOnSaveLanguages; !got["go"] {
		t.Fatalf("saved overrides = %v", got)
	}
	if !s.settings.cfg.Editor.FormatsOnSave("go") || s.settings.cfg.Editor.FormatsOnSave("python") {
		t.Fatal("Go alone is formatted")
	}
	clickID(t, d, goSwitch) // off again: the setting's own choice, no override
	if got := s.settings.cfg.Editor.FormatOnSaveLanguages; len(got) != 0 {
		t.Fatalf("overrides = %v, want none", got)
	}
	clickID(t, d, goSwitch)
	clickID(t, d, setPrefix+keyFormatOnSave+":go"+resetSuffix)
	if len(s.settings.cfg.Editor.FormatOnSaveLanguages) != 0 {
		t.Fatalf("reset left %v", s.settings.cfg.Editor.FormatOnSaveLanguages)
	}
}

// Typing over the commands' tree goes to the next command named so, as a
// native outline's type-ahead does.
func TestShortcutTreeTypeAhead(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "keyboard")
	s := d.State()
	tree := &s.settings.shortcuts
	d.Send(key(flatte.KeyDown))
	label := func() string {
		for _, r := range tree.VisibleRows() {
			if r.ID == tree.CursorID() {
				return r.Label
			}
		}
		return ""
	}
	for _, r := range "dup" {
		d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r})
	}
	if !strings.HasPrefix(strings.ToLower(label()), "dup") {
		t.Fatalf("typing dup: cursor on %q", label())
	}
}
