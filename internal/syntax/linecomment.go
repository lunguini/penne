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
	"less":          "//",
	"make":          "#",
	"nginx":         "#",
	"properties":    "#",
	"python":        "#",
	"ruby":          "#",
	"rust":          "//",
	"scss":          "//",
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

// blockComments are the languages' block-comment delimiters, by the name
// LineComment's table uses. A language absent here has none (Python,
// the shell and the config files: their line comment is all they have).
var blockComments = map[string][2]string{
	"c": {"/*", "*/"}, "cpp": {"/*", "*/"}, "css": {"/*", "*/"}, "go": {"/*", "*/"}, "hcl": {"/*", "*/"},
	"html": {"<!--", "-->"}, "java": {"/*", "*/"}, "javascript": {"/*", "*/"}, "json5": {"/*", "*/"},
	"kotlin": {"/*", "*/"}, "rust": {"/*", "*/"}, "sql": {"/*", "*/"}, "swift": {"/*", "*/"},
	"tsx": {"/*", "*/"}, "typescript": {"/*", "*/"}, "xml": {"<!--", "-->"},
	"scss": {"/*", "*/"}, "less": {"/*", "*/"}, "vue": {"<!--", "-->"}, "svelte": {"<!--", "-->"}, "astro": {"<!--", "-->"},
}

// BlockComment returns the language's block-comment delimiters, when it
// has them.
func BlockComment(language string) (open, close string, ok bool) {
	pair, ok := blockComments[strings.ToLower(strings.TrimSpace(language))]
	return pair[0], pair[1], ok
}
