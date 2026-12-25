package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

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
	completionDetailMax = 22  // the most of a detail the list makes room for; the side panel shows it whole
)

// completion is the popup's state, its one write site this file: the
// request it is for and the answer, filtered.
type completion struct {
	open    bool
	path    string
	pane    int
	seq     uint64     // the request in flight or answered; an older answer is dropped
	start   buffer.Pos // what is completed starts here: the word, or before it where an item replaces more
	back    int        // how far before the word that is
	joins   string     // the characters no word has that what is typed may go on with (placeItems)
	asked   buffer.Pos // the cursor when it was asked
	prefix  string     // the word before the cursor when asked, which incomplete answers depend on
	pending bool

	items      []completionItem
	incomplete bool
	answered   bool   // an answer landed for this word
	ranked     string // the word hits are ranked by
	ranking    string // the word a ranking off the loop is for ("\x00": none)
	hits       []fuzzy.Hit
	listScroll // the selected hit, the first shown
	panel      completionPanel

	// dismissed is the word Esc closed the popup on: typing it on does
	// not open it again; deleting it and typing another there does.
	dismissed struct {
		path  string
		start buffer.Pos
		joins string
		empty bool // nothing of it was typed
	}
}

// moreOfWord reports text as more of a word being completed whose items have
// joins too.
func moreOfWord(text, joins string) bool {
	return !strings.ContainsFunc(text, func(r rune) bool { return !buffer.WordRune(r) && !strings.ContainsRune(joins, r) })
}

// completionSources are the sources asked for f's suggestions, in order;
// their answers are joined.
// When f's language has a running server that completes, it answers;
// else Markdown's own (markdownSource, at pos, alone) or the words
// fallback stands in for a missing one. The language's live and postfix
// templates (completion_templates.go) join either.
func (s *State) completionSources(f *openFile, pos buffer.Pos) []completionSource {
	main, ok := s.serverCompletion(f)
	switch {
	case !ok && isMarkdown(f.path):
		return []completionSource{s.markdownSource(f, pos)}
	case !ok:
		main = s.wordsSource(f, pos)
	}
	out := []completionSource{main}
	for _, src := range []completionSource{s.templateSource(f, pos), s.postfixSource(f, pos)} {
		if src != nil {
			out = append(out, src)
		}
	}
	return out
}

// completionTimeout bounds a request: a server that never answers (or
// never gets the version asked about) closes no popup but stops waiting.
const completionTimeout = 5 * time.Second

// completionTriggers are the characters that ask f's sources as they are
// typed (with Show suggestions as you type), besides word characters: the
// language server's, else Markdown's own.
func (s *State) completionTriggers(f *openFile) string {
	if triggers := s.serverTriggers(f); len(triggers) > 0 || !isMarkdown(f.path) {
		return string(triggers)
	}
	return markdownTriggers
}

