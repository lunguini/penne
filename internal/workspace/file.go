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
)

// File is a text file read for editing. CRLF and FinalNewline record the
// file's line-ending style so WriteFile can preserve it.
type File struct {
	Path         string // relative to the workspace root, slash-separated
	Lines        []string
	CRLF         bool // the first line ending is "\r\n"
	FinalNewline bool // the file ends with a line ending
	Version      Version
}

// Version identifies a file's content: Sum, with the time and size that
// say without reading that it is likely the same. Gone is no file there.
type Version struct {
	Mod  time.Time
	Size int64
	Sum  [sha256.Size]byte
	Gone bool
}

// Known reports a version that was read (or found gone), not the zero one.
func (v Version) Known() bool { return v.Gone || v.Sum != [sha256.Size]byte{} }

// Same reports the same content.
func (v Version) Same(w Version) bool { return v.Gone == w.Gone && v.Sum == w.Sum }

// Current is the version of the file at path now; it is read only when its
// time or size differ from was's.
func Current(path string, was Version) (Version, error) {
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Version{Gone: true}, nil
	case err != nil:
		return Version{}, err
	case !fi.Mode().IsRegular():
		return Version{}, fmt.Errorf("read %q: not a regular file", path)
	}
	if !was.Gone && fi.ModTime().Equal(was.Mod) && fi.Size() == was.Size {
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
	return Version{Mod: fi.ModTime(), Size: fi.Size(), Sum: [sha256.Size]byte(h.Sum(nil))}, nil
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
	data, err := io.ReadAll(io.LimitReader(f, MaxViewBytes+1))
	if err != nil {
		return File{}, err
	}
	file, err := Parse(name, data)
	if err == nil {
		file.Version = Version{Mod: fi.ModTime(), Size: fi.Size(), Sum: sha256.Sum256(data)}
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
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return File{}, ErrBinary
	}
	s := string(data)
	nl := strings.IndexByte(s, '\n')
	return File{
		Path:         rel,
		Lines:        splitLines(s),
		CRLF:         nl > 0 && s[nl-1] == '\r',
		FinalNewline: strings.HasSuffix(s, "\n"),
	}, nil
}

func splitLines(s string) []string {
	if s == "" {
		return []string{""}
	}
	s = strings.TrimSuffix(s, "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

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
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		if !info.Mode().IsRegular() {
			return Version{}, fmt.Errorf("write %q: not a regular file", name)
		}
		mode = info.Mode().Perm()
	}
	eol := "\n"
	if crlf {
		eol = "\r\n"
	}
	content := strings.Join(lines, eol)
	if finalNewline {
		content += eol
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
	if err := tmp.Close(); err != nil {
		return Version{}, err
	}
	fi, err := os.Stat(tmp.Name()) // the rename keeps its time
	if err != nil {
		return Version{}, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return Version{}, err
	}
	return Version{Mod: fi.ModTime(), Size: fi.Size(), Sum: sha256.Sum256([]byte(content))}, nil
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
