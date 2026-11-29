package app

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/semdiff"
)

const semanticDebounce = 250 * time.Millisecond

const (
	idDiffSymbolsPanel  = "diff.symbols.panel"
	idDiffSymbolsQuery  = "diff.symbols.query"
	diffSymbolRowPrefix = "diff.symbol:"
	diffSymbolRows      = 12
)

type diffRowsCacheKey struct {
	ops, result uint64
	folds       uint64
	semantic    bool
	sideBySide  bool
	all         bool
	hideFormat  bool
}

type symbolPicker struct {
	open   bool
	query  flatui.TextField
	items  []diffSymbolItem
	hits   []fuzzy.Hit
	cursor int
	top    int
}

type diffSymbolItem struct {
	symbol semdiff.Symbol
	label  string
	range_ string
}

type diffViewSpec struct {
	tab        string
	sideBySide bool
	height     int
}

func (s *State) visibleDiffSpecs() []diffViewSpec {
	specs := []diffViewSpec{{tab: s.currentFile().path, sideBySide: s.sideBySide(), height: s.editorRows}}
	for i, view := range s.panes {
		if view.terminal() != nil {
			continue
		}
		width, height := s.editorBody.W, s.editorRows
		if body, ok := s.paneBodies[i]; ok {
			width, height = body.W, body.H
		}
		specs = append(specs, diffViewSpec{tab: view.shownPath(), sideBySide: s.sideBySideAt(width), height: height})
	}
	return specs
}

func (s *State) diffViewSpecs(dv *diffView) []diffViewSpec {
	var specs []diffViewSpec
	for _, view := range s.visibleDiffSpecs() {
		key, ok := diffOf(view.tab)
		if ok && s.diffs[key] == dv {
			specs = append(specs, view)
		}
	}
	if len(specs) == 0 {
		specs = append(specs, diffViewSpec{sideBySide: s.sideBySide(), height: s.editorRows})
	}
	return specs
}

func (s *State) semanticActive(dv *diffView) bool {
	return dv != nil && !isConfigPath(dv.path) && !s.diffText && dv.semantic != nil && dv.semantic.OK
}

func (s *State) hoverDiffNote(m flatte.MouseEvent) {
	dv := s.shownDiff()
	if dv == nil {
		return
	}
	row := -1
	if m.Target == idEditorBody {
		_, y := m.Point()
		at := int(math.Floor(dv.pos + y - float64(m.TargetRect.Y)))
		rows := s.diffRows(dv)
		if at >= 0 && at < len(rows) && rows[at].Kind == diff.Note && rows[at].HasJump {
			row = at
		}
	}
	dv.hoverNote, dv.noteHovered = row, row >= 0
}

func semanticLineMarks(result *semdiff.Result, side int, lines []string, line int) [][2]int {
	if result == nil || !result.OK || side < 0 || side >= len(result.Marks) || line < 0 || line >= len(lines) {
		return nil
	}
	if marks, ok := result.Marks[side][line]; ok {
		return marks
	}
	if lines[line] == "" {
		return nil
	}
	return [][2]int{{0, len(lines[line])}}
}

func (s *State) diffRowsKey(dv *diffView, sideBySide bool) diffRowsCacheKey {
	semantic := s.semanticActive(dv)
	return diffRowsCacheKey{
		ops: dv.opsVersion, result: dv.resultVersion, folds: dv.foldVersion,
		semantic: semantic, sideBySide: sideBySide, all: dv.all,
		hideFormat: semantic && dv.hideFormatting,
	}
}

func (s *State) cachedDiffRows(dv *diffView, sideBySide bool) []diff.Row {
	key := s.diffRowsKey(dv, sideBySide)
	index := 0
	if sideBySide {
		index = 1
	}
	if dv.rowsCached[index] && dv.rowsKey[index] == key {
		return dv.rows[index]
	}
	rows := s.makeDiffRows(dv, key)
	dv.rows[index], dv.rowsKey[index], dv.rowsCached[index] = rows, key, true
	return rows
}

// makeDiffRows works out the rows key names.
func (s *State) makeDiffRows(dv *diffView, key diffRowsCacheKey) []diff.Row {
	context := diffContext
	if dv.all {
		context = -1
	}
	var pairing []map[int]int
	if key.semantic {
		pairing = append(pairing, dv.semantic.Pairs)
	}
	rows := diff.Rows(dv.ops, context, key.sideBySide, pairing...)
	if len(dv.open) > 0 {
		rows = diff.Unfold(rows, func(r diff.Row) bool { return dv.open[r.A] })
	}
	if key.semantic {
		rows = semanticRows(rows, *dv.semantic, dv.hideFormatting, dv.semanticOpen)
	}
	return rows
}

