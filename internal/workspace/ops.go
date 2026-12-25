package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// CreateFile makes an empty file under root, creating missing parent folders.
func CreateFile(root, rel string) error {
	base, parts, err := rooted(root, rel)
	if err != nil {
		return err
	}
	parent, created, err := walkParents(base, parts[:len(parts)-1], true)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(parent, parts[len(parts)-1]), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		removeDirs(created)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(file.Name())
		removeDirs(created)
		return err
	}
	return nil
}

// CreateDir makes a directory under root, creating missing parent folders.
func CreateDir(root, rel string) error {
	base, parts, err := rooted(root, rel)
	if err != nil {
		return err
	}
	parent, created, err := walkParents(base, parts[:len(parts)-1], true)
	if err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(parent, parts[len(parts)-1]), 0o755); err != nil {
		removeDirs(created)
		return err
	}
	return nil
}

// MakeDirs makes the folder rel under root and those it lies in, where they
// are missing. made are the ones it made, outermost first, for RemoveMade.
func MakeDirs(root, rel string) (made []string, err error) {
	if rel == "" {
		return nil, nil
	}
	base, parts, err := rooted(root, rel)
	if err != nil {
		return nil, err
	}
	_, made, err = walkParents(base, parts, true)
	for i := range made { // as root is written
		made[i] = filepath.Join(root, filepath.Join(parts[:len(parts)-len(made)+i+1]...))
	}
	return made, err
}

// RemoveMade removes the folders of MakeDirs that are empty, innermost first.
func RemoveMade(made []string) { removeDirs(made) }

// Rename moves a file, link, or directory under root without replacing a
// destination. A case-only rename is supported on case-insensitive disks.
func Rename(root, from, to string) error {
	base, oldParts, err := rooted(root, from)
	if err != nil {
		return err
	}
	base2, newParts, err := rooted(root, to)
	if err != nil {
		return err
	}
	if base != base2 {
		return errors.New("rename paths have different roots")
	}
	oldParent, _, err := walkParents(base, oldParts[:len(oldParts)-1], false)
	if err != nil {
		return err
	}
	newParent, _, err := walkParents(base, newParts[:len(newParts)-1], false)
	if err != nil {
		return err
	}
	oldPath := filepath.Join(oldParent, oldParts[len(oldParts)-1])
	newPath := filepath.Join(newParent, newParts[len(newParts)-1])
	oldInfo, err := os.Lstat(oldPath)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(newPath); err == nil {
		if !caseAlias(oldPath, newPath, oldInfo, info) {
			return fmt.Errorf("rename %q: %w", to, fs.ErrExist)
		}
		return renameCaseOnly(oldPath, newPath)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return renameNoReplace(oldPath, newPath)
}

func caseAlias(oldPath, newPath string, oldInfo, newInfo fs.FileInfo) bool {
	if !os.SameFile(oldInfo, newInfo) || !strings.EqualFold(filepath.Clean(oldPath), filepath.Clean(newPath)) {
		return false
	}
	entries, err := os.ReadDir(filepath.Dir(oldPath))
	if err != nil {
		return false
	}
	oldName, newName := filepath.Base(oldPath), filepath.Base(newPath)
	hasOld, hasNew := false, false
	for _, entry := range entries {
		hasOld = hasOld || entry.Name() == oldName
		hasNew = hasNew || entry.Name() == newName
	}
	return hasOld && !hasNew
}

// Duplicate copies a file or symlink beside itself with a free "copy" name.
func Duplicate(root, rel string) (string, error) {
	return DuplicateAvoiding(root, rel, nil)
}

// DuplicateAvoiding also skips names held by open files that are not on disk.
func DuplicateAvoiding(root, rel string, occupied []string) (string, error) {
	base, parts, err := rooted(root, rel)
	if err != nil {
		return "", err
	}
	parent, _, err := walkParents(base, parts[:len(parts)-1], false)
	if err != nil {
		return "", err
	}
	source := filepath.Join(parent, parts[len(parts)-1])
	info, err := os.Lstat(source)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return "", fmt.Errorf("duplicate %q: not a file", rel)
	}
	name := parts[len(parts)-1]
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		stem, ext = name, ""
	}
	occupiedNames := make(map[string]bool, len(occupied))
	for _, name := range occupied {
		occupiedNames[filepath.ToSlash(filepath.Clean(filepath.FromSlash(name)))] = true
	}
	parentRel := filepath.ToSlash(filepath.Dir(filepath.FromSlash(strings.Join(parts, "/"))))
	if parentRel == "." {
		parentRel = ""
	}
	for i := 1; ; i++ {
		copyName := stem + " copy" + ext
		if i > 1 {
			copyName = fmt.Sprintf("%s copy %d%s", stem, i, ext)
		}
		copyRel := filepath.ToSlash(filepath.Join(filepath.FromSlash(parentRel), copyName))
		if parentRel == "" {
			copyRel = copyName
		}
		if occupiedNames[copyRel] {
			continue
		}
		dest := filepath.Join(parent, copyName)
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(source)
			if err != nil {
				return "", err
			}
			if err := os.Symlink(link, dest); err != nil {
				if errors.Is(err, fs.ErrExist) {
					continue
				}
				return "", err
			}
			return copyRel, nil
		}
		out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		in, err := os.Open(source)
		if err == nil {
			_, err = io.Copy(out, in)
			if closeErr := in.Close(); err == nil {
				err = closeErr
			}
		}
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(dest)
			return "", err
		}
		return copyRel, nil
	}
}

