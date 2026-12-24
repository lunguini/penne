package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Pending is a file's new content, written beside it and not yet in its
// place. A change across files prepares every file before it places the
// first: what can fail for want of room or permission fails while no file
// has changed, and placing is a rename each.
type Pending struct {
	path, resolved, tmp string
	was, made           Version
}

// Beside is the path name has in the folder of the file t leads to.
func (t FileTarget) Beside(name string) string { return filepath.Join(filepath.Dir(t.path), name) }

// Prepare writes content for the file at path into tmp, a new file in the
// same folder (FileTarget.Beside), checking path as SavePath does. The
// content is durable once Settle has run.
func Prepare(path, content string, was Version, target FileTarget, tmp string) (*Pending, error) {
	abs, resolved, now, err := checkSave(path, was, target)
	if err != nil {
		return nil, err
	}
	mode, err := saveMode(resolved, path)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	made, err := fillTemp(f, content, mode, handOver)
	if err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	return &Pending{path: abs, resolved: resolved, tmp: tmp, was: now, made: made}, nil
}

// Place puts the prepared content in the file's place, unless the file, or
// where its path leads, changed since it was prepared.
func (p *Pending) Place() (Saved, error) {
	if now, err := stillThere(p.path, p.resolved, p.was); err != nil {
		return Saved{Version: now}, err
	}
	if err := os.Rename(p.tmp, p.resolved); err != nil {
		return Saved{}, err
	}
	return Saved{Version: p.made, Target: FileTarget{path: p.resolved}}, nil
}

// Discard removes the prepared content, if it is not in its place.
func (p *Pending) Discard() { _ = os.Remove(p.tmp) }

// Settle makes the content of all of prepared safe from a power cut, in
// one go for all of them.
func Settle(prepared []*Pending) error {
	paths := make([]string, len(prepared))
	for i, p := range prepared {
		paths[i] = p.tmp
	}
	return flushDrives(paths)
}

// stillThere is the last look before a save replaces the file at resolved,
// which path led to and was at version was.
func stillThere(path, resolved string, was Version) (Version, error) {
	if again, err := resolvePath(path); err != nil || again != resolved {
		return Version{}, errors.New("the path led elsewhere while it was saved")
	}
	fi, err := os.Lstat(resolved)
	now, err := current(resolved, was, fi, err)
	if err == nil && !now.Same(was) {
		err = ErrChangedOnDisk
	}
	return now, err
}

// checkSave is what a save looks at first: where path leads, and that it
// is target and still at version was. now is its version.
func checkSave(path string, was Version, target FileTarget) (abs, resolved string, now Version, err error) {
	if abs, err = filepath.Abs(path); err != nil {
		return "", "", Version{}, err
	}
	if resolved, err = resolvePath(abs); err != nil {
		return "", "", Version{}, err
	}
	fi, statErr := os.Lstat(resolved)
	now, err = current(resolved, was, fi, statErr)
	switch {
	case err != nil:
		return "", "", Version{}, err
	case target.path != "" && target.path != resolved:
		err = ErrMoved
	case was.Known() && !now.Same(was):
		err = ErrChangedOnDisk
	}
	return abs, resolved, now, err
}

// saveMode is the permissions a save over path gives the new file: the old
// one's.
func saveMode(path, name string) (os.FileMode, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return 0o644, nil
	case err != nil:
		return 0, err
	case !info.Mode().IsRegular():
		return 0, fmt.Errorf("write %q: not a regular file", name)
	}
	return info.Mode().Perm(), nil
}

// fillTemp writes content to f, a new file, with mode, makes it as durable
// as sync does and closes it. The rename that follows keeps the version's
// identity and time.
func fillTemp(f *os.File, content string, mode os.FileMode, sync func(*os.File) error) (Version, error) {
	_, err := f.WriteString(content)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = sync(f)
	}
	var fi os.FileInfo
	if err == nil {
		fi, err = f.Stat()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Version{}, err
	}
	v := VersionOf(content)
	v.Mod, v.info = fi.ModTime(), fi
	return v, nil
}