// viewDiffRows are the rows for View: those prepared on the loop, else (a
// change of width not yet followed) worked out without keeping them.
func (s *State) viewDiffRows(dv *diffView) []diff.Row {
	key := s.diffRowsKey(dv, s.sideBySide())
	index := 0
	if key.sideBySide {
		index = 1
	}
	if !dv.rowsCached[index] || dv.rowsKey[index] != key {
		return s.makeDiffRows(dv, key)
	}
	return dv.rows[index]
}

// keepDiffPlace runs fn, which changes dv's rows, and scrolls so the line at
// the top stays there.
func (s *State) keepDiffPlace(dv *diffView, sideBySide bool, fn func()) {
	a, b, lead := -1, -1, 0
	rows := s.cachedDiffRows(dv, sideBySide)
	for i := max(int(dv.pos), 0); i < len(rows); i++ {
		if r := rows[i]; r.A >= 0 || r.B >= 0 {
			a, b, lead = r.A, r.B, i-int(dv.pos)
			break
		}
	}
	fn()
	if a < 0 && b < 0 {
		return
	}
	if i := diffRowAt(s.cachedDiffRows(dv, sideBySide), max(a, b), a < 0 || b > a && b >= 0); i >= 0 {
		dv.pos = float64(max(i-lead, 0)) + dv.pos - math.Floor(dv.pos)
	}
}

// diffRowAt is the row that shows line (of the new side, or the old), or the
// nearest before it (the fold that holds it); -1 when there is none.
func diffRowAt(rows []diff.Row, line int, sideB bool) int {
	at := -1
	for i, r := range rows {
		n := r.A
		if sideB {
			n = r.B
		}
		if n < 0 || r.Kind == diff.Note {
			continue
		}
		if n > line {
			break
		}
		if at = i; n == line {
			break
		}
	}
	return at
}

func (s *State) compareDiff(dv *diffView, lang string, fx flatte.Effects[State]) {
	root, key := s.root, diffKey(dv.path, dv.rev)
	generation := dv.semanticGen
	a, b, ops := dv.base.Lines, dv.work, dv.ops
	semCompare := s.deps.semCompare
	name := "diff.semantic:" + key
	flatte.Latest(fx, name,
		func(ctx context.Context) (semdiff.Result, error) {
			timer := time.NewTimer(semanticDebounce)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return semdiff.Result{}, ctx.Err()
			case <-timer.C:
			}
			if err := ctx.Err(); err != nil {
				return semdiff.Result{}, err
			}
			return semCompare(ctx, lang, a, b, ops), nil
		},
		func(s *State, result semdiff.Result, err error) {
			ok := false
			s.keepDiffPlace(dv, s.diffViewSpecs(dv)[0].sideBySide, func() {
				ok = applySemanticResult(s, dv, key, root, generation, lang, result, err)
			})
			if !ok {
				return
			}
			for _, view := range s.diffViewSpecs(dv) {
				s.cachedDiffRows(dv, view.sideBySide)
				s.clampDiffAt(dv, view.sideBySide, view.height)
			}
		})
}

func applySemanticResult(s *State, dv *diffView, key, root string, generation uint64, lang string, result semdiff.Result, err error) bool {
	if err != nil || s.root != root || s.diffs[key] != dv || dv.semanticGen != generation || dv.semanticLang != lang {
		return false
	}
	dv.semantic = &result
	dv.semanticSummary = semanticSummary(&result)
	dv.formatCount = semanticFormattingCount(&result)
	dv.resultVersion++
	if dv.openSymbolsWhenReady {
		dv.openSymbolsWhenReady = false
		s.openDiffSymbols(dv)
	}
	return true
}

