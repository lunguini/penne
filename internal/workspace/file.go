package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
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
	data, err := io.ReadAll(io.LimitReader(f, MaxViewBytes+1))
	if err != nil {
		return File{}, err
	}
	return Parse(name, data)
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
// its permission bits; a new one is created 0644.
func WriteFile(root, rel string, lines []string, crlf, finalNewline bool) error {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return fmt.Errorf("write %q: path escapes workspace", rel)
	}
	return writeFile(filepath.Join(root, filepath.FromSlash(rel)), rel, lines, crlf, finalNewline)
}

// WritePath is WriteFile for a file anywhere, by its absolute path.
func WritePath(path string, lines []string, crlf, finalNewline bool) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("write %q: not an absolute path", path)
	}
	return writeFile(path, path, lines, crlf, finalNewline)
}

func writeFile(path, name string, lines []string, crlf, finalNewline bool) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("write %q: not a regular file", name)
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
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
