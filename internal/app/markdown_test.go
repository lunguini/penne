package app

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/markdown"
	"github.com/lunguini/penne/internal/restore"
)

// mdPreviewKey is Markdown Preview's chord (⇧⌘V).
var mdPreviewKey = cmdKey('v', flatte.ModShift)

const mdText = "# Read Me\n\nSome **bold** words and a [site](https://example.com/docs).\n\nSee [the notes](notes.md) too.\n\n## Usage\n\n- one\n- two\n"

// openMarkdown starts the app on a workspace of files with path open in
// the editor.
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

func TestMarkdownOpensAsSourceAndTogglesRendered(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText}, "README.md")
	s := d.State()
	if s.previewShown() || !strings.Contains(frameText(d.Frame()), "# Read Me") {
		t.Fatalf("a Markdown file should open as source:\n%s", frameText(d.Frame()))
	}
	if !strings.Contains(frameText(d.Frame()), "M↓") {
		t.Fatalf("the Markdown toggle should show its full glyph:\n%s", frameText(d.Frame()))
	}
	d.Send(mdPreviewKey)
	d.Settle()
	frame := frameText(d.Frame())
	if !s.previewShown() || strings.Contains(frame, "# Read Me") || !strings.Contains(frame, "Read Me") || !strings.Contains(frame, "• one") || strings.Contains(frame, "**bold**") {
		t.Fatalf("⇧⌘V should show it rendered:\n%s", frame)
	}
	if item := s.markdownItem(); !item.Checked || item.Disabled {
		t.Errorf("the menu item should be ticked: %+v", item)
	}
	d.Send(mdPreviewKey)
	d.Settle()
	if s.previewShown() || !strings.Contains(frameText(d.Frame()), "# Read Me") {
		t.Fatalf("⇧⌘V again should show the source:\n%s", frameText(d.Frame()))
	}
}

func TestMarkdownPreviewIsForMarkdownOnly(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"main.go": "package main\n"}, "main.go")
	s := d.State()
	d.Send(mdPreviewKey)
	d.Settle()
	if s.previewShown() || !s.markdownItem().Disabled {
		t.Fatal("a Go file has no rendered view")
	}
	if _, ok := frameLayout(d).Rects[idMarkdownToggle]; ok {
		t.Error("a Go file's tab strip has no M↓ button")
	}
}

