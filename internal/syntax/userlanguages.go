package syntax

import (
	"os"
	"strings"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/lang"
)

// ReadLanguages is the built-in languages with those of the folder dir over
// them (the user's), and what is wrong there, each with its file under dir. A
// key or a query that is wrong is left out, so that no language is worse off
// for it. It reads files and compiles queries: off the loop.
func ReadLanguages(dir string) (*lang.Set, []lang.Problem) {
	folders, wrong := lang.Read(os.DirFS(dir))
	if len(folders.IDs()) == 0 {
		return lang.Builtin(), wrong
	}
	for { // each round leaves something out, or is the last
		langs, more := folders.With()
		more = append(more, tryLanguages(folders, langs)...)
		wrong = append(wrong, more...)
		if len(more) == 0 {
			return langs, wrong
		}
	}
}

// tryLanguages leaves out of folders the grammars there are none of and the
// queries that do not compile, and says so.
func tryLanguages(folders lang.Folders, langs *lang.Set) (wrong []lang.Problem) {
	for _, id := range folders.IDs() {
		if g := langs.For(id).Grammar; g != "" && grammarIn(langs, id) == nil {
			wrong = append(wrong, folders.DropKey(id, "grammar", "Penne has no grammar called "+g))
		}
	}
	if len(wrong) > 0 {
		return wrong
	}
	for _, kind := range lang.QueryKinds {
		for _, id := range langs.Names() {
			q, err := langs.Query(id, kind, "")
			if was, _ := lang.Builtin().Query(id, kind, ""); err == nil && q == was {
				continue // not the user's in any part
			}
			own, has := folders.Query(id, kind)
			entry := grammarIn(langs, id)
			switch {
			case err != nil && has:
				wrong = append(wrong, folders.DropQuery(id, kind, 1, err.Error()))
				continue
			case entry == nil && has:
				wrong = append(wrong, folders.DropQuery(id, kind, 0, `a query needs a grammar: name one with "grammar" in language.json`))
				continue
			case entry == nil:
				continue
			}
			if has {
				if line, text := wrongIn(own, entry.Language()); text != "" {
					wrong = append(wrong, folders.DropQuery(id, kind, line, text))
					continue
				}
			}
			if _, err := gotreesitter.NewQuery(q, entry.Language()); err != nil {
				for _, from := range langs.QueryFrom(id, kind) { // of what it extends: one of those the user has
					if text, has := folders.Query(from, kind); has {
						line, _ := wrongIn(text, entry.Language())
						wrong = append(wrong, folders.DropQuery(from, kind, line, queryError(err)+", as "+langs.For(id).Name+" is read"))
					}
				}
			}
			if len(wrong) > 0 {
				return wrong // what follows may extend it: look again without
			}
		}
	}
	return wrong
}

// queryLines is the most lines of a query a mistake is looked for in.
const queryLines = 2000

// wrongIn is what is wrong with a query of l's, and the line it is on: the
// first that brings the same error about as the whole.
func wrongIn(query string, l *gotreesitter.Language) (line int, text string) {
	_, err := gotreesitter.NewQuery(query, l)
	if err == nil {
		return 0, ""
	}
	lines := strings.SplitAfter(query, "\n")
	if len(lines) > queryLines {
		return 0, queryError(err)
	}
	for i := range lines {
		if _, at := gotreesitter.NewQuery(strings.Join(lines[:i+1], ""), l); at != nil && at.Error() == err.Error() {
			return i + 1, queryError(err)
		}
	}
	return 0, queryError(err)
}

func queryError(err error) string { return strings.TrimPrefix(err.Error(), "query: ") }
