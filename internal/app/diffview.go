package app

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"io/fs"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/vcs"
)

// A diff tab shows a file's changes since a revision — its last commit
// (HEAD), or where an agent session's branch began — on the left, and the
// working copy on the right: the editor's buffer when the file is open
// (unsaved edits included), else the file on disk.
const diffPrefix = "\x00diff:"

// diffContext is how many unchanged lines show around each change.
const diffContext = 3

// sideBySideMin is the narrowest view (cells) shown side by side.
const sideBySideMin = 90

// Layout IDs of the diff bar's controls.
const (
	idDiffPrev           = "diff.prev"
	idDiffNext           = "diff.next"
	idDiffMode           = "diff.mode"
	idDiffText           = "diff.text"
	idDiffAll            = "diff.all"
	idDiffHideFormatting = "diff.hideFormatting"
	idDiffSymbols        = "diff.symbols"
)

// diffKey names a diff: its file (root-relative, or absolute outside the
// workspace) and, unless HEAD, the revision it compares against.
func diffKey(path, rev string) string {
	if rev == "HEAD" {
		return path
	}
	return path + "\x00" + rev
}

// splitDiffKey is a diff's file and revision.
func splitDiffKey(key string) (path, rev string) {
	path, rev, ok := strings.Cut(key, "\x00")
	if !ok {
		rev = "HEAD"
	}
	return path, rev
}

func diffTab(key string) string { return diffPrefix + key }

// diffOf is the key of the diff a tab shows.
func diffOf(tab string) (string, bool) { return strings.CutPrefix(tab, diffPrefix) }

// isPage reports a tab that is no file (Settings, a diff).
func isPage(path string) bool { return strings.HasPrefix(path, "\x00") }

// diffView is one file's diff tab.
type diffView struct {
	left    int    // first visible column of its lines
	path    string // the file, relative to the root (absolute outside it)
	rev     string // the revision compared against
	loading bool
	err     error
	base    vcs.Base
	disk    []string // the last read of the file on disk (nil: deleted)
	gone    bool     // the file is not on disk
	origin  vcs.Origin
	// colors are HEAD's (0) and the disk side's (1, used while no buffer
	// has the file), chunked and colored near the view as the editor does.
	colors   [2]*syntax.Colors
	coloring [2]bool

	// The comparison, recomputed when its source changes.
	work     []string // the right side's lines
	ops      []diff.Op
	from     *openFile // the buffer work came from; nil: disk
	ver      uint64    // and its version then
	computed bool
	pending  *diffRequest
	pairs    map[int]int // removed line → the added line in its place (word marks)
	rpairs   map[int]int // and back

	semantic        *semdiff.Result
	semanticLang    string
	semanticGen     uint64
	removed         int
	added           int
	semanticSummary string
	formatCount     int
	opsVersion      uint64
	resultVersion   uint64
	rows            [2][]diff.Row // unified, side by side
	rowsKey         [2]diffRowsCacheKey
	rowsCached      [2]bool
	foldVersion     uint64
	semanticOpen    map[int]bool
	hideFormatting  bool
	symbols         symbolPicker
	hoverNote       int
	noteHovered     bool

	open map[int]bool // folds opened, by their first line on the HEAD side
	all  bool         // every line shows (no folds)

	pos float64 // the first visible row, fractional when scrolled smoothly
}

// shownDiff is the diff the editor shows, or nil.
func (s *State) shownDiff() *diffView {
	if p, ok := diffOf(s.file.path); ok {
		return s.diffs[p]
	}
	return nil
}

// showChanges opens the diff of the file in the editor (or, from the
// files pane, the selected file); on a diff, it goes back to the file.
func (s *State) showChanges(fx flatte.Effects[State]) {
	if key, ok := diffOf(s.file.path); ok {
		p, _ := splitDiffKey(key)
		s.openTab(p, true, fx)
		return
	}
	path := ""
	switch {
	case s.focused() == PaneTree:
		if row, ok := s.cursorRow(); ok && !s.dirs[row.ID] && !strings.HasSuffix(row.ID, placeholderSuffix) {
			path = row.ID
		}
	case s.file.ready():
		path = s.file.path
	}
	if path == "" {
		s.notice = "Open a file to see its changes"
		return
	}
	s.openDiff(path, "HEAD", false, fx)
}

// openDiff shows path's diff against rev in its tab, loading rev's version
// first: when the tab is new or failed, or fresh asks (the disk side may
// have changed under it).
func (s *State) openDiff(path, rev string, fresh bool, fx flatte.Effects[State]) {
	key := diffKey(path, rev)
	if dv, ok := s.diffs[key]; !ok || dv.err != nil || fresh && !dv.loading {
		s.loadDiff(path, rev, fx)
	}
	s.openTab(diffTab(key), true, fx)
}

