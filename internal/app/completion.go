package app

import (
	"cmp"
	"context"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/syntax"
)

// The completion popup: Edit ▸ Trigger Suggestion (⌃Space), or typing
// when Settings ▸ Editor ▸ Show suggestions says so, asks the file's
// sources (completionSources) off the loop; the answer is filtered by the
// word before the cursor as it is typed and shown at the caret; Tab (and
// Enter, when set) applies the chosen item's edits as one undo step.

const (
	idCompletion        = "completion"
	idCompletionCaret   = "completion.caret" // the caret's cell, the popup's anchor
	completionRowPrefix = "completion.row:"
	completionRows      = 10  // the most rows shown; more scroll
	completionCap       = 200 // the most items the words source answers
	completionDocMax    = 280 // the most of an item's doc shown, in bytes
)

// completion is the popup's state, its one write site this file: the
// request it is for and the answer, filtered.
type completion struct {
	open    bool
	path    string
	pane    int
	seq     uint64     // the request in flight or answered; an older answer is dropped
	start   buffer.Pos // the word being completed starts here
	asked   buffer.Pos // the cursor when it was asked
	prefix  string     // the word before the cursor when asked, which incomplete answers depend on
	pending bool

	items      []completionItem
	incomplete bool
	answered   bool   // an answer landed for this word
	filtered   string // the word hits were filtered by
	hits       []fuzzy.Hit
	cursor     int // the selected hit
	top        int // the first hit shown

	// dismissed is the word Esc closed the popup on: typing it on does
	// not open it again.
	dismissed struct {
		path  string
		start buffer.Pos
	}
}

// completionSources are the sources asked for f's suggestions, in order;
// their answers are joined.
// When f's language has a running server that completes, it alone
// answers; the words fallback stands in for a missing one.
func (s *State) completionSources(f *openFile) []completionSource {
	if src, ok := s.serverCompletion(f); ok {
		return []completionSource{src}
	}
	return []completionSource{s.wordsSource(f)}
}

// completionTimeout bounds a request: a server that never answers (or
// never gets the version asked about) closes no popup but stops waiting.
const completionTimeout = 5 * time.Second

// completionTriggers are the characters that ask f's sources as they are
// typed (with Show suggestions as you type), besides word characters: the
// language server's.
func (s *State) completionTriggers(f *openFile) string {
	return string(s.serverTriggers(f))
}

// wordRune is a character of a word: a letter, a digit or '_'.
func wordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// wordStart is where the word ending at col of line starts (col: none).
func wordStart(line string, col int) int {
	for col > 0 {
		r, n := utf8.DecodeLastRuneInString(line[:col])
		if !wordRune(r) {
			break
		}
		col -= n
	}
	return col
}

// wordEnd is where the word starting at col of line ends.
func wordEnd(line string, col int) int {
	for col < len(line) {
		r, n := utf8.DecodeRuneInString(line[col:])
		if !wordRune(r) {
			break
		}
		col += n
	}
	return col
}

// askCompletion asks the current file's sources for the word at the
// cursor: manual from the command, else as trigger (0: a letter) was
// typed. The popup shows once an answer lands.
func (s *State) askCompletion(manual bool, trigger rune, fx flatte.Effects[State]) {
	f := s.currentFile()
	if !f.ready() || s.focused() != PaneEditor || s.findShown() && s.find.focused || hasSelection(f.doc) {
		return
	}
	cur := f.doc.Cursor()
	line := f.doc.Line(cur.Line)
	start := buffer.Pos{Line: cur.Line, Col: wordStart(line, cur.Col)}
	c := &s.completion
	if !c.open || c.path != f.path || c.pane != s.pane || c.start != start {
		*c = completion{seq: c.seq, dismissed: c.dismissed} // a new word: nothing of the last
	}
	c.open, c.path, c.pane, c.start, c.asked = true, f.path, s.pane, start, cur
	c.prefix, c.pending = line[start.Col:cur.Col], true
	c.seq++
	seq := c.seq
	sources := s.completionSources(f.openFile) // first: a server's source hands it the latest text and version
	req := completionRequest{path: f.path, lang: f.lang, text: f.doc.Text(), version: f.lspVersion, pos: cur, manual: manual, trigger: trigger}
	flatte.Latest(fx, "completion", func(ctx context.Context) (completionList, error) {
		ctx, cancel := context.WithTimeout(ctx, completionTimeout)
		defer cancel()
		return askSources(ctx, sources, req)
	}, func(s *State, l completionList, err error) {
		s.completionAnswered(seq, l, err)
	})
}

