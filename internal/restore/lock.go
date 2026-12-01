package restore

import (
	"os"
	"path/filepath"
)

// A separate inode stays locked while session.json is atomically replaced.
func withLock(dir string, work func() error) error {
	f, err := os.OpenFile(filepath.Join(dir, "session.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return err
	}
	return work()
}
