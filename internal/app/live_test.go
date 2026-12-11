package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/livemd"
	"github.com/lunguini/penne/internal/markdown"
	"github.com/lunguini/penne/internal/restore"
)

// mdToggleKey is Markdown Live's chord (⇧⌘V).
var mdToggleKey = cmdKey('v', flatte.ModShift)

const mdText = "# Read Me\n\nSome **bold** words and a [site](https://example.com/docs).\n\nSee [the notes](notes.md) too.\n\n## Usage\n\n- one\n- [ ] task\n- [x] done\n\n> quote **q**\n\n```go\nx := 1\n```\n"

// shown is the frame's text, styles stripped (a ticked task's strike
// nests its own escapes, which the frame cleaner leaves).
func shown(d *flatest.Driver[State]) string { return ansi.Strip(frameText(d.Frame())) }

// openMarkdown starts the app on a workspace of files with path open in
// the editor, live.
func openMarkdown(t *testing.T, files map[string]string, path string, options ...testOption) *flatest.Driver[State] {
	t.Helper()
	d := launch(t, restoreRoot(t, files), options...)
	selectPath(t, d, path)
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if !d.State().currentFile().ready() {
		t.Fatalf("%s did not open", path)
	}
	return d
}

// A Markdown tab opens live: the file reads as it renders, markers hidden
// everywhere but the caret's line, and ⇧⌘V shows the plain source.
func TestMarkdownOpensLiveAndTogglesSource(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText, "notes.md": "# Notes\n"}, "README.md")
	s := d.State()
	if !s.liveShown() {
		t.Fatal("a Markdown file should open live")
	}
	frame := shown(d)
	for _, want := range []string{"# Read Me", "Some bold words and a site.", "• one", "• ☐ task", "• ☑ done", "│ quote q", "x := 1", "M↓"} {
		if !strings.Contains(frame, want) {
			t.Errorf("live frame lacks %q:\n%s", want, frame)
		}
	}
	for _, not := range []string{"**bold**", "[site]", "```go", "[ ] task"} {
		if strings.Contains(frame, not) {
			t.Errorf("live frame shows marker %q:\n%s", not, frame)
		}
	}
	d.Send(key(flatte.KeyDown))
	d.Settle()
	if frame = shown(d); strings.Contains(frame, "# Read Me") || !strings.Contains(frame, "Read Me") {
		t.Fatalf("the heading's # should hide once the caret leaves its line:\n%s", frame)
	}
	if item := s.markdownItem(); !item.Checked || item.Disabled {
		t.Errorf("the menu item should be ticked: %+v", item)
	}
	d.Send(mdToggleKey)
	d.Settle()
	if frame = shown(d); s.liveShown() || !strings.Contains(frame, "# Read Me") || !strings.Contains(frame, "**bold**") || !strings.Contains(frame, "```go") {
		t.Fatalf("⇧⌘V should show the source:\n%s", frame)
	}
	clickTarget(t, d, idMarkdownToggle)
	d.Settle()
	if !s.liveShown() {
		t.Fatal("the tab's button should show the file live again")
	}
}

func TestMarkdownSourceSettingAndRememberedMode(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.md": mdText, "b.md": mdText}))
	s := d.State()
	selectPath(t, d, "a.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(mdToggleKey)
	d.Settle() // source
	w := s.snapshot()
	if len(w.Panes) != 1 || len(w.Panes[0].Tabs) != 1 || !w.Panes[0].Tabs[0].Source {
		t.Fatalf("the kept state should say the tab is source: %+v", w.Panes)
	}
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.md": mdText})
	abs, _ := filepath.Abs(root)
	if err := restore.Save(dir, abs, restore.Workspace{Panes: []restore.Pane{{Path: "a.md", Tabs: []restore.Tab{{Path: "a.md"}}}}}); err != nil { // as kept before Markdown tabs were live
		t.Fatal(err)
	}
	again := launch(t, root, stateAt(dir))
	if !again.State().liveShown() || !strings.Contains(shown(again), "• one") {
		t.Fatalf("a Markdown tab kept without source should come back live:\n%s", shown(again))
	}
	// The setting opens new Markdown tabs as source.
	s.settings.cfg.Editor.MarkdownSource = true
	s.focus.Select(int(PaneTree))
	selectPath(t, d, "b.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != "b.md" || s.liveShown() || !strings.Contains(shown(d), "**bold**") {
		t.Fatalf("with Open Markdown as source on, a Markdown file opens as source: %+v", s.activePane().tabs)
	}
	if item := s.markdownItem(); item.Checked || item.Disabled {
		t.Errorf("menu item for a source tab: %+v", item)
	}
}

// Turning "Open Markdown as source" on in Settings shows the Markdown tabs
// already open as source too, in every pane, and its reset shows them live
// again: the setting is how Markdown shows, not only how it opens.
func TestMarkdownSourceSettingSwitchesOpenTabs(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d := openMarkdown(t, map[string]string{"a.md": mdText, "b.md": mdText}, "a.md", settingsAt(path))
	s := d.State()
	d.Send(cmdKey('\\'))
	d.Settle()
	d.Send(cmdKey('p'))
	typeText(d, "b.md")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "b.md to load", func(s *State) bool { return s.currentFile().ready() && s.currentFile().path == "b.md" })
	if len(s.panes) != 2 || !s.liveShown() || !s.paneView(0).live() {
		t.Fatalf("two live Markdown panes: %d panes, live %v %v", len(s.panes), s.paneView(0).live(), s.liveShown())
	}
	d.Send(cmdKey(','))
	s.showGroup("editor", flatte.Effects[State]{})
	d.Resize(settingsW, settingsH)
	d.Settle()
	clickID(t, d, setPrefix+keyMarkdownSource)
	if !s.settings.cfg.Editor.MarkdownSource || !saved(t, path).Editor.MarkdownSource {
		t.Fatal("the setting was not turned on and saved")
	}
	for i := range s.panes {
		for _, tab := range s.panes[i].tabs {
			if isMarkdown(tab.path) && tab.live {
				t.Errorf("pane %d's %s stayed live with the setting on", i, tab.path)
			}
		}
	}
	clickID(t, d, setPrefix+keyMarkdownSource+resetSuffix)
	for i := range s.panes {
		for _, tab := range s.panes[i].tabs {
			if isMarkdown(tab.path) && !tab.live {
				t.Errorf("pane %d's %s stayed source after the reset", i, tab.path)
			}
		}
	}
}