// diffLoad is what a diff tab reads off the loop.
type diffLoad struct {
	base      vcs.Base
	baseColor *syntax.Colors
	disk      diffDisk
	origin    vcs.Origin
}

type diffDisk struct {
	lines  []string
	gone   bool
	colors *syntax.Colors
}

func readDiffDisk(root, path, lang string) (diffDisk, error) {
	f, err := readIn(root, path)
	switch {
	case err == nil:
		return diffDisk{lines: f.Lines, colors: firstColors(path, f.Lines, lang)}, nil
	case errors.Is(err, fs.ErrNotExist):
		return diffDisk{gone: true}, nil
	default:
		return diffDisk{}, err
	}
}

func (s *State) loadDiff(path, rev string, fx flatte.Effects[State]) {
	key := diffKey(path, rev)
	s.cancelDiffWork(key, fx)
	dv := &diffView{path: path, rev: rev, loading: true}
	s.diffs[key] = dv
	root := s.root
	lang, _ := s.languageFor(path)
	flatte.Latest(fx, "diff.load:"+key,
		func(ctx context.Context) (diffLoad, error) {
			var l diffLoad
			dir, rel := root, path
			if filepath.IsAbs(path) {
				dir, rel = filepath.Dir(path), filepath.Base(path)
			}
			var base vcs.Base
			var err error
			if rev == diskRev {
				base, err = diskBase(root, path)
			} else {
				base, err = vcs.Show(ctx, filepath.Join(dir, filepath.FromSlash(rel)), rev)
			}
			if err != nil {
				return l, err
			}
			l.base, l.origin = base, originIn(ctx, root, path)
			l.disk, err = readDiffDisk(root, path, lang)
			if err != nil {
				return l, err
			}
			l.baseColor = firstColors(path, l.base.Lines, lang)
			return l, nil
		},
		func(s *State, l diffLoad, err error) {
			if s.root != root || s.diffs[key] != dv {
				return // the workspace changed, or the view was reopened
			}
			if current, _ := s.languageFor(path); current != lang {
				l.baseColor = colorsFor(path, buffer.New(l.base.Lines), current)
				l.disk.colors = colorsFor(path, buffer.New(l.disk.lines), current)
			}
			dv.loading, dv.err = false, err
			dv.base, dv.disk, dv.gone, dv.origin = l.base, l.disk.lines, l.disk.gone, l.origin
			dv.colors = [2]*syntax.Colors{l.baseColor, l.disk.colors}
			s.refreshDiffs(fx)
			s.colorizeDiff(fx)
		})
}

func (s *State) reloadDiffDisk(key string, dv *diffView, lang string, fx flatte.Effects[State]) {
	root, path, version := s.root, dv.path, dv.opsVersion
	flatte.Go(fx, "diff.disk",
		func(context.Context) (diffDisk, error) { return readDiffDisk(root, path, lang) },
		func(s *State, disk diffDisk, err error) {
			if s.root != root || s.diffs[key] != dv || dv.opsVersion != version {
				return
			}
			if f := s.files[path]; f != nil && f.ready() {
				return
			}
			if current, _ := s.languageFor(path); current != lang {
				disk.colors = colorsFor(path, buffer.New(disk.lines), current)
			}
			dv.disk, dv.gone, dv.err = disk.lines, disk.gone, err
			dv.colors[1], dv.coloring[1], dv.computed = disk.colors, false, false
			s.refreshDiffs(fx)
			s.colorizeDiff(fx)
		})
}

type diffRequest struct {
	from   *openFile
	ver    uint64
	lang   string
	cancel context.CancelFunc
}

type lineComparison struct {
	work           []string
	ops            []diff.Op
	pairs, rpairs  map[int]int
	removed, added int
}

func (s *State) diffSource(path string) (*openFile, uint64) {
	if f := s.files[path]; f != nil && f.ready() {
		return f, f.doc.Version()
	}
	return nil, 0
}

// refreshDiffs starts any comparison whose working side changed. A diff
// in a background tab catches up when shown.
func (s *State) refreshDiffs(fx flatte.Effects[State]) {
	for _, view := range s.visibleDiffSpecs() {
		key, ok := diffOf(view.tab)
		dv := s.diffs[key]
		if !ok || dv == nil || dv.loading || dv.err != nil {
			continue
		}
		from, ver := s.diffSource(dv.path)
		lang, _ := s.languageFor(dv.path)
		if pending := dv.pending; pending != nil {
			if from != pending.from || ver != pending.ver || lang != pending.lang {
				s.compareLines(dv, from, ver, lang, fx)
			}
		} else if !dv.computed || from != dv.from || ver != dv.ver {
			s.compareLines(dv, from, ver, lang, fx)
		} else if dv.semanticLang != lang {
			dv.resetDiffSemantic(lang)
			s.compareDiff(dv, lang, fx)
		}
		s.clampDiffAt(dv, view.sideBySide, view.height)
	}
}