// askSources joins the sources' answers; a source that fails adds none.
func askSources(ctx context.Context, sources []completionSource, req completionRequest) (completionList, error) {
	var out completionList
	for _, src := range sources {
		l, err := src(ctx, req)
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if err != nil {
			continue
		}
		out.items = append(out.items, l.items...)
		out.incomplete = out.incomplete || l.incomplete
	}
	return out, nil
}

// completionAnswered folds request seq's answer: dropped when the popup
// closed or asked again since (latest wins).
func (s *State) completionAnswered(seq uint64, l completionList, err error) {
	c := &s.completion
	if !c.open || c.seq != seq || err != nil {
		return
	}
	slices.SortStableFunc(l.items, func(a, b completionItem) int { return cmp.Compare(orLabel(a.sort, a), orLabel(b.sort, b)) })
	c.items, c.incomplete, c.pending, c.answered = l.items, l.incomplete, false, true
	c.filtered = "\x00" // filter anew
	s.filterCompletion()
}

func orLabel(v string, it completionItem) string {
	if v != "" {
		return v
	}
	return it.label
}

// closeCompletion closes the popup; its answer in flight is dropped.
func (s *State) closeCompletion() {
	s.completion = completion{seq: s.completion.seq, dismissed: s.completion.dismissed}
}

// completionWord is the word being completed as the editor has it now:
// its text before the cursor; ok is false when the cursor left it (or
// the popup is not for what the editor shows).
func (s *State) completionWord() (string, bool) {
	c := &s.completion
	f := s.currentFile()
	if !c.open || !f.ready() || f.path != c.path || s.pane != c.pane || s.focused() != PaneEditor ||
		s.activeOverlay() != overlayNone || hasSelection(f.doc) {
		return "", false
	}
	cur := f.doc.Cursor()
	if cur.Line != c.start.Line || cur.Col < c.start.Col || c.start.Col > len(f.doc.Line(cur.Line)) {
		return "", false
	}
	line := f.doc.Line(cur.Line)
	if cur.Col > len(line) || wordStart(line, cur.Col) != c.start.Col {
		return "", false
	}
	return line[c.start.Col:cur.Col], true
}

// followCompletion keeps the popup on the word being typed after every
// event: it filters the answer by the word, asks again when the answer
// was incomplete, and closes when the cursor left the word (or the
// editor lost focus) or nothing matches.
func (s *State) followCompletion(fx flatte.Effects[State]) {
	c := &s.completion
	if !c.open {
		return
	}
	word, ok := s.completionWord()
	if !ok {
		s.closeCompletion()
		return
	}
	if c.incomplete && c.answered && word != c.prefix {
		s.askCompletion(false, 0, fx) // typing on may give other items
	}
	s.filterCompletion()
}

// filterCompletion ranks the answer by the word before the cursor, and
// closes the popup when nothing matches (or the cursor left the word).
func (s *State) filterCompletion() {
	c := &s.completion
	word, ok := s.completionWord()
	if !ok {
		s.closeCompletion()
		return
	}
	if word != c.filtered && c.answered {
		c.filtered = word
		targets := make([]string, len(c.items))
		for i, it := range c.items {
			targets[i] = orLabel(it.filter, it)
		}
		c.hits = fuzzy.Rank(word, targets, 0)
		c.cursor, c.top = 0, 0
	}
	if c.answered && !c.pending && len(c.hits) == 0 {
		s.closeCompletion()
	}
}

