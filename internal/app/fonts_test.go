package app

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lunguini/penne/internal/fonts"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/window"
)

// testFonts is the system's font families as the font tests see them.
var testFonts = []window.FontFamily{
	{Name: "Arial"},
	{Name: "Fira Code", Monospace: true},
	{Name: "Helvetica"},
	{Name: "Menlo", Monospace: true},
}

// fakeFonts makes fams the installed font families and counts the reads.
func fakeFonts(t *testing.T, fams []window.FontFamily) (*atomic.Int32, testOption, func([]window.FontFamily)) {
	t.Helper()
	var reads atomic.Int32
	items := append([]window.FontFamily(nil), fams...)
	option := func(d *deps) {
		d.installedFonts = func() []window.FontFamily {
			reads.Add(1)
			return append([]window.FontFamily(nil), items...)
		}
	}
	set := func(next []window.FontFamily) { items = append([]window.FontFamily(nil), next...) }
	return &reads, option, set
}

// fontSettings opens Settings with the fonts read, the page all in view.
func fontSettings(t *testing.T, options ...testOption) *flatest.Driver[State] {
	t.Helper()
	d, _ := editing(t, "long.txt", options...)
	d.Send(cmdKey(','))
	d.Resize(120, 72)
	d.Settle()
	return d
}

// fontNames is the picker's rows, by family ("" the system's), in order.
func fontNames(s *State) []string {
	p := &s.settings.fontPick
	out := make([]string, len(p.hits))
	for i, h := range p.hits {
		out[i] = p.items[h].name
	}
	return out
}