func (s *State) compareLines(dv *diffView, from *openFile, ver uint64, lang string, fx flatte.Effects[State]) {
	key, root := diffKey(dv.path, dv.rev), s.root
	closed := dv.from
	if pending := dv.pending; pending != nil && pending.from != nil {
		closed = pending.from
	}
	s.cancelDiffWork(key, fx)
	ctx, cancel := context.WithCancel(fx.Ctx())
	req := &diffRequest{from: from, ver: ver, lang: lang, cancel: cancel}
	dv.pending = req
	dv.resetDiffSemantic(lang)

	path, base, disk := dv.path, dv.base.Lines, dv.disk
	var text buffer.Text
	if from != nil {
		text = from.doc.Text()
	}
	detached := from == nil && closed != nil

	flatte.Go(fx, "diff.lines:"+key, func(context.Context) (lineComparison, error) {
		defer cancel()
		var result lineComparison
		work := disk
		if from != nil {
			work = make([]string, 0, text.Lines())
			for i := 0; i < text.Lines(); i += 1024 {
				if err := ctx.Err(); err != nil {
					return result, err
				}
				work = text.LinesRange(work, i, i+1024)
			}
		}
		ops := diff.LinesContext(ctx, base, work)
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.work, result.ops = work, diff.Tidy(base, ops)
		result.removed, result.added = diffStats(result.ops)
		result.pairs, result.rpairs = diff.Pairs(result.ops), map[int]int{}
		for a, b := range result.pairs {
			result.rpairs[b] = a
		}
		return result, ctx.Err()
	}, func(s *State, result lineComparison, err error) {
		if s.root != root || s.diffs[key] != dv || dv.pending != req {
			return
		}
		current, version := s.diffSource(path)
		currentLang, _ := s.languageFor(path)
		if err != nil {
			dv.pending = nil
			return
		}
		if current != from || version != ver || currentLang != lang {
			s.refreshDiffs(fx)
			return
		}
		first := !dv.computed
		dv.pending, dv.from, dv.ver, dv.computed = nil, from, ver, true
		dv.work, dv.ops = result.work, result.ops
		dv.removed, dv.added = result.removed, result.added
		dv.pairs, dv.rpairs = result.pairs, result.rpairs
		dv.opsVersion++
		if detached { // the disk may have what was saved, or not what was discarded
			s.reloadDiffDisk(key, dv, lang, fx)
		}
		for i, view := range s.diffViewSpecs(dv) {
			rows := s.diffRowsAt(dv, view.sideBySide)
			if first && i == 0 {
				for row, r := range rows {
					if r.Kind != diff.Same && r.Kind != diff.Fold {
						dv.pos = float64(max(row-diffContext, 0))
						break
					}
				}
			}
			s.clampDiffAt(dv, view.sideBySide, view.height)
		}
		s.compareDiff(dv, lang, fx)
		s.colorizeDiff(fx)
	})
}

func (dv *diffView) resetDiffSemantic(lang string) {
	if dv.semantic != nil {
		dv.resultVersion++
	}
	dv.semantic = nil
	dv.semanticSummary, dv.formatCount = "", 0
	dv.semanticGen++
	dv.semanticLang = lang
	dv.semanticOpen = nil
	dv.symbols = symbolPicker{}
}

func (s *State) cancelDiffWork(key string, fx flatte.Effects[State]) {
	if dv := s.diffs[key]; dv != nil && dv.pending != nil {
		dv.pending.cancel()
		dv.pending = nil
	}
	flatte.Cancel(fx, "diff.semantic:"+key)
}

// dropDiff forgets path's diff once no pane has its tab.
func (s *State) dropDiff(tab string, fx flatte.Effects[State]) {
	if key, ok := diffOf(tab); ok && !s.tabbed(tab) {
		s.cancelDiffWork(key, fx)
		delete(s.diffs, key)
	}
}

// sideBySide reports whether diffs show side by side: unless the user
// chose unified, when the view is wide enough.
func (s *State) sideBySide() bool { return s.sideBySideAt(s.editorBody.W) }

func (s *State) sideBySideAt(width int) bool { return !s.diffUnified && width >= sideBySideMin }

func (s *State) diffRows(dv *diffView) []diff.Row {
	return s.diffRowsAt(dv, s.sideBySide())
}