// A file just over the on-loop parse's limit with its line endings, and
// within it without them, still renders live once opened: its parse runs
// off the loop and lands.
func TestMarkdownNearTheParseLimitRendersLive(t *testing.T) {
	t.Parallel()
	text := "# Top\n\n" + strings.Repeat("filler\n", markdownSyncLimit/len("filler\n")+1)
	if n := buffer.FromString(text).Len(); n > markdownSyncLimit || len(text) <= markdownSyncLimit {
		t.Fatalf("%d bytes without line endings, %d with: not astride the limit", n, len(text))
	}
	d := openMarkdown(t, map[string]string{"a.md": text}, "a.md")
	f := d.State().currentFile().openFile
	waitFor(t, d, "the parse", func(*State) bool { return f.decoration() != nil })
}

// Editing works on the source: typing into a hidden line lands on its
// bytes, and the text round-trips byte for byte.
func TestMarkdownTypingEditsTheSource(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText}, "README.md")
	s := d.State()
	for range 2 {
		d.Send(key(flatte.KeyDown))
	}
	d.Send(key(flatte.KeyEnd))
	d.Settle()
	typeText(d, " More")
	d.Settle()
	loaded := strings.TrimSuffix(mdText, "\n") // the buffer's final line break is its own line
	want := strings.Replace(loaded, "docs).", "docs). More", 1)
	if got := s.currentFile().doc.Text().String(); got != want {
		t.Fatalf("text = %q\nwant %q", got, want)
	}
	if frame := shown(d); !strings.Contains(frame, "site. More") || strings.Contains(frame, "[site]") {
		t.Errorf("the caret's line, off the link, does not keep it rendered:\n%s", frame)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if s.currentFile().doc.Text().String() != loaded {
		t.Fatal("undo did not restore the text byte for byte")
	}
	// A click just past a hidden marker puts the caret after its bytes: the
	// space after the closing ** is where the caret lands, and ⌫ there
	// removes a *.
	d.Send(key(flatte.KeyUp))
	d.Settle()
	clickText(t, d, " words", 0, 0, flatte.MouseLeft, 1)
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 2, Col: 13}) {
		t.Fatalf("click on the word after a marker → %v, want 2:13", c)
	}
	d.Send(key(flatte.KeyBackspace))
	d.Settle()
	if got := s.currentFile().doc.Line(2); got != "Some **bold* words and a [site](https://example.com/docs)." {
		t.Fatalf("line 2 = %q", got)
	}
}

// A click maps through the hidden markers: the start of a bold word puts
// the caret inside its markers; the end of a linked word after the link.
func TestMarkdownClickMapsThroughMarkers(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText}, "README.md")
	s := d.State()
	// "site" shows at column 22 of the line; in the source it is at 27,
	// after the [.
	clickText(t, d, "site", 0, 0, flatte.MouseLeft, 1)
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 2, Col: 27}) {
		t.Fatalf("click on the link text → %v, want 2:27 (after [)", c)
	}
	typeText(d, "x")
	d.Settle()
	if got := s.currentFile().doc.Line(2); !strings.HasPrefix(got, "Some **bold** words and a [xsite]") {
		t.Fatalf("typed inside the link: %q", got)
	}
	// A bullet: a click on the glyph lands after the marker.
	d.Send(cmdKey('z'))
	d.Settle()
	clickText(t, d, "• one", 0, 0, flatte.MouseLeft, 1)
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 8, Col: 1}) {
		t.Fatalf("click on a bullet → %v, want 8:1 (after -)", c)
	}
	// A click on a heading's text, with its # hidden, lands on the text.
	d.Send(key(flatte.KeyUp))
	for range 8 {
		d.Send(key(flatte.KeyUp))
	}
	d.Send(key(flatte.KeyHome))
	d.Settle()
	clickText(t, d, "Read Me", 0, 0, flatte.MouseLeft, 1)
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 0, Col: 2}) {
		t.Fatalf("click on a heading's text → %v, want 0:2", c)
	}
}

func TestMarkdownTaskBoxTogglesAndUndoes(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText}, "README.md")
	s := d.State()
	clickText(t, d, "☐", 0, 0, flatte.MouseLeft, 1)
	if got := s.currentFile().doc.Line(9); got != "- [x] task" {
		t.Fatalf("task line = %q", got)
	}
	if frame := shown(d); !strings.Contains(frame, "- [x] task") {
		t.Errorf("the edited line is the caret's: its source shows:\n%s", frame)
	}
	d.Send(key(flatte.KeyUp))
	d.Settle()
	if frame := shown(d); !strings.Contains(frame, "☑ task") {
		t.Errorf("away from the line, the ticked box shows:\n%s", frame)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := s.currentFile().doc.Line(9); got != "- [ ] task" {
		t.Fatalf("undo: task line = %q", got)
	}
	// A click on the text beside the box is a plain click.
	d.Send(key(flatte.KeyUp))
	d.Settle()
	clickText(t, d, "task", 0, 0, flatte.MouseLeft, 1)
	if got := s.currentFile().doc.Line(9); got != "- [ ] task" || s.currentFile().doc.Cursor().Col != 6 {
		t.Fatalf("text click → %q at %v", got, s.currentFile().doc.Cursor())
	}
}

