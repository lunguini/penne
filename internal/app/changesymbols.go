package app

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/vcs"
)

const (
	changeSymbolPrefix = "changes.symbol:"
	// Files past these are listed without their declarations: reading
	// them all would keep the list waiting.
	changeSymbolFiles = 200
	changeSymbolLines = 4000 // changed lines in one file
)

// changeSymbolJob is a file whose declarations the list reads.
type changeSymbolJob struct {
	path, abs, lang string
}

// changeSymbolJobs are the rows whose declarations can be read: text
// files in a language, not too large, and not too many.
func (s *State) changeSymbolJobs(cl *changeList) []changeSymbolJob {
	var jobs []changeSymbolJob
	for _, r := range cl.rows {
		if len(jobs) == changeSymbolFiles {
			break
		}
		if r.Added < 0 || r.Added+r.Deleted > changeSymbolLines {
			continue
		}
		lang, _ := s.languageFor(r.path)
		if lang == "" {
			continue
		}
		jobs = append(jobs, changeSymbolJob{path: r.path, abs: filepath.Join(cl.set.Top, filepath.FromSlash(r.Path)), lang: lang})
	}
	return jobs
}

// fileSymbols are the declarations a change to one file touches, against
// rev; none when its language is not understood or it does not parse.
func fileSymbols(ctx context.Context, root, rev string, job changeSymbolJob) []semdiff.Symbol {
	base, err := vcs.Show(ctx, job.abs, rev)
	if err != nil {
		return nil
	}
	var work []string
	if f, err := readIn(root, job.path); err == nil {
		work = f.Lines
	}
	ops := diff.Tidy(base.Lines, diff.LinesContext(ctx, base.Lines, work))
	if ctx.Err() != nil {
		return nil
	}
	result := semCompare(ctx, job.lang, base.Lines, work, ops)
	if !result.OK {
		return nil
	}
	return result.Symbols
}

// loadChangeSymbols reads, off the loop, the declarations each listed file
// changes, so the list says what changed before a diff opens.
func (s *State) loadChangeSymbols(cl *changeList, fx flatte.Effects[State]) {
	jobs := s.changeSymbolJobs(cl)
	root, key, rev, rows := s.root, changesKey(cl.dir, cl.session), cl.set.Base, cl.rows
	flatte.Latest(fx, "changes.symbols:"+key,
		func(ctx context.Context) (map[string][]semdiff.Symbol, error) {
			out := map[string][]semdiff.Symbol{}
			for _, job := range jobs {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if syms := fileSymbols(ctx, root, rev, job); len(syms) > 0 {
					out[job.path] = symbolItemsOrder(syms)
				}
			}
			return out, ctx.Err()
		},
		func(s *State, syms map[string][]semdiff.Symbol, err error) {
			if err != nil || s.root != root || s.changes[key] != cl || !sameRows(cl.rows, rows) {
				return // stale: the list changed while its files were read
			}
			cl.symbols = syms
		})
}

// symbolItemsOrder is syms in file order, as a diff's overview lists them.
func symbolItemsOrder(syms []semdiff.Symbol) []semdiff.Symbol {
	items := symbolItems(syms)
	out := make([]semdiff.Symbol, len(items))
	for i, item := range items {
		out[i] = item.symbol
	}
	return out
}

func sameRows(a, b []changeRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// changeLines is the list's rows in order: each file, then the
// declarations its change touches (j ≥ 0).
type changeLine struct{ file, sym int }

func (cl *changeList) lines() []changeLine {
	var out []changeLine
	for i, r := range cl.rows {
		out = append(out, changeLine{i, -1})
		for j := range cl.symbols[r.path] {
			out = append(out, changeLine{i, j})
		}
	}
	return out
}

// lineOf is the index among cl.lines() of file i's row.
func (cl *changeList) lineOf(i int) int {
	n := 0
	for k := 0; k < i && k < len(cl.rows); k++ {
		n += 1 + len(cl.symbols[cl.rows[k].path])
	}
	return n
}

// allSymbols are the declarations every listed file changes.
func (cl *changeList) allSymbols() []semdiff.Symbol {
	var all []semdiff.Symbol
	for _, r := range cl.rows {
		all = append(all, cl.symbols[r.path]...)
	}
	return all
}

// changeSymbolRows are file i's declarations as rows under it.
func (s *State) changeSymbolRows(cl *changeList, i int, dc diffColors) []layout.Node {
	syms := cl.symbols[cl.rows[i].path]
	kindW := kindWidth(syms)
	rows := make([]layout.Node, len(syms))
	for j, sym := range syms {
		rows[j] = symbolRow(s.id(changeSymbolPrefix)+strconv.Itoa(i)+":"+strconv.Itoa(j), sym, kindW, 4, dc)
	}
	return rows
}

// changeSymbolClick opens a file's diff at the declaration clicked.
func (s *State) changeSymbolClick(cl *changeList, target string, fx flatte.Effects[State]) bool {
	rest, ok := strings.CutPrefix(target, changeSymbolPrefix)
	if !ok {
		return false
	}
	a, b, _ := strings.Cut(rest, ":")
	i, err1 := strconv.Atoi(a)
	j, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil || i < 0 || i >= len(cl.rows) {
		return true
	}
	syms := cl.symbols[cl.rows[i].path]
	if j < 0 || j >= len(syms) {
		return true
	}
	s.openChange(cl, i, fx)
	if dv := s.diffs[diffKey(cl.rows[i].path, cl.set.Base)]; dv != nil {
		dv.jumpToSymbolOnce(s, syms[j])
	}
	return true
}

// jumpToSymbolOnce shows sym now, or once the diff has been compared.
func (dv *diffView) jumpToSymbolOnce(s *State, sym semdiff.Symbol) {
	line, sideB := sym.B0, true
	if sym.B0 == sym.B1 {
		line, sideB = sym.A0, false
	}
	if dv.computed && dv.pending == nil && !dv.loading {
		s.jumpToDiffLine(dv, line, sideB)
		return
	}
	dv.jump = &diffJump{line: line, sideB: sideB}
}

// diffJump is a line a diff shows once it has been compared.
type diffJump struct {
	line  int
	sideB bool
}

// changesFooter sums up, across files, what happened to declarations:
// "1 added · 1 modified · 1 deleted across 2 files".
func (s *State) changesFooter(cl *changeList, g bool, dc diffColors) layout.Node {
	all := cl.allSymbols()
	if len(all) == 0 {
		return nil
	}
	files := 0
	for _, r := range cl.rows {
		if len(cl.symbols[r.path]) > 0 {
			files++
		}
	}
	where := " across " + strconv.Itoa(files) + " files"
	if files == 1 {
		where = " in 1 file"
	}
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	runs := append(symbolTally(all, dc), layout.Run{Text: where, Style: subtle})
	return layout.Row{NodeBase: layout.NodeBase{H: h, PadLeft: 2, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Runs: runs, Truncate: true},
	}}
}