func (s *State) diffRowsAt(dv *diffView, sideBySide bool) []diff.Row {
	return s.cachedDiffRows(dv, sideBySide)
}

// firstColors chunks lines for coloring and colors the first screen, off
// the loop; the rest follows near the view (colorizeDiff).
func firstColors(path string, lines []string, lang string) *syntax.Colors {
	c := colorsFor(path, buffer.New(lines), lang)
	if c == nil {
		return nil
	}
	jobs := c.Want(0, passLines)
	c.Apply(jobs, syntax.RunJobsForLanguage(path, lang, jobs, nil))
	return c
}

// colorizeDiff colors the shown diff near its view: HEAD's side from its
// own colors, the working side from the buffer's (when open) or its own.
func (s *State) colorizeDiff(fx flatte.Effects[State]) {
	dv := s.shownDiff()
	if dv == nil || dv.loading || dv.err != nil {
		return
	}
	near := [2]int{-1, -1}
	if rows := s.diffRows(dv); len(rows) > 0 {
		mid := min(int(dv.pos)+max(s.editorRows, 1)/2, len(rows)-1)
		for k := mid; k >= 0 && (near[0] < 0 || near[1] < 0); k-- { // the nearest line on each side
			if near[0] < 0 && rows[k].A >= 0 {
				near[0] = rows[k].A
			}
			if near[1] < 0 && rows[k].B >= 0 {
				near[1] = rows[k].B
			}
		}
	}
	near[0], near[1] = max(near[0], 0), max(near[1], 0)
	if dv.from != nil {
		s.colorizeAt(dv.from, near[1], fx)
	}
	for side, c := range dv.colors {
		if c == nil || dv.coloring[side] || side == 1 && dv.from != nil {
			continue
		}
		c.Forget(near[side])
		jobs := c.Want(near[side], passLines)
		if len(jobs) == 0 {
			continue
		}
		dv.coloring[side] = true
		path := dv.path
		lang := c.Language()
		flatte.Go(fx, "diff.highlight",
			func(context.Context) (map[uint64][][]syntax.Span, error) {
				return syntax.RunJobsForLanguage(path, lang, jobs, nil), nil
			},
			func(s *State, res map[uint64][][]syntax.Span, _ error) {
				if dv.colors[side] != c {
					return // replaced meanwhile (its jobs are void)
				}
				dv.coloring[side] = false
				c.Apply(jobs, res)
				s.colorizeDiff(fx)
			})
	}
}

func (s *State) clampDiff(dv *diffView) {
	s.clampDiffAt(dv, s.sideBySide())
}

func (s *State) clampDiffAt(dv *diffView, sideBySide bool, visibleRows ...int) {
	visible := s.editorRows
	if len(visibleRows) > 0 {
		visible = visibleRows[0]
	}
	limit := float64(max(len(s.diffRowsAt(dv, sideBySide))-max(visible, 1), 0))
	dv.pos = min(max(dv.pos, 0), limit)
	if dv.pos != dv.pos {
		dv.pos = 0
	}
}

func (s *State) scrollDiff(dv *diffView, rows float64) {
	s.scrollDiffAt(dv, rows, s.sideBySide(), s.editorRows)
}

func (s *State) scrollDiffAt(dv *diffView, rows float64, sideBySide bool, visibleRows int) {
	dv.pos += rows
	s.clampDiffAt(dv, sideBySide, visibleRows)
}

// stepChange scrolls to the next (d 1) or previous (-1) change, with its
// context above it.
func (s *State) stepChange(d int) {
	dv := s.shownDiff()
	if dv == nil || dv.loading {
		return
	}
	stops := diff.Changes(s.diffRows(dv))
	cur := math.Round(dv.pos)
	target := -1.0
	for i := range stops {
		k := i
		if d < 0 {
			k = len(stops) - 1 - i
		}
		at := float64(max(stops[k]-diffContext, 0))
		if d > 0 && at > cur || d < 0 && at < cur {
			target = at
			break
		}
	}
	if target < 0 {
		if d > 0 {
			s.notice = "No more changes below"
		} else {
			s.notice = "No more changes above"
		}
		return
	}
	limit := float64(max(len(s.diffRows(dv))-max(s.editorRows, 1), 0))
	if target > limit && cur >= limit {
		s.notice = "No more changes below"
		return
	}
	dv.pos = target
	s.clampDiff(dv)
}

