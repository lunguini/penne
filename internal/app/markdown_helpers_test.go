package app

import (
	"path/filepath"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/penne/internal/markdown"
)

func TestMarkdownFileReferenceIsSharedByLinksAndImages(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	s := testState(t, root)
	name, target, abs, ok := s.markdownFileReference("docs/read me.md", "../assets/my%20image.png#crop")
	wantAbs := filepath.Join(root, "assets", "my image.png")
	if !ok || name != "../assets/my image.png" || target != filepath.Join("assets", "my image.png") || abs != wantAbs {
		t.Fatalf("resolved local ref = (%q, %q, %q, %v), want (%q, %q, %q, true)", name, target, abs, ok,
			"../assets/my image.png", filepath.Join("assets", "my image.png"), wantAbs)
	}
	if imagePath, ok := s.markdownImagePath("docs/read me.md", "../assets/my%20image.png#crop"); !ok || imagePath != abs {
		t.Fatalf("image path = %q, %v; want the shared disk path %q", imagePath, ok, abs)
	}
	absolute := filepath.Join(root, "assets", "my image.png")
	_, target, disk, ok := s.markdownFileReference("docs/read me.md", absolute)
	if !ok || target != filepath.Join("assets", "my image.png") || disk != absolute {
		t.Fatalf("absolute in-workspace ref = (%q, %q, %v), want a relative tab path and absolute disk path", target, disk, ok)
	}
}

func TestMarkdownImageWalkerVisitsNestedBlocksAndFootnotes(t *testing.T) {
	t.Parallel()
	doc := markdown.Parse("![top](top.png)\n\n- nested\n  - ![list](list.png)\n\n> ![quote](quote.png)\n\nSee note[^n].\n\n[^n]: ![foot](foot.png)\n\n    A note (its last paragraph carries the back link).\n")
	got := map[string]bool{}
	eachMarkdownImage(doc, func(src string) { got[src] = true })
	for _, src := range []string{"top.png", "list.png", "quote.png", "foot.png"} {
		if !got[src] {
			t.Errorf("walker missed %q: %v", src, got)
		}
	}
}

func TestMarkdownImageCachePrunesClosedDocuments(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"README.md": "![logo](logo.png)\n"}, "README.md")
	s := d.State()
	f := s.currentFile().openFile
	key, _, _ := s.markdownImageKey(f.path, "logo.png")
	s.activePane().shownTabRef().rendered = true
	s.syncMarkdown(flatte.Effects[State]{}, true)
	if s.mdImages[key] == nil {
		t.Fatal("a rendered document did not retain its image cache entry")
	}
	s.syncMarkdown(flatte.Effects[State]{}, false)
	if s.mdImages[key] == nil {
		t.Fatal("an unchanged rendered document lost its image cache entry")
	}
	s.activePane().shownTabRef().rendered = false
	s.syncMarkdown(flatte.Effects[State]{}, false)
	if s.mdImages[key] != nil {
		t.Fatalf("closed preview kept image cache entry %q", key)
	}
}