func TestMarkdownLinksFollowOnClickAndMenu(t *testing.T) {
	t.Parallel()
	var opened string
	open := func(d *deps) {
		d.openURL = func(_ context.Context, u string) error {
			opened = u
			return nil
		}
	}
	d := openMarkdown(t, map[string]string{"README.md": mdText, "notes.md": "# Notes\n"}, "README.md", open)
	s := d.State()
	x, y := textAt(t, d, "site")
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Mod: flatte.ModSuper})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease, Mod: flatte.ModSuper})
	d.Settle()
	if opened != "https://example.com/docs" {
		t.Fatalf("⌘-click on the link opened %q", opened)
	}
	clickText(t, d, "the notes", 0, 0, flatte.MouseLeft, 1)
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 4, Col: 5}) {
		t.Fatalf("cursor after clicking the link text: %v", c)
	}
	var labels []string
	for _, it := range ContextMenu(s, idEditorBody) {
		labels = append(labels, it.Label)
	}
	if got := strings.Join(labels, "|"); !strings.Contains(got, "Open notes.md") {
		t.Errorf("context menu over a link: %s", got)
	}
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Mod: flatte.ModSuper})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease, Mod: flatte.ModSuper})
	d.Settle()
	if s.currentFile().path != "README.md" {
		t.Fatalf("⌘-click on the first link left the file: %q", s.currentFile().path)
	}
	// A ⌘-click on the file link opens the file.
	x, y = textAt(t, d, "the notes")
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Mod: flatte.ModSuper})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease, Mod: flatte.ModSuper})
	d.Settle()
	if s.currentFile().path != "notes.md" {
		t.Fatalf("⌘-click on a file link should open it; current %q (%s)", s.currentFile().path, s.notice)
	}
}

func TestMarkdownAnchorLinkMovesToItsHeading(t *testing.T) {
	t.Parallel()
	text := "[Jump](#far-away)\n\n" + strings.Repeat("Filler.\n\n", 50) + "## Far away\n\nHere.\n"
	d := openMarkdown(t, map[string]string{"a.md": text}, "a.md")
	s := d.State()
	s.followLink("#far-away", flatte.Effects[State]{})
	if c := s.currentFile().doc.Cursor(); c.Line != 102 || !strings.Contains(frameText(d.Frame()), "Far away") {
		t.Fatalf("anchor link → %v; heading not in view:\n%s", c, frameText(d.Frame()))
	}
	s.followLink("#nowhere", flatte.Effects[State]{})
	if s.notice != "No heading #nowhere" {
		t.Fatalf("notice = %q", s.notice)
	}
}

// Find matches on hidden lines are drawn over the shown bytes, and the
// caret moves to the match through the markers.
func TestMarkdownFindMatchesThroughMarkers(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText}, "README.md")
	s := d.State()
	d.Send(cmdKey('f'))
	typeText(d, "bold")
	d.Settle()
	c := s.currentFile().doc.Cursor()
	if c.Line != 2 || s.currentFile().doc.SelectedText() != "bold" {
		t.Fatalf("find → %v %q", c, s.currentFile().doc.SelectedText())
	}
	// A match on a line the caret left is highlighted at its shown bytes.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 6}, false)
	d.Send(cmdKey('g'))
	d.Settle()
	v := s.paneView(s.pane)
	if c := s.currentFile().doc.Cursor(); c.Line != 2 {
		t.Fatalf("next match → %v", c)
	}
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 6}, false)
	sels := v.lineSelections(2, 3, false)
	dl := v.display(2)
	if len(sels[2].marks) != 1 || sels[2].marks[0] != [2]int{7, 11} {
		t.Fatalf("source marks = %v", sels[2].marks)
	}
	if m := mapSelection(sels[2], dl).marks[0]; m != [2]int{5, 9} {
		t.Fatalf("display mark = %v, want 5..9 over \"bold\"", m)
	}
}

// Soft wrap wraps a live line as it is shown, and a click on a wrapped
// row maps back to the source.
func TestMarkdownSoftWrapWrapsTheShownText(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"README.md": mdText})
	d := openWorkspace(t, root, 44)
	s := d.State()
	s.settings.cfg.Editor.SoftWrap = true
	s.wrapChanged()
	selectPath(t, d, "README.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	v := s.paneView(s.pane)
	rows, _ := v.lineRows(2)
	if len(rows) < 2 || !strings.HasPrefix(v.lineText(2), "Some bold") || rows[1].Start <= 0 {
		t.Fatalf("rows = %v of %q", rows, v.lineText(2))
	}
	if src := v.toSrc(2, rows[1].Start); src <= rows[1].Start {
		t.Fatalf("row 2's start maps to source byte %d of %q", src, s.currentFile().doc.Line(2))
	}
	// Clicking on the wrapped row's text lands on its source bytes.
	x, y := textAt(t, d, "site")
	clickXY(d, x, y)
	if c := s.currentFile().doc.Cursor(); c.Line != 2 || c.Col != 27 {
		t.Fatalf("click on the wrapped row → %v, want 2:27", c)
	}
	// Home goes to the start of the caret's row: the row the (now revealed)
	// line wraps into at that column.
	rows, _ = v.lineRows(2)
	d.Send(key(flatte.KeyHome))
	d.Settle()
	c := s.currentFile().doc.Cursor()
	if k := editor.RowOf(rows, v.toDisp(2, c.Col)); v.toDisp(2, c.Col) != rows[k].Start || c.Col == 0 {
		t.Fatalf("home on a wrapped row → %v (display %d, row %d starts at %d)", c, v.toDisp(2, c.Col), k, rows[k].Start)
	}
}

