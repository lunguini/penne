package workspace

import (
	"io/fs"
	"os"
	"path/filepath"
)

// WriteAtomic makes path hold data with permissions perm, through a
// temporary file beside it that is synced and renamed over it, so a crash
// leaves the old file or the new one. Missing folders are made with dirPerm.
func WriteAtomic(path string, data []byte, perm, dirPerm fs.FileMode) error {
	return ReplaceAtomic(path, perm, dirPerm, filling(data, perm, (*os.File).Sync))
}

// WriteAtomicSoon is WriteAtomic for one of many files: a crash of Penne
// loses nothing, but a power cut can until the next WriteAtomic on the same
// drive.
func WriteAtomicSoon(path string, data []byte, perm, dirPerm fs.FileMode) error {
	return ReplaceAtomic(path, perm, dirPerm, filling(data, perm, handOver))
}

// WriteNew is WriteAtomic for a file that is not there: one made meanwhile
// is left alone (fs.ErrExist).
func WriteNew(path string, data []byte, perm, dirPerm fs.FileMode) error {
	return placeAtomic(path, perm, dirPerm, filling(data, perm, (*os.File).Sync), renameNoReplace)
}

// filling writes data to the name it is given, as durable as sync makes it.
func filling(data []byte, perm fs.FileMode, sync func(*os.File) error) func(tmp string) error {
	return func(tmp string) error {
		f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		if err == nil {
			err = sync(f)
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	}
}

// ReplaceAtomic makes path's new content through fill, which creates tmp:
// a name in path's folder no file has. It is then given perm and renamed
// over path; on any failure it is removed and path is left as it was.
// Missing folders are made with dirPerm.
func ReplaceAtomic(path string, perm, dirPerm fs.FileMode, fill func(tmp string) error) error {
	return placeAtomic(path, perm, dirPerm, fill, os.Rename)
}

// placeAtomic is ReplaceAtomic with how the file made is put at path.
func placeAtomic(path string, perm, dirPerm fs.FileMode, fill func(tmp string) error, place func(from, to string) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_ = f.Close()
	if err := os.Remove(tmp); err != nil {
		return err
	}
	err = fill(tmp)
	if err == nil {
		err = os.Chmod(tmp, perm)
	}
	if err == nil {
		err = place(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
