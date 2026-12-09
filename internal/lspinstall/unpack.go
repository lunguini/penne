package lspinstall

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// unpackSingle writes the one program a download is (gunzipped when gz)
// to dest, executable.
func unpackSingle(file, dest string, gz bool) error {
	in, err := os.Open(file)
	if err != nil {
		return err
	}
	defer in.Close()
	var r io.Reader = in
	if gz {
		z, err := gzip.NewReader(in)
		if err != nil {
			return err
		}
		defer z.Close()
		r = z
	}
	return writeFile(dest, r, 0o755)
}

// inside is name joined under dest, refused when it would land outside it.
func inside(dest, name string) (string, error) {
	path := filepath.Join(dest, filepath.FromSlash(name))
	if path != dest && !strings.HasPrefix(path, dest+string(filepath.Separator)) {
		return "", fmt.Errorf("archive entry %q is outside the folder", name)
	}
	return path, nil
}

// linkInside refuses a symbolic link whose target leaves dest.
func linkInside(dest, path, target string) error {
	if filepath.IsAbs(target) {
		return fmt.Errorf("archive link %q is absolute", target)
	}
	to := filepath.Join(filepath.Dir(path), target)
	if to != dest && !strings.HasPrefix(to, dest+string(filepath.Separator)) {
		return fmt.Errorf("archive link %q leads outside the folder", target)
	}
	return nil
}

func writeFile(path string, r io.Reader, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode.Perm()|0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, r)
	return errors.Join(err, out.Close())
}

func symlink(dest, path, target string) error {
	if err := linkInside(dest, path, target); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.Symlink(target, path)
}

// unzip unpacks a zip archive into dest, keeping modes and links.
func unzip(file, dest string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		path, err := inside(dest, f.Name)
		if err != nil {
			return err
		}
		mode := f.Mode()
		switch {
		case mode.IsDir():
			err = os.MkdirAll(path, 0o755)
		case mode&fs.ModeSymlink != 0:
			err = unzipLink(f, dest, path)
		default:
			err = unzipFile(f, path, mode)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func unzipLink(f *zip.File, dest, path string) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	target, err := io.ReadAll(io.LimitReader(r, 4096))
	if err != nil {
		return err
	}
	return symlink(dest, path, string(target))
}

func unzipFile(f *zip.File, path string, mode fs.FileMode) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	if mode.Perm() == 0 {
		mode = 0o644
	}
	return writeFile(path, r, mode)
}

// untarGz unpacks a gzipped tar archive into dest, keeping modes and links.
func untarGz(file, dest string) error {
	in, err := os.Open(file)
	if err != nil {
		return err
	}
	defer in.Close()
	z, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	defer z.Close()
	t := tar.NewReader(z)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		path, err := inside(dest, h.Name)
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(path, 0o755)
		case tar.TypeSymlink:
			err = symlink(dest, path, h.Linkname)
		case tar.TypeLink:
			var from string
			if from, err = inside(dest, h.Linkname); err == nil {
				err = os.Link(from, path)
			}
		case tar.TypeReg:
			err = writeFile(path, t, fs.FileMode(h.Mode))
		}
		if err != nil {
			return err
		}
	}
}