// A large file parses off the loop: until then its lines show as written;
// an edit keeps the decoration aligned with the text, and a parse of text
// edited since is discarded.
func TestLargeMarkdownParsesOffLoopAndSplices(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("A paragraph with **bold** words and `code`.\n\n", 6000)
	d := openMarkdown(t, map[string]string{"big.md": text}, "big.md")
	s := d.State()
	f := s.currentFile().openFile
	if f.live == nil || !f.live.pending && f.decoration() == nil && f.live.doc == nil {
		t.Fatalf("large file: %+v", f.live)
	}
	d.Settle()
	if f.decoration() == nil {
		t.Fatal("the off-loop parse did not land")
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "A paragraph with bold words and code.") {
		t.Errorf("markers not hidden:\n%s", frame)
	}
	// Enter in the middle of a paragraph: the keystroke's frame still has a
	// decoration (spliced: the lines after the split keep theirs, and the
	// next parse decorates the halves), whether or not it has landed yet.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 3000, Col: 10}, false)
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if f.decoration() == nil {
		t.Fatal("the decoration was dropped by the edit instead of spliced")
	}
	for i := 0; i < 2; i++ {
		l := f.decoration().Lines[3003+i*2]
		if len(l.Marks) != 4 || len(l.Runs) == 0 {
			t.Fatalf("line %d lost its decoration: %+v", 3003+i*2, l)
		}
	}
	if frame := shown(d); !strings.Contains(frame, "A para") && !strings.Contains(frame, "A paragraph with bold words and code.") {
		t.Errorf("spliced lines:\n%s", frame)
	}
	// The parse of the edited text lands; one for the text before it is
	// discarded.
	for range 100 {
		if f.live.parsed == f.doc.Version() {
			break
		}
		d.Settle()
		time.Sleep(5 * time.Millisecond)
	}
	version, before := f.doc.Version(), f.live.doc
	if version < 1 || f.live.parsed != version || f.doc.Lines() != 12001 {
		t.Fatalf("the current text was not parsed: version %d parsed %d lines %d dirty %v", version, f.live.parsed, f.doc.Lines(), f.doc.Dirty())
	}
	s.acceptMarkdownParse(f, version-1, livemd.New(text, markdown.Parse(text)), nil)
	if f.live.parsed != version || f.live.doc != before {
		t.Fatal("a stale parse was accepted")
	}
}

// In a window, heading rows are scaled; in a terminal they are one cell.
func TestMarkdownHeadingsScaleInAWindow(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText}, "README.md")
	s := d.State()
	v := s.paneView(s.pane)
	p := darkPalette()
	_, scales, _ := v.codeLines(p, false)
	if len(scales) < 7 || scales[0] != 1.6 || scales[1] != 1 || scales[6] != 1.4 {
		t.Fatalf("scales = %v, want 1.6 at the heading row, 1 below it, and 1.4 at Usage (row 6)", scales)
	}
	if text, _, _ := v.codeLines(p, false); !strings.Contains(ansi.Strip(text), "Read Me") {
		t.Fatalf("no heading text:\n%s", text)
	}
}

func TestMarkdownFileReference(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	s := testState(t, root)
	name, target, abs, ok := s.markdownFileReference("docs/read me.md", "../assets/my%20image.png#crop")
	wantAbs := filepath.Join(root, "assets", "my image.png")
	if !ok || name != "../assets/my image.png" || target != filepath.Join("assets", "my image.png") || abs != wantAbs {
		t.Fatalf("resolved local ref = (%q, %q, %q, %v), want (%q, %q, %q, true)", name, target, abs, ok,
			"../assets/my image.png", filepath.Join("assets", "my image.png"), wantAbs)
	}
	absolute := filepath.Join(root, "assets", "my image.png")
	if _, target, disk, ok := s.markdownFileReference("docs/read me.md", absolute); !ok || target != filepath.Join("assets", "my image.png") || disk != absolute {
		t.Fatalf("absolute in-workspace ref = (%q, %q, %v)", target, disk, ok)
	}
}

