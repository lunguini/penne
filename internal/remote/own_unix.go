//go:build unix

package remote

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// maxSocket is the longest path a Unix socket has on macOS (Linux takes
// four bytes more).
const maxSocket = 103

// ownDir is an error unless dir is a folder (no link) of the user's that
// nobody else can enter. With make it is created, and one of the user's
// open to others is closed to them.
func ownDir(dir string, make bool) error {
	if make {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.IsDir() || !ok || int(st.Uid) != os.Geteuid() {
		return errors.New("not a folder of yours: " + dir)
	}
	if fi.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if make {
		return os.Chmod(dir, fs.FileMode(0o700))
	}
	return errors.New("other users can enter " + dir)
}