// diffKey handles keys over a diff: arrows and pages scroll; F7 / ⇧F7
// and ⌥⌘] / ⌥⌘[ step between changes.
func (s *State) diffKey(k flatte.KeyEvent) bool {
	dv := s.shownDiff()
	if dv == nil {
		return false
	}
	page := float64(max(s.editorRows-1, 1))
	switch k.Key {
	case flatte.KeyUp, flatte.KeyDown:
		switch {
		case k.Mod.Contains(flatte.ModSuper) && k.Key == flatte.KeyUp:
			s.scrollDiff(dv, -dv.pos)
		case k.Mod.Contains(flatte.ModSuper):
			s.scrollDiff(dv, math.Inf(1))
		case k.Key == flatte.KeyUp:
			s.scrollDiff(dv, -1)
		default:
			s.scrollDiff(dv, 1)
		}
	case flatte.KeyCharacter: // ⌥⌘] / ⌥⌘[, as the menu
		if !k.Mod.Contains(flatte.ModSuper) || !k.Mod.Contains(flatte.ModAlt) || k.Rune != ']' && k.Rune != '[' {
			return false
		}
		if k.Rune == ']' {
			s.stepChange(1)
		} else {
			s.stepChange(-1)
		}
	case flatte.KeyPageUp:
		s.scrollDiff(dv, -page)
	case flatte.KeyPageDown:
		s.scrollDiff(dv, page)
	case flatte.KeyHome:
		s.scrollDiff(dv, -dv.pos)
	case flatte.KeyEnd:
		s.scrollDiff(dv, math.Inf(1))
	case flatte.KeyF7:
		if k.Mod.Contains(flatte.ModShift) {
			s.stepChange(-1)
		} else {
			s.stepChange(1)
		}
	default:
		return false
	}
	return true
}

// diffClick handles the diff bar's buttons.
func (s *State) diffClick(target string) bool {
	if s.shownDiff() == nil {
		return false
	}
	switch target {
	case idDiffPrev:
		s.stepChange(-1)
	case idDiffNext:
		s.stepChange(1)
	case idDiffMode:
		s.diffUnified = !s.diffUnified
		s.clampDiff(s.shownDiff())
	case idDiffText:
		s.toggleDiffText()
	case idDiffAll:
		dv := s.shownDiff()
		dv.all, dv.open = !dv.all, nil
		dv.foldVersion++
		s.clampDiff(dv)
	case idDiffHideFormatting:
		dv := s.shownDiff()
		dv.hideFormatting = !dv.hideFormatting
		dv.foldVersion++
		s.clampDiff(dv)
	case idDiffSymbols:
		s.openDiffSymbols(s.shownDiff())
	default:
		return false
	}
	s.focus.Select(int(PaneEditor))
	return true
}

func (s *State) toggleDiffText() {
	s.diffText = !s.diffText
	if dv := s.shownDiff(); dv != nil {
		s.closeDiffSymbols(dv)
		s.clampDiff(dv)
	}
}

// diffStats counts a diff's removed and added lines.
func diffStats(ops []diff.Op) (del, ins int) {
	for _, op := range ops {
		switch op.Kind {
		case diff.Delete:
			del += op.A1 - op.A0
		case diff.Insert:
			ins += op.B1 - op.B0
		}
	}
	return del, ins
}