// Off the caret's line an ordered item keeps its number, a ticked task's
// bullet and box are not struck through (only its text is), and a fenced
// block hides both its fences.
func TestMarkdownNumbersTasksAndFences(t *testing.T) {
	t.Parallel()
	src := "# Top\n\n1. first\n2) second\n- [x] done\n\n```go\nx := 1\n```\n\nafter\n"
	d := openMarkdown(t, map[string]string{"a.md": src}, "a.md")
	frame := shown(d)
	for _, want := range []string{"1. first", "2) second"} {
		if !strings.Contains(frame, want) {
			t.Errorf("frame lacks %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "```") {
		t.Errorf("a fence shows off the caret's line:\n%s", frame)
	}
	v := d.State().paneView(d.State().pane)
	text, _, _ := v.codeLines(darkPalette(), true)
	rows := strings.Split(text, "\n")
	done := rows[4]
	if i := strings.Index(done, "☑"); i < 0 || strings.Contains(ansi.Strip(done), "☑") && strings.Contains(done[:i], "\x1b[9") {
		t.Errorf("the done task's box is struck: %q", done)
	}
	if !strings.Contains(done, "\x1b[9") && !strings.Contains(done, ";9m") {
		t.Errorf("the done task's text is not struck: %q", done)
	}
}

// A code line's fill reaches the view's right edge, as the caret line's
// does, not just the end of its text.
func TestMarkdownCodeLineFillsTheRow(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"a.md": "# Top\n\n```go\nx := 1\n```\n"}, "a.md")
	v := d.State().paneView(d.State().pane)
	text, _, _ := v.codeLines(darkPalette(), true)
	code := strings.Split(text, "\n")[3]
	plain := strings.TrimRight(ansi.Strip(code), " ")
	if w := ansi.StringWidth(code); w < v.body.W-1 {
		t.Fatalf("code row is %d wide of %d", w, v.body.W)
	}
	// The cells after the text are drawn with the code fill, not bare.
	tail := code[strings.LastIndex(code, "1")+1:]
	if !strings.Contains(tail, "\x1b[") || plain == "" {
		t.Errorf("code row's tail is unstyled: %q", tail)
	}
}

// In a window a click maps through a heading's taller row: below it rows
// are shifted by its extra height, and along it its columns past the
// gutter are as wide as its zoom.
func TestMarkdownClickMapsThroughHeadingRows(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText}, "README.md")
	s := d.State()
	body := s.editorBody
	g := float64(s.gutterCols(s.currentFile().doc.Lines()))
	at := func(x, y float64) flatte.MouseEvent {
		px, py := float64(body.X)+x, float64(body.Y)+y
		return flatte.MouseEvent{X: int(px), Y: int(py), PreciseX: px, PreciseY: py, HasPrecise: true, Target: idEditorBody, TargetRect: body}
	}
	// The heading (row 0) is 1.6 lines tall: 2.1 lines down is row 1.
	if x, y := s.codeCell(at(g+0.5, 2.1), body); y != 1 || x != int(g) {
		t.Errorf("below the heading: cell %d,%d, want %d,1", x, y, int(g))
	}
	// On the heading, 3.3 columns past the gutter is its column 2.
	if x, y := s.codeCell(at(g+3.3, 0.5), body); y != 0 || x != int(g)+2 {
		t.Errorf("on the heading: cell %d,%d, want %d,0", x, y, int(g)+2)
	}
	// The gutter keeps its own columns.
	if x, _ := s.codeCell(at(1.5, 0.5), body); x != 1 {
		t.Errorf("gutter column %d, want 1", x)
	}
	// A terminal's event has whole cells only: no mapping.
	m := at(g+3.3, 2.1)
	m.HasPrecise = false
	if x, y := s.codeCell(m, body); y != 2 || x != int(g)+3 {
		t.Errorf("terminal cell %d,%d", x, y)
	}
}

// An extra caret on a line whose markers are hidden sits where its byte
// is drawn: past the hidden ** before it.
func TestMarkdownExtraCaretMapsThroughMarkers(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"a.md": "# Top\n\nSome **bold** word\n"}, "a.md")
	s := d.State()
	v := s.paneView(s.pane)
	// "word" starts at byte 14 of the source, 10 of the display.
	x, _, ok := v.cellOf(buffer.Pos{Line: 2, Col: 14})
	if g := s.gutterCols(s.currentFile().doc.Lines()); !ok || x != g+10 {
		t.Fatalf("cell of a byte after hidden markers: %d (ok %v), want %d", x, ok, g+10)
	}
}

// In a window a live view's headings are taller rows, so the caret is kept
// in view by real height: moving down past a run of headings scrolls
// sooner than line counts would, a page moves by the lines that fit, and
// the view scrolls far enough to show the file's end.
func TestMarkdownTallRowsKeepTheCaretInView(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for i := range 60 {
		fmt.Fprintf(&b, "# Heading %d\n", i) // every line 1.6 lines tall
	}
	d := openMarkdown(t, map[string]string{"a.md": b.String()}, "a.md")
	s := d.State()
	v := s.paneView(s.pane)
	s.line = 16 // a window
	rows := max(s.editorRows, 1)
	fit := int(float64(rows) / 1.6)
	if got := v.linesFitting(0, rows); got != fit {
		t.Fatalf("lines fitting %d rows = %d, want %d", rows, got, fit)
	}
	// The caret on the last line that fits stays without scrolling; one more
	// line down scrolls.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: fit - 1}, false)
	s.ensureVisible()
	if f := s.currentFile(); f.scroll != 0 {
		t.Fatalf("caret on the last fitting line scrolled to %d", f.scroll)
	}
	s.currentFile().doc.SetCursor(buffer.Pos{Line: fit}, false)
	s.ensureVisible()
	if f := s.currentFile(); f.scroll != 1 || !v.fitsFrom(f.scroll, fit, rows) {
		t.Fatalf("caret one line past the fitting ones: scroll %d", f.scroll)
	}
	// The end of the file can be scrolled to.
	s.clampScroll()
	if top := v.lastTop(rows); top != 60-fit {
		t.Errorf("last top = %d, want %d (the end in view)", top, 60-fit)
	}
	// In a terminal every row is one line.
	s.line = 0
	if got := v.linesFitting(0, rows); got != rows {
		t.Errorf("terminal lines fitting = %d, want %d", got, rows)
	}
}

// Under soft wrap in a window a heading wraps at its own zoom: its columns
// are wider, so fewer fit a row; a terminal wraps it as any line. The
// caret is kept in view by the rows' real heights.
func TestMarkdownScaledHeadingWraps(t *testing.T) {
	t.Parallel()
	long := "# " + strings.Repeat("word ", 40)
	var b strings.Builder
	b.WriteString(long + "\n")
	for range 40 {
		b.WriteString("## " + strings.Repeat("more ", 30) + "\n")
	}
	root := restoreRoot(t, map[string]string{"a.md": b.String()})
	d := openWorkspace(t, root, 100)
	s := d.State()
	s.settings.cfg.Editor.SoftWrap = true
	s.wrapChanged()
	selectPath(t, d, "a.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	v := s.paneView(s.pane)
	terminal, _ := v.lineRows(0)
	s.line = 16
	window, _ := v.lineRows(0)
	cols := v.wrapCols()
	text := v.lineText(0)
	for k, r := range window {
		end := len(text)
		if k+1 < len(window) {
			end = window[k+1].Start
		}
		if w := end - r.Start; w > int(float64(cols)/1.6)+1 {
			t.Errorf("row %d is %d columns, past the scaled width %d", k, w, int(float64(cols)/1.6))
		}
	}
	if len(window) <= len(terminal) {
		t.Fatalf("scaled heading rows %d, terminal %d: want more rows at 1.6×", len(window), len(terminal))
	}
	// The caret far down is in view by height: the rows from the top to it
	// fit the view's lines.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 30}, false)
	s.ensureVisible()
	if !v.wrapFits(v.top(), v.rowOf(s.currentFile().doc.Cursor()), max(s.editorRows, 1)) {
		t.Fatalf("caret not in view after ensureVisible: top %+v", v.top())
	}
}

// In a window a code block is one rounded band behind its rows, its fence
// lines included, inset from the gutter; the rows themselves carry no
// fill. Its opening fence shows the language, a closing one nothing, and
// headings keep the text's own color.
func TestMarkdownCodeBlockBandAndLanguage(t *testing.T) {
	t.Parallel()
	src := "# Top\n\n```bash\ngo test\n```\n\nafter\n"
	d := openMarkdown(t, map[string]string{"a.md": src}, "a.md")
	s := d.State()
	s.line = 16 // a window
	v := s.paneView(s.pane)
	p := darkPalette()
	bands := v.codeBands(p)
	if len(bands) != 1 || bands[0].From != 2 || bands[0].To != 5 || bands[0].Col != s.gutterCols(v.file.doc.Lines()) || bands[0].Pad <= 0 || bands[0].Fill == nil {
		t.Fatalf("bands = %+v, want rows 2–4 from the gutter", bands)
	}
	text, _, _ := v.codeLines(p, false)
	rows := strings.Split(text, "\n")
	if got := strings.TrimSpace(ansi.Strip(rows[2])); !strings.HasSuffix(got, "bash") || strings.Contains(got, "`") {
		t.Errorf("opening fence shows %q, want its language", got)
	}
	if got := strings.TrimSpace(ansi.Strip(rows[4])); got != "5" {
		t.Errorf("closing fence shows %q, want nothing past its number", got)
	}
	if v.pictureRoom(1) != v.pictureRoom(2) || bands[0].Rise != v.pictureRoom(1)*s.line {
		t.Errorf("room above the label %v, under it %v, band rise %v: want the label centred", v.pictureRoom(1), v.pictureRoom(2), bands[0].Rise)
	}
	if v.lineScale(2) >= 1 || v.lineScale(4) >= 1 || v.pictureRoom(2) <= 0 || v.pictureRoom(4) != 0 || v.lineScale(3) != 1 {
		t.Errorf("fence scales %v/%v, rooms %v/%v: want small fences and room under the label only", v.lineScale(2), v.lineScale(4), v.pictureRoom(2), v.pictureRoom(4))
	}
	if strings.Contains(rows[3], "48;") {
		t.Errorf("a code row is filled cell by cell in a window: %q", rows[3])
	}
	lp := livePaletteOf(p)
	if h := lp.run(0, false, 1); !h.GetBold() || strings.Contains(h.Render("x"), "38;") {
		t.Errorf("a heading is colored: %q", h.Render("x"))
	}
	s.line = 0 // a terminal keeps the cell fill and has no bands
	if v := s.paneView(s.pane); v.codeBands(p) != nil {
		t.Error("a terminal has code bands")
	}
}

// On the caret's line, a span stays rendered until the caret is in it; a
// link shows as written while the pointer is over it.
func TestMarkdownRevealsTheSpanUnderTheCaretOrPointer(t *testing.T) {
	t.Parallel()
	src := "some **bold** and [link](u) end\n\nnext\n"
	d := openMarkdown(t, map[string]string{"a.md": src}, "a.md")
	s := d.State()
	v := s.paneView(s.pane)
	if got := v.display(0).Text; got != "some bold and link end" {
		t.Errorf("caret at the line's start: %q", got)
	}
	v.file.doc.SetCursor(buffer.Pos{Line: 0, Col: 8}, false)
	if got := v.display(0).Text; got != "some **bold** and link end" {
		t.Errorf("caret in the bold: %q", got)
	}
	v.file.doc.SetCursor(buffer.Pos{Line: 2, Col: 0}, false)
	s.hoverCode = codeHover{file: v.file.openFile, pos: buffer.Pos{Line: 0, Col: 20}}
	if got := v.display(0).Text; got != "some bold and [link](u) end" {
		t.Errorf("pointer on the link: %q", got)
	}
}

// Up and down keep the caret's column on screen: past a hidden link's
// destination, not the source's column.
func TestMarkdownVerticalMovesByTheShownText(t *testing.T) {
	t.Parallel()
	src := "see [site](https://example.com/long/path) now\nanother line of text here\n# Big\nplain\n"
	d := openMarkdown(t, map[string]string{"a.md": src}, "a.md")
	s := d.State()
	doc := s.currentFile().doc
	doc.SetCursor(buffer.Pos{Line: 1, Col: 9}, false) // "another l|ine": under the n of "now" on screen ("see site now")
	s.vertical(-1, false)
	if c := doc.Cursor(); c != (buffer.Pos{Line: 0, Col: 42}) {
		t.Fatalf("up from 1:9 → %v, want 0:42 (the \"n\" of now, as shown)", c)
	}
	s.vertical(1, false)
	if c := doc.Cursor(); c != (buffer.Pos{Line: 1, Col: 9}) {
		t.Fatalf("back down → %v, want 1:9", c)
	}
	doc.SetCursor(buffer.Pos{Line: 1, Col: 9}, false)
	if !doc.AddCursorVerticalBy(-1, s.rowX, func(line, x int) buffer.Pos { return s.atRowX(vrow{line, 0}, x) }) || doc.Cursor() != (buffer.Pos{Line: 0, Col: 42}) {
		t.Fatalf("a cursor added above 1:9 → %v, want 0:42", doc.Cursor())
	}
	doc.SetCursor(buffer.Pos{Line: 1, Col: 9}, false)
	s.line = 16 // a window: the heading's columns are wider
	doc.SetCursor(buffer.Pos{Line: 3, Col: 3}, false)
	s.vertical(-1, false)
	if c := doc.Cursor(); c.Line != 2 || c.Col != 4 {
		t.Fatalf("up from plain's 3rd column → %v, want 2:4 (after \"# B\", under it on screen)", c)
	}
}

// Typing after a long link keeps the caret in view: the view follows the
// caret by the columns shown, not the hidden destination's.
func TestMarkdownTypingAfterALongLinkKeepsTheCaretInView(t *testing.T) {
	t.Parallel()
	line := "see [site](https://example.com/" + strings.Repeat("a", 200) + ") end"
	d := openMarkdown(t, map[string]string{"a.md": line + "\n"}, "a.md")
	s := d.State()
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyEnd))
	d.Settle()
	typeText(d, "x")
	d.Settle()
	if f := s.currentFile(); f.left != 0 {
		t.Errorf("left = %d after typing at the end of a short shown line", f.left)
	}
	if _, _, ok := s.caretCell(); !ok {
		t.Errorf("the caret left the view:\n%s", shown(d))
	}
	if frame := shown(d); !strings.Contains(frame, "see site endx") {
		t.Errorf("the line is not in view:\n%s", frame)
	}
}

