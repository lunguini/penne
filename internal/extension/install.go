package extension

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Built is a pack an importer made, not yet installed: its manifest and
// the assets it keeps (pack-relative slash paths).
type Built struct {
	Manifest
	Files map[string][]byte
}

// empty reports whether b gives nothing Penne keeps.
func (b Built) empty() bool {
	c := b.Contributes
	return len(c.Themes) == 0 && len(c.Snippets) == 0 && len(c.Languages) == 0 && len(c.Grammars) == 0 && len(c.IconThemes) == 0
}

// ErrNothing is an import that found nothing a pack can hold (a VS Code
// extension of code alone).
var ErrNothing = errors.New("it has no themes, snippets, language settings, grammars or icon themes")

// Install writes b into dir as pack b.ID, replacing one of that id: the
// folder is written beside it first, then moved into place, so a failed
// install leaves the old pack as it was.
func Install(dir string, b Built) (Pack, error) {
	if !validID(b.ID) {
		return Pack{}, fmt.Errorf("not a pack id: %q", b.ID)
	}
	if b.empty() {
		return Pack{}, ErrNothing
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Pack{}, err
	}
	tmp, err := os.MkdirTemp(dir, ".install-")
	if err != nil {
		return Pack{}, err
	}
	defer os.RemoveAll(tmp)
	if err := writeAssets(tmp, b.Files); err != nil {
		return Pack{}, err
	}
	m, err := json.MarshalIndent(b.Manifest, "", "  ")
	if err != nil {
		return Pack{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, manifestName), m, 0o644); err != nil {
		return Pack{}, err
	}
	final := filepath.Join(dir, b.ID)
	old := ""
	if _, err := os.Stat(final); err == nil {
		old = tmp + ".old"
		if err := os.Rename(final, old); err != nil {
			return Pack{}, err
		}
		defer os.RemoveAll(old)
	}
	if err := os.Rename(tmp, final); err != nil {
		if old != "" {
			_ = os.Rename(old, final)
		}
		return Pack{}, err
	}
	return Pack{Manifest: b.Manifest, Dir: final}, nil
}

// Import reads the file at path into a pack, by what it is: a VS Code
// extension (.vsix), an IntelliJ theme (.theme.json, a plugin .jar or
// .zip) or color scheme (.icls, .xml), a TextMate/Sublime theme
// (.tmTheme), or a Zed theme (other .json).
func Import(path string) (Built, error) {
	name := strings.ToLower(filepath.Base(path))
	switch {
	case strings.HasSuffix(name, ".vsix"):
		return ImportVSIX(path, SourceVSCode)
	case strings.HasSuffix(name, ".tmtheme"):
		return importFile(path, importTmTheme)
	case strings.HasSuffix(name, ".theme.json"), strings.HasSuffix(name, ".jar"), strings.HasSuffix(name, ".zip"),
		strings.HasSuffix(name, ".icls"), strings.HasSuffix(name, ".xml"):
		return ImportIntelliJ(path)
	case strings.HasSuffix(name, ".json"):
		return importFile(path, importZed)
	}
	return Built{}, fmt.Errorf("%s is not a theme or extension Penne reads (.vsix, .tmTheme, .theme.json, .icls, .jar, Zed .json)", filepath.Base(path))
}

// importFile reads one file whole (within the size limit) and converts it.
func importFile(path string, convert func(name string, b []byte) (Built, error)) (Built, error) {
	b, err := readLimited(path)
	if err != nil {
		return Built{}, err
	}
	return convert(filepath.Base(path), b)
}

// themePack is a pack of themes alone, from a single file of source
// src: its id is src and the name's slug; skipped is what failed.
func themePack(src, name, author string, themes []Theme, skipped []string) (Built, error) {
	if len(themes) == 0 {
		return Built{}, ErrNothing
	}
	id := src + "." + slug(name)
	if slug(name) == "" {
		id = src + "." + slug(themes[0].Label)
	}
	return Built{Manifest: Manifest{
		ID: id, Name: name, Publisher: author, Source: src,
		Contributes: Contributes{Themes: themes}, Skipped: skipped,
	}}, nil
}