// Kept serial: the terminal test host shares one cell palette.
func TestCodeFontPickerListsMonospacedFamilies(t *testing.T) {
	path := freshSettings(t)
	_, fontOption, _ := fakeFonts(t, testFonts)
	d := fontSettings(t, settingsAt(path), fontOption)
	s := d.State()
	s.settings.group = "editor"
	d.Settle()
	nth(t, d, "System monospaced ▾", 0)
	if s.activeOverlay() != overlayFont || s.settings.fontPick.key != keyCodeFont {
		t.Fatalf("no code font picker:\n%s", frameText(d.Frame()))
	}
	if got := strings.Join(fontNames(s), ","); got != ",Fira Code,Menlo" {
		t.Fatalf("rows %q, want the system's then the monospaced families", got)
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "✓  System monospaced") || strings.Contains(frame, "Arial") {
		t.Fatalf("the current one is not marked, or a proportional family shows:\n%s", frame)
	}
	// Show all: monospaced first, then the rest.
	nth(t, d, "Show all fonts", 0)
	if got := strings.Join(fontNames(s), ","); got != ",Fira Code,Menlo,Arial,Helvetica" {
		t.Fatalf("all rows %q", got)
	}
	// Filtering keeps that order and matches loosely.
	typeText(d, "c")
	if got := strings.Join(fontNames(s), ","); got != ",Fira Code,Helvetica" {
		t.Fatalf("filtered rows %q", got)
	}
	d.Send(key(flatte.KeyBackspace))
	typeText(d, "lv")
	if got := strings.Join(fontNames(s), ","); got != "Helvetica" {
		t.Fatalf("filtered rows %q, want Helvetica", got)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.activeOverlay() != overlayNone {
		t.Fatal("the picker stayed open")
	}
	if th := d.Frame().Theme; th == nil || th.MonoFont != "Helvetica" {
		t.Fatalf("code font not applied: %+v", th)
	}
	if c, err := loadSettingsForTest(path); err != nil || c.Appearance.CodeFont != "Helvetica" || c.Appearance.Font != "" {
		t.Fatalf("saved %+v %v", c.Appearance, err)
	}
	if !strings.Contains(frameText(d.Frame()), "Helvetica ▾") {
		t.Fatalf("the control does not show the choice:\n%s", frameText(d.Frame()))
	}
	// Opened again: the choice is marked and under the cursor, and the
	// list is read again (a family installed since shows).
	nth(t, d, "Helvetica ▾", 0)
	if p := s.settings.fontPick; !p.all || p.items[p.hits[p.cursor]].name != "Helvetica" {
		t.Fatalf("cursor on %q (all %v)", fontNames(s)[p.cursor], p.all)
	}
	if !strings.Contains(frameText(d.Frame()), "✓  Helvetica") {
		t.Fatalf("the current one is not marked:\n%s", frameText(d.Frame()))
	}
}

// Kept serial: the terminal test host shares one cell palette.
func TestInterfaceFontPickerKeyboardAndMouse(t *testing.T) {
	path := freshSettings(t)
	_, fontOption, _ := fakeFonts(t, testFonts)
	d := fontSettings(t, settingsAt(path), fontOption)
	s := d.State()
	nth(t, d, "System ▾", 0)
	if s.settings.fontPick.key != keyFont || strings.Contains(frameText(d.Frame()), "Show all fonts") {
		t.Fatalf("not the interface font's picker:\n%s", frameText(d.Frame()))
	}
	if got := strings.Join(fontNames(s), ","); got != ",Arial,Fira Code,Helvetica,Menlo" {
		t.Fatalf("rows %q, want the system's then every family by name", got)
	}
	if s.settings.fontPick.cursor != 0 {
		t.Fatalf("cursor %d, want on the system font", s.settings.fontPick.cursor)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'k', Mod: flatte.ModCtrl})
	d.Send(key(flatte.KeyPageDown))
	if p := s.settings.fontPick; p.cursor != 4 {
		t.Fatalf("cursor %d after down, down, up, page down; want 4 (the last)", p.cursor)
	}
	d.Send(key(flatte.KeyPageUp))
	if p := s.settings.fontPick; p.cursor != 0 {
		t.Fatalf("cursor %d after page up", p.cursor)
	}
	// Escape leaves the setting as it was.
	d.Send(key(flatte.KeyEscape))
	if s.activeOverlay() != overlayNone || s.settings.cfg.Appearance.Font != "" {
		t.Fatalf("escape: overlay %v font %q", s.activeOverlay(), s.settings.cfg.Appearance.Font)
	}
	// A press outside closes it, also unchanged.
	nth(t, d, "System ▾", 0)
	nth(t, d, "Translucency", 0)
	if s.activeOverlay() != overlayNone || s.settings.cfg.Appearance.Font != "" {
		t.Fatalf("press outside: overlay %v font %q", s.activeOverlay(), s.settings.cfg.Appearance.Font)
	}
	// A click on a row chooses it.
	nth(t, d, "System ▾", 0)
	nth(t, d, "Fira Code", 0)
	if s.activeOverlay() != overlayNone || s.settings.cfg.Appearance.Font != "Fira Code" {
		t.Fatalf("click: overlay %v font %q", s.activeOverlay(), s.settings.cfg.Appearance.Font)
	}
	if c, _ := loadSettingsForTest(path); c.Appearance.Font != "Fira Code" {
		t.Fatalf("saved %+v", c.Appearance)
	}
	if th := d.Frame().Theme; th == nil || th.Font != "Fira Code" || th.MonoFont != fonts.Mono {
		t.Fatalf("interface font not applied: %+v", th)
	}
	// And the system's row goes back to the default.
	nth(t, d, "Fira Code ▾", 0)
	nth(t, d, "  System", 0)
	if c, _ := loadSettingsForTest(path); c.Appearance.Font != "" || d.Frame().Theme != nil {
		t.Fatalf("back to the system font: saved %+v", c.Appearance)
	}
}

