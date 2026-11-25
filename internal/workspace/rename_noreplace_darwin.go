package workspace

import (
	"errors"
	"fmt"
	"io/fs"

	"golang.org/x/sys/unix"
)

func renameNoReplace(oldPath, newPath string) error {
	err := unix.RenamexNp(oldPath, newPath, unix.RENAME_EXCL)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EEXIST):
		return fmt.Errorf("rename %q: %w", newPath, fs.ErrExist)
	case errors.Is(err, unix.ENOTSUP), errors.Is(err, unix.EINVAL): // a volume without it
		return renameChecked(oldPath, newPath)
	}
	return fmt.Errorf("rename %q to %q: %w", oldPath, newPath, err)
}