// A diagnostic's underline on a live line is drawn under the shown bytes.
func TestMarkdownDiagnosticUnderlineMapsThroughMarkers(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText}, "README.md")
	v := d.State().paneView(d.State().pane)
	dl := v.display(8) // "- one", shown "• one"
	got := mapSelection(lineSel{under: []underline{{from: 2, to: 5}}}, dl)
	if a := strings.Index(dl.Text, "one"); len(got.under) != 1 || got.under[0].from != a || got.under[0].to != a+3 {
		t.Fatalf("under = %+v in %q, want [%d, %d)", got.under, dl.Text, a, a+3)
	}
}

// Enter in a list item starts the next item; on an empty item it ends the
// list. Each is one undo step.
func TestMarkdownEnterContinuesAList(t *testing.T) {
	t.Parallel()
	text := "- one\n3. three\n* [x] done\n  - sub\n"
	d := openMarkdown(t, map[string]string{"a.md": text}, "a.md")
	s := d.State()
	doc := func() string { return s.currentFile().doc.Text().String() }
	d.Send(key(flatte.KeyEnd))
	d.Send(key(flatte.KeyEnter))
	typeText(d, "two")
	d.Settle()
	if got := s.currentFile().doc.Line(1); got != "- two" {
		t.Fatalf("after Enter in a bullet item: %q", got)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnd))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.currentFile().doc.Line(3); got != "4. " {
		t.Fatalf("after Enter in a numbered item: %q", got)
	}
	// Enter on the empty item ends the list: its marker goes, no new line.
	before := doc()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got, c := s.currentFile().doc.Line(3), s.currentFile().doc.Cursor(); got != "" || c != (buffer.Pos{Line: 3}) || s.currentFile().doc.Line(4) != "* [x] done" {
		t.Fatalf("Enter on an empty item: line %q, caret %v\n%s", got, c, doc())
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if doc() != before {
		t.Fatalf("one undo did not restore the empty item:\n%s", doc())
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnd))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.currentFile().doc.Line(5); got != "* [ ] " {
		t.Fatalf("after Enter in a task item: %q", got)
	}
	d.Send(cmdKey('z'))
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnd))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.currentFile().doc.Line(6); got != "  - " {
		t.Fatalf("after Enter in a nested item: %q\n%s", got, doc())
	}
	d.Send(cmdKey('z'))
	d.Settle()
	// Before the marker, Enter is a plain line break.
	d.Send(key(flatte.KeyHome))
	d.Send(key(flatte.KeyHome))
	d.Settle()
	if c := s.currentFile().doc.Cursor(); c.Col != 0 {
		t.Fatalf("Home twice: %v", c)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.currentFile().doc.Line(5); got != "" || s.currentFile().doc.Line(6) != "  - sub" {
		t.Fatalf("Enter before the marker: %q / %q", got, s.currentFile().doc.Line(6))
	}
}

