package syntax

import "strings"

var lineCommentPrefixes = map[string]string{
	"bash":       "#",
	"c":          "//",
	"cpp":        "//",
	"go":         "//",
	"java":       "//",
	"javascript": "//",
	"kotlin":     "//",
	"python":     "#",
	"ruby":       "#",
	"rust":       "//",
	"sql":        "--",
	"swift":      "//",
	"toml":       "#",
	"tsx":        "//",
	"typescript": "//",
	"yaml":       "#",
}

// LineComment returns the language's line-comment prefix, when it has one.
func LineComment(language string) (string, bool) {
	prefix, ok := lineCommentPrefixes[strings.ToLower(strings.TrimSpace(language))]
	return prefix, ok
}
