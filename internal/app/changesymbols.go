package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/anchor"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

const (
	changeSymbolPrefix     = "changes.symbol:"
	changeSymbolMorePrefix = "changes.symbol.more:"
	// Files past these are listed without their declarations: reading
	// them all would keep the list waiting.
	changeSymbolFiles = 200
	changeSymbolLines = 4000 // changed lines in one file
)

// changeJob is a file whose change the list reads.
type changeJob struct {
	row    changeRow
	lang   string
	base   func(context.Context) (diffSide, error)           // the diff's left side (baseReader)
	right  func(context.Context) (vcs.Base, error)           // its right side, when a commit has it (nil: the file on disk)
	keys   func(base, work []string, ops []diff.Op) []string // names its changes (markKeys)
	edited *buffer.Text                                      // the open buffer's unsaved text, which the diff has on its right
	from   *openFile                                         // that buffer
	ver    uint64                                            // and its version then
	review bool                                              // read each change's mark and proof too
	parse  bool                                              // compare what the two sides mean
	noted  bool                                              // read its sides for the comments on it
	was    *changeRead                                       // what the last read knew, kept while the file is the same
}

// changeRead is what is known of a file's change.
type changeRead struct {
	symbols []semdiff.Symbol
	config  []configChange
	review  *fileReview
	texts   [2]*anchor.Text // its sides, of a changeJob.noted
}

// changeJobs are the rows to read: text files in a language, not too
// large, and not too many. An agent's review reads every text file, and
// parses those.
func (s *State) changeJobs(cl *changeList) []changeJob {
	var jobs []changeJob
	parsed, review, rev := 0, cl.isReview(), cl.reviewRev()
	noted := s.commentPaths(cl.reviewID())
	fixed := cl.fixed()
	for _, r := range cl.rows {
		if r.Added < 0 || r.more && !cl.moreOpen {
			continue
		}
		lang, _ := s.languageFor(r.path)
		job := changeJob{row: r, lang: lang, keys: markKeys(rev), review: review, noted: noted[r.path], parse: lang != "" && !r.more && r.Added+r.Deleted <= changeSymbolLines && parsed < changeSymbolFiles}
		if job.parse {
			parsed++
		} else if !review {
			continue
		}
		delete(noted, r.path)
		job.base = s.baseReader(r.path, rev)
		if fixed {
			job.base, job.right = cl.branch.sides(r.Change)
		}
		if review {
			if f := s.files[r.path]; !fixed && f != nil && f.ready() && f.doc.Dirty() {
				text := f.doc.Text()
				job.edited, job.from, job.ver = &text, f, f.doc.Version()
			}
			if was := cl.reviews[r.path]; was != nil && (cl.reviewsRev == rev || cl.branch != nil) { // by its text, whatever commits have it
				job.was = &changeRead{symbols: cl.symbols[r.path], config: cl.configSymbols[r.path], review: was}
			}
		}
		jobs = append(jobs, job)
	}
	for path := range noted { // no longer changed, or not listed now
		job := changeJob{row: changeRow{path: path}, noted: true, base: s.baseReader(path, rev)}
		if fixed {
			file, tip := onDisk(s.root, path), cl.branch.got.Tip
			job.right = func(ctx context.Context) (vcs.Base, error) { return vcs.Show(ctx, file, tip) }
		}
		jobs = append(jobs, job)
	}
	return jobs
}