// An anchor link finds its heading as GitHub does: escaped, in any case,
// and in another file.
func TestMarkdownAnchorLinksMatchLikeGitHub(t *testing.T) {
	t.Parallel()
	text := "# Read Me\n\n[go](other.md#Two)\n\n## Usage Notes\n"
	d := openMarkdown(t, map[string]string{"a.md": text, "other.md": "# One\n\ntext\n\n## Two\n"}, "a.md")
	s := d.State()
	for _, dest := range []string{"#Usage-Notes", "#usage%20notes"} {
		s.currentFile().doc.SetCursor(buffer.Pos{}, false)
		s.followLink(dest, flatte.Effects[State]{})
		if c := s.currentFile().doc.Cursor(); c.Line != 4 {
			t.Errorf("%s → %v (%s), want line 4", dest, c, s.notice)
		}
	}
	s.notice = ""
	x, y := textAt(t, d, "go")
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Mod: flatte.ModSuper})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease, Mod: flatte.ModSuper})
	d.Settle()
	if f := s.currentFile(); f.path != "other.md" || f.doc.Cursor().Line != 4 {
		t.Fatalf("other.md#Two → %s at %v (%s)", f.path, f.doc.Cursor(), s.notice)
	}
}

func TestListEnter(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		line    string
		col     int
		next    string
		end, ok bool
	}{
		{"+ a", 3, "+ ", false, true},
		{"9) a", 4, "10) ", false, true},
		{"\t-\ta", 4, "", false, false},
		{"    - a", 8, "", false, false},
		{"- [X]  a", 8, "- [ ]  ", false, true},
		{"- [ ] ", 6, "", true, true},
		{"12. ", 4, "", true, true},
		{"- a", 1, "", false, false},
		{"-a", 2, "", false, false},
		{"text", 4, "", false, false},
	} {
		next, end, ok := listEnter(c.line, c.col)
		if next != c.next || end != c.end || ok != c.ok {
			t.Errorf("listEnter(%q, %d) = %q, %v, %v; want %q, %v, %v", c.line, c.col, next, end, ok, c.next, c.end, c.ok)
		}
	}
}

