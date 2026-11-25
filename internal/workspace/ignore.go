package workspace

import (
	"context"
	"errors"
	"io"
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
	patterns, _ := readPatternsContext(context.Background(), path, domain)
	return patterns
}

func readPatternsContext(ctx context.Context, path string, domain []string) ([]gitignore.Pattern, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil
	}
	f, err := os.OpenFile(path, ignoreOpenFlags, 0)
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil
	}
	var data []byte
	buf := make([]byte, 32<<10)
	for len(data) <= maxIgnoreBytes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		want := min(len(buf), maxIgnoreBytes+1-len(data))
		n, readErr := f.Read(buf[:want])
		data = append(data, buf[:n]...)
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return nil, nil
		}
		if n == 0 {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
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
	return ps, nil
}

// splitPath splits a slash-separated relative path; "" is the root (nil).
func splitPath(rel string) []string {
	if rel == "" {
		return nil
	}
	return strings.Split(rel, "/")
}
