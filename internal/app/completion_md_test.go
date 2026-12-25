package app

import (
	"context"
	"slices"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/livemd"
	"github.com/lunguini/penne/internal/markdown"
	"github.com/lunguini/penne/internal/search"
)

// A link's target lists the project's files when its request runs, not on
// the loop the source is made on.
func TestMarkdownLinkCompletionListsFilesOffTheLoop(t *testing.T) {
	t.Parallel()
	d := markdownWorkspace(t, "# Guide\n\nSee [it](")
	s := d.State()
	f := s.currentFile()
	lists, list := 0, s.projectFiles()
	s.fileList = func() []search.File { lists++; return list() }
	source := s.markdownSource(f.openFile, f.doc.Cursor())
	if lists != 0 {
		t.Fatalf("the project's files were listed %d time(s) on the loop", lists)
	}
	got, err := source(context.Background(), completionRequest{text: f.doc.Text(), version: f.lspVersion, pos: f.doc.Cursor()})
	if err != nil || lists != 1 || len(got.items) == 0 {
		t.Fatalf("listed %d time(s), %d items, %v", lists, len(got.items), err)
	}
}

func TestMarkdownCompletionAt(t *testing.T) {
	t.Parallel()
	text := buffer.New([]string{
		"See [the guide](docs/gu", // 0
		"![logo](",                // 1
		"[a](#intr",               // 2
		"[b](other.md#se",         // 3
		"```py",                   // 4
		"x = 1",                   // 5
		"```",                     // 6: closes the fence
		"[c](https://example.com", // 7
		"[d](done) and more",      // 8
		"  ~~~",                   // 9
		"```go run",               // 10
	})
	end := func(line int) buffer.Pos { return buffer.Pos{Line: line, Col: len(text.Line(line))} }
	live := livemd.New(text.String(), markdown.Parse(text.String()))
	for _, tc := range []struct {
		at   buffer.Pos
		want mdCompletion
	}{
		{end(0), mdCompletion{spot: mdPath, start: len("See [the guide](")}},
		{end(1), mdCompletion{spot: mdPath, start: len("![logo](")}},
		{end(2), mdCompletion{spot: mdAnchor, start: len("[a](#")}},
		{end(3), mdCompletion{spot: mdAnchor, start: len("[b](other.md#"), file: "other.md"}},
		{end(4), mdCompletion{spot: mdFence, start: 3}},
		{end(6), mdCompletion{}}, // a closing fence names no language
		{end(7), mdCompletion{}},
		{end(8), mdCompletion{}},
		{end(9), mdCompletion{spot: mdFence, start: 5}},
		{end(10), mdCompletion{}},
		{buffer.Pos{Line: 0, Col: 4}, mdCompletion{}},
	} {
		if got := markdownCompletionAt(text, tc.at, nil); got != tc.want {
			t.Errorf("at %v: %+v, want %+v", tc.at, got, tc.want)
		}
		if got := markdownCompletionAt(text, tc.at, live); got != tc.want {
			t.Errorf("live at %v: %+v, want %+v", tc.at, got, tc.want)
		}
	}
	if got := completionStart("x.md", text, end(0), nil); got != len("See [the guide](") {
		t.Errorf("completionStart in a link = %d", got)
	}
	if got := completionStart("x.txt", text, end(0), nil); got != len("See [the guide](docs/") {
		t.Errorf("completionStart outside Markdown = %d (the word)", got)
	}
}

// markdownWorkspace opens docs/guide.md, holding text, among other files.
func markdownWorkspace(t *testing.T, text string) *flatest.Driver[State] {
	t.Helper()
	root := restoreRoot(t, map[string]string{
		"README.md":        "# Readme\n",
		"img/logo.png":     "png",
		"docs/guide.md":    text,
		"docs/other.md":    "# Other\n\n## Setting up\n\n- item\n\n  ### In a list\n",
		"docs/my notes.md": "notes\n",
	})
	d := launch(t, root)
	d.State().settings.cfg.Editor.Suggest = config.SuggestAsked
	openAll(t, d, "docs/guide.md")
	f := d.State().currentFile()
	f.doc.SetCursor(buffer.Pos{Line: f.doc.Lines() - 1, Col: len(f.doc.Line(f.doc.Lines() - 1))}, false)
	d.State().focus.Select(int(PaneEditor))
	return d
}

