package lsp

import (
	"testing"
	"unicode/utf8"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/buffer"
)

// FuzzChangeBetween: the incremental change sent to a server, applied to
// the document it last had, gives the new document exactly (else the
// server works on text the user does not see).
func FuzzChangeBetween(f *testing.F) {
	for _, c := range [][2]string{
		{"", "a"}, {"a", ""}, {"a\nb", "a\nb\nc"}, {"a\nb\nc", "a"}, {"x😀y", "x😀😀y"},
		{"ab\ncd", "ab\nXcd"}, {"é\n", "é\n"}, {"aaa", "aa"}, {"a\n\n", "a\n"},
	} {
		f.Add(c[0], c[1])
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		if !utf8.ValidString(a) || !utf8.ValidString(b) {
			return
		}
		before := buffer.FromString(a)
		// after shares before's chunks, as an edited version does.
		after, _ := before.Replace(buffer.Pos{}, buffer.Pos{Line: before.Lines(), Col: 1 << 30}, b)
		c, changed := ChangeBetween(before, after)
		if !changed {
			if a != b {
				t.Fatalf("%q -> %q: no change", a, b)
			}
			return
		}
		from, to := TextPos(before, c.Range.Start), TextPos(before, c.Range.End)
		if TextPosition(before, from) != c.Range.Start || TextPosition(before, to) != c.Range.End {
			t.Fatalf("%q -> %q: range %v is not on the text", a, b, c.Range)
		}
		got, _ := before.Replace(from, to, c.Text)
		if got.String() != b {
			t.Fatalf("%q -> %q: change %+v gives %q", a, b, c, got.String())
		}
	})
}

// FuzzSemanticTokens: whatever numbers a server sends, the spans drawn
// lie inside their lines, on rune boundaries.
func FuzzSemanticTokens(f *testing.F) {
	f.Add("a😀b\nxyz", []byte{0, 0, 1, 0, 0, 0, 1, 2, 1, 0, 1, 0, 9, 2, 0})
	f.Fuzz(func(t *testing.T, s string, raw []byte) {
		if !utf8.ValidString(s) {
			return
		}
		data := make([]uint32, len(raw))
		for i, v := range raw {
			data[i] = uint32(v)
			if v > 250 {
				data[i] = ^uint32(0) - uint32(255-v) // near the top: deltas that wrap
			}
		}
		legend := protocol.SemanticTokensLegend{
			TokenTypes:     []string{"method", "variable", "type"},
			TokenModifiers: []string{"declaration", "readonly", "defaultLibrary"},
		}
		text := buffer.FromString(s)
		for l, spans := range Spans(DecodeSemanticTokens(data, legend), text) {
			line := text.Line(l)
			for _, sp := range spans {
				if sp.Start < 0 || sp.End > len(line) || sp.Start >= sp.End ||
					sp.Start < len(line) && !utf8.RuneStart(line[sp.Start]) || sp.End < len(line) && !utf8.RuneStart(line[sp.End]) {
					t.Fatalf("span %+v in %q", sp, line)
				}
			}
		}
	})
}
