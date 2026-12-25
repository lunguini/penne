package syntax

import (
	"embed"
	"io/fs"
)

// foldFiles holds what folds in a language, folds/queries/<language>.scm:
// each match's @fold captures are one range, from the first to the last, as
// Neovim and Helix read them. "; extends <base>" puts a base's lines first,
// as in the highlight queries (composeQuery).
//
//go:embed folds/queries/*.scm
var foldFiles embed.FS

// FoldQuery is the query for what folds in lang (a grammar's name), and
// whether there is one: a language without one folds by its indentation.
func FoldQuery(lang string) (string, bool) {
	files, err := fs.Sub(foldFiles, "folds")
	if err != nil {
		return "", false
	}
	q, err := composeQuery(files, lang, "")
	return q, err == nil && q != ""
}

// offside are the languages whose blocks end where the indentation does,
// not at a line that closes them.
var offside = map[string]bool{
	"python": true, "yaml": true, "haskell": true, "make": true, "nim": true,
	"starlark": true, "gdscript": true, "elm": true, "fsharp": true, "pug": true, "markdown": true, "rst": true,
}

// Offside reports whether a block in lang ends with its last indented line:
// the blank lines after it are not its own.
func Offside(lang string) bool { return offside[lang] }