func TestFontPickerScrollsAndFiltersToNothing(t *testing.T) {
	t.Parallel()
	var many []window.FontFamily
	for _, c := range "ABCDEFGHIJKLMNOPQRST" {
		many = append(many, window.FontFamily{Name: "Font " + string(c)})
	}
	_, fontOption, _ := fakeFonts(t, many)
	d := fontSettings(t, fontOption)
	s := d.State()
	nth(t, d, "System ▾", 0)
	p := &s.settings.fontPick
	if strings.Contains(frameText(d.Frame()), "Font T") {
		t.Fatal("all rows shown at once")
	}
	r := s.rects[idFontPanel]
	for range 10 {
		d.Send(flatte.MouseEvent{X: r.X + 3, Y: r.Y + 4, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	}
	if p.top != len(p.hits)-fontRows || !strings.Contains(frameText(d.Frame()), "Font T") || p.cursor != 0 {
		t.Fatalf("wheel: top %d cursor %d", p.top, p.cursor)
	}
	d.Send(key(flatte.KeyDown)) // the cursor comes back into view
	if p.cursor != 1 || p.top != 1 {
		t.Fatalf("down after the wheel: cursor %d top %d", p.cursor, p.top)
	}
	typeText(d, "zz")
	if len(p.hits) != 0 || !strings.Contains(frameText(d.Frame()), "No matching fonts") {
		t.Fatalf("filtered to nothing: %v\n%s", fontNames(s), frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter)) // nothing to choose: closes, unchanged
	if s.activeOverlay() != overlayNone || s.settings.cfg.Appearance.Font != "" {
		t.Fatalf("enter on nothing: overlay %v font %q", s.activeOverlay(), s.settings.cfg.Appearance.Font)
	}
}

// Kept serial: the terminal test host shares one cell palette.
func TestMissingFontWarnsAndStaysSaved(t *testing.T) {
	path := freshSettings(t)
	writeSettings(t, path, `{"appearance":{"font":"Gone Sans","codeFont":"menlo"}}`)
	reads, fontOption, setFonts := fakeFonts(t, testFonts)
	d, _ := editing(t, "long.txt", settingsAt(path), fontOption)
	// A font is set, so the list is read at startup: the window falls back
	// for the missing family at once, and names the installed one as set.
	if reads.Load() != 1 {
		t.Fatalf("fonts read %d times at startup, want once", reads.Load())
	}
	if th := d.Frame().Theme; th == nil || th.Font != "" || th.MonoFont != "menlo" {
		t.Fatalf("theme %+v, want the system font for the missing family", th)
	}
	d.Send(cmdKey(','))
	d.Resize(120, 72)
	d.Settle()
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "Not installed, using System") || !strings.Contains(frame, "Gone Sans ▾") {
		t.Fatalf("no warning for the missing interface family:\n%s", frame)
	}
	d.State().settings.group = "editor"
	d.Settle()
	frame = frameText(d.Frame())
	if strings.Contains(frame, "Not installed") || !strings.Contains(frame, "menlo ▾") {
		t.Fatalf("the installed code family is not shown as set:\n%s", frame)
	}
	// The picker marks the installed family whatever its case.
	nth(t, d, "menlo ▾", 0)
	if !strings.Contains(frameText(d.Frame()), "✓  Menlo") {
		t.Fatalf("Menlo not marked:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))
	// Other settings save it as it is (a switch in the editor group).
	d.State().settings.group = "editor"
	d.Settle()
	nth(t, d, "[○ ]", 0)
	if c, _ := loadSettingsForTest(path); c.Appearance.Font != "Gone Sans" || c.Appearance.CodeFont != "menlo" {
		t.Fatalf("saved %+v", c.Appearance)
	}
	// Installed later: the next read clears the warning.
	setFonts(append(append([]window.FontFamily(nil), testFonts...), window.FontFamily{Name: "Gone Sans"}))
	d.State().settings.group = "appearance"
	d.Settle()
	nth(t, d, "Gone Sans ▾", 0)
	d.Send(key(flatte.KeyEscape))
	if strings.Contains(frameText(d.Frame()), "Not installed") {
		t.Fatalf("still warned:\n%s", frameText(d.Frame()))
	}
	if th := d.Frame().Theme; th == nil || th.Font != "Gone Sans" {
		t.Fatalf("theme %+v", th)
	}
}

// TestFontFieldsWithoutAFontList: where the fonts cannot be listed (a
// terminal off macOS), the settings stay typed names, and nothing warns.
// Kept serial: the terminal test host shares one cell palette.
func TestFontFieldsWithoutAFontList(t *testing.T) {
	path := freshSettings(t)
	reads, fontOption, _ := fakeFonts(t, nil)
	d, _ := editing(t, "long.txt", settingsAt(path), fontOption)
	if reads.Load() != 0 {
		t.Fatalf("fonts read %d times at startup with none set", reads.Load())
	}
	s := d.State()
	d.Send(cmdKey(','))
	d.Resize(120, 72)
	d.Settle()
	if reads.Load() != 1 {
		t.Fatalf("fonts read %d times, want once on opening Settings", reads.Load())
	}
	if strings.Contains(frameText(d.Frame()), "System ▾") {
		t.Fatalf("a picker without fonts:\n%s", frameText(d.Frame()))
	}
	typeInto(d, keyCodeFont, "Iosevka")
	if c, _ := loadSettingsForTest(path); c.Appearance.CodeFont != "Iosevka" || s.activeOverlay() != overlayNone {
		t.Fatalf("saved %+v", c.Appearance)
	}
	if strings.Contains(frameText(d.Frame()), "Not installed") {
		t.Fatal("warned with no list to check against")
	}
	if th := d.Frame().Theme; th == nil || th.MonoFont != "Iosevka" {
		t.Fatalf("theme %+v", th)
	}
}

// TestFontsArriveWhileTyping: a field being typed in when the list arrives
// is committed, not left with the keyboard under a picker's button.
// Kept serial: the terminal test host shares one cell palette.
func TestFontsArriveWhileTyping(t *testing.T) {
	path := freshSettings(t)
	_, fontOption, _ := fakeFonts(t, testFonts)
	d, _ := editing(t, "long.txt", settingsAt(path), fontOption)
	s := d.State()
	s.settings.field = keyFont
	s.settings.font.InsertText("Arial")
	d.Send(cmdKey(','))
	d.Settle()
	if s.settings.field != keySettingsSearch || s.settings.cfg.Appearance.Font != "Arial" {
		t.Fatalf("field %q font %q", s.settings.field, s.settings.cfg.Appearance.Font)
	}
	if c, _ := loadSettingsForTest(path); c.Appearance.Font != "Arial" {
		t.Fatalf("saved %+v", c.Appearance)
	}
}

func TestFontRanking(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		key, query string
		all        bool
		want       string
	}{
		{keyFont, "", false, ",Arial,Fira Code,Helvetica,Menlo"},
		{keyFont, "", true, ",Arial,Fira Code,Helvetica,Menlo"}, // all is the code font's
		{keyCodeFont, "", false, ",Fira Code,Menlo"},
		{keyCodeFont, "", true, ",Fira Code,Menlo,Arial,Helvetica"},
		{keyCodeFont, "sys", false, ""},
		{keyCodeFont, "c", true, ",Fira Code,Helvetica"},
		{keyCodeFont, "c", false, ",Fira Code"},
		{keyFont, "ar", false, "Arial"},
		{keyFont, "MENLO", false, "Menlo"},
	} {
		p := fontPicker{key: tc.key, all: tc.all}
		p.query.InsertText(tc.query)
		p.rank(testFonts)
		names := make([]string, len(p.hits))
		for i, h := range p.hits {
			names[i] = p.items[h].name
		}
		if got := strings.Join(names, ","); got != tc.want {
			t.Errorf("%s %q all=%v: %q, want %q", tc.key, tc.query, tc.all, got, tc.want)
		}
	}
}

// Penne ships its code and terminal font: a window draws in it whatever
// the Mac has, and the pickers list it; a terminal keeps its own look.
func TestTheShippedFontIsTheDefault(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	if th := s.settings.frameTheme(true); th == nil || th.MonoFont != fonts.Mono || th.TerminalFont != "" {
		t.Fatalf("a window's default design: %+v", th)
	}
	if th := s.settings.frameTheme(false); th != nil {
		t.Fatal("a terminal was given a design")
	}
	got := withShipped([]window.FontFamily{{Name: "Menlo", Monospace: true}, {Name: "Arial"}})
	if len(got) != 3 || got[1].Name != fonts.Mono || !got[1].Monospace {
		t.Fatalf("families with the shipped one: %+v", got)
	}
	if len(withShipped(nil)) != 0 {
		t.Fatal("an empty list (fonts typed) gained an entry")
	}
	if !(fontList{families: got}).installed("fira code") {
		t.Fatal("the shipped font reads as missing")
	}
	if len(fonts.Files()) != 2 || !strings.Contains(fonts.License, "SIL Open Font License") {
		t.Fatal("the fonts or their license are not shipped")
	}
}
