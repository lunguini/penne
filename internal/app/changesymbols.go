package app

import (
	"context"
	"fmt"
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
	changeSymbolPrefix     = "changes.symbol:"
	changeSymbolMorePrefix = "changes.symbol.more:"
	// Files past these are listed without their declarations: reading
	// them all would keep the list waiting.
	changeSymbolFiles = 200
	changeSymbolLines = 4000 // changed lines in one file
)

// changeSymbolJob is a file whose changed paths the list reads.
type changeSymbolJob struct {
	path, abs, lang string
}

// changeSymbolJobs are the rows whose paths can be read: text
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

// fileSymbols are the paths a file's change touches, against rev; none
// when the file does not parse.
func fileSymbols(ctx context.Context, root, rev string, job changeSymbolJob, compare func(context.Context, string, []string, []string, []diff.Op) semdiff.Result) ([]semdiff.Symbol, []configChange) {
	base, err := vcs.Show(ctx, job.abs, rev)
	if err != nil {
		return nil, nil
	}
	var work []string
	if f, err := readIn(root, job.path); err == nil {
		work = f.Lines
	}
	ops := diff.Tidy(base.Lines, diff.LinesContext(ctx, base.Lines, work))
	if ctx.Err() != nil {
		return nil, nil
	}
	if isConfigPath(job.path) {
		changes, ok := configDiff(job.path, base.Lines, work)
		if !ok {
			return nil, nil
		}
		syms := make([]semdiff.Symbol, len(changes))
		for i, change := range changes {
			syms[i] = change.symbol
		}
		return syms, changes
	}
	result := compare(ctx, job.lang, base.Lines, work, ops)
	if !result.OK {
		return nil, nil
	}
	return result.Symbols, nil
}

// loadChangeSymbols reads, off the loop, the paths each listed file changes.
// A read that is out finishes: a listing that lands meanwhile (every
// agent tool use starts one) does not restart it, or a list whose files
// take long to read would never show them. One that lands after the list
// changed is dropped, and the new rows read then.
func (s *State) loadChangeSymbols(cl *changeList, fx flatte.Effects[State]) {
	if cl.symbolsReading {
		return
	}
	jobs := s.changeSymbolJobs(cl)
	root, key, rev, rows := s.root, changesKey(cl.dir, cl.session), cl.set.Base, cl.rows
	semCompare := s.deps.semCompare
	type loadedSymbols struct {
		symbols map[string][]semdiff.Symbol
		config  map[string][]configChange
	}
	cl.symbolsReading = true
	flatte.Latest(fx, "changes.symbols:"+key,
		func(ctx context.Context) (loadedSymbols, error) {
			out := loadedSymbols{symbols: map[string][]semdiff.Symbol{}, config: map[string][]configChange{}}
			for _, job := range jobs {
				if err := ctx.Err(); err != nil {
					return loadedSymbols{}, err
				}
				if syms, config := fileSymbols(ctx, root, rev, job, semCompare); len(syms) > 0 {
					out.symbols[job.path] = symbolItemsOrder(syms)
					if len(config) > 0 {
						out.config[job.path] = config
					}
				}
			}
			return out, ctx.Err()
		},
		func(s *State, loaded loadedSymbols, err error) {
			if s.root != root || s.changes[key] != cl {
				return // the workspace changed, or the tab closed
			}
			cl.symbolsReading = false
			if err != nil {
				return
			}
			if !sameRows(cl.rows, rows) || cl.set.Base != rev {
				s.loadChangeSymbols(cl, fx) // stale: the list changed while its files were read
				return
			}
			cl.symbols, cl.configSymbols = loaded.symbols, loaded.config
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

// changeLines is the list's rows in order: each file, then paths and a More
// row when there are many.
type changeLine struct{ file, sym int }

func (cl *changeList) lines() []changeLine {
	var out []changeLine
	for i, r := range cl.rows {
		out = append(out, changeLine{i, -1})
		syms := cl.symbols[r.path]
		shown := min(len(syms), overviewMax-1)
		for j := range shown {
			out = append(out, changeLine{i, j})
		}
		if len(syms) > shown {
			out = append(out, changeLine{i, -2})
		}
	}
	return out
}

// lineOf is the index among cl.lines() of file i's row.
func (cl *changeList) lineOf(i int) int {
	n := 0
	for k := 0; k < i && k < len(cl.rows); k++ {
		syms := cl.symbols[cl.rows[k].path]
		shown := min(len(syms), overviewMax-1)
		n += 1 + shown
		if len(syms) > shown {
			n++
		}
	}
	return n
}

// allSymbols are the paths every listed file changes.
func (cl *changeList) allSymbols() []semdiff.Symbol {
	var all []semdiff.Symbol
	for _, r := range cl.rows {
		all = append(all, cl.symbols[r.path]...)
	}
	return all
}

// changeSymbolRows are file i's changed paths as rows under it.
func (s *State) changeSymbolRowsAt(v paneView, cl *changeList, i int, dc diffColors) []layout.Node {
	path := cl.rows[i].path
	syms := cl.symbols[path]
	kindW := kindWidth(syms)
	shown := min(len(syms), overviewMax-1)
	rows := make([]layout.Node, 0, min(len(syms), overviewMax))
	for j := range shown {
		id := v.id(changeSymbolPrefix) + strconv.Itoa(i) + ":" + strconv.Itoa(j)
		if change, ok := changeSymbolAt(cl.configSymbols[path], syms[j].Name); ok {
			rows = append(rows, configSymbolRow(id, change, 4, dc))
		} else {
			rows = append(rows, symbolRow(id, syms[j], kindW, 4, dc))
		}
	}
	if len(syms) > shown {
		label := fmt.Sprintf("All %d symbols…", len(syms))
		if len(cl.configSymbols[path]) > 0 {
			label = fmt.Sprintf("All %d properties…", len(syms))
		}
		rows = append(rows, layout.Button{
			NodeBase: layout.NodeBase{ID: v.id(changeSymbolMorePrefix) + strconv.Itoa(i), H: layout.RowSize(), PadLeft: 4, PadRight: 1, Tooltip: "Show all changed paths", Box: layout.Box{Round: true, Interactive: true}},
			Label:    label, Style: subtle, Plain: true,
		})
	}
	return rows
}

func changeSymbolAt(changes []configChange, path string) (configChange, bool) {
	for _, change := range changes {
		if change.path == path {
			return change, true
		}
	}
	return configChange{}, false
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

func (s *State) changeSymbolMoreClick(cl *changeList, target string, fx flatte.Effects[State]) bool {
	n, ok := strings.CutPrefix(target, changeSymbolMorePrefix)
	if !ok {
		return false
	}
	i, err := strconv.Atoi(n)
	if err != nil || i < 0 || i >= len(cl.rows) || len(cl.symbols[cl.rows[i].path]) <= overviewMax-1 {
		return true
	}
	s.openChange(cl, i, fx)
	if dv := s.diffs[diffKey(cl.rows[i].path, cl.set.Base)]; dv != nil {
		dv.openSymbolsWhenReady = true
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

// changesFooter sums up, across files, what happened to symbols and paths:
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