// completionKey is a key the open popup takes: moving, accepting,
// closing. Others go to the editor (typing filters).
func (s *State) completionKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	c := &s.completion
	if !c.open {
		return false
	}
	ctrl := func(r rune) bool {
		return k.Key == flatte.KeyCharacter && k.Mod == flatte.ModCtrl && unicode.ToLower(k.Rune) == r
	}
	switch {
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		c.dismissed.path, c.dismissed.start = c.path, c.start
		s.closeCompletion()
		return true
	case len(c.hits) == 0: // nothing shown yet: the keys are the editor's
		return false
	case k.Key == flatte.KeyUp && k.Mod == 0, ctrl('p'):
		s.moveCompletion(-1)
	case k.Key == flatte.KeyDown && k.Mod == 0, ctrl('n'):
		s.moveCompletion(1)
	case k.Key == flatte.KeyPageUp && k.Mod == 0:
		s.moveCompletion(-completionRows)
	case k.Key == flatte.KeyPageDown && k.Mod == 0:
		s.moveCompletion(completionRows)
	case k.Key == flatte.KeyTab && k.Mod == 0,
		k.Key == flatte.KeyEnter && k.Mod == 0 && s.settings.cfg.Editor.SuggestAccept != config.SuggestAcceptTab && !s.completionTyped():
		s.acceptCompletion(c.cursor, fx)
	case k.Key == flatte.KeyEnter:
		s.closeCompletion() // and the editor starts a new line
		return false
	default:
		return false
	}
	return true
}

// completionTyped reports the selected suggestion as what is typed
// already: Enter then starts a new line rather than accept nothing new.
func (s *State) completionTyped() bool {
	c := &s.completion
	f := s.currentFile()
	if c.cursor >= len(c.hits) || !f.ready() {
		return false
	}
	it := c.items[c.hits[c.cursor].Index]
	cur := f.doc.Cursor()
	line := f.doc.Line(cur.Line)
	return len(it.extra) == 0 && it.edit.text == line[wordStart(line, cur.Col):cur.Col]
}

// proseFile reports a file written as prose (Markdown, plain text, or one
// of no known language), where suggestions open only when asked.
func proseFile(path, lang string) bool {
	return isMarkdown(path) || lang == "" || lang == syntax.PlainText
}

// moveCompletion moves the selection by n, within the hits, scrolling
// the rows to keep it shown.
func (s *State) moveCompletion(n int) {
	c := &s.completion
	if len(c.hits) == 0 {
		return
	}
	c.cursor = min(max(c.cursor+n, 0), len(c.hits)-1)
	switch {
	case c.cursor < c.top:
		c.top = c.cursor
	case c.cursor >= c.top+completionRows:
		c.top = c.cursor - completionRows + 1
	}
}

// typedForCompletion opens the popup as k types a word's letter or a
// trigger character, when suggestions show as you type.
func (s *State) typedForCompletion(k flatte.KeyEvent, fx flatte.Effects[State]) {
	if k.Key != flatte.KeyCharacter || primary(k) || s.settings.cfg.Editor.Suggest == config.SuggestAsked {
		return
	}
	f := s.currentFile()
	if !f.ready() {
		return
	}
	if strings.ContainsRune(s.completionTriggers(f.openFile), k.Rune) {
		s.askCompletion(false, k.Rune, fx)
		return
	}
	if proseFile(f.path, f.lang) {
		return // prose: every word would open it, and Enter take a word; ⌃Space still asks
	}
	c := &s.completion
	cur := f.doc.Cursor()
	line := f.doc.Line(cur.Line)
	start := wordStart(line, cur.Col)
	if c.open || !wordRune(k.Rune) || start == cur.Col {
		return
	}
	if first, _ := utf8.DecodeRuneInString(line[start:]); unicode.IsDigit(first) {
		return // a number
	}
	if c.dismissed.path == f.path && c.dismissed.start == (buffer.Pos{Line: cur.Line, Col: start}) {
		return // Esc closed it on this word
	}
	s.askCompletion(false, 0, fx)
}

// acceptCompletion applies hit i's item: its edit at the cursor (and at
// every other cursor whose word before it is the same, with the same
// text after it the edit replaces), then its extra edits, as one undo
// step.
func (s *State) acceptCompletion(i int, fx flatte.Effects[State]) {
	c := &s.completion
	f := s.currentFile()
	if i < 0 || i >= len(c.hits) || !f.ready() {
		return
	}
	it := c.items[c.hits[i].Index]
	d := f.doc
	cur := d.Cursor()
	e := it.edit
	if e.from.Line == c.asked.Line && e.to.Line == c.asked.Line && cur.Line == c.asked.Line {
		// Typed since the request: the edit's end moves with the cursor.
		e.to.Col = max(e.to.Col+cur.Col-c.asked.Col, e.from.Col)
	}
	line := d.Line(cur.Line)
	single := e.from.Line == cur.Line && e.to.Line == cur.Line && e.from.Col <= cur.Col && cur.Col <= e.to.Col && e.to.Col <= len(line)
	sels, primaryIdx := d.Sels()
	own := make([]editor.Replacement, len(sels))
	for j, sel := range sels {
		own[j] = editor.Replacement{From: sel.Cursor, To: sel.Cursor}
		switch {
		case j == primaryIdx:
			own[j] = editor.Replacement{From: e.from, To: e.to, Text: e.text}
		case single && sel.Empty():
			own[j] = sameWordEdit(d.Text(), sel.Cursor, line, cur, e)
		}
	}
	var extra []editor.Replacement
	for _, x := range it.extra {
		extra = append(extra, editor.Replacement{From: x.from, To: x.to, Text: x.text})
	}
	s.closeCompletion()
	s.afterEdit(d.ReplaceEach(own, extra), fx)
	s.ensureVisible()
}

