package restore

import (
	"os"
	"path/filepath"
)

// A separate inode stays locked while session.json is atomically replaced.
func withLock(dir string, work func() error) error {
	return WithLock(filepath.Join(dir, "session.lock"), work)
}

// WithLock runs work while no other holder of the lock file at path, in
// this Penne or another, does; the system lets go of it for one that dies.
func WithLock(path string, work func() error) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return err
	}
	return work()
}