// diffBar is the strip over a diff: what it compares, how much changed,
// and its controls.
func (s *State) diffBar(dv *diffView, g bool, p *theme.Palette) layout.Node {
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	base := "HEAD"
	if dv.rev != "HEAD" {
		base = "Branch start " + shortRev(dv.rev)
	}
	what := base + " ↔ Working copy"
	switch {
	case dv.rev == diskRev:
		what = "On disk ↔ This version"
	case dv.base.New && dv.rev == "HEAD":
		what = "New file (not in HEAD)"
	case dv.base.New:
		what = "New file (not at the branch start)"
	case dv.gone:
		what = base + " ↔ Deleted"
	}
	kids := []layout.Node{layout.Label{Text: what, Style: subtle, Truncate: true}}
	if !dv.loading && dv.err == nil {
		del, ins := dv.removed, dv.added
		runs := []layout.Run{{Text: "No changes", Style: subtle}}
		if dv.pending != nil {
			runs[0].Text = "Comparing…"
		} else if del+ins > 0 {
			dc := diffColorsOf(p)
			runs = []layout.Run{{Text: fmt.Sprintf("−%d", del), Style: layout.TextStyle{Fg: dc.delSign.GetForeground()}}, {Text: "  "}, {Text: fmt.Sprintf("+%d", ins), Style: layout.TextStyle{Fg: dc.addSign.GetForeground()}}}
		}
		if s.semanticActive(dv) {
			if dv.semanticSummary != "" {
				runs = append(runs, layout.Run{Text: "  ·  ", Style: subtle}, layout.Run{Text: dv.semanticSummary, Style: subtle})
			}
		}
		kids = append(kids, layout.Label{NodeBase: layout.NodeBase{PadLeft: 2}, Runs: runs})
	}
	kids = append(kids, layout.NewSpacer())
	btnH := layout.Fixed(1)
	if g {
		btnH = layout.ControlSize()
	}
	// ↑/↓ are kit.Actions: icon buttons sized like every inner action.
	button := func(id string, icon layout.IconName, glyph, tip string) layout.Node {
		return kit.Action{ID: s.id(id), Icon: icon, Glyph: glyph, Tooltip: tip}.Layout()
	}
	mode, modeTip := "Unified", "Show the changes in one column"
	if s.diffUnified {
		mode, modeTip = "Side by side", "Show the old and new file side by side"
	}
	lineModeBtn := layout.Button{
		NodeBase: layout.NodeBase{ID: s.id(idDiffMode), H: btnH, PadLeft: 1, PadRight: 1, Tooltip: modeTip, Box: layout.Box{Round: true, Interactive: true}},
		Label:    mode, Style: subtle, Plain: true,
	}
	semanticMode, semanticTip := "Text diff", "Show the changed lines only"
	if s.diffText {
		semanticMode, semanticTip = "Semantic", "Show what the changes mean: moved, renamed, formatting only"
	}
	if dv.semantic != nil && !dv.semantic.OK {
		switch dv.semantic.Why {
		case "does not parse":
			semanticTip = "A text diff: the file does not parse"
		case "too large":
			semanticTip = "A text diff: the file is too large"
		}
	}
	semanticBtn := lineModeBtn
	semanticBtn.ID, semanticBtn.Label, semanticBtn.Tooltip = s.id(idDiffText), semanticMode, semanticTip
	all, allTip := "Expand all", "Show the unchanged lines between changes"
	if dv.all {
		all, allTip = "Collapse", "Fold the unchanged lines between changes"
	}
	allBtn := lineModeBtn
	allBtn.ID, allBtn.Label, allBtn.Tooltip = s.id(idDiffAll), all, allTip
	if s.semanticActive(dv) {
		formatCount := dv.formatCount
		if formatCount > 0 {
			label := fmt.Sprintf("Hide formatting %d", formatCount)
			if dv.hideFormatting {
				label = fmt.Sprintf("Show formatting %d", formatCount)
			}
			kids = append(kids, layout.Button{NodeBase: layout.NodeBase{ID: s.id(idDiffHideFormatting), H: btnH, PadLeft: 1, PadRight: 1, Tooltip: "Fold formatting-only changes", Box: layout.Box{Round: true, Interactive: true}}, Label: label, Style: subtle, Plain: true})
		}
		if len(dv.semantic.Symbols) > 0 {
			label := fmt.Sprintf("%d symbols", len(dv.semantic.Symbols))
			if len(dv.semantic.Symbols) == 1 {
				label = "1 symbol"
			}
			kids = append(kids, layout.Button{NodeBase: layout.NodeBase{ID: s.id(idDiffSymbols), H: btnH, PadLeft: 1, PadRight: 1, Box: layout.Box{Round: true, Interactive: true}}, Label: label, Style: subtle, Plain: true})
		}
	}
	kids = append(kids, button(idDiffPrev, layout.IconChevronUp, "↑", "Previous change  ⇧F7"), button(idDiffNext, layout.IconChevronDown, "↓", "Next change  F7"), allBtn, lineModeBtn)
	if dv.semantic == nil || dv.semantic.Why != "language not supported" {
		kids = append(kids, semanticBtn)
	}
	return layout.Row{NodeBase: layout.NodeBase{H: h, PadLeft: 1, PadRight: 1, Gap: 1}, Align: layout.AlignCenter, Children: kids}
}

// diffColors are a diff's line backgrounds and sign colors in a palette.
type diffColors struct {
	del, add, empty, fold color.Color
	delQuiet, addQuiet    color.Color
	moved                 color.Color
	delWord, addWord      color.Color // a changed word inside a changed line
	delSign, addSign      lipgloss.Style
	foldText              color.Color // a fold's "N unchanged lines" label
}

func diffColorsOf(p *theme.Palette) diffColors {
	d := p.Diff
	return diffColors{
		del: d.Del, add: d.Add, empty: d.Blank, fold: d.Fold,
		delQuiet: theme.Mix(p.Field, d.Del, 0.28), addQuiet: theme.Mix(p.Field, d.Add, 0.28), moved: p.InfoTint,
		delWord: d.DelWord, addWord: d.AddWord,
		delSign: fg(p.Danger), addSign: fg(p.Success),
		foldText: p.TextSecondary,
	}
}