// In a link's target ⌃Space suggests the workspace's files as paths from
// the document; typing filters them, Tab puts one in; after its "#" the
// headings of the file it names (read from disk) are suggested.
func TestMarkdownLinkCompletion(t *testing.T) {
	t.Parallel()
	d := markdownWorkspace(t, "# Guide\n\nSee ")
	s := d.State()
	typeText(d, "[it](")
	d.Send(ctrlSpace)
	d.Settle()
	got := suggested(s)
	for _, want := range []string{"other.md", "my%20notes.md", "../README.md", "../img/logo.png"} {
		if !slices.Contains(got, want) {
			t.Fatalf("suggested %v, want %q among them", got, want)
		}
	}
	if slices.Contains(got, "guide.md") || got[0] != "my%20notes.md" && got[0] != "other.md" {
		t.Fatalf("suggested %v: the document itself, or a nearer file not first", got)
	}
	typeText(d, "../re")
	d.Settle()
	if got := suggested(s); len(got) == 0 || got[0] != "../README.md" {
		t.Fatalf("typing a path filtered to %v", got)
	}
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got := lastLine(s); got != "See [it](../README.md)" { // its closer was typed with the opener
		t.Fatalf("accepted: %q", got)
	}

	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Line: f.doc.Lines() - 1, Col: len("See [it](")}, false)
	f.doc.Insert("other.md#")
	d.Send(ctrlSpace)
	d.Settle()
	if got := suggested(s); !slices.Equal(got, []string{"other", "setting-up", "in-a-list"}) {
		t.Fatalf("headings of other.md: %v", got)
	}
	typeText(d, "set")
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got := lastLine(s); got != "See [it](other.md#setting-up../README.md)" {
		t.Fatalf("accepted the anchor: %q", got)
	}
}

// "](#" suggests the document's own headings; ")" ends the target and
// closes the list.
func TestMarkdownOwnAnchors(t *testing.T) {
	t.Parallel()
	d := markdownWorkspace(t, "# Guide\n\n## Two words\n\n## Two words\n\nback to [top](#")
	s := d.State()
	d.Send(ctrlSpace)
	d.Settle()
	if got := suggested(s); !slices.Equal(got, []string{"guide", "two-words", "two-words-1"}) {
		t.Fatalf("own headings: %v", got)
	}
	typeText(d, "gu)")
	d.Settle()
	if s.completion.open {
		t.Fatal(`")" left the list open`)
	}
}

// After a fence's backticks the languages are suggested; inside a fence,
// and in prose, a trigger typed opens nothing.
func TestMarkdownFenceLanguages(t *testing.T) {
	t.Parallel()
	d := markdownWorkspace(t, "# Guide\n\n")
	s := d.State()
	s.settings.cfg.Editor.Suggest = "" // as you type
	typeText(d, "```")
	d.Settle()
	if got := suggested(s); !slices.Contains(got, "go") || !slices.Contains(got, "python") {
		t.Fatalf("the third backtick suggested %v", got)
	}
	typeText(d, "pyth")
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got := lastLine(s); got != "```python" {
		t.Fatalf("accepted: %q", got)
	}
	d.Send(key(flatte.KeyEnter))
	typeText(d, "x = (1)\n```")
	d.Settle()
	if s.completion.open {
		t.Fatalf("a closing fence or a ( in code opened %v", suggested(s))
	}
	d.Send(key(flatte.KeyEnter))
	typeText(d, "a (b) # c")
	d.Settle()
	if s.completion.open {
		t.Fatalf("prose triggers opened %v", suggested(s))
	}
}
