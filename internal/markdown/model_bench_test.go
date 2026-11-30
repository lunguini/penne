package markdown

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// BenchmarkParseFencedGo measures Markdown parsing and syntax highlighting
// together, as syncMarkdown pays for both when a file changes.
func BenchmarkParseFencedGo(b *testing.B) {
	for _, lines := range []int{128, 240, 256, 512, 1024, 10000} {
		b.Run(fmt.Sprintf("%d-lines", lines), func(b *testing.B) {
			var src strings.Builder
			src.WriteString("```go\n")
			for i := range lines {
				src.WriteString("var value")
				src.WriteString(strconv.Itoa(i))
				src.WriteString(" = 1 // TODO: revisit\n")
			}
			src.WriteString("```\n")
			text := src.String()
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			_ = Parse(text) // warm parser and grammar setup outside the timed run
			b.ResetTimer()
			for range b.N {
				_ = Parse(text)
			}
		})
	}
}
