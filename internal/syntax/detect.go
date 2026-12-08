package syntax

import (
	"path/filepath"
	"strings"

	"github.com/odvcencio/gotreesitter/grammars"
)

// Penne names some files itself, over the grammars' detection (which knows
// most names and suffixes): by whole name, then by name beginning, then by
// suffix. The registry sees no suffix in a dotfile (.env, .gitignore), gives
// .conf to Hyprlang where an INI file is far likelier, and does not know
// .jsonc, .plist or .svg. Names are in lower case.
var (
	namedFiles = map[string]string{
		".env":           "properties",
		".npmrc":         "ini",
		".babelrc":       "json",
		".eslintrc":      "json",
		".jsfmtrc":       "json",
		".jshintrc":      "json",
		".prettierrc":    "json",
		".swcrc":         "json",
		".yarnrc":        "yaml",
		".gitignore":     "gitignore",
		".dockerignore":  "gitignore",
		".gitattributes": "gitattributes",
		"dockerfile":     "dockerfile",
		"containerfile":  "dockerfile",
		"go.work":        "gomod",
	}
	namedFilePrefixes = []struct{ prefix, lang string }{
		{".env.", "properties"},
		{"dockerfile.", "dockerfile"},
		{"containerfile.", "dockerfile"},
	}
	namedSuffixes = map[string]string{
		".jsonc": "json", ".ndjson": "json",
		".tmlanguage": "json", ".sublime-settings": "json", ".sublime-commands": "json", ".code-workspace": "json", ".code-snippets": "json",
		".conf":  "ini",
		".env":   "properties",
		".plist": "xml", ".svg": "xml", ".xsl": "xml", ".xslt": "xml", ".rng": "xml", ".qrc": "xml", ".tld": "xml",
		".atom": "xml", ".xul": "xml", ".xbl": "xml", ".xspf": "xml", ".ipr": "xml", ".iws": "xml",
	}
)

// namedLanguage is Penne's name for path's language by whole name or name
// beginning, or "".
func namedLanguage(path string) string {
	base := strings.ToLower(filepath.Base(path))
	if lang, ok := namedFiles[base]; ok {
		return lang
	}
	for _, p := range namedFilePrefixes {
		if strings.HasPrefix(base, p.prefix) {
			return p.lang
		}
	}
	return ""
}

// suffixedLanguage is Penne's name for path's language by suffix when the
// registry found nothing (e nil) or matched a grammar that claims the suffix
// (Hyprlang's .conf); a file the registry knows by name (nginx.conf) keeps
// its answer. "" when neither names the suffix.
func suffixedLanguage(path string, e *grammars.LangEntry) string {
	ext := strings.ToLower(filepath.Ext(path))
	lang, ok := namedSuffixes[ext]
	if !ok {
		return ""
	}
	if e == nil {
		return lang
	}
	for _, claimed := range e.Extensions {
		if strings.EqualFold(claimed, ext) {
			return lang
		}
	}
	return ""
}

// plainText reports files that are prose, whatever a grammar claims:
// .txt is vim's help format to tree-sitter, but a notes file anywhere else.
func plainText(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".txt" || ext == ".log"
}
