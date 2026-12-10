package restore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/lunguini/penne/internal/workspace"
)

// FileExt is a workspace file's extension.
const FileExt = ".penne-workspace"

// IsWorkspaceFile reports whether path names a workspace file.
func IsWorkspaceFile(path string) bool {
	return strings.EqualFold(filepath.Ext(path), FileExt)
}

// Shared is what a workspace file holds, to share it (in a repository,
// say): its name, its folders (the first is its root) and the settings it
// changes. Tabs, terminals and drafts stay in the user's state.
type Shared struct {
	Name     string
	Folders  []string // absolute
	Settings json.RawMessage
}

// sharedFile is the file's JSON: folders inside the file's folder are
// relative to it, with slashes ("." the folder itself); others absolute.
type sharedFile struct {
	Version  int             `json:"version"`
	Name     string          `json:"name,omitempty"`
	Folders  []string        `json:"folders"`
	Settings json.RawMessage `json:"settings,omitempty"`
}

// ReadShared reads the workspace file at path (JSON with comments and
// trailing commas allowed), its folders made absolute.
func ReadShared(path string) (Shared, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Shared{}, err
	}
	std, err := hujson.Standardize(data)
	if err != nil {
		return Shared{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	var f sharedFile
	if err := json.Unmarshal(std, &f); err != nil {
		return Shared{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if f.Version > 1 {
		return Shared{}, fmt.Errorf("%s: made by a newer Penne (version %d)", filepath.Base(path), f.Version)
	}
	base := filepath.Dir(path)
	if abs, err := filepath.Abs(base); err == nil {
		base = abs
	}
	out := Shared{Name: strings.TrimSpace(f.Name), Settings: f.Settings}
	for _, folder := range f.Folders {
		if folder == "" {
			continue
		}
		folder = filepath.FromSlash(folder)
		if !filepath.IsAbs(folder) {
			folder = filepath.Join(base, folder)
		}
		if folder = filepath.Clean(folder); !slices.Contains(out.Folders, folder) {
			out.Folders = append(out.Folders, folder)
		}
	}
	if len(out.Folders) == 0 {
		return Shared{}, fmt.Errorf("%s: lists no folders", filepath.Base(path))
	}
	if len(out.Settings) > 0 {
		if !bytes.HasPrefix(bytes.TrimSpace(out.Settings), []byte("{")) {
			return Shared{}, fmt.Errorf("%s: settings is not an object", filepath.Base(path))
		}
		var buf bytes.Buffer
		if err := json.Compact(&buf, out.Settings); err != nil {
			return Shared{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		out.Settings = buf.Bytes()
	}
	return out, nil
}

// WriteShared writes sh as the workspace file at path, atomically.
func WriteShared(path string, sh Shared) error {
	if len(sh.Folders) == 0 {
		return errors.New("a workspace needs a folder")
	}
	data, err := MarshalShared(path, sh)
	if err != nil {
		return err
	}
	return workspace.WriteAtomic(path, data, 0o600, 0o700)
}

// MarshalShared is the workspace file sh makes at path.
func MarshalShared(path string, sh Shared) ([]byte, error) {
	base := filepath.Dir(path)
	if abs, err := filepath.Abs(base); err == nil {
		base = abs
	}
	f := sharedFile{Version: 1, Name: sh.Name, Folders: []string{}, Settings: sh.Settings}
	for _, folder := range sh.Folders {
		if rel, ok := withinOrSame(base, folder); ok {
			folder = filepath.ToSlash(rel)
		}
		f.Folders = append(f.Folders, folder)
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