// semanticRows adds labels and quiet formatting folds to the line rows.
func semanticRows(rows []diff.Row, result semdiff.Result, hideFormatting bool, opened map[int]bool) []diff.Row {
	if !result.OK || len(result.Changes) == 0 {
		return rows
	}
	byA, byB := map[int]int{}, map[int]int{}
	for i, change := range result.Changes {
		for line := change.A0; line < change.A1; line++ {
			byA[line] = i
		}
		for line := change.B0; line < change.B1; line++ {
			byB[line] = i
		}
	}
	labels := semanticChangeLabels(result)
	movedA, movedB := make(map[int]bool), make(map[int]bool)
	for _, move := range result.Moves {
		for line := move.A0; line < move.A1; line++ {
			movedA[line] = true
		}
		for line := move.B0; line < move.B1; line++ {
			movedB[line] = true
		}
	}
	seen, folded := map[int]bool{}, map[int]bool{}
	out := make([]diff.Row, 0, len(rows)+len(labels))
	for _, row := range rows {
		changeIndex, inChange := byA[row.A]
		if !inChange {
			changeIndex, inChange = byB[row.B]
		}
		if !inChange {
			out = append(out, row)
			continue
		}
		change := result.Changes[changeIndex]
		folding := hideFormatting && formattingChange(change) && !opened[changeIndex]
		if !seen[changeIndex] {
			seen[changeIndex] = true
			label := labels[changeIndex]
			if label.text != "" && (!folding || label.text != "Formatting only") {
				out = append(out, diff.Row{
					Kind: diff.Note, A: -1, B: -1, Text: label.text,
					Tone: diff.ToneQuiet, Change: changeIndex,
					HasJump: label.hasJump, JumpTo: label.jumpTo, JumpB: label.jumpB,
				})
			}
		}
		if folding {
			if !folded[changeIndex] {
				n := max(change.A1-change.A0, change.B1-change.B0)
				out = append(out, diff.Row{
					Kind: diff.FormattingFold, A: change.A0, B: change.B0, N: n,
					Text: formattingFoldLabel(n), Tone: diff.ToneQuiet, Change: changeIndex,
				})
				folded[changeIndex] = true
			}
			continue
		}
		row.Change = changeIndex
		if movedA[row.A] || movedB[row.B] {
			row.Tone = diff.ToneMoved
		} else if formattingChange(change) || commentsChange(change) {
			row.Tone = diff.ToneQuiet
		}
		out = append(out, row)
	}
	return out
}

type semanticLabel struct {
	text    string
	hasJump bool
	jumpTo  int
	jumpB   bool
}

func formattingChange(change semdiff.Change) bool {
	return change.Formatting && len(change.From)+len(change.To) == 0
}

func commentsChange(change semdiff.Change) bool {
	return change.Comments && len(change.From)+len(change.To) == 0
}

func semanticChangeLabels(result semdiff.Result) []semanticLabel {
	labels := make([]semanticLabel, len(result.Changes))
	parts := make([][]string, len(labels))
	add := func(i int, text string) {
		if i < 0 || i >= len(labels) || text == "" {
			return
		}
		parts[i] = append(parts[i], text)
	}
	for i, change := range result.Changes {
		if formattingChange(change) {
			add(i, "Formatting only")
		}
		if commentsChange(change) {
			add(i, "Comments only")
		}
		for _, moveIndex := range change.From {
			if moveIndex < 0 || moveIndex >= len(result.Moves) {
				continue
			}
			move := result.Moves[moveIndex]
			add(i, fmt.Sprintf("Moved to line %d", move.B0+1))
			if !labels[i].hasJump {
				labels[i].hasJump, labels[i].jumpTo, labels[i].jumpB = true, move.B0, true
			}
		}
		for _, moveIndex := range change.To {
			if moveIndex < 0 || moveIndex >= len(result.Moves) {
				continue
			}
			move := result.Moves[moveIndex]
			text := fmt.Sprintf("Moved from line %d", move.A0+1)
			if move.Edited {
				text += " · edited"
			}
			add(i, text)
			if !labels[i].hasJump {
				labels[i].hasJump, labels[i].jumpTo, labels[i].jumpB = true, move.A0, false
			}
		}
	}
	for _, rename := range result.Renames {
		i := firstRenameChange(result.Changes, rename)
		places := "places"
		if rename.Count == 1 {
			places = "place"
		}
		add(i, fmt.Sprintf("Renamed %s → %s (%d %s)", rename.From, rename.To, rename.Count, places))
	}
	for i, text := range parts {
		labels[i].text = strings.Join(text, " · ")
	}
	return labels
}

func firstRenameChange(changes []semdiff.Change, rename semdiff.Rename) int {
	best := len(changes)
	for _, line := range rename.Lines {
		i := sort.Search(best, func(i int) bool { return changes[i].B1 > line })
		if i < best && changes[i].B0 <= line {
			best = i
		}
	}
	if best < len(changes) {
		return best
	}
	if len(changes) > 0 {
		return 0
	}
	return -1
}

func formattingFoldLabel(n int) string {
	unit := "lines"
	if n == 1 {
		unit = "line"
	}
	return fmt.Sprintf("⋯ %d %s differ in formatting only", n, unit)
}

