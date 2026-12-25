package workspace

import (
	"path"
	"path/filepath"
	"strings"
)

// MatchTail reports a path one of patterns (path.Match globs) names: a
// pattern matches its name, or the end of its path ("build/out" matches
// every build/out), or, begun with "./", all of it ("./build" matches only
// the one at the top). Files ▸ Hide and Find in Files' globs read patterns so.
func MatchTail(patterns []string, p string) bool {
	if len(patterns) == 0 {
		return false
	}
	parts := strings.Split(filepath.ToSlash(p), "/")
	for _, pat := range patterns {
		pat, top := strings.CutPrefix(strings.TrimSpace(pat), "./")
		pat = strings.Trim(pat, "/")
		if pat == "" {
			continue
		}
		n := strings.Count(pat, "/") + 1
		if n > len(parts) || top && n != len(parts) {
			continue
		}
		if ok, err := path.Match(pat, strings.Join(parts[len(parts)-n:], "/")); err == nil && ok {
			return true
		}
	}
	return false
}

// MatchUnder reports a path patterns name, or one of the folders it is in
// does (MatchTail): "vendor" matches every file under a vendor folder.
func MatchUnder(patterns []string, p string) bool {
	parts := strings.Split(filepath.ToSlash(p), "/")
	for i := len(parts); i > 0; i-- {
		if MatchTail(patterns, strings.Join(parts[:i], "/")) {
			return true
		}
	}
	return false
}
