package syntax

import "strings"

var lineCommentPrefixes = map[string]string{
	"bash":          "#",
	"c":             "//",
	"cpp":           "//",
	"desktop":       "#",
	"dockerfile":    "#",
	"editorconfig":  "#",
	"git_config":    "#",
	"gitattributes": "#",
	"gitignore":     "#",
	"go":            "//",
	"hcl":           "#",
	"ini":           "#",
	"java":          "//",
	"javascript":    "//",
	"json5":         "//",
	"kotlin":        "//",
	"make":          "#",
	"nginx":         "#",
	"properties":    "#",
	"python":        "#",
	"ruby":          "#",
	"rust":          "//",
	"sql":           "--",
	"swift":         "//",
	"toml":          "#",
	"tsx":           "//",
	"typescript":    "//",
	"yaml":          "#",
}

// LineComment returns the language's line-comment prefix, when it has one.
func LineComment(language string) (string, bool) {
	prefix, ok := lineCommentPrefixes[strings.ToLower(strings.TrimSpace(language))]
	return prefix, ok
}
