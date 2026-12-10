package workspace

import "path/filepath"

// Within reports path relative to root when path is root ("."), or inside
// it, by their names: both absolute, or both relative to one folder.
// Symlinks are not followed.
func Within(root, path string) (rel string, ok bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return rel, true
}
