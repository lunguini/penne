package term

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestLinksAt(t *testing.T) {
	// ^ marks the cell clicked.
	for _, tc := range []struct {
		text, at string
		want     Link
	}{
		{"see window/theme.go:142 for it", "theme", Link{"window/theme.go", 142, 0}},
		{"a.go:12:3: undefined: x", "a.go", Link{"a.go", 12, 3}},
		{"a.go:12:3: undefined: x", "12", Link{"a.go", 12, 3}},
		{"lines a.go:10-20.", "a.go", Link{"a.go", 10, 0}},
		{"⏺ Update(src/app.ts)", "app", Link{"src/app.ts", 0, 0}},
		{"  --> src/main.rs:5:9", "main", Link{"src/main.rs", 5, 9}},
		{"src/a.ts(12,3): error TS1", "a.ts", Link{"src/a.ts", 12, 3}},
		{"`docs/x.md`, and more", "docs", Link{"docs/x.md", 0, 0}},
		{"(see README.md).", "README", Link{"README.md", 0, 0}},
		{`open "my file.txt" now`, "file", Link{"my file.txt", 0, 0}},
		{`  File "a/b.py", line 10, in f`, "b.py", Link{"a/b.py", 10, 0}},
		{"app/[id]/page.tsx", "page", Link{"app/[id]/page.tsx", 0, 0}},
		{"a.go#L12-L20", "a.go", Link{"a.go", 12, 0}},
		{"don't touch it.go", "it.go", Link{"it.go", 0, 0}},
		{"日本 x.go", "x.go", Link{"x.go", 0, 0}},
		{"~/a/b.go", "b.go", Link{"~/a/b.go", 0, 0}},
	} {
		q := NewQueue()
		s := NewScreen(60, 4, q)
		s.Feed([]byte(tc.text))
		before, _, _ := strings.Cut(tc.text, tc.at)
		col := 0
		for _, r := range before {
			col++
			if r >= 0x3000 {
				col++
			}
		}
		if got := s.LinksAt(Pos{Line: 0, Col: col}); !slices.Contains(got, tc.want) {
			t.Errorf("%q at %q: %+v, want %+v", tc.text, tc.at, got, tc.want)
		}
		s.Close()
	}
}

func TestLinksAtWrappedAndHyperlinked(t *testing.T) {
	s := NewScreen(10, 4, NewQueue())
	defer s.Close()
	s.Feed([]byte("internal/app/open.go:7 x"))
	for line := range 2 {
		if got := s.LinksAt(Pos{Line: line, Col: 1}); len(got) == 0 || got[0] != (Link{"internal/app/open.go", 7, 0}) {
			t.Errorf("row %d: %+v", line, got)
		}
	}
	s.Feed([]byte("\r\n\x1b]8;;file:///a/b%20c.go#L4\x1b\\here\x1b]8;;\x1b\\"))
	_, y, _ := s.Cursor()
	if got := s.LinksAt(Pos{Line: s.Scrollback() + y, Col: 1}); len(got) != 1 || got[0] != (Link{"/a/b c.go", 4, 0}) {
		t.Errorf("hyperlink: %+v", got)
	}
	for _, p := range []Pos{{Line: -1}, {Line: 99}, {Col: -1}, {Col: 99}} {
		s.LinksAt(p) // out of range is nothing, not a panic
	}
	if got := linksIn([]rune("https://x.y/z"), 9); len(got) > 0 && got[0].Path == "https://x.y/z" {
		t.Errorf("a web address: %+v", got)
	}
}

func TestHyperlinkWithC1ByteInACharacter(t *testing.T) {
	s := NewScreen(20, 2, NewQueue())
	defer s.Close()
	out := "\x1b]8;;file:///tmp/✳❳.go#L4\x1b\\here\x1b]8;;\x1b\\"
	for i := range len(out) {
		s.Feed([]byte(out[i : i+1]))
	}
	if got, want := s.LinksAt(s.At(0, 1, 0)), []Link{{"/tmp/✳❳.go", 4, 0}}; !slices.Equal(got, want) {
		t.Errorf("hyperlink = %+v, want %+v", got, want)
	}
}

