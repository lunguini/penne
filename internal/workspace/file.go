package workspace

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxViewBytes is the largest file the editor opens (about 5M lines of
// code): it loads files in full, and opening costs ~75 ms per million
// lines. Larger files are refused with ErrTooLarge until files are mapped
// rather than read.
const MaxViewBytes = 128 << 20

var (
	// ErrBinary reports a file that is not UTF-8 text.
	ErrBinary = errors.New("binary file")
	// ErrTooLarge reports a file above MaxViewBytes.
	ErrTooLarge = errors.New("file too large to view")
	// ErrChangedOnDisk reports a save blocked by a newer version.
	ErrChangedOnDisk = errors.New("it changed on disk")
	// ErrMoved reports a save blocked because the path leads to another file
	// than the one opened (a symbolic link was changed).
	ErrMoved = errors.New("its link leads to another file now")
)

// Endings are how a text's lines end: the first line's ending (the one
// the others are read against, and the one a new line takes), whether the
// last line ends with a line break, and the lines whose ending differs
// from the first's, if they are mixed.
type Endings struct {
	CRLF             bool   // the first line ending is "\r\n"
	FinalNewline     bool   // the text ends with a line ending
	AlternateEndings []bool // lines with an ending different from the first, if mixed
}

// File is a text file read for editing.
type File struct {
	Path  string // relative to the workspace root, slash-separated
	Lines []string
	Endings
	Version Version
	Target  FileTarget
}

// FileTarget is where an open file's path led, its links followed; zero when
// any place will do.
type FileTarget struct {
	path string
}

// Renamed follows a move of the target or an enclosing directory.
func (t FileTarget) Renamed(from, to string) FileTarget {
	if from == "" || t.path == "" {
		return t
	}
	if rel, ok := Within(from, t.path); ok {
		t.path = filepath.Join(to, rel)
	}
	return t
}

// Version identifies a file's content: Sum, with the time and size that
// say without reading that it is likely the same. Gone is no file there.
type Version struct {
	Mod  time.Time
	Size int64
	Sum  [sha256.Size]byte
	Gone bool
	info fs.FileInfo
}

// Known reports a version that was read (or found gone), not the zero one.
func (v Version) Known() bool { return v.Gone || v.Sum != [sha256.Size]byte{} }

// VersionOf is the version of a file with content, wherever it is.
func VersionOf(content string) Version {
	return Version{Size: int64(len(content)), Sum: sha256.Sum256([]byte(content))}
}

// ReadOnly reports a file on disk without a write bit for its owner, as
// vendored and generated files are. A save keeps the mode, so it stays so.
func (v Version) ReadOnly() bool { return v.info != nil && !v.Gone && v.info.Mode().Perm()&0o200 == 0 }

// Same reports the same content.
func (v Version) Same(w Version) bool { return v.Gone == w.Gone && v.Sum == w.Sum }

// Current is the version of the file at path now; it is read only when its
// time or size differ from was's.
func Current(path string, was Version) (Version, error) {
	fi, err := os.Stat(path)
	return current(path, was, fi, err)
}

func current(path string, was Version, fi fs.FileInfo, err error) (Version, error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Version{Gone: true}, nil
	case err != nil:
		return Version{}, err
	case !fi.Mode().IsRegular():
		return Version{}, fmt.Errorf("read %q: not a regular file", path)
	}
	if was.info != nil && os.SameFile(was.info, fi) && fi.ModTime().Equal(was.Mod) && fi.Size() == was.Size {
		return was, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return Version{}, err
	}
	defer f.Close()
	if fi, err = f.Stat(); err != nil { // before reading: a write meanwhile shows next time
		return Version{}, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return Version{}, err
	}
	return Version{Mod: fi.ModTime(), Size: fi.Size(), Sum: [sha256.Size]byte(h.Sum(nil)), info: fi}, nil
}

// ReadFile reads rel (slash-separated, relative to root) as text. It rejects
// paths that escape root, files larger than MaxViewBytes, and content that is
// not valid UTF-8 or contains NUL bytes. Line endings (LF, CRLF) are
// stripped; a trailing newline does not produce an extra empty line.
func ReadFile(root, rel string) (File, error) {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return File{}, fmt.Errorf("read %q: path escapes workspace", rel)
	}
	return readFile(filepath.Join(root, filepath.FromSlash(rel)), rel)
}

// ReadPath is ReadFile for a file anywhere, by its absolute path.
func ReadPath(path string) (File, error) {
	if !filepath.IsAbs(path) {
		return File{}, fmt.Errorf("read %q: not an absolute path", path)
	}
	return readFile(path, path)
}

