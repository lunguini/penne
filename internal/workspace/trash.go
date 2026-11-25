package workspace

import (
	"fmt"
	"os"
	"path/filepath"
)

// MoveToTrash moves an item under root to the platform trash, or deletes it
// permanently where the system has no supported trash API.
func MoveToTrash(root, rel string) error {
	base, parts, err := rooted(root, rel)
	if err != nil {
		return err
	}
	parent, _, err := walkParents(base, parts[:len(parts)-1], false)
	if err != nil {
		return err
	}
	path := filepath.Join(parent, parts[len(parts)-1])
	if _, err := os.Lstat(path); err != nil {
		return fmt.Errorf("trash %q: %w", rel, err)
	}
	return moveToTrash(path)
}