// sameWordEdit is edit e (made at cur of line) at another cursor p: the
// same replacement when p has the same word before it and the same text
// after it that e replaces; else none.
func sameWordEdit(t buffer.Text, p buffer.Pos, line string, cur buffer.Pos, e textEdit) editor.Replacement {
	none := editor.Replacement{From: p, To: p}
	before, after := line[e.from.Col:cur.Col], line[cur.Col:e.to.Col]
	l := t.Line(p.Line)
	from, to := p.Col-len(before), p.Col+len(after)
	if from < 0 || to > len(l) || l[from:p.Col] != before || l[p.Col:to] != after || wordStart(l, p.Col) != from {
		return none
	}
	return editor.Replacement{From: buffer.Pos{Line: p.Line, Col: from}, To: buffer.Pos{Line: p.Line, Col: to}, Text: e.text}
}

// completionMouse closes the popup on a press anywhere else, and accepts
// a row pressed. It reports whether the popup took the event.
func (s *State) completionMouse(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	c := &s.completion
	if !c.open || m.Action != flatte.MousePress {
		return false
	}
	if i, ok := strings.CutPrefix(m.Target, completionRowPrefix); ok {
		if n, err := strconv.Atoi(i); err == nil {
			s.acceptCompletion(n, fx)
		}
		return true
	}
	if m.Target == idCompletion {
		return true
	}
	s.closeCompletion()
	return false
}

// wordsSource is the fallback source: the words of the open files (f's
// first; identifiers of two or more characters, not the word at the
// cursor) and the project's definitions when they are indexed, matched
// against the word before the cursor and capped. It reads snapshots taken
// here, on the loop.
func (s *State) wordsSource(f *openFile) completionSource {
	others := make([]buffer.Text, 0, len(s.files))
	seen := map[string]bool{f.path: true}
	add := func(p string) {
		if o := s.files[p]; o != nil && !seen[p] && o.ready() {
			seen[p] = true
			others = append(others, o.doc.Text())
		}
	}
	for _, p := range s.recent {
		add(p)
	}
	paths := make([]string, 0, len(s.files))
	for p := range s.files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		add(p)
	}
	var defs []indexedSymbolFile
	if s.projectSymbols.ready && s.projectSymbols.root == s.root {
		for _, file := range s.projectSymbols.files {
			defs = append(defs, file)
		}
	}
	return func(ctx context.Context, req completionRequest) (completionList, error) {
		return completeWords(ctx, req, others, defs)
	}
}