func rooted(root, rel string) (string, []string, error) {
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", nil, fmt.Errorf("path %q: invalid path", rel)
	}
	rel = filepath.ToSlash(rel)
	if filepath.IsAbs(filepath.FromSlash(rel)) || filepath.VolumeName(filepath.FromSlash(rel)) != "" {
		return "", nil, fmt.Errorf("path %q: path escapes root", rel)
	}
	parts := strings.Split(rel, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", nil, fmt.Errorf("path %q: invalid path", rel)
		}
	}
	base, err := filepath.Abs(root)
	if err != nil {
		return "", nil, err
	}
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(base)
	if err != nil {
		return "", nil, err
	}
	if !info.IsDir() {
		return "", nil, fmt.Errorf("root %q: not a directory", root)
	}
	return base, parts, nil
}

func walkParents(root string, parts []string, create bool) (string, []string, error) {
	current := root
	var made []string
	for _, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) && create {
			if err := os.Mkdir(current, 0o755); err != nil {
				removeDirs(made)
				return "", nil, err
			}
			made = append(made, current)
			info, err = os.Lstat(current)
		}
		if err != nil {
			removeDirs(made)
			return "", nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			removeDirs(made)
			return "", nil, fmt.Errorf("path %q: parent is not a directory", current)
		}
	}
	return current, made, nil
}

func removeDirs(paths []string) {
	for i := len(paths) - 1; i >= 0; i-- {
		_ = os.Remove(paths[i])
	}
}

func renameCaseOnly(oldPath, newPath string) error {
	parent := filepath.Dir(oldPath)
	for range 8 {
		var random [12]byte
		if _, err := rand.Read(random[:]); err != nil {
			return err
		}
		temporary := filepath.Join(parent, ".penne-rename-"+hex.EncodeToString(random[:]))
		if _, err := os.Lstat(temporary); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := renameNoReplace(oldPath, temporary); err != nil {
			return err
		}
		if err := renameNoReplace(temporary, newPath); err != nil {
			if restoreErr := renameNoReplace(temporary, oldPath); restoreErr != nil {
				return fmt.Errorf("rename %q: %w (could not restore %q: %w)", newPath, err, oldPath, restoreErr)
			}
			return err
		}
		return nil
	}
	return errors.New("could not find a temporary name for case-only rename")
}

// renameChecked is a rename that looks for the target first, where the
// system cannot refuse to replace it in one step.
func renameChecked(oldPath, newPath string) error {
	if _, err := os.Lstat(newPath); err == nil {
		return fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(oldPath, newPath)
}