func semanticSummary(result *semdiff.Result) string {
	if result == nil || !result.OK {
		return ""
	}
	formatting, comments := 0, 0
	for _, change := range result.Changes {
		if formattingChange(change) {
			formatting++
		}
		if commentsChange(change) {
			comments++
		}
	}
	var parts []string
	if formatting > 0 {
		parts = append(parts, fmt.Sprintf("%d formatting", formatting))
	}
	if comments > 0 {
		parts = append(parts, fmt.Sprintf("%d comments", comments))
	}
	if len(result.Moves) > 0 {
		parts = append(parts, fmt.Sprintf("%d moved", len(result.Moves)))
	}
	if len(result.Renames) > 0 {
		parts = append(parts, fmt.Sprintf("%d renamed", len(result.Renames)))
	}
	return strings.Join(parts, " · ")
}

func semanticFormattingCount(result *semdiff.Result) int {
	if result == nil || !result.OK {
		return 0
	}
	n := 0
	for _, change := range result.Changes {
		if formattingChange(change) {
			n++
		}
	}
	return n
}

func symbolItems(symbols []semdiff.Symbol) []diffSymbolItem {
	ordered := append([]semdiff.Symbol(nil), symbols...)
	sort.SliceStable(ordered, func(i, j int) bool {
		line := func(s semdiff.Symbol) int {
			if s.B0 < s.B1 {
				return s.B0
			}
			return s.A0
		}
		return line(ordered[i]) < line(ordered[j])
	})
	items := make([]diffSymbolItem, 0, len(ordered))
	for _, symbol := range ordered {
		name := symbol.Name
		if name == "" {
			name = symbol.Old
		}
		label := "~ " + symbol.Kind + " " + name
		switch symbol.What {
		case semdiff.Added:
			label = "+ " + symbol.Kind + " " + name
		case semdiff.Removed:
			label = "− " + symbol.Kind + " " + name
		case semdiff.Renamed:
			label = "→ renamed " + symbol.Old + " → " + name
		case semdiff.Moved:
			label = "↕ moved " + name
		}
		items = append(items, diffSymbolItem{symbol: symbol, label: strings.TrimSpace(label), range_: symbolRange(symbol)})
	}
	return items
}

func symbolRange(symbol semdiff.Symbol) string {
	oldRange, newRange := lineRange(symbol.A0, symbol.A1), lineRange(symbol.B0, symbol.B1)
	switch {
	case oldRange != "" && newRange != "":
		return oldRange + " → " + newRange
	case newRange != "":
		return newRange
	default:
		return oldRange
	}
}

func lineRange(start, end int) string {
	if end <= start {
		return ""
	}
	if end-start == 1 {
		return fmt.Sprintf("L%d", start+1)
	}
	return fmt.Sprintf("L%d–%d", start+1, end)
}

func symbolLabels(items []diffSymbolItem) []string {
	labels := make([]string, len(items))
	for i, item := range items {
		labels[i] = item.label
	}
	return labels
}

func (q *symbolPicker) rank() {
	q.hits = fuzzy.Rank(q.query.Value, symbolLabels(q.items), 0)
	q.cursor, q.top = 0, 0
}

func (q *symbolPicker) move(n int) {
	if len(q.hits) == 0 {
		return
	}
	q.cursor = min(max(q.cursor+n, 0), len(q.hits)-1)
	switch {
	case q.cursor < q.top:
		q.top = q.cursor
	case q.cursor >= q.top+diffSymbolRows:
		q.top = q.cursor - diffSymbolRows + 1
	}
}

func (s *State) openDiffSymbols(dv *diffView) {
	if dv == nil {
		return
	}
	var items []diffSymbolItem
	if isConfigPath(dv.path) {
		if !dv.configOK || len(dv.configChanges) == 0 {
			return
		}
		items = configSymbolItems(dv.configChanges)
	} else {
		if dv.semantic == nil || !dv.semantic.OK || len(dv.semantic.Symbols) == 0 {
			return
		}
		items = symbolItems(dv.semantic.Symbols)
	}
	s.closeOverlay()
	dv.symbols = symbolPicker{open: true, items: items}
	dv.symbols.rank()
}

func (s *State) closeDiffSymbols(dv *diffView) {
	if dv != nil {
		s.cancelFieldPaste(&dv.symbols.query)
		dv.symbols.open = false
	}
}