func readFile(path, name string) (File, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return File{}, err
	}
	path, err = resolvePath(abs)
	if err != nil {
		return File{}, err
	}
	// Opening a pipe would wait for its writer, and a device may never end.
	if fi, err := os.Stat(path); err != nil {
		return File{}, err
	} else if !fi.Mode().IsRegular() {
		return File{}, fmt.Errorf("read %q: not a regular file", name)
	}
	f, err := os.Open(path)
	if err != nil {
		return File{}, err
	}
	defer f.Close()
	fi, err := f.Stat() // before reading: a write meanwhile shows later
	if err != nil {
		return File{}, err
	}
	if !fi.Mode().IsRegular() {
		return File{}, fmt.Errorf("read %q: not a regular file", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxViewBytes+1))
	if err != nil {
		return File{}, err
	}
	file, err := Parse(name, data)
	if err == nil {
		file.Version = Version{Mod: fi.ModTime(), Size: fi.Size(), Sum: sha256.Sum256(data), info: fi}
		file.Target = FileTarget{path: path}
	}
	return file, err
}

// Parse reads data as the text of rel the way ReadFile does: it rejects
// content over MaxViewBytes, invalid UTF-8, and NUL bytes, and strips
// line endings.
func Parse(rel string, data []byte) (File, error) {
	if len(data) > MaxViewBytes {
		return File{}, ErrTooLarge
	}
	if !Text(data) {
		return File{}, ErrBinary
	}
	s := string(data)
	nl := strings.IndexByte(s, '\n')
	f := File{Path: rel, Endings: Endings{CRLF: nl > 0 && s[nl-1] == '\r', FinalNewline: strings.HasSuffix(s, "\n")}}
	f.Lines = strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	n := len(f.Lines)
	if !f.FinalNewline {
		n--
	}
	for i, line := range f.Lines[:n] {
		stripped, crlf := strings.CutSuffix(line, "\r")
		f.Lines[i] = stripped
		if crlf != f.CRLF {
			if f.AlternateEndings == nil {
				f.AlternateEndings = make([]bool, len(f.Lines))
			}
			f.AlternateEndings[i] = true
		}
	}
	return f, nil
}

// Text reports data the editor reads as text: valid UTF-8 with no NUL
// bytes.
func Text(data []byte) bool { return bytes.IndexByte(data, 0) < 0 && utf8.Valid(data) }

// WriteFile saves lines to rel (slash-separated, relative to root) joined
// with "\r\n" when crlf is set and "\n" otherwise, plus a final line ending
// when finalNewline is set. The write is atomic: a temporary file in the
// same directory is written, synced, and renamed over the target, so a
// crash leaves either the old file or the new one. An existing file keeps
// its permission bits; a new one is created 0644. It returns the version
// written.
func WriteFile(root, rel string, lines []string, crlf, finalNewline bool) (Version, error) {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return Version{}, fmt.Errorf("write %q: path escapes workspace", rel)
	}
	return writeFile(filepath.Join(root, filepath.FromSlash(rel)), rel, lines, crlf, finalNewline)
}

// WritePath is WriteFile for a file anywhere, by its absolute path.
func WritePath(path string, lines []string, crlf, finalNewline bool) (Version, error) {
	if !filepath.IsAbs(path) {
		return Version{}, fmt.Errorf("write %q: not an absolute path", path)
	}
	return writeFile(path, path, lines, crlf, finalNewline)
}

func writeFile(path, name string, lines []string, crlf, finalNewline bool) (Version, error) {
	path, err := resolvePath(path)
	if err != nil {
		return Version{}, fmt.Errorf("write %q: %w", name, err)
	}
	eol := "\n"
	if crlf {
		eol = "\r\n"
	}
	content := strings.Join(lines, eol)
	if finalNewline {
		content += eol
	}
	return writeResolved(path, name, content, nil)
}

// Saved is the version written and the target of that write.
type Saved struct {
	Version Version
	Target  FileTarget
}

// SavePath verifies an open file's target and version before replacing it,
// and again once the new content is written beside it, right before the
// rename: a write that lands meanwhile stays, and the save is refused
// (ErrChangedOnDisk).
func SavePath(path, content string, was Version, target FileTarget) (Saved, error) {
	return savePath(path, content, was, target, nil)
}

