package workspace

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

func renameNoReplace(oldPath, newPath string) error {
	err := unix.Renameat2(unix.AT_FDCWD, oldPath, unix.AT_FDCWD, newPath, unix.RENAME_NOREPLACE)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENOSYS), errors.Is(err, unix.ENOTSUP): // a file system without it
		return renameChecked(oldPath, newPath)
	}
	return fmt.Errorf("rename %q to %q: %w", oldPath, newPath, err)
}
