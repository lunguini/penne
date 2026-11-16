package workspace

import (
	"os"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

// maxIgnoreBytes bounds a single ignore file; a larger one is read up to
// the limit (a pathological file cannot stall the scan).
const maxIgnoreBytes = 1 << 20

// readPatterns parses the gitignore-format file at path, scoping its
// patterns to domain (the slash-separated directory it lives in, split).
// A missing or unreadable file yields no patterns: ignore rules only ever
// hide entries, so failing open shows more, never less.
func readPatterns(path string, domain []string) []gitignore.Pattern {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if len(data) > maxIgnoreBytes {
		data = data[:maxIgnoreBytes]
	}
	var ps []gitignore.Pattern
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		ps = append(ps, gitignore.ParsePattern(line, domain))
	}
	return ps
}

// splitPath splits a slash-separated relative path; "" is the root (nil).
func splitPath(rel string) []string {
	if rel == "" {
		return nil
	}
	return strings.Split(rel, "/")
}
