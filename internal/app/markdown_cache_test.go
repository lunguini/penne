package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/penne/internal/markdown"
)

func TestMarkdownDocReadsOnlyThePreparedCache(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": "# Prepared\n\n[link](notes.md)\n"}, "README.md")
	s := d.State()
	if got := s.markdownDoc(s.currentFile().openFile); len(got.Blocks) != 0 || len(got.Links) != 0 {
		t.Fatalf("a cache miss parsed from the view path: %+v", got)
	}
}

func TestLargeMarkdownPreviewUsesCurrentAsyncParse(t *testing.T) {
	text := "```go\n" + strings.Repeat("var value = 1 // TODO: revisit\n", 512) + "```\n"
	if len(text) <= markdownSyncLimit {
		t.Fatalf("test document is %d bytes, want more than %d", len(text), markdownSyncLimit)
	}
	d := openMarkdown(t, map[string]string{"large.md": text}, "large.md")
	s := d.State()
	d.Send(mdPreviewKey)
	d.Settle()
	f := s.currentFile().openFile
	got := s.mdDocs[f.path]
	if got == nil || got.pending || got.version != f.doc.Version() {
		t.Fatalf("large parse was not accepted for the current version: %+v, current=%d", got, f.doc.Version())
	}
	if len(got.doc.Blocks) != 1 || got.doc.Blocks[0].Kind != markdown.Code || len(got.doc.Blocks[0].Spans) == 0 {
		t.Fatalf("large fenced block was not parsed and highlighted: %+v", got.doc.Blocks)
	}
}

func TestMarkdownParseResultForAnOldVersionIsDiscarded(t *testing.T) {
	d := openMarkdown(t, map[string]string{"README.md": "# Original\n"}, "README.md")
	s := d.State()
	f := s.currentFile().openFile
	version := f.doc.Version()
	d.Send(cmdKey('a'))
	typeText(d, "# Fresh\n")
	if f.doc.Version() == version {
		t.Fatal("test edit did not change the file version")
	}
	s.activePane().shownTabRef().rendered = true
	s.putMarkdownDoc(f.path, &mdDoc{version: version, pending: true})
	s.acceptMarkdownParse(f, version, markdown.Parse("# Stale\n"), nil, flatte.Effects[State]{})
	if got := s.mdDocs[f.path]; got != nil {
		t.Fatalf("old parse was retained for version %d: %+v", version, got)
	}
}
