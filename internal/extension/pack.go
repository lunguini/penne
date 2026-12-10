// Package extension is Penne's extension packs: other editors' declarative
// content (color themes, snippets, language configuration, grammars, icon
// themes) converted once, when installed, into a folder Penne reads. A pack
// is data only: nothing in it runs. Importers read VS Code extensions
// (.vsix, from a file or Open VSX), Zed themes, IntelliJ themes and color
// schemes, and TextMate/Sublime .tmTheme files.
package extension

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Sources of a pack (Manifest.Source).
const (
	SourceVSCode   = "vscode"
	SourceOpenVSX  = "openvsx"
	SourceZed      = "zed"
	SourceIntelliJ = "intellij"
	SourceTextMate = "textmate"
)

// manifestName is a pack's manifest, in its folder.
const manifestName = "pack.json"

// Manifest is a pack: who made it and what it gives. Assets it names
// (grammars, icon files) are paths relative to its folder.
type Manifest struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Version     string      `json:"version,omitempty"`
	Publisher   string      `json:"publisher,omitempty"`
	Description string      `json:"description,omitempty"`
	Source      string      `json:"source"`
	Contributes Contributes `json:"contributes"`
	// Skipped say what the import failed to read and why; Notes what it
	// kept but Penne does not use yet. Plain sentences, for the person.
	Skipped []string `json:"skipped,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

// Contributes is what a pack gives Penne.
type Contributes struct {
	Themes []Theme `json:"themes,omitempty"`
	// Snippets are live templates by Penne language, then abbreviation.
	Snippets   map[string]map[string]Snippet `json:"snippets,omitempty"`
	Languages  []Language                    `json:"languages,omitempty"`
	Grammars   []Grammar                     `json:"grammars,omitempty"`
	IconThemes []IconTheme                   `json:"iconThemes,omitempty"`
}

// Snippet is a live template's body, in snippet syntax ($1, ${2:x}, $0),
// and what it is for.
type Snippet struct {
	Body        string `json:"body"`
	Description string `json:"description,omitempty"`
}

// Language is a language's editing rules, as VS Code's language
// configuration has them, under Penne's name for the language (or the
// source's id when Penne has none).
type Language struct {
	ID               string      `json:"id"`
	Extensions       []string    `json:"extensions,omitempty"`
	LineComment      string      `json:"lineComment,omitempty"`
	BlockComment     [2]string   `json:"blockComment,omitzero"`
	Brackets         [][2]string `json:"brackets,omitempty"`
	AutoClosingPairs [][2]string `json:"autoClosingPairs,omitempty"`
	SurroundingPairs [][2]string `json:"surroundingPairs,omitempty"`
	WordPattern      string      `json:"wordPattern,omitempty"`
	IncreaseIndent   string      `json:"increaseIndent,omitempty"`
	DecreaseIndent   string      `json:"decreaseIndent,omitempty"`
}

// Grammar is a TextMate grammar kept in the pack (Penne does not run
// TextMate grammars yet).
type Grammar struct {
	Language  string `json:"language,omitempty"`
	ScopeName string `json:"scopeName"`
	Path      string `json:"path"`
}

// IconTheme is a file icon theme kept in the pack: its definition file
// and the pictures it names, copied as they were.
type IconTheme struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Path  string `json:"path"`
}

// Pack is an installed pack: its manifest and folder.
type Pack struct {
	Manifest
	Dir string
}

// Load reads every pack in dir, by name; a folder whose manifest cannot
// be read is skipped and named in the error (the rest still load). A
// missing dir is no packs.
func Load(dir string) ([]Pack, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var packs []Pack
	var errs []error
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p, err := readPack(filepath.Join(dir, e.Name()))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", e.Name(), err))
			continue
		}
		packs = append(packs, p)
	}
	slices.SortFunc(packs, ByName)
	return packs, errors.Join(errs...)
}

// LoadOne reads the pack id in dir, as Load would.
func LoadOne(dir, id string) (Pack, error) {
	if !validID(id) {
		return Pack{}, fmt.Errorf("not a pack id: %q", id)
	}
	return readPack(filepath.Join(dir, id))
}

// ByName orders packs as Load lists them: by name, case ignored.
func ByName(a, b Pack) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) }

func readPack(dir string) (Pack, error) {
	b, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		return Pack{}, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return Pack{}, err
	}
	if m.ID != filepath.Base(dir) {
		return Pack{}, fmt.Errorf("pack id %q is not its folder's name", m.ID)
	}
	return Pack{Manifest: m, Dir: dir}, nil
}

// Remove deletes the pack id from dir.
func Remove(dir, id string) error {
	if !validID(id) {
		return fmt.Errorf("not a pack id: %q", id)
	}
	return os.RemoveAll(filepath.Join(dir, id))
}

// validID reports whether id can name a pack's folder: lower-case
// letters, digits, '.', '-' and '_', not starting with a dot.
func validID(id string) bool {
	if id == "" || len(id) > 128 || id[0] == '.' {
		return false
	}
	for _, r := range id {
		if ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_'; !ok {
			return false
		}
	}
	return true
}

// slug is s as part of a pack id: lower case, runs of anything else
// than letters and digits one '-'.
func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

// ThemeKey is the name a pack's theme is chosen by in the settings:
// the pack's id and the theme's label, lower case.
func (p Pack) ThemeKey(t Theme) string { return p.ID + "/" + slug(t.Label) }
