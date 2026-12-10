package extension

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/lunguini/penne/internal/lspinstall"
)

// Limits on what an import reads: an archive's size and entries, one
// file's size, and all it reads together. A pack is themes and text; an
// archive past these is refused rather than unpacked.
const (
	maxArchive = 64 << 20
	maxEntries = 10_000
	maxFile    = 16 << 20
	maxTotal   = 96 << 20
)

// archive is a zip read entry by entry within the limits; entries are
// looked up by their cleaned slash path.
type archive struct {
	files map[string]*zip.File
	read  int64
	close func() error
}

// openArchive opens the zip at file.
func openArchive(file string) (*archive, error) {
	st, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if st.Size() > maxArchive {
		return nil, fmt.Errorf("%s is larger than %d MB", filepath.Base(file), maxArchive>>20)
	}
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	a, err := newArchive(&z.Reader)
	if err != nil {
		z.Close()
		return nil, err
	}
	a.close = z.Close
	return a, nil
}

// newArchive indexes z's entries, refusing a name that leaves the
// archive's root (a zip-slip: "../x", "/x", a drive or backslashes).
func newArchive(z *zip.Reader) (*archive, error) {
	if len(z.File) > maxEntries {
		return nil, fmt.Errorf("the archive has more than %d entries", maxEntries)
	}
	a := &archive{files: map[string]*zip.File{}, close: func() error { return nil }}
	for _, f := range z.File {
		name, ok := entryName(f.Name)
		if !ok {
			return nil, fmt.Errorf("archive entry %q is outside the archive", f.Name)
		}
		if !f.FileInfo().IsDir() {
			a.files[name] = f
		}
	}
	return a, nil
}

// entryName is an entry's path cleaned; ok is false for one that would
// leave the archive's root.
func entryName(name string) (string, bool) {
	if strings.Contains(name, `\`) || strings.HasPrefix(name, "/") || strings.Contains(name, ":") {
		return "", false
	}
	clean := path.Clean(name)
	if clean == ".." || strings.HasPrefix(clean, "../") || clean == "." {
		return "", false
	}
	return clean, true
}

// resolve is rel (as a manifest writes it: "./theme/x.json") under base,
// cleaned; ok is false when it leaves the archive.
func resolve(base, rel string) (string, bool) {
	if strings.HasPrefix(rel, "/") || strings.Contains(rel, `\`) {
		return "", false
	}
	return entryName(path.Join(base, rel))
}

var errMissing = errors.New("not in the archive")

// file is the content of the entry name, within the limits.
func (a *archive) file(name string) ([]byte, error) {
	f, ok := a.files[name]
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, errMissing)
	}
	if f.UncompressedSize64 > maxFile {
		return nil, fmt.Errorf("%s is larger than %d MB", name, maxFile>>20)
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxFile {
		return nil, fmt.Errorf("%s is larger than %d MB", name, maxFile>>20)
	}
	a.read += int64(len(b))
	if a.read > maxTotal {
		return nil, fmt.Errorf("the archive unpacks to more than %d MB", maxTotal>>20)
	}
	return b, nil
}

// writeAssets writes files (pack-relative slash paths) under dir; a path
// that would land outside it is refused.
func writeAssets(dir string, files map[string][]byte) error {
	for name, b := range files {
		p, err := lspinstall.Inside(dir, name)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