// diffBody is the diff's visible rows as text.
func (s *State) diffBody(dv *diffView, p *theme.Palette) layout.Node {
	if dv.loading {
		return note("Loading…")
	}
	if dv.err != nil {
		return note(dv.err.Error())
	}
	if !dv.computed && dv.pending != nil {
		return note("Comparing…")
	}
	rows := s.viewDiffRows(dv)
	if len(rows) == 0 {
		return note("No changes")
	}
	n := s.editorRows
	if n <= 0 {
		n = maxRenderedLines
	}
	top := int(dv.pos)
	frac := dv.pos - float64(top)
	if frac > 0 {
		n++
	}
	end := min(top+n, len(rows))
	pal, dc := codePaletteOf(p), diffColorsOf(p)
	w := max(s.editorBody.W, 20)
	gw := len(strconv.Itoa(max(len(dv.base.Lines), len(dv.work))))
	gw = max(gw, 3)
	side := s.sideBySide()
	line := func(right bool, i int) (string, []syntax.Span) {
		lines, c := dv.base.Lines, dv.colors[0]
		if right {
			lines, c = dv.work, dv.colors[1]
			if dv.from != nil {
				c = nil
				if dv.from.doc.Version() == dv.ver {
					c = dv.from.colors
				}
			}
		}
		if c == nil {
			return lines[i], nil
		}
		return lines[i], c.Line(i)
	}
	// marks are line i's changed words, against the line it pairs with.
	marks := func(right bool, i int) [][2]int {
		if i < 0 {
			return nil
		}
		if s.semanticActive(dv) {
			side := 0
			lines := dv.base.Lines
			if right {
				side, lines = 1, dv.work
			}
			return semanticLineMarks(dv.semantic, side, lines, i)
		}
		if right {
			if a, ok := dv.rpairs[i]; ok {
				_, rb, _ := diff.Words(dv.base.Lines[a], dv.work[i])
				return rb
			}
			return nil
		}
		if b, ok := dv.pairs[i]; ok {
			ra, _, _ := diff.Words(dv.base.Lines[i], dv.work[b])
			return ra
		}
		return nil
	}
	styleOn := func(right bool, bg color.Color) codeStyle {
		word := dc.delWord
		if right {
			word = dc.addWord
		}
		return codeStyle{kinds: pal.kinds, line: bg, match: lipgloss.NewStyle().Background(word)}
	}
	// cell is one side's line in cw cells: its number, then its text, on bg.
	cell := func(right bool, i, cw int, bg color.Color) string {
		if i < 0 {
			return lipgloss.NewStyle().Background(dc.empty).Render(strings.Repeat(" ", cw))
		}
		text, spans := line(right, i)
		num := fmt.Sprintf(" %*d  ", gw, i+1)
		gst := pal.gutter
		if bg != nil {
			gst = gst.Background(bg)
		}
		var sel lineSel
		if bg != nil {
			sel.marks = marks(right, i)
		}
		return fitCells(gst.Render(num)+shiftCells(renderLine(text, spans, sel, styleOn(right, bg)), dv.left), bg, cw)
	}
	out := make([]string, 0, end-top)
	half := (w - 1) / 2
	for _, r := range rows[top:end] {
		switch {
		case r.Kind == diff.Note:
			label := r.Text
			if r.HasJump {
				label = "↗ " + label
			}
			style := lipgloss.NewStyle().Foreground(dc.foldText)
			if dv.noteHovered && dv.hoverNote == top+len(out) && r.HasJump {
				style = style.Foreground(p.Info).Underline(true)
			}
			out = append(out, fillLine(style.Render("  "+label), nil, w))
		case r.Kind == diff.Fold || r.Kind == diff.FormattingFold:
			label := r.Text
			if r.Kind == diff.Fold {
				label = fmt.Sprintf("  ⋯  %d unchanged lines", r.N)
				if r.N == 1 {
					label = "  ⋯  1 unchanged line"
				}
			}
			out = append(out, fillLine(lipgloss.NewStyle().Background(dc.fold).Foreground(dc.foldText).Render(label), dc.fold, w))
		case side:
			var lbg, rbg color.Color
			switch r.Kind {
			case diff.Removed:
				lbg = dc.del
			case diff.Added:
				rbg = dc.add
			case diff.Changed:
				lbg, rbg = dc.del, dc.add
			}
			switch r.Tone {
			case diff.ToneQuiet:
				if lbg != nil {
					lbg = dc.delQuiet
				}
				if rbg != nil {
					rbg = dc.addQuiet
				}
			case diff.ToneMoved:
				if lbg != nil {
					lbg = dc.moved
				}
				if rbg != nil {
					rbg = dc.moved
				}
			}
			out = append(out, cell(false, r.A, half, lbg)+" "+cell(true, r.B, w-half-1, rbg))
		default:
			var bg color.Color
			sign, i, right := " ", r.A, false
			var signStyle lipgloss.Style
			switch r.Kind {
			case diff.Removed:
				bg, sign, signStyle = dc.del, "−", dc.delSign
			case diff.Added:
				bg, sign, signStyle, i, right = dc.add, "+", dc.addSign, r.B, true
			}
			switch r.Tone {
			case diff.ToneQuiet:
				if right {
					bg = dc.addQuiet
				} else {
					bg = dc.delQuiet
				}
			case diff.ToneMoved:
				bg = dc.moved
			}
			if sign != " " {
				sign = signStyle.Background(bg).Render(sign)
			}
			text, spans := line(right, i)
			gst := pal.gutter
			if bg != nil {
				gst = gst.Background(bg)
			}
			num := func(k int) string {
				if k < 0 {
					return strings.Repeat(" ", gw)
				}
				return fmt.Sprintf("%*d", gw, k+1)
			}
			lead := gst.Render(" "+num(r.A)+" "+num(r.B)+" ") + sign + gst.Render(" ")
			var sel lineSel
			if bg != nil {
				sel.marks = marks(right, i)
			}
			out = append(out, fitCells(lead+shiftCells(renderLine(text, spans, sel, styleOn(right, bg)), dv.left), bg, w))
		}
	}
	return layout.Text{String: strings.Join(out, "\n"), OffsetY: frac}
}

