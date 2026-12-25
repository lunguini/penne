package app

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/lsp"
)

// A rename that is put together from several answers (a script's names that
// go along, scriptrename.go; a Go method's others, methodrename.go) is a set
// of changes by their places: what two answers have in common is there once.

// placedEdit is one change of a rename, in a file on disk.
type placedEdit struct {
	file string
	lsp.TextEdit
}

// placedEdits is edit by its places; false for a file that is not on disk.
func placedEdits(edit lsp.WorkspaceEdit) ([]placedEdit, bool) {
	var out []placedEdit
	for _, file := range edit.Files {
		u, err := uri.Parse(file.URI)
		if err != nil || !u.IsFile() {
			return nil, false
		}
		for _, e := range file.Edits {
			out = append(out, placedEdit{filepath.Clean(u.FsPath()), e})
		}
	}
	return out, true
}

// compare orders places: by file, then as they are written in it.
func (a placedEdit) compare(b placedEdit) int {
	return cmp.Or(strings.Compare(a.file, b.file), comparePositions(a.Range.Start, b.Range.Start), comparePositions(a.Range.End, b.Range.End))
}

func comparePositions(a, b lsp.Position) int {
	return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Character, b.Character))
}

// editOf is places as one edit, in their order, each file's URI as a server
// wrote it in was.
func editOf(places []placedEdit, was ...lsp.WorkspaceEdit) lsp.WorkspaceEdit {
	known := map[string]lsp.FileEdit{}
	for _, edit := range was {
		for _, f := range edit.Files {
			if u, err := uri.Parse(f.URI); err == nil {
				known[filepath.Clean(u.FsPath())] = lsp.FileEdit{URI: f.URI, Version: f.Version}
			}
		}
	}
	slices.SortStableFunc(places, placedEdit.compare)
	var out lsp.WorkspaceEdit
	for i, p := range places {
		if i == 0 || places[i-1].file != p.file {
			file, ok := known[p.file]
			if !ok {
				file.URI = uri.File(p.file).String()
			}
			out.Files = append(out.Files, file)
		}
		file := &out.Files[len(out.Files)-1]
		file.Edits = append(file.Edits, p.TextEdit)
	}
	return out
}