// wordStart is where the word ending at col of line starts (col: none).
func wordStart(line string, col int) int {
	for col > 0 {
		r, n := utf8.DecodeLastRuneInString(line[:col])
		if !buffer.WordRune(r) {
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
		if !buffer.WordRune(r) {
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
	word := completionStart(f.path, f.doc.Text(), cur, f.decoration())
	start := buffer.Pos{Line: cur.Line, Col: word}
	c := &s.completion
	if _, ok := s.completionWord(); ok {
		start = c.start // more of it is typed: what shows stays until the answer
	} else {
		c.reset() // a new word: nothing of the last
	}
	c.open, c.path, c.pane, c.start, c.asked = true, f.path, s.pane, start, cur
	c.prefix, c.back, c.pending = line[start.Col:cur.Col], word-start.Col, true
	c.seq++
	seq := c.seq
	sources := s.completionSources(f.openFile, cur) // first: a server's source hands it the latest text and version
	req := completionRequest{text: f.doc.Text(), version: f.lspVersion, pos: cur, manual: manual, trigger: trigger}
	accepted := slices.Clone(s.accepted[f.langAt(cur)])
	flatte.Latest(fx, "completion", func(ctx context.Context) (completionAnswer, error) {
		ctx, cancel := context.WithTimeout(ctx, completionTimeout)
		defer cancel()
		l, err := askSources(ctx, sources, req)
		if err != nil {
			return completionAnswer{}, err
		}
		if word < cur.Col {
			markNear(l.items, req.text, req.pos)
		}
		slices.SortStableFunc(l.items, func(a, b completionItem) int { return cmp.Compare(orLabel(a.sort, a), orLabel(b.sort, b)) })
		a := completionAnswer{list: l}
		a.start, a.joins = placeItems(l.items, req.pos.Line, word)
		a.word = line[a.start:cur.Col]
		a.hits = rankCompletion(l.items, a.word, accepted)
		return a, nil
	}, func(s *State, a completionAnswer, err error) {
		s.completionAnswered(seq, a, err, fx)
	})
}

// completionAnswer is a request's answer in the source's order, ranked
// by what was typed when it was asked: word, from the column start.
type completionAnswer struct {
	list  completionList
	start int
	joins string
	word  string
	hits  []fuzzy.Hit
}

// placeItems finds where on line what items complete starts: at the word (its
// column), or before it where a server's item replaces more ("bg-emer" and
// not "emer"). Each is matched by the text from its own start. joins are the
// characters no word has with which such an item goes on: typed, they leave
// the word the same one.
func placeItems(items []completionItem, line, word int) (start int, joins string) {
	from := func(it *completionItem) int {
		if it.server && it.edit.from.Line == line {
			return min(it.edit.from.Col, word)
		}
		return word
	}
	start = word
	for i := range items {
		start = min(start, from(&items[i]))
	}
	for i := range items {
		it := &items[i]
		it.skip = from(it) - start
		if !it.server || len(joins) == len(joinRunes) {
			continue
		}
		for _, r := range joinRunes {
			if !strings.ContainsRune(joins, r) && strings.ContainsRune(orLabel(it.filter, *it), r) {
				joins += string(r)
			}
		}
	}
	return start, joins
}

// joinRunes are what the names of classes, attributes and paths have between
// their words. A dot is not among them: what follows one is asked for.
const joinRunes = "-:/@"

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
func (s *State) completionAnswered(seq uint64, a completionAnswer, err error, fx flatte.Effects[State]) {
	c := &s.completion
	if !c.open || c.seq != seq {
		return
	}
	if err != nil {
		c.open, c.pending = false, false
		return
	}
	c.items, c.incomplete, c.pending, c.answered = a.list.items, a.list.incomplete, false, true
	c.back += c.start.Col - a.start
	c.start.Col, c.joins, c.prefix = a.start, a.joins, a.word
	c.ranking = noRanking
	c.panel.stop()
	c.panel = completionPanel{item: -1} // for the last answer's items
	s.rankedCompletion(a.word, a.hits, fx)
	if word, ok := s.completionWord(); ok && word != c.prefix && c.incomplete { // typed on meanwhile
		s.askCompletion(false, 0, fx)
	}
	s.filterCompletion(fx)
}

// noRanking is completion.ranking with no ranking out.
const noRanking = "\x00"

// rankedCompletion shows hits, the items ranked by word: the first
// selected, its details asked for.
func (s *State) rankedCompletion(word string, hits []fuzzy.Hit, fx flatte.Effects[State]) {
	c := &s.completion
	c.hits, c.ranked = hits, word
	c.cursor, c.top = 0, 0
	s.completionSelected(fx)
}

func orLabel(v string, it completionItem) string {
	if v != "" {
		return v
	}
	return it.label
}

// closeCompletion closes the popup; its answer in flight is dropped.
func (s *State) closeCompletion() { s.completion.reset() }

// reset closes the popup, keeping only its request count and the word
// Esc dismissed; the side panel's pause stops.
func (c *completion) reset() {
	c.panel.stop()
	*c = completion{seq: c.seq, dismissed: c.dismissed, ranking: noRanking, panel: completionPanel{item: -1}}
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
	if cur.Col > len(line) {
		return "", false
	}
	if completionStart(f.path, f.doc.Text(), cur, f.decoration()) != c.start.Col+c.back &&
		(c.joins == "" || !moreOfWord(line[min(c.asked.Col, cur.Col):cur.Col], c.joins)) {
		return "", false
	}
	return line[c.start.Col:cur.Col], true
}

// completionHas reports that the suggestions shown have some that go on with
// what is typed now: a character that asks for others elsewhere asks for
// none.
func (s *State) completionHas() bool {
	c := &s.completion
	word, ok := s.completionWord()
	return ok && c.answered && !c.pending && !c.incomplete && strings.HasPrefix(word, c.ranked) &&
		slices.ContainsFunc(c.hits, func(h fuzzy.Hit) bool {
			it := &c.items[h.Index]
			typed, target := word[min(it.skip, len(word)):], orLabel(it.filter, *it)
			return typed != "" && len(target) > len(typed) && strings.HasPrefix(target, typed)
		})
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
	s.filterCompletion(fx)
}

// filterCompletion ranks the answer by the word before the cursor, off
// the loop (the rows shown stay until it lands). When nothing matches it
// asks again for a word that grew since it was asked for, and closes the
// popup when that was for this word (or the cursor left it).
func (s *State) filterCompletion(fx flatte.Effects[State]) {
	c := &s.completion
	word, ok := s.completionWord()
	if !ok {
		s.closeCompletion()
		return
	}
	if c.answered && word != c.ranked && word != c.ranking {
		c.ranking = word
		seq, items, accepted := c.seq, c.items, slices.Clone(s.accepted[s.completionLang()])
		flatte.Latest(fx, "completion.rank", func(context.Context) ([]fuzzy.Hit, error) {
			return rankCompletion(items, word, accepted), nil
		}, func(s *State, hits []fuzzy.Hit, _ error) {
			c := &s.completion
			if !c.open || c.seq != seq || c.ranking != word {
				return
			}
			c.ranking = noRanking
			s.rankedCompletion(word, hits, fx)
			s.filterCompletion(fx)
		})
	}
	if c.answered && !c.pending && c.ranked == word && len(c.hits) == 0 {
		if len(word) > len(c.prefix) {
			// The answer is for less than is typed now (nothing yet, after a
			// quote): what the whole word gets may be another.
			s.askCompletion(false, 0, fx)
			return
		}
		s.closeCompletion()
	}
}

// rankCompletionNow ranks by the word typed at once, when the ranking for
// it has not landed: what is accepted is what the word chooses.
func (s *State) rankCompletionNow(fx flatte.Effects[State]) {
	c := &s.completion
	if word, ok := s.completionWord(); ok && c.answered && word != c.ranked {
		c.ranking = noRanking
		s.rankedCompletion(word, rankCompletion(c.items, word, s.accepted[s.completionLang()]), fx)
	}
}

// completionLang is the language at the caret of the file the popup is for.
func (s *State) completionLang() string {
	if f := s.files[s.completion.path]; f != nil {
		return f.langAt(s.completion.start)
	}
	return ""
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
		c.dismissed.path, c.dismissed.start, c.dismissed.joins = c.path, c.start, c.joins
		word, _ := s.completionWord()
		c.dismissed.empty = word == ""
		s.closeCompletion()
		return true
	case len(c.hits) == 0: // nothing shown yet: the keys are the editor's
		return false
	case k.Key == flatte.KeyUp && k.Mod == 0, ctrl('p'):
		s.moveCompletion(-1, fx)
	case k.Key == flatte.KeyDown && k.Mod == 0, ctrl('n'):
		s.moveCompletion(1, fx)
	case k.Key == flatte.KeyPageUp && k.Mod == 0:
		s.moveCompletion(-completionRows, fx)
	case k.Key == flatte.KeyPageDown && k.Mod == 0:
		s.moveCompletion(completionRows, fx)
	case k.Key == flatte.KeyTab && k.Mod == 0,
		k.Key == flatte.KeyEnter && k.Mod == 0 && s.settings.cfg.Editor.SuggestAccept != config.SuggestAcceptTab && !s.completionTyped():
		s.rankCompletionNow(fx)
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
// already, or a keyword typed whole with none picked: Enter then starts a new line rather than accept nothing new.
func (s *State) completionTyped() bool {
	c := &s.completion
	f := s.currentFile()
	if c.cursor >= len(c.hits) || !f.ready() {
		return false
	}
	it := c.items[c.hits[c.cursor].Index]
	cur := f.doc.Cursor()
	line := f.doc.Line(cur.Line)
	if start := wordStart(line, cur.Col); c.cursor == 0 && c.back == 0 && (start == 0 || line[start-1] != '.') && bareKeyword(f.langAt(cur), line[start:cur.Col]) {
		return true // "for" and Enter: a new line, not the first suggestion
	}
	typed, ok := s.completionWord()
	return ok && len(it.extra) == 0 && it.edit.text == typed[min(it.skip, len(typed)):]
}

// proseFile reports a file written as prose (Markdown, plain text, or one
// of no known language), where suggestions open only when asked.
func proseFile(path, lang string) bool {
	return isMarkdown(path) || lang == "" || lang == syntax.PlainText
}

// moveCompletion moves the selection by n, within the hits, scrolling
// the rows to keep it shown.
func (s *State) moveCompletion(n int, fx flatte.Effects[State]) {
	c := &s.completion
	c.move(n, len(c.hits))
	c.reveal(c.cursor, completionRows)
	s.completionSelected(fx)
}

// typedForCompletion opens the popup as k types a word's letter or a
// trigger character, when suggestions show as you type.
func (s *State) typedForCompletion(k flatte.KeyEvent, fx flatte.Effects[State]) {
	if k.Key != flatte.KeyCharacter || primary(k) || s.settings.cfg.Editor.Suggest == config.SuggestAsked {
		return
	}
	if s.snippet != nil && s.snippet.naming {
		return // a new name: Enter keeps it, and takes no suggestion
	}
	f := s.currentFile()
	if !f.ready() {
		return
	}
	c := &s.completion
	cur := f.doc.Cursor()
	line := f.doc.Line(cur.Line)
	d := &c.dismissed
	if d.path == f.path && !d.empty && cur == (buffer.Pos{Line: d.start.Line, Col: d.start.Col + utf8.RuneLen(k.Rune)}) {
		d.path = "" // the first letter of another word
	}
	dismissed := d.path == f.path && d.start.Line == cur.Line && d.start.Col < cur.Col && moreOfWord(line[d.start.Col:cur.Col], d.joins) // Esc closed it on this word
	if strings.ContainsRune(s.completionTriggers(f.openFile), k.Rune) {
		if !dismissed && !s.completionHas() {
			s.askCompletion(false, k.Rune, fx)
		}
		return
	}
	if proseFile(f.path, f.lang) {
		return // prose: every word would open it, and Enter take a word; ⌃Space still asks
	}
	start := wordStart(line, cur.Col)
	if dismissed || c.open || !buffer.WordRune(k.Rune) || start == cur.Col {
		return
	}
	if first, _ := utf8.DecodeRuneInString(line[start:]); unicode.IsDigit(first) {
		return // a number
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
	if e.to.Line == c.asked.Line && cur.Line == c.asked.Line {
		// Typed since the request: the edit's end moves with the cursor (a
		// postfix template's starts lines before, at its expression).
		floor := 0
		if e.from.Line == e.to.Line {
			floor = e.from.Col
		}
		e.to.Col = max(e.to.Col+cur.Col-c.asked.Col, floor)
	}
	line := d.Line(cur.Line)
	single := e.from.Line == cur.Line && e.to.Line == cur.Line && e.from.Col <= cur.Col && cur.Col <= e.to.Col && e.to.Col <= len(line)
	sels, primaryIdx := d.Sels()
	before, after := d.Line(e.from.Line), d.Line(e.to.Line)
	text, stops, inside := completedCall(it, f.langAt(cur), before[:min(e.from.Col, len(before))], after[min(e.to.Col, len(after)):], c.completionSignature(c.hits[i].Index))
	e.text = text
	own := make([]editor.Replacement, len(sels))
	for j, sel := range sels {
		own[j] = editor.Replacement{From: sel.Cursor, To: sel.Cursor}
		switch {
		case j == primaryIdx:
			own[j] = editor.Replacement{From: e.from, To: e.to, Text: e.text}
		case single && sel.Empty():
			own[j] = sameWordEdit(d.Text(), sel.Cursor, line, cur, e)
		}
		if len(sels) > 1 && own[j].Text != "" {
			own[j] = atEachCaret(own[j], text, stops, inside)
		}
	}
	var extra []editor.Replacement
	for _, x := range it.extra {
		extra = append(extra, editor.Replacement{From: x.from, To: x.to, Text: x.text})
	}
	s.rememberAccepted(f.langAt(cur), it.label)
	s.closeCompletion()
	asked := d.Text()
	s.linkingTags(f.openFile, d, fx, func() { s.afterEdit(d.ReplaceEach(own, extra), fx) })
	if it.server && len(extra) == 0 {
		s.importAccepted(f, it, asked, fx)
	}
	if len(sels) == 1 { // a snippet's stops: at the one cursor
		end := d.Cursor()
		start := buffer.Pos{Line: end.Line - strings.Count(e.text, "\n"), Col: e.from.Col}
		if !strings.Contains(e.text, "\n") {
			start.Col = end.Col - len(e.text)
		}
		s.startSnippet(f, start, e.text, stops)
	}
	s.ensureVisible()
	switch {
	case inside:
		s.showParameters(fx)
	case it.again:
		s.askCompletion(false, 0, fx)
	}
}

// importAccepted makes the further edits of an accepted item that its server
// tells only when asked about it (TypeScript's: the import the name needs),
// once it has: a step of its own to undo. They are for text, as the item was
// asked for; lines above an edit that changed since leave them out.
func (s *State) importAccepted(f *paneFileView, it completionItem, text buffer.Text, fx flatte.Effects[State]) {
	if it.resolve == nil {
		return
	}
	flatte.Latest(fx, "completion.import",
		func(ctx context.Context) ([]textEdit, error) {
			info, err := it.resolve(ctx)
			return info.extra, err
		},
		func(s *State, edits []textEdit, err error) {
			if err != nil && !errors.Is(err, context.Canceled) && s.files[f.path] == f.openFile {
				s.notice = "Not imported: " + err.Error() // the name is in the text; its import is not
			}
			if err != nil || len(edits) == 0 || s.files[f.path] != f.openFile {
				return
			}
			slices.SortStableFunc(edits, func(a, b textEdit) int {
				return cmp.Or(cmp.Compare(a.from.Line, b.from.Line), cmp.Compare(a.from.Col, b.from.Col))
			})
			d, last := f.doc, 0
			at, texts := make([]editor.Match, len(edits)), make([]string, len(edits))
			for i, e := range edits {
				last = max(last, e.to.Line)
				at[i], texts[i] = editor.Match{From: e.from, To: e.to}, e.text
			}
			now := d.Text()
			if last >= now.Lines() || last >= text.Lines() {
				return
			}
			for i := range last + 1 {
				if now.Line(i) != text.Line(i) {
					s.notice = "Not imported: the lines above changed meanwhile"
					return
				}
			}
			s.afterFileEdit(f.openFile, d.ReplaceRanges(at, texts, true), fx) // another file may show by now
		})
}

// sameWordEdit is edit e (made at cur of line) at another cursor p: the
// same replacement when p has the same text before it, with no more of a
// word before that, and the same after it that e replaces; else none.
func sameWordEdit(t buffer.Text, p buffer.Pos, line string, cur buffer.Pos, e textEdit) editor.Replacement {
	none := editor.Replacement{From: p, To: p}
	before, after := line[e.from.Col:cur.Col], line[cur.Col:e.to.Col]
	l := t.Line(p.Line)
	from, to := p.Col-len(before), p.Col+len(after)
	if from < 0 || to > len(l) || l[from:p.Col] != before || l[p.Col:to] != after || wordStart(l, from) != from {
		return none
	}
	return editor.Replacement{From: buffer.Pos{Line: p.Line, Col: from}, To: buffer.Pos{Line: p.Line, Col: to}, Text: e.text}
}

// completionMouse closes the popup on a press anywhere else, accepts a
// row pressed and scrolls the rows by the wheel over them. It reports
// whether the popup took the event.
func (s *State) completionMouse(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	c := &s.completion
	if !c.open || m.Action != flatte.MousePress {
		return false
	}
	if s.completionDocMouse(m) {
		return true
	}
	if over := m.Target == idCompletion || strings.HasPrefix(m.Target, completionRowPrefix); over && c.wheel(m, len(c.hits), completionRows) {
		return true
	}
	if n, ok := listRowOf(m.Target, completionRowPrefix); ok { // the row, or its detail column
		s.acceptCompletion(n, fx)
		return true
	}
	if strings.HasPrefix(m.Target, completionRowPrefix) {
		return true
	}
	if m.Target == idCompletion {
		return true
	}
	s.closeCompletion()
	return false
}

// wordsSource is the fallback source: the words of the open files (f's
// first, nearest the caret first; identifiers of two or more characters,
// not the word at the cursor) and the project's definitions when they are
// indexed, matched against the word before the cursor and capped. A word
// of f's is local to it, more so inside the definition the caret is in
// (by f's outline, when it is read). It reads snapshots taken here, on
// the loop.
func (s *State) wordsSource(f *openFile, pos buffer.Pos) completionSource {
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
	var defs map[string]indexedSymbolFile
	if s.projectSymbols.ready && s.projectSymbols.root == s.root {
		defs = s.projectSymbols.files // replaced, never changed in place
	}
	var outline []symbols.Symbol
	if f.structure.loaded {
		outline = f.structure.symbols
	}
	if n, ok := f.nestedAt(pos); ok && !n.Expr { // a style's words are nearer in a style
		outline = append(slices.Clip(outline), symbols.Symbol{Line: n.Start.Line, EndLine: n.End.Line})
	}
	return func(ctx context.Context, req completionRequest) (completionList, error) {
		return completeWords(ctx, req, others, defs, outline)
	}
}

// enclosingLines is the lines of the innermost definition of outline
// holding line (ok false: none does).
func enclosingLines(outline []symbols.Symbol, line int) (from, to int, ok bool) {
	for _, sym := range outline {
		if sym.Line <= line && line <= sym.EndLine && (!ok || sym.EndLine-sym.Line < to-from) {
			from, to, ok = sym.Line, sym.EndLine, true
		}
	}
	return from, to, ok
}

// completeWords is the words source's answer for req: the words nearest
// the caret first (in the definition it is in, then in its file by
// distance, then the other files', then the definitions'), the best of
// them by rankCompletion when there are too many.
func completeWords(ctx context.Context, req completionRequest, others []buffer.Text, defs map[string]indexedSymbolFile, outline []symbols.Symbol) (completionList, error) {
	line := req.text.Line(req.pos.Line)
	start := wordStart(line, req.pos.Col)
	prefix := line[start:req.pos.Col]
	scopeFrom, scopeTo, scoped := enclosingLines(outline, req.pos.Line)
	type word struct {
		name        string
		local, dist int
		kind        completionKind
	}
	var words []word
	index := map[string]int{} // name: its index in words
	note := func(w string, local, dist int) {
		i, ok := index[w]
		switch {
		case w == prefix: // the word typed is no suggestion
		case !ok:
			index[w] = len(words)
			words = append(words, word{name: w, local: local, dist: dist})
		case local > words[i].local || local == words[i].local && dist < words[i].dist:
			words[i].local, words[i].dist = local, dist
		}
	}
	at := buffer.Pos{Line: req.pos.Line, Col: start}
	scan := func(t buffer.Text, own bool) error {
		for i := range t.Lines() {
			if i%4096 == 0 && ctx.Err() != nil {
				return ctx.Err()
			}
			local, dist := localElsewhere, 0
			if own {
				local, dist = localFile, max(i-req.pos.Line, req.pos.Line-i)
				if scoped && scopeFrom <= i && i <= scopeTo {
					local = localScope
				}
			}
			l := t.Line(i)
			for col := 0; col < len(l); {
				r, n := utf8.DecodeRuneInString(l[col:])
				if !buffer.WordRune(r) {
					col += n
					continue
				}
				e := wordEnd(l, col)
				if w := l[col:e]; utf8.RuneCountInString(w) >= 2 && !unicode.IsDigit(r) && (!own || at != buffer.Pos{Line: i, Col: col}) {
					note(w, local, dist)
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
	for _, file := range defs {
		for _, sym := range file.symbols {
			if utf8.RuneCountInString(sym.Name) < 2 {
				continue
			}
			note(sym.Name, localElsewhere, 0)
			if i, ok := index[sym.Name]; ok && words[i].kind == kindText {
				words[i].kind = kindOfSymbol(sym.Kind)
			}
		}
	}
	// Nearest first; the file's words before the others' (stable: first
	// seen first).
	slices.SortStableFunc(words, func(a, b word) int {
		if a.local != b.local {
			return b.local - a.local
		}
		return a.dist - b.dist
	})
	edit := textEdit{from: at, to: req.pos}
	items := make([]completionItem, len(words))
	for i, w := range words {
		items[i] = completionItem{label: w.name, kind: w.kind, local: w.local, sort: rankKey(i), edit: edit}
		items[i].edit.text = w.name
	}
	hits := rankCompletion(items, prefix, nil)
	out := completionList{incomplete: len(hits) > completionCap}
	keep := make([]bool, len(items))
	for _, h := range hits[:min(len(hits), completionCap)] {
		keep[h.Index] = true
	}
	for i, it := range items {
		if keep[i] {
			out.items = append(out.items, it)
		}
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
	if !v.file.ready() {
		return 0, 0, 0, false
	}
	return v.positionPoint(v.file.doc.Cursor(), g)
}

// completionView is the open popup: a mark over the caret's cell (its
// anchor) and the list under it, above it near the bottom; nil when there
// is nothing to show.
func (s *State) completionView(frameW int, p *theme.Palette, g bool) []layout.Node {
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
		word = v.displayCol(cur) -
			v.displayCol(buffer.Pos{Line: cur.Line, Col: c.start.Col})
	}
	// The list's labels line up with the word: its border, the list's
	// inset, a row's padding and the kind's mark go before it.
	lead := 4.0
	if g {
		lead = 2.5
	}
	x = max(x-float64(word)*h-lead, 0)
	mark := v.pointAnchor(idCompletionCaret, x, y)
	end := min(c.top+completionRows, len(c.hits))
	labelW, detailW := 0, 0
	for _, h := range c.hits[c.top:end] {
		it := c.items[h.Index]
		labelW = max(labelW, utf8.RuneCountInString(it.label))
		detailW = max(detailW, utf8.RuneCountInString(it.detail))
	}
	width := 2 + 2 + labelW + 4 // a row's padding, the kind, the label
	if detailW > 0 {
		width += 2 + min(detailW, completionDetailMax)
	}
	width = min(max(width, 24), 64, max(frameW-2, 10))
	rows := make([]kit.ListRow, 0, end-c.top)
	for i := c.top; i < end; i++ {
		rows = append(rows, s.completionRow(i, p))
	}
	panel := kit.Popover{ID: idCompletion, Anchor: idCompletionCaret, Width: layout.Fixed(width), Rows: rows, Tight: true}.Layout() // an editor's list: more at once
	out := []layout.Node{mark, panel}
	if doc := s.completionPanelView(float64(v.body.X)+x, width, frameW, g); doc != nil {
		out = append(out, doc)
	}
	return out
}

// completionRow is hit i's row, as the launcher's symbol rows are: the
// kind's mark, neutral (colour is kept for meaning), the name in code
// with the letters typed emphasized, and its detail in a column after it.
// A color's mark is its swatch, as before one in the code.
func (s *State) completionRow(i int, p *theme.Palette) kit.ListRow {
	c := &s.completion
	h := c.hits[i]
	it := c.items[h.Index]
	pos := h.Pos
	if it.filter != "" && it.filter != it.label {
		pos = nil // matched against other text than shown
	}
	selected := i == c.cursor
	mark := layout.TextStyle{Color: layout.ColorSecondary}
	if selected {
		mark = layout.TextStyle{} // the selected title's
	}
	glyph := completionGlyph(it.kind)
	switch {
	case it.kind == kindColor && !s.swatches():
		glyph = completionGlyph(kindText)
	case it.kind == kindColor:
		if shown, seen := swatchColor(it.swatch, p.Raised); seen {
			mark = layout.TextStyle{Fg: shown}
		} else {
			glyph = swatchRing
		}
	}
	runs := []layout.Run{{Text: glyph + " ", Style: mark}}
	runs = append(runs, highlightRuns(it.label, 0, pos, layout.TextStyle{}, matchStyle())...)
	return kit.ListRow{ID: completionRowPrefix + strconv.Itoa(i), Runs: runs, Detail: it.detail, Code: true, Selected: selected, Active: true}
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
	case kindColor:
		return swatchMark
	}
	return "·"
}