func TestMarkdownPreviewIgnoresTypingAndScrollsByKeys(t *testing.T) {
	t.Parallel()
	long := "# Top\n\n" + strings.Repeat("A paragraph of text.\n\n", 80)
	d := openMarkdown(t, map[string]string{"long.md": long}, "long.md")
	s := d.State()
	d.Send(mdPreviewKey)
	d.Settle()
	d.Frame()
	version := s.currentFile().doc.Version()
	typeText(d, "xyz")
	d.Send(key(flatte.KeyBackspace))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().doc.Version() != version || s.currentFile().doc.Dirty() {
		t.Fatal("keys typed into the rendered view changed the text")
	}
	tab := func() paneTab { return s.activePane().shownTab() }
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	if tab().mdScroll.at != 2 {
		t.Fatalf("↓↓ scrolled to %v, want 2", tab().mdScroll.at)
	}
	d.Send(key(flatte.KeyPageDown))
	page := tab().mdScroll.at
	if page <= 2 {
		t.Fatalf("Page Down did not scroll: %v", page)
	}
	d.Send(key(flatte.KeyEnd))
	d.Frame()
	end := tab().mdScroll.at
	view, content := s.rects[idMarkdownView], s.rects[idMarkdownContent]
	if want := float64(content.H - view.H); end != want || end <= page {
		t.Fatalf("End scrolled to %v, want the last page at %v", end, want)
	}
	if !strings.Contains(frameText(d.Frame()), "A paragraph of text.") || strings.Contains(frameText(d.Frame()), "Top") {
		t.Errorf("the end is not shown:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyHome))
	if tab().mdScroll.at != 0 {
		t.Errorf("Home scrolled to %v", tab().mdScroll.at)
	}
}

func TestMarkdownPreviewScrollsByWheelAndKeepsItsPlaceAcrossEdits(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("Line of text.\n\n", 60)
	d := openMarkdown(t, map[string]string{"long.md": long}, "long.md")
	s := d.State()
	d.Send(mdPreviewKey)
	d.Settle()
	d.Frame()
	r := s.rects[idMarkdownView]
	d.Send(flatte.MouseEvent{X: r.X + 4, Y: r.Y + 2, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	at := s.activePane().shownTab().mdScroll.at
	if at != wheelLines {
		t.Fatalf("a wheel notch scrolled to %v, want %d", at, wheelLines)
	}
	// Back to the source, an edit, and rendered again: the same place,
	// the new text.
	d.Send(mdPreviewKey)
	d.Send(cmdKey('a'))
	typeText(d, "Fresh words.\n\n")
	d.Send(mdPreviewKey)
	d.Settle()
	frame := frameText(d.Frame())
	if got := s.activePane().shownTab().mdScroll.at; got != 0 {
		// The text is now short: the place is clamped to what there is.
		t.Fatalf("scroll %v after the text shrank to one paragraph", got)
	}
	if !strings.Contains(frame, "Fresh words.") || strings.Contains(frame, "Line of text.") {
		t.Fatalf("the rendered view did not follow the edit:\n%s", frame)
	}
	if doc := s.mdDocs["long.md"]; doc == nil || doc.version != s.currentFile().doc.Version() {
		t.Error("the parse kept is not the text's current version")
	}
}

func TestMarkdownPreviewKeepsPlaceWhileTextGrows(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("Line of text.\n\n", 60)
	d := openMarkdown(t, map[string]string{"long.md": long}, "long.md")
	s := d.State()
	d.Send(mdPreviewKey)
	d.Settle()
	d.Frame()
	for range 5 {
		d.Send(key(flatte.KeyDown))
	}
	d.Send(mdPreviewKey)
	d.Send(cmdKey('a'))
	d.Send(key(flatte.KeyEnd)) // after Select All, the end of the text
	typeText(d, "\n\nMore.\n")
	d.Send(mdPreviewKey)
	d.Settle()
	d.Frame()
	if got := s.activePane().shownTab().mdScroll.at; got != 5 {
		t.Fatalf("scroll %v after an edit, want 5", got)
	}
}

func TestMarkdownLinksOpen(t *testing.T) {
	t.Parallel()
	var opened string
	open := func(d *deps) { d.openURL = func(_ context.Context, u string) error { opened = u; return nil } }
	d := openMarkdown(t, map[string]string{"README.md": mdText, "notes.md": "# Notes\n"}, "README.md", open)
	s := d.State()
	d.Send(mdPreviewKey)
	d.Settle()
	clickTarget(t, d, markdownPrefix+markdown.LinkPrefix+"0:0")
	d.Settle()
	if opened != "https://example.com/docs" {
		t.Fatalf("a click on the link opened %q", opened)
	}
	clickTarget(t, d, markdownPrefix+markdown.LinkPrefix+"1:0")
	d.Settle()
	if s.currentFile().path != "notes.md" {
		t.Fatalf("a link to a file should open it; current %q (%s)", s.currentFile().path, s.notice)
	}
}

func TestMarkdownSecondLinkInParagraphOpensIt(t *testing.T) {
	t.Parallel()
	var opened string
	open := func(d *deps) {
		d.openURL = func(_ context.Context, u string) error {
			opened = u
			return nil
		}
	}
	d := openMarkdown(t, map[string]string{"a.md": "[one](https://one.example) and [two](https://two.example)\n"}, "a.md", open)
	s := d.State()
	d.Send(mdPreviewKey)
	d.Settle()
	clickText(t, d, "two", 0, 0, flatte.MouseLeft, 1)
	if opened != "https://two.example" {
		t.Fatalf("a click on the second link opened %q", opened)
	}
	target := markdownPrefix + markdown.LinkPrefix + "0:0"
	var labels []string
	for _, it := range ContextMenu(s, target) {
		labels = append(labels, it.Label)
	}
	got := strings.Join(labels, "|")
	if !strings.Contains(got, "Open https://one.example|Open https://two.example") || !strings.Contains(got, "Markdown Preview") {
		t.Errorf("context menu: %s", got)
	}
}

func TestMarkdownAnchorLinkScrollsToItsHeading(t *testing.T) {
	t.Parallel()
	text := "[Jump](#far-away)\n\n" + strings.Repeat("Filler.\n\n", 50) + "## Far away\n\nHere.\n"
	d := openMarkdown(t, map[string]string{"a.md": text}, "a.md")
	s := d.State()
	d.Send(mdPreviewKey)
	d.Settle()
	clickTarget(t, d, markdownPrefix+markdown.LinkPrefix+"0:0")
	d.Settle()
	if at := s.activePane().shownTab().mdScroll.at; at < 50 {
		t.Fatalf("scrolled to %v, want the heading near line 100", at)
	}
	if !strings.Contains(frameText(d.Frame()), "Far away") {
		t.Errorf("heading not in view:\n%s", frameText(d.Frame()))
	}
}

func TestMarkdownPreviewScrollBarTracksAndDrags(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("A paragraph that takes a row.\n\n", 100)
	d := openMarkdown(t, map[string]string{"long.md": text}, "long.md")
	s := d.State()
	d.Send(mdPreviewKey)
	d.Settle()
	d.Frame()
	r, ok := s.rects[idMarkdownBar]
	if !ok || r.H <= 0 {
		t.Fatalf("rendered Markdown bar not laid out: %+v", s.rects)
	}
	bar := s.markdownBarAt(s.paneView(s.pane))
	if _, _, ok := bar.Thumb(r.H); !ok {
		t.Fatalf("bar should show content beyond the view: %+v over %d rows", bar, r.H)
	}
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + r.H/2, Button: flatte.MouseLeft, Action: flatte.MousePress, Target: idMarkdownBar, TargetRect: r})
	if at := s.activePane().shownTab().mdScroll.at; at <= 0 {
		t.Fatalf("bar press did not scroll the preview: %v", at)
	}
	d.Send(flatte.MouseEvent{Button: flatte.MouseLeft, Action: flatte.MouseRelease})
}

func TestMarkdownWideBlocksScrollIndependently(t *testing.T) {
	t.Parallel()
	code := strings.Repeat("long_identifier_", 10)
	tableCell := strings.Repeat("wide table cell ", 12)
	text := "```text\n" + code + "\n```\n\n| left | right |\n|---|---|\n| one | " + tableCell + " |\n\n```text\n" + code + "\n```\n"
	d := openMarkdown(t, map[string]string{"wide.md": text}, "wide.md")
	s := d.State()
	d.Send(mdPreviewKey)
	d.Settle()
	d.Frame()
	parsed := s.markdownDoc(s.currentFile().openFile)
	codeLine, tableLine, secondCodeLine := parsed.Blocks[0].Line, parsed.Blocks[1].Line, parsed.Blocks[2].Line
	blockID := func(line int) string { return markdownPrefix + markdown.BlockPrefix + strconv.Itoa(line) }
	for _, line := range []int{codeLine, tableLine} {
		view, content := s.rects[blockID(line)], s.rects[markdownPrefix+markdown.BlockContentPrefix+strconv.Itoa(line)]
		if view.W <= 0 || content.W <= view.W {
			t.Fatalf("block %d should retain its wide content: view %+v, content %+v", line, view, content)
		}
	}
	if i, base, ok := s.overMarkdown(blockID(codeLine)); !ok || i != s.pane || base != blockID(codeLine) {
		t.Fatalf("block target not routed: pane=%d base=%q ok=%v active=%d", i, base, ok, s.pane)
	}
	send := func(line int, button flatte.MouseButton, mod flatte.Mod) {
		r := s.rects[blockID(line)]
		d.Send(flatte.MouseEvent{X: r.X + 1, Y: r.Y, Button: button, Action: flatte.MousePress, Mod: mod, Target: blockID(line), TargetRect: r})
	}
	send(codeLine, flatte.MouseWheelRight, 0)
	codeAt := s.activePane().shownTab().mdAcross[codeLine].at
	if codeAt <= 0 {
		t.Fatalf("horizontal wheel did not move the first code block: %+v", s.activePane().shownTab().mdAcross)
	}
	send(tableLine, flatte.MouseWheelDown, flatte.ModShift)
	tab := s.activePane().shownTab()
	if tab.mdAcross[tableLine].at <= 0 || tab.mdAcross[codeLine].at != codeAt || tab.mdAcross[secondCodeLine].at != 0 {
		t.Fatalf("block positions are not independent: %+v", tab.mdAcross)
	}
	send(codeLine, flatte.MouseWheelLeft, 0)
	if got := s.activePane().shownTab().mdAcross[codeLine].at; got != 0 {
		t.Errorf("left wheel returned first block to %d, want 0", got)
	}
}

func TestMarkdownFootnoteLinksJumpBothWays(t *testing.T) {
	t.Parallel()
	text := "See source[^source].\n\n" + strings.Repeat("Filler paragraph.\n\n", 50) + "[^source]: The source note.\n"
	d := openMarkdown(t, map[string]string{"notes.md": text}, "notes.md")
	s := d.State()
	d.Send(mdPreviewKey)
	d.Settle()
	clickTarget(t, d, markdownPrefix+markdown.LinkPrefix+"0:0")
	d.Settle()
	if at := s.activePane().shownTab().mdScroll.at; at < 40 || !strings.Contains(frameText(d.Frame()), "The source note.") {
		t.Fatalf("reference did not jump to its note at %v:\n%s", at, frameText(d.Frame()))
	}
	clickTarget(t, d, markdownPrefix+markdown.LinkPrefix+"1:0")
	d.Settle()
	if at := s.activePane().shownTab().mdScroll.at; at != 0 {
		t.Fatalf("back link returned to row %v, want the reference at the top", at)
	}
}

func TestMarkdownToggleButtonAndDefaultSetting(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText, "b.md": "# B\n"}, "README.md")
	s := d.State()
	pressID(t, d, idMarkdownToggle)
	d.Settle()
	if !s.previewShown() {
		t.Fatal("the M↓ button should show the rendered view")
	}
	s.settings.cfg.Editor.MarkdownPreview = true
	s.focus.Select(int(PaneTree))
	selectPath(t, d, "b.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != "b.md" || !s.previewShown() {
		t.Fatalf("with Open Markdown rendered on, a Markdown file opens rendered: %+v", s.activePane().tabs)
	}
}

func TestMarkdownRenderedIsRemembered(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": mdText}, "README.md")
	d.Send(mdPreviewKey)
	d.Settle()
	w := d.State().snapshot()
	if len(w.Panes) != 1 || len(w.Panes[0].Tabs) != 1 || !w.Panes[0].Tabs[0].Rendered {
		t.Fatalf("the kept state should say the tab is rendered: %+v", w.Panes)
	}
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"README.md": mdText})
	abs, _ := filepath.Abs(root)
	if err := restore.Save(dir, abs, restore.Workspace{Panes: []restore.Pane{{Tabs: []restore.Tab{{Path: "README.md", Rendered: true}}, Path: "README.md"}}}); err != nil {
		t.Fatal(err)
	}
	again := launch(t, root, stateAt(dir))
	if !again.State().previewShown() || !strings.Contains(frameText(again.Frame()), "• one") {
		t.Fatalf("a tab kept rendered should come back rendered:\n%s", frameText(again.Frame()))
	}
}