// readChange reads a file's change; ok is false when ctx ended first.
func readChange(ctx context.Context, root string, job changeJob, compare func(context.Context, string, []string, []string, []diff.Op) semdiff.Result) (read changeRead, ok bool) {
	stamp := workspace.StatFile(onDisk(root, job.row.path))               // before it is read: a write meanwhile shows
	if job.review && job.row.Same && !job.row.Mode && job.edited == nil { // git compared it, a binary file too
		read.review = &fileReview{row: job.row, stamp: stamp}
		if !job.noted {
			return read, ctx.Err() == nil
		}
	}
	failed := changeRead{review: &fileReview{row: job.row, failed: true, stamp: stamp, from: job.from, ver: job.ver}}
	side, err := job.base(ctx)
	base := side.base
	if ctx.Err() != nil {
		return read, false
	}
	if err != nil {
		return failed, true
	}
	var work []string
	var endings workspace.Endings
	var f workspace.File
	if job.right != nil {
		var at vcs.Base
		if at, err = job.right(ctx); err == nil && at.New {
			err = fs.ErrNotExist
		}
		f.Lines, f.Endings = at.Lines, at.Endings
	} else {
		f, err = readIn(root, job.row.path)
	}
	if ctx.Err() != nil {
		return read, false
	}
	gone := errors.Is(err, fs.ErrNotExist)
	if err != nil && !gone {
		return failed, true
	}
	work, endings = f.Lines, f.Endings
	var under []string
	if job.edited != nil {
		work, endings = job.edited.LinesRange(nil, 0, job.edited.Lines()), textEndings(*job.edited)
		under, gone = underKeys(ctx, job.keys, base.Lines, work, f.Lines, endings, f.Endings, gone), false
	}
	if job.noted {
		read.texts = [2]*anchor.Text{anchor.Read(base.Lines), anchor.Read(work)}
		if !job.review {
			return read, true
		}
	}
	if job.review {
		read.review = &fileReview{row: job.row, unsure: side.unsure, parsed: job.parse, sum: textSum(job.lang, base.Lines, work),
			stamp: stamp, from: job.from, ver: job.ver, under: under}
		read.review.other = job.row.Mode || !base.New && !gone && endingChange(base.Endings, endings) != ""
		if was := job.was; was != nil && was.review.sum == read.review.sum && was.review.parsed == job.parse { // the same texts: the same changes
			read.symbols, read.config, read.review.keys, read.review.proofs = was.symbols, was.config, was.review.keys, was.review.proofs
			read.review.text = was.review.text
			return read, true
		}
	}
	ops := diff.Tidy(base.Lines, diff.LinesContext(ctx, base.Lines, work))
	if ctx.Err() != nil {
		return read, false
	}
	if job.review {
		read.review.keys = job.keys(base.Lines, work, ops)
		old := base.Lines
		if base.New {
			old = nil
		}
		read.review.text = newNeedleText(job.row, job.lang, old, work, ops, read.review.keys)
	}
	if !job.parse {
		return read, true
	}
	if isConfigPath(job.row.path) {
		changes, ok := configDiff(job.row.path, base.Lines, work)
		if !ok {
			return read, true
		}
		syms := make([]semdiff.Symbol, len(changes))
		for i, change := range changes {
			syms[i] = change.symbol
		}
		read.symbols, read.config = symbolItemsOrder(syms), changes
		return read, true
	}
	result := compare(ctx, job.lang, base.Lines, work, ops)
	if ctx.Err() != nil {
		return read, false
	}
	if result.OK {
		read.symbols = symbolItemsOrder(result.Symbols)
		if job.review {
			read.review.proofs = proofsOf(result, len(read.review.keys))
		}
	}
	return read, true
}

// underKeys are the changes (hunkKey) since base of the text on disk under
// an open buffer's unsaved text work, nil when that has the same. A review
// shows the buffer's: a change only the disk has is not in it. "" is one
// that is not of lines.
func underKeys(ctx context.Context, keysOf func(base, work []string, ops []diff.Op) []string, base, work, disk []string, workEnds, diskEnds workspace.Endings, gone bool) []string {
	ends := !gone && endingChange(workEnds, diskEnds) != ""
	if !gone && !ends && slices.Equal(work, disk) {
		return nil
	}
	keys := keysOf(base, disk, diff.Tidy(base, diff.LinesContext(ctx, base, disk)))
	if ends {
		keys = append(keys, "")
	}
	return keys
}

// loadChangeSymbols reads, off the loop, the paths each listed file changes
// (in a review, its changes' marks and proofs too). A read that is out
// finishes: a listing that lands meanwhile (every agent tool use starts
// one) does not restart it, or a list whose files take long to read would
// never show them. When one lands after the list changed, what it read of
// the rows that are still the same is kept, and the list read again.
func (s *State) loadChangeSymbols(cl *changeList, fx flatte.Effects[State]) {
	s.loadChangeSymbolsOf(cl, nil, fx)
}

// loadChangeSymbolsOf is loadChangeSymbols of the files only alone (nil:
// all).
func (s *State) loadChangeSymbolsOf(cl *changeList, only map[string]bool, fx flatte.Effects[State]) {
	if cl.symbolsReading {
		cl.readAgain = cl.isReview()
		return
	}
	jobs := s.changeJobs(cl)
	if only != nil {
		jobs = slices.DeleteFunc(jobs, func(j changeJob) bool { return !only[j.row.path] })
	}
	root, key, rev, rows := s.root, cl.key(), cl.reviewRev(), cl.rows
	semCompare := s.deps.semCompare
	cl.symbolsReading, cl.readAgain = true, false
	unasked := cl.unasked
	flatte.Latest(fx, "changes.symbols:"+key,
		func(ctx context.Context) (map[string]changeRead, error) {
			if unasked {
				ctx = vcs.Background(ctx)
			}
			ctx, done := vcs.Batch(ctx) // what is read of commits, from one git process
			defer done()
			out := map[string]changeRead{}
			for _, job := range jobs {
				read, ok := readChange(ctx, root, job, semCompare)
				if !ok {
					return nil, ctx.Err()
				}
				out[job.row.path] = read
			}
			return out, ctx.Err()
		},
		func(s *State, read map[string]changeRead, err error) {
			if s.root != root || s.changes[key] != cl {
				return // the workspace changed, or the tab closed
			}
			cl.symbolsReading = false
			if err != nil {
				s.roundRead(cl, fx)
				return
			}
			stale := !sameRows(cl.rows, rows) || cl.reviewRev() != rev
			if cl.reviewRev() == rev {
				for path, r := range read {
					s.placeListed(cl.reviewID(), path, r.texts)
				}
				s.keepPagePlace(cl, func() { s.keepChangeReads(cl, read, rows, rev, only) })
				if s.roundRead(cl, fx) {
					return
				}
				s.listComments(cl.reviewID())
				s.lookForNeedles(cl, fx)
			}
			if stale || cl.readAgain {
				s.loadChangeSymbols(cl, fx) // the list changed while its files were read
			}
		})
}