func TestLinkSpanAtFindsWholeLinksAcrossWrappedRows(t *testing.T) {
	s := NewScreen(10, 4, NewQueue())
	defer s.Close()
	s.Feed([]byte("https://x.io/abcdefghijkl!"))
	urlAt := Pos{Line: 1, Col: 2}
	span, ok := s.LinkSpanAt(urlAt)
	if !ok || span.From != (Pos{Line: 0, Col: 0}) || span.To != (Pos{Line: 2, Col: 5}) {
		t.Fatalf("URL span = %+v, %v", span, ok)
	}
	if span.covers(2, 5) || !span.covers(2, 4) {
		t.Fatalf("URL punctuation range = %+v", span)
	}

	styled := s.RenderBack(0, Span{}, nil, span)
	if !strings.Contains(styled, "\x1b[4") {
		t.Fatalf("URL underline missing: %q", styled)
	}
	if s.lineAt(0)[0].Style.Underline != 0 {
		t.Fatal("render changed the terminal cell")
	}
}

func TestLinkSpanAtFindsFilePath(t *testing.T) {
	s := NewScreen(40, 2, NewQueue())
	defer s.Close()
	s.Feed([]byte("see internal/app/open.go:7. now"))
	span, ok := s.LinkSpanAt(Pos{Line: 0, Col: 12})
	if !ok || span.From != (Pos{Line: 0, Col: 4}) || span.To != (Pos{Line: 0, Col: 26}) {
		t.Fatalf("file path span = %+v, %v", span, ok)
	}
}

func TestLinkSpanAtFindsOSC8AndFileLinks(t *testing.T) {
	s := NewScreen(8, 4, NewQueue())
	defer s.Close()
	s.Feed([]byte("\x1b]8;;https://go.dev\x1b\\go.dev/docs\x1b]8;;\x1b\\\r\n"))
	span, ok := s.LinkSpanAt(Pos{Line: 0, Col: 2})
	if !ok || span.From != (Pos{Line: 0, Col: 0}) || span.To != (Pos{Line: 1, Col: 3}) {
		t.Fatalf("OSC 8 span = %+v, %v", span, ok)
	}

	s.Feed([]byte("\x1b]8;;file:///tmp/a.go\x1b\\/tmp/a.go\x1b]8;;\x1b\\"))
	span, ok = s.LinkSpanAt(Pos{Line: 2, Col: 3})
	if !ok || span.Empty() {
		t.Fatalf("file hyperlink span = %+v, %v", span, ok)
	}
}

func TestPlacesInALine(t *testing.T) {
	for _, c := range []struct {
		line, spans string
	}{
		{"ip.go:3:14: undefined: b", "ip.go:3:14 ip.go@3"},
		{"at run (x.go:3) by main(y.go:4)", "x.go:3 x.go@3; y.go:4 y.go@4"},
		{`  File "app/x.py", line 4, in <module>`, "app/x.py app/x.py@4"},
		{"src/a.ts(12,3): error TS1005", "src/a.ts(12,3) src/a.ts@12"},
		{"panic at 10:32:01 in thread 2", ""},
		{"see ip.go and ./run.sh", ""},
		{"a.go:1 b/c.go:2", "a.go:1 a.go@1; b/c.go:2 b/c.go@2"},
	} {
		var got []string
		for _, p := range PlacesIn(c.line) {
			got = append(got, fmt.Sprintf("%s %s@%d", string([]rune(c.line)[p.From:p.To]), p.Links[0].Path, p.Links[0].Line))
		}
		if strings.Join(got, "; ") != c.spans {
			t.Errorf("PlacesIn(%q) = %q, want %q", c.line, strings.Join(got, "; "), c.spans)
		}
	}
}
