package syntax

import "github.com/lunguini/penne/internal/lang"

// FoldQuery is the query for what folds in language, the folds.scm of its
// folder, and whether there is one: a language without one folds by its
// indentation. Each match's @fold captures are one range, from the first to
// the last, as Neovim and Helix read them. One read by the grammar of another
// and without a query of its own has that one's.
func FoldQuery(language string) (string, bool) {
	langs := lang.Now()
	q, err := langs.Query(language, "folds", "")
	if g := langs.For(language).Grammar; q == "" && err == nil && g != "" {
		q, err = langs.Query(g, "folds", "")
	}
	return q, err == nil && q != ""
}

// Offside reports whether a block in language ends with its last indented
// line, not at a line that closes it: the blank lines after it are not its
// own.
func Offside(language string) bool { return lang.For(language).Folding.OffSide }
