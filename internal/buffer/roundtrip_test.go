package buffer_test

import (
	"testing"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/workspace"
)

// FuzzFileRoundTrip checks that any text file Penne opens is written back
// byte for byte when it was not edited: line endings (LF, CRLF, mixed, a
// stray CR), a final newline or none, a BOM.
func FuzzFileRoundTrip(f *testing.F) {
	for _, s := range []string{
		"", "\n", "\r\n", "a", "a\n", "a\r\n", "a\r", "\r", "\r\r\n",
		"a\r\nb\nc\r\n", "a\nb\r\nc", "\xef\xbb\xbfa\r\n", "a\n\n\n", "\r\n\n\r\n",
		"tab\there\n", "e\u0301 \U0001F468\u200D\U0001F469 中文 שלום\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		file, err := workspace.Parse("f", []byte(s))
		if err != nil {
			return // binary or too large: not opened as text
		}
		text := buffer.NewFile(file.Lines, file.CRLF, file.FinalNewline, file.AlternateEndings)
		if got := text.FileString(); got != s {
			t.Fatalf("round trip %q -> %q", s, got)
		}
		// An edit that changes nothing keeps the bytes too.
		end := buffer.Pos{Line: text.Lines() - 1, Col: len(text.Line(text.Lines() - 1))}
		mid := text.Clamp(buffer.Pos{Line: text.Lines() / 2})
		same, _ := text.Replace(mid, mid, "")
		if got := same.FileString(); got != s {
			t.Fatalf("no-op edit %q -> %q", s, got)
		}
		whole := text.Slice(buffer.Pos{}, end)
		again, _ := text.Replace(buffer.Pos{}, end, whole)
		_ = again.FileString() // must not panic
	})
}