func (s *State) diffSymbolsKey(dv *diffView, k flatte.KeyEvent, fx flatte.Effects[State]) {
	q := &dv.symbols
	switch {
	case k.Key == flatte.KeyEscape:
		s.closeDiffSymbols(dv)
	case k.Key == flatte.KeyEnter:
		s.chooseDiffSymbol(dv)
	case k.Key == flatte.KeyUp || k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModCtrl) && k.Rune == 'k':
		q.move(-1)
	case k.Key == flatte.KeyDown || k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModCtrl) && k.Rune == 'j':
		q.move(1)
	case k.Key == flatte.KeyPageUp:
		q.move(-diffSymbolRows)
	case k.Key == flatte.KeyPageDown:
		q.move(diffSymbolRows)
	default:
		s.inputEvent(k, fx)
	}
}

// diffSymbolsOpen reports whether the shown diff's symbol list is open.
func (s *State) diffSymbolsOpen() bool {
	dv := s.shownDiff()
	return dv != nil && dv.symbols.open
}

func (s *State) diffSymbolsMouse(dv *diffView, m flatte.MouseEvent, fx flatte.Effects[State]) {
	q := &dv.symbols
	switch {
	case m.Button == flatte.MouseWheelUp:
		q.top = max(q.top-wheelLines, 0)
	case m.Button == flatte.MouseWheelDown:
		q.top = max(min(q.top+wheelLines, len(q.hits)-diffSymbolRows), 0)
	case m.Target == s.id(idDiffSymbolsQuery):
		s.inputEvent(m, fx)
	case m.Action != flatte.MousePress || m.Button != flatte.MouseLeft:
	case m.Target == s.id(idDiffSymbolsPanel):
	case strings.HasPrefix(m.Target, s.id(diffSymbolRowPrefix)):
		i, err := strconv.Atoi(strings.TrimPrefix(m.Target, s.id(diffSymbolRowPrefix)))
		if err == nil && i >= 0 && i < len(q.hits) {
			q.cursor = i
			s.chooseDiffSymbol(dv)
		}
	default:
		s.closeDiffSymbols(dv)
	}
}

func (s *State) chooseDiffSymbol(dv *diffView) {
	q := &dv.symbols
	if q.cursor >= 0 && q.cursor < len(q.hits) {
		hit := q.hits[q.cursor]
		if hit.Index >= 0 && hit.Index < len(q.items) {
			s.jumpToSymbol(dv, q.items[hit.Index].symbol)
		}
	}
	s.closeDiffSymbols(dv)
}

func (s *State) jumpToSymbol(dv *diffView, symbol semdiff.Symbol) {
	line, sideB := symbol.B0, true
	if symbol.B0 == symbol.B1 {
		line, sideB = symbol.A0, false
	}
	s.jumpToDiffLine(dv, line, sideB)
}

func (s *State) diffSymbolsPanel(frameW int, g bool, _ *theme.Palette, dv *diffView) layout.Node {
	q := &dv.symbols
	in := q.query.Layout(s.id(idDiffSymbolsQuery), true)
	placeholder := "Filter symbols"
	if isConfigPath(dv.path) {
		placeholder = "Filter key paths"
	}
	in.Placeholder, in.W = placeholder, layout.Grow(1)
	field := layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{in}}
	if g {
		field.NodeBase = layout.NodeBase{H: layout.ControlSize(), NoPadding: true}
	}
	var rows []layout.Node
	end := min(q.top+diffSymbolRows, len(q.hits))
	for i := q.top; i < end; i++ {
		item := q.items[q.hits[i].Index]
		style := subtle
		if i == q.cursor {
			style = body
		}
		rows = append(rows, layout.Row{
			NodeBase: layout.NodeBase{ID: s.id(diffSymbolRowPrefix) + strconv.Itoa(i), H: layout.RowSize(), PadLeft: 1, PadRight: 1, Box: layout.Box{Selected: i == q.cursor, Interactive: true, Round: true}},
			Children: []layout.Node{
				layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: item.label, Style: style, Truncate: true},
				layout.Label{Text: item.range_, Style: subtle},
			},
		})
	}
	if len(q.hits) == 0 {
		rows = append(rows, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1}, Text: "No matching symbols", Style: subtle})
	}
	children := []layout.Node{field, &layout.Spacer{NodeBase: layout.NodeBase{H: layout.Points(4)}}, layout.Col{Children: rows}}
	return kit.Popover{ID: s.id(idDiffSymbolsPanel), Anchor: s.id(idDiffSymbols), Width: pickerWidth(frameW, g), Children: children}.Layout()
}