// SaveInPlace is SavePath into the very file that is there, not a new one
// renamed over it: for a program that keeps the file open, or looks for
// the same one, while an editor it started saves it (crontab). A file that
// is not there yet is made as SavePath makes it.
func SaveInPlace(path, content string, was Version, target FileTarget) (Saved, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Saved{}, err
	}
	resolved, err := resolvePath(abs)
	if err != nil {
		return Saved{}, err
	}
	fi, statErr := os.Lstat(resolved)
	now, err := current(resolved, was, fi, statErr)
	switch {
	case err != nil:
		return Saved{}, err
	case now.Gone:
		return SavePath(path, content, was, target)
	case target.path != "" && target.path != resolved:
		return Saved{Version: now}, ErrMoved
	case was.Known() && !now.Same(was):
		return Saved{Version: now}, ErrChangedOnDisk
	}
	f, err := os.OpenFile(resolved, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return Saved{}, err
	}
	_, err = f.WriteString(content)
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		fi, err = f.Stat()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Saved{}, err
	}
	return Saved{Version: Version{Mod: fi.ModTime(), Size: fi.Size(), Sum: sha256.Sum256([]byte(content)), info: fi}, Target: FileTarget{path: resolved}}, nil
}

// savePath is SavePath; written (nil: nothing) runs once the content is
// written beside the file, before the last look at it (tests write the
// file then).
func savePath(path, content string, was Version, target FileTarget, written func()) (Saved, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Saved{}, err
	}
	resolved, err := resolvePath(abs)
	if err != nil {
		return Saved{}, err
	}
	fi, statErr := os.Lstat(resolved)
	now, err := current(resolved, was, fi, statErr)
	if err != nil {
		return Saved{}, err
	}
	if target.path != "" && target.path != resolved {
		return Saved{Version: now}, ErrMoved
	}
	if was.Known() && !now.Same(was) {
		return Saved{Version: now}, ErrChangedOnDisk
	}
	newer := now
	v, err := writeResolved(resolved, path, content, func() error {
		if written != nil {
			written()
		}
		if again, err := resolvePath(abs); err != nil || again != resolved {
			return errors.New("the path led elsewhere while it was saved")
		}
		fi, err := os.Lstat(resolved)
		if newer, err = current(resolved, now, fi, err); err != nil {
			return err
		}
		if !newer.Same(now) {
			return ErrChangedOnDisk
		}
		return nil
	})
	if errors.Is(err, ErrChangedOnDisk) {
		return Saved{Version: newer}, err
	}
	return Saved{Version: v, Target: FileTarget{path: resolved}}, err
}

func writeResolved(path, name, content string, verify func() error) (Version, error) {
	mode := os.FileMode(0o644)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return Version{}, fmt.Errorf("write %q: not a regular file", name)
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Version{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".penne-*")
	if err != nil {
		return Version{}, err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return Version{}, err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return Version{}, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return Version{}, err
	}
	fi, err := tmp.Stat() // the rename keeps its identity and time
	if err != nil {
		tmp.Close()
		return Version{}, err
	}
	if err := tmp.Close(); err != nil {
		return Version{}, err
	}
	if verify != nil {
		if err := verify(); err != nil {
			return Version{}, err
		}
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return Version{}, err
	}
	return Version{Mod: fi.ModTime(), Size: fi.Size(), Sum: sha256.Sum256([]byte(content)), info: fi}, nil
}

// resolvePath follows each symlink in path, including a dangling final link.
// Missing parent directories and loops are errors.
func resolvePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	volume := filepath.VolumeName(abs)
	root := volume + string(os.PathSeparator)
	if !filepath.IsAbs(root) {
		root = string(os.PathSeparator)
	}
	parts := splitPathComponents(strings.TrimPrefix(abs, root))
	current := root
	links := 0
	for len(parts) > 0 {
		part := parts[0]
		parts = parts[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			current = filepath.Dir(current)
			continue
		}
		candidate := filepath.Join(current, part)
		info, err := os.Lstat(candidate)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) || len(parts) > 0 {
				return "", err
			}
			return candidate, nil // a new final file; CreateTemp checks its directory
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			current = candidate
			continue
		}
		links++
		if links > 255 {
			return "", errors.New("too many symbolic links (loop)")
		}
		target, err := os.Readlink(candidate)
		if err != nil {
			return "", err
		}
		target = strings.ReplaceAll(target, "/", string(os.PathSeparator))
		if filepath.IsAbs(target) {
			volume = filepath.VolumeName(target)
			current = volume + string(os.PathSeparator)
			if !filepath.IsAbs(current) {
				current = string(os.PathSeparator)
			}
			target = strings.TrimPrefix(target, current)
		} else {
			current = filepath.Dir(candidate)
		}
		parts = append(splitPathComponents(target), parts...)
	}
	return current, nil
}

func splitPathComponents(path string) []string {
	path = strings.ReplaceAll(path, "/", string(os.PathSeparator))
	return strings.Split(path, string(os.PathSeparator))
}