// completeWords is the words source's answer for req.
func completeWords(ctx context.Context, req completionRequest, others []buffer.Text, defs []indexedSymbolFile) (completionList, error) {
	line := req.text.Line(req.pos.Line)
	start := wordStart(line, req.pos.Col)
	prefix := line[start:req.pos.Col]
	var names []string
	index := map[string]int{} // name: its index in names
	note := func(w string) {
		if _, ok := index[w]; !ok && w != prefix { // the word typed is no suggestion
			index[w] = len(names)
			names = append(names, w)
		}
	}
	at := buffer.Pos{Line: req.pos.Line, Col: start}
	scan := func(t buffer.Text, skip bool) error {
		for i := range t.Lines() {
			if i%4096 == 0 && ctx.Err() != nil {
				return ctx.Err()
			}
			l := t.Line(i)
			for col := 0; col < len(l); {
				r, n := utf8.DecodeRuneInString(l[col:])
				if !wordRune(r) {
					col += n
					continue
				}
				e := wordEnd(l, col)
				if w := l[col:e]; utf8.RuneCountInString(w) >= 2 && !unicode.IsDigit(r) && (!skip || at != buffer.Pos{Line: i, Col: col}) {
					note(w)
				}
				col = e
			}
		}
		return nil
	}
	if err := scan(req.text, true); err != nil {
		return completionList{}, err
	}
	for _, t := range others {
		if err := scan(t, false); err != nil {
			return completionList{}, err
		}
	}
	defKind := map[string]completionKind{}
	for _, file := range defs {
		for _, sym := range file.symbols {
			if utf8.RuneCountInString(sym.Name) < 2 {
				continue
			}
			note(sym.Name)
			if _, ok := defKind[sym.Name]; !ok {
				defKind[sym.Name] = kindOfSymbol(sym.Kind)
			}
		}
	}
	hits := fuzzy.Rank(prefix, names, completionCap+1)
	out := completionList{incomplete: len(hits) > completionCap}
	hits = hits[:min(len(hits), completionCap)]
	edit := textEdit{from: at, to: req.pos}
	for i, h := range hits {
		w := names[h.Index]
		it := completionItem{label: w, kind: defKind[w], sort: rankKey(i)}
		it.edit = edit
		it.edit.text = w
		out.items = append(out.items, it)
	}
	return out, nil
}

// rankKey sorts as i does.
func rankKey(i int) string { return strconv.Itoa(1_000_000 + i) }

// kindOfSymbol is a definition kind's completion kind.
func kindOfSymbol(kind string) completionKind {
	switch {
	case kind == symbols.KindFunction, kind == symbols.KindConstructor:
		return kindFunction
	case kind == symbols.KindMethod, kind == symbols.KindInterfaceMethod:
		return kindMethod
	case kind == symbols.KindField:
		return kindField
	case kind == symbols.KindConstant:
		return kindConstant
	case kind == symbols.KindVariable:
		return kindVariable
	case symbols.TypeKind(kind):
		return kindType
	}
	return kindText
}

// caretPoint is the caret's cell in the active pane's code view, from the
// view's top-left, in columns and lines (a window's taller live rows and
// its part-scrolled top included), with the caret line's height; ok is
// false when the caret is out of view.
func (v paneView) caretPoint(g bool) (x, y, h float64, ok bool) {
	cx, cy, ok := v.caretCell()
	if !ok {
		return 0, 0, 0, false
	}
	x, y, h = float64(cx), float64(cy), 1
	if !g || !v.tall() {
		if g {
			y -= v.pane.frac
		}
		return x, y, h, true
	}
	lines := v.rowLines()
	top := -v.pane.frac
	for row := 0; row < cy && row < len(lines); row++ {
		top += v.lineScale(lines[row]) + v.roomUnder(lines, row)
	}
	if cy < len(lines) {
		h = v.lineScale(lines[cy])
		if gut := float64(v.state.gutterCols(v.file.doc.Lines())); x > gut {
			x = gut + (x-gut)*h
		}
	}
	return x, top, h, true
}