// fitCells makes a rendered line exactly w cells: cut, or padded on bg
// (plain spaces without one), so columns after it line up.
func fitCells(rendered string, bg color.Color, w int) string {
	rendered = ansi.Truncate(rendered, w, "")
	pad := w - ansi.StringWidth(rendered)
	if pad <= 0 {
		return rendered
	}
	if bg == nil {
		return rendered + strings.Repeat(" ", pad)
	}
	return rendered + lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", pad))
}

// diffBodyClick opens the fold under a click at y (fractional, from the
// view's top).
func (s *State) diffBodyClick(dv *diffView, y float64) {
	rows := s.diffRows(dv)
	i := int(math.Floor(dv.pos + y))
	if i < 0 || i >= len(rows) {
		return
	}
	row := rows[i]
	switch row.Kind {
	case diff.Note:
		if row.HasJump {
			s.jumpToDiffLine(dv, row.JumpTo, row.JumpB)
		}
	case diff.FormattingFold:
		if dv.semanticOpen == nil {
			dv.semanticOpen = map[int]bool{}
		}
		dv.semanticOpen[row.Change] = true
		dv.foldVersion++
		s.clampDiff(dv)
	case diff.Fold:
		if dv.open == nil {
			dv.open = map[int]bool{}
		}
		dv.open[row.A] = true
		dv.foldVersion++
		s.clampDiff(dv)
	}
}

func (s *State) jumpToDiffLine(dv *diffView, line int, sideB bool) {
	if i := diffRowAt(s.diffRows(dv), line, sideB); i >= 0 {
		dv.pos = float64(max(i-diffContext, 0))
		s.clampDiff(dv)
	}
}

// diffScrollBar is the diff's scroll bar.
func (s *State) diffScrollBar(dv *diffView) layout.ScrollBar {
	rows := s.viewDiffRows(dv)
	return layout.ScrollBar{
		NodeBase: layout.NodeBase{ID: s.id(idEditorBar)},
		Offset:   int(dv.pos), Visible: max(s.editorRows, 1), Total: max(len(rows), 1),
	}
}

// diffToBar scrolls the diff to where the pointer points on its bar.
func (s *State) diffToBar(dv *diffView, m flatte.MouseEvent) {
	r, ok := s.rects[idEditorBar]
	if !ok || r.H <= 0 {
		return
	}
	if !m.HasPrecise {
		dv.pos = float64(s.diffScrollBar(dv).OffsetAt(m.Y-r.Y, r.H))
	} else {
		_, py := m.Point()
		at := (py - float64(r.Y)) / float64(r.H)
		dv.pos = math.Round(at*float64(len(s.diffRows(dv))) - float64(max(s.editorRows, 1))/2)
	}
	s.clampDiff(dv)
}

// isShowChanges is ⇧⌘D (⇧Ctrl+D in a terminal that tells it from Ctrl+D).
func isShowChanges(k flatte.KeyEvent) bool {
	return k.Key == flatte.KeyCharacter && primary(k) && k.Mod.Contains(flatte.ModShift) && (k.Rune == 'd' || k.Rune == 'D')
}