// keepChangeReads takes what was read of cl's files (only: of those alone),
// listed as rows then.
func (s *State) keepChangeReads(cl *changeList, read map[string]changeRead, rows []changeRow, rev string, only map[string]bool) {
	listed := make(map[changeRow]bool, len(rows))
	for _, r := range rows {
		listed[r] = true
	}
	symbols, config, reviews := map[string][]semdiff.Symbol{}, map[string][]configChange{}, map[string]*fileReview{}
	for _, r := range cl.rows {
		got := read[r.path]
		if !listed[r] || only != nil && !only[r.path] { // changed since, or not read: what was known
			got = changeRead{symbols: cl.symbols[r.path], config: cl.configSymbols[r.path]}
			if cl.reviewsRev == rev {
				got.review = cl.reviews[r.path]
			}
		}
		if len(got.symbols) > 0 {
			symbols[r.path] = got.symbols
		}
		if len(got.config) > 0 {
			config[r.path] = got.config
		}
		if got.review != nil && cl.isReview() {
			reviews[r.path] = got.review
		}
	}
	cl.symbols, cl.configSymbols, cl.reviews, cl.reviewsRev = symbols, config, reviews, rev
	s.branchRead(cl)
	s.arrange(cl)
	cl.anew = false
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

// lineOf is the index among the list's lines of item i's row: each file,
// then its paths and a More row when there are many, and a group's divider
// before its first. lineOf(len(items)) is how many lines there are.
func (cl *changeList) lineOf(i int) int {
	n := 0
	for k, it := range cl.items {
		if k <= i && it.group {
			n++
		}
		if k >= i {
			break
		}
		if !it.isFile() {
			if n++; it.note != "" {
				n++
			}
			continue
		}
		syms := cl.symbols[cl.rows[it.row].path]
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
	kinds := kindsOf(syms)
	shown := min(len(syms), overviewMax-1)
	rows := make([]layout.Node, 0, min(len(syms), overviewMax))
	for j := range shown {
		id := v.id(changeSymbolPrefix) + strconv.Itoa(i) + ":" + strconv.Itoa(j)
		if change, ok := changeSymbolAt(cl.configSymbols[path], syms[j].Name); ok {
			rows = append(rows, configSymbolRow(id, change, 4, dc))
		} else {
			rows = append(rows, symbolRow(id, syms[j], kinds, 4, dc))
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
	if dv := s.diffs[diffKey(cl.rows[i].path, cl.reviewRev())]; dv != nil {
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
	if dv := s.diffs[diffKey(cl.rows[i].path, cl.reviewRev())]; dv != nil {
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

// changesFooter sums up, across files, what happened to symbols (keys, in
// config files): "3 symbols: 1 added · 1 modified · 1 deleted in 2 files".
func (s *State) changesFooter(cl *changeList, g bool, dc diffColors) layout.Node {
	all := cl.allSymbols()
	if len(all) == 0 {
		return nil
	}
	files, config := 0, 0
	for _, r := range cl.rows {
		if len(cl.symbols[r.path]) > 0 {
			files++
		}
		if len(cl.configSymbols[r.path]) > 0 {
			config++
		}
	}
	kind := pluralWord(len(all), "symbol", "symbols")
	switch {
	case config == files:
		kind = pluralWord(len(all), "key", "keys")
	case config > 0:
		kind = "symbols and keys"
	}
	what := strconv.Itoa(len(all)) + " " + kind + ": "
	where := " in " + strconv.Itoa(files) + " " + pluralWord(files, "file", "files")
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	runs := slices.Concat([]layout.Run{{Text: what, Style: subtle}}, symbolTally(all, dc), []layout.Run{{Text: where, Style: subtle}})
	return layout.Row{NodeBase: layout.NodeBase{H: h, PadLeft: 2, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Runs: runs, Truncate: true},
	}}
}