// completionView is the open popup: a mark over the caret's cell (its
// anchor) and the list under it, above it near the bottom; nil when there
// is nothing to show.
func (s *State) completionView(frameW int, g bool) []layout.Node {
	c := &s.completion
	if !c.open || len(c.hits) == 0 || s.activeOverlay() != overlayNone {
		return nil
	}
	v := s.paneView(s.pane)
	x, y, h, ok := v.caretPoint(g)
	if !ok {
		return nil
	}
	// The mark is at the word typed, so the list lines up with its start.
	word := 0
	if f := s.currentFile(); f.ready() {
		cur := f.doc.Cursor()
		word = f.doc.Tabs().DisplayCol(v.lineText(cur.Line), v.toDisp(cur.Line, cur.Col)) -
			f.doc.Tabs().DisplayCol(v.lineText(cur.Line), v.toDisp(cur.Line, c.start.Col))
	}
	// The list's labels line up with the word: its border, padding and
	// the kind's mark go before it.
	lead := 4.0
	if g {
		lead = 2
	}
	x = max(x-float64(word)*h-lead, 0)
	mark := layout.Col{NodeBase: layout.NodeBase{
		ID: idCompletionCaret, Overlay: true, Anchor: v.id(idEditorBody), At: &layout.Point{X: x, Y: y},
		W: layout.Fixed(1), H: layout.Fixed(1), NoPadding: true,
		Box: layout.Box{Background: color.Transparent},
	}}
	end := min(c.top+completionRows, len(c.hits))
	labelW, detailW := 0, 0
	for _, h := range c.hits[c.top:end] {
		it := c.items[h.Index]
		labelW = max(labelW, utf8.RuneCountInString(it.label))
		detailW = max(detailW, utf8.RuneCountInString(it.detail))
	}
	width := 2 + 2 + labelW + 4 // a row's padding, the kind, the label
	if detailW > 0 {
		width += 2 + min(detailW, 30)
	}
	width = min(max(width, 24), 64, max(frameW-2, 10))
	// The details take what the longest name leaves, in one column: a long
	// signature is cut, never the name.
	detailCol := max(width-(2+2+labelW+1+2), 0)
	var rows []layout.Node
	for i := c.top; i < end; i++ {
		rows = append(rows, s.completionRow(i, detailCol))
	}
	kids := []layout.Node{layout.Col{Children: rows}}
	if doc := s.completionDoc(); doc != "" { // under a hairline, inset as the rows' text is
		gap := &layout.Spacer{NodeBase: layout.NodeBase{H: layout.Points(4)}}
		kids = append(kids, hrule(g), gap,
			layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1}, Text: doc, Style: layout.TextStyle{Role: layout.TextMeta}, Wrap: true}, gap)
	}
	panel := kit.Popover{ID: idCompletion, Anchor: idCompletionCaret, Width: layout.Fixed(width), Children: kids}.Layout()
	return []layout.Node{mark, panel}
}

// completionRow is hit i's row, as the launcher's symbol rows are: the
// kind's mark, neutral (colour is kept for meaning), the name in the code
// font with the letters typed emphasized, and its detail after it.
func (s *State) completionRow(i, detailCol int) layout.Node {
	c := &s.completion
	h := c.hits[i]
	it := c.items[h.Index]
	pos := h.Pos
	if it.filter != "" && it.filter != it.label {
		pos = nil // matched against other text than shown
	}
	code := s.settings.codeFamily()
	selected := i == c.cursor
	mark := layout.TextStyle{Color: layout.ColorSecondary, Font: code}
	if selected {
		mark.Color = layout.ColorDefault
	}
	runs := []layout.Run{{Text: completionGlyph(it.kind) + " ", Style: mark}}
	for _, r := range highlightRuns(it.label, 0, pos, layout.TextStyle{}, matchStyle()) {
		r.Style.Font = code
		runs = append(runs, r)
	}
	row := kit.ListRow{ID: completionRowPrefix + strconv.Itoa(i), Runs: runs, Selected: selected, Active: true}
	if it.detail != "" && detailCol > 0 {
		row.Trailing = []layout.Node{layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(detailCol)}, Text: it.detail, Style: layout.TextStyle{Role: layout.TextMeta, Font: code}, Truncate: true}}
	}
	return row.Layout()
}

// completionDoc is the selected item's documentation, shortened.
func (s *State) completionDoc() string {
	c := &s.completion
	if c.cursor >= len(c.hits) {
		return ""
	}
	doc := strings.TrimSpace(c.items[c.hits[c.cursor].Index].doc)
	if para, _, ok := strings.Cut(doc, "\n\n"); ok {
		doc = para
	}
	if len(doc) > completionDocMax {
		cut := strings.LastIndexByte(doc[:completionDocMax], ' ')
		doc = doc[:max(cut, completionDocMax/2)] + "…"
	}
	return doc
}

// completionGlyph is a kind's mark in the list: the Outline's marks for
// definitions (symbolKindGlyph), else a mark of its own.
func completionGlyph(k completionKind) string {
	switch k {
	case kindFunction:
		return symbolKindGlyph(symbols.KindFunction)
	case kindMethod:
		return symbolKindGlyph(symbols.KindMethod)
	case kindVariable:
		return symbolKindGlyph(symbols.KindVariable)
	case kindField:
		return symbolKindGlyph(symbols.KindField)
	case kindConstant:
		return symbolKindGlyph(symbols.KindConstant)
	case kindType:
		return symbolKindGlyph(symbols.KindType)
	case kindModule:
		return "◫"
	case kindKeyword:
		return "k"
	case kindSnippet:
		return "›"
	case kindFile:
		return "▤"
	case kindHeading:
		return "#"
	}
	return "·"
}