// A right-click on a link offers it though the caret is elsewhere and the
// pointer last hovered nothing there: the menu takes the press.
func TestMarkdownContextMenuUsesThePress(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText, "notes.md": "# Notes\n"}, "README.md")
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{}, false)
	s.hoverCode = codeHover{}
	x, y := textAt(t, d, "the notes")
	press := flatte.MouseEvent{X: x, Y: y, Target: idEditorBody, TargetRect: s.editorBody, Button: flatte.MouseRight, Action: flatte.MousePress}
	var labels []string
	for _, it := range ContextMenuAt(s, idEditorBody, press) {
		labels = append(labels, it.Label)
	}
	if got := strings.Join(labels, "|"); !strings.Contains(got, "Open notes.md") || strings.Contains(got, "example.com") {
		t.Errorf("menu over the second link: %s", got)
	}
	// Away from any link, none is offered even with the caret on one.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 5}, false)
	hx, hy := textAt(t, d, "Usage")
	press.X, press.Y = hx, hy
	for _, it := range ContextMenuAt(s, idEditorBody, press) {
		if strings.HasPrefix(it.Label, "Open ") {
			t.Errorf("link offered away from it: %s", it.Label)
		}
	}
}

// In a window (the Shell, as the app runs), every way to switch a
// Markdown tab works both ways: the tab's M↓ button pressed where it is
// drawn, View ▸ Markdown Live, and ⇧⌘V.
func TestMarkdownToggleEveryWayInAWindow(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"README.md": mdText})
	sh := NewShell(testState(t, root))
	d := flatest.StartWith(ShellApp(sh), flatest.Options{Width: 160, Height: 40, Graphical: true})
	t.Cleanup(d.Close)
	d.Settle()
	w := sh.windows[""]
	openIn(t, d, w, "README.md")
	if !w.s.liveShown() {
		t.Fatal("README.md should open live")
	}
	for _, way := range []struct {
		name string
		do   func()
	}{
		{"M↓ button", func() { clickShell(t, d, "M↓") }},
		{"View menu", func() { d.Send(flatte.MenuEvent{ID: mMarkdownPreview}); d.Settle() }},
		{"⇧⌘V", func() { d.Send(mdToggleKey); d.Settle() }},
	} {
		for _, want := range []bool{false, true} {
			way.do()
			if w.s.liveShown() != want {
				t.Fatalf("%s should show the tab live=%v", way.name, want)
			}
			if source := strings.Contains(frameText(d.Frame()), "**bold**"); source == want {
				t.Fatalf("after %s (live=%v) the frame shows the source %v:\n%s", way.name, want, source, frameText(d.Frame()))
			}
		}
	}
}

// A Markdown tab shown as source keeps its file's live decoration (another
// pane may show it live, or the tab will again): a soft-wrapped source
// line is cut by its own bytes, never by its live display's, which is
// longer for a task (• ☐ for "- [ ]"). Scrolling over one with the caret
// moving on and off it crashed (lunguini/penne#5).
func TestMarkdownSourceWrapsBySourceBytes(t *testing.T) {
	t.Parallel()
	task := "- [ ] " + strings.Repeat("word ", 40) + "end"
	text := "# Notes\n\n" + task + "\n\n" + strings.Repeat("filler line\n", 60)
	d := openMarkdown(t, map[string]string{"a.md": text}, "a.md")
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mSoftWrap})
	d.Settle()
	d.Send(cmdKey('\\'))
	d.Settle() // a second pane of the file, live
	d.Send(mdToggleKey)
	d.Settle() // this one source; the decoration stays for the other
	if s.liveShown() || !s.paneView(1-s.pane).live() || s.currentFile().decoration() == nil {
		t.Fatalf("want a source pane beside a live one of a decorated file: live %v other %v", s.liveShown(), s.paneView(1-s.pane).live())
	}
	for _, line := range []int{2, 0, 2, 5} { // the caret onto the task line and off it
		s.currentFile().doc.SetCursor(buffer.Pos{Line: line}, false)
		for _, lines := range []float64{0.5, 1, 1, -1, -0.5, -1} {
			d.Send(trackpad(s, idEditorBody, lines))
			d.Settle()
			if got := s.paneView(s.pane).display(2).Text; got != task {
				t.Fatalf("the source pane shows the task line as %q", got)
			}
		}
	}
	if !strings.Contains(shown(d), "- [ ] word") {
		t.Fatalf("the source pane does not draw the task's source:\n%s", shown(d))
	}
}

// renderStyled cuts a range made for a longer form of the line to the
// line, rather than crash the frame.
func TestRenderStyledClampsItsRange(t *testing.T) {
	t.Parallel()
	const line = "- [ ] task"
	for _, tc := range []struct {
		from, to int
		want     string
	}{{0, 12, line}, {8, 12, "sk"}, {12, 14, ""}, {-2, 3, "- ["}} {
		if got := ansi.Strip(renderStyled(line, tc.from, tc.to, 0, nil, lineSel{}, codeStyle{})); got != tc.want {
			t.Errorf("[%d, %d) drew %q, want %q", tc.from, tc.to, got, tc.want)
		}
	}
}
