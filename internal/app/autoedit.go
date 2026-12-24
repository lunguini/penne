package app

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/syntax"
)

// Typing beyond inserting text, by the file's language: brackets and quotes
// that close as they are typed and are typed over and backspaced as pairs
// (syntax.PairsFor), Enter and a closing bracket indenting by the code
// around them (syntax.IndentFor), and a paste keeping its relative
// indentation. Settings: Editor ▸ Auto-close and Smart indent.

const (
	// literalBefore and literalAfter are the lines around the caret that
	// the check for a string or comment parses, and literalBytes the most
	// text it parses (more: the caret counts as in code).
	literalBefore = 80
	literalAfter  = 20
	literalBytes  = 256 << 10
	// closeBefore are the characters, besides blanks and the line's end,
	// that an opening bracket still closes in front of.
	closeBefore = ";:.,=}])>"
)

func (s *State) autoClose() bool   { return !s.settings.cfg.Editor.NoAutoClose }
func (s *State) smartIndent() bool { return !s.settings.cfg.Editor.NoSmartIndent }

// literalAt is "string" or "comment" where the caret at pos is in one of
// them by f's syntax tree, else "". It reads the lines around pos only, and
// parses them only where the line itself cannot say (syntax.LiteralOnLine:
// a parse of lines cut through a function costs 8-15 ms, Enter's whole
// budget).
func (s *State) literalAt(f *openFile, text buffer.Text, pos buffer.Pos) string {
	if f.lang == "" || f.lang == syntax.PlainText || !s.syntaxOn(f) {
		return ""
	}
	first := max(pos.Line-literalBefore, 0)
	lines := text.LinesRange(nil, first, pos.Line+literalAfter+1)
	size := 0
	for _, l := range lines {
		size += len(l) + 1
	}
	if size > literalBytes {
		return ""
	}
	at, lang := pos.Line-first, f.lang
	if n, ok := f.nestedAt(pos); ok {
		lines, lang = nestedLines(lines, first, n), f.langAt(pos)
	}
	if at < len(lines) {
		if kind, ok := syntax.LiteralOnLine(lang, lines[:at], lines[at], pos.Col); ok {
			return kind
		}
	}
	return symbols.LiteralAt(lang, strings.Join(lines, "\n"), buffer.Pos{Line: at, Col: pos.Col})
}

// typed is what typing a character does at a caret.
type typed int

const (
	typedPlain typed = iota // the character alone
	typedOver               // moves over the closer already there
	typedPair               // the opener and its closer, the caret between
)

// typingAt decides what typing r does at a caret with before and after,
// the line's text either side of it; in is what the caret is in (called
// only when a pair's NotIn asks). A closer is typed over when its opener
// is still open on the line (a quote, when the line holds an odd number of
// them); an opener closes ahead of a blank, a closing character or the
// line's end, and a quote not after a word character or itself.
func typingAt(pairs syntax.Pairs, r rune, before, after string, in func() string) (typed, syntax.Pair) {
	ch := string(r)
	for _, p := range pairs.Auto {
		if p.Close != ch || !strings.HasPrefix(after, ch) {
			continue
		}
		if p.IsQuote() && strings.Count(before, ch)%2 == 1 || !p.IsQuote() && strings.Count(before, p.Open) > strings.Count(before, p.Close) {
			return typedOver, p
		}
	}
	for _, p := range pairs.Auto {
		if p.Open != ch {
			continue
		}
		if next, _ := utf8.DecodeRuneInString(after); after != "" && !unicode.IsSpace(next) && !strings.ContainsRune(closeBefore, next) {
			return typedPlain, p
		}
		if p.IsQuote() {
			if prev, _ := utf8.DecodeLastRuneInString(before); buffer.WordRune(prev) || prev == r || prev == '\\' {
				return typedPlain, p
			}
		}
		if len(p.NotIn) > 0 && slices.Contains(p.NotIn, in()) {
			return typedPlain, p
		}
		return typedPair, p
	}
	return typedPlain, syntax.Pair{}
}

// typeRune types r at every selection of d: closing brackets and quotes as
// the language does, going over a closer, and a closing bracket on a line
// of its own back to its opener's indentation.
func (s *State) typeRune(f *openFile, d *editor.View, r rune) editor.Edit {
	text := string(r)
	doc := d.Text()
	sels, _ := d.Sels()
	reps := make([]editor.Replacement, len(sels))
	special, over := false, len(sels) > 0
	for i, sel := range sels {
		from, to := sel.Range()
		reps[i] = editor.Replacement{From: from, To: to, Text: text}
		if !sel.Empty() {
			over = false
			continue
		}
		line := doc.Line(from.Line)
		before, after := line[:from.Col], line[from.Col:]
		if s.autoClose() {
			kind, p := typingAt(s.pairsFor(f.langAt(from)), r, before, after, func() string { return s.literalAt(f, doc, from) })
			switch kind {
			case typedOver:
				continue
			case typedPair:
				reps[i].Text, reps[i].Back = p.Open+p.Close, len(p.Close)
				special, over = true, false
				continue
			}
		}
		over = false
		if rep, ok := s.dedentedCloser(f, doc, from, r); ok {
			reps[i], special = rep, true
		}
	}
	switch {
	case over:
		d.Right(false)
		return editor.Edit{}
	case !special:
		return d.Insert(text)
	}
	return d.TypeEach(reps)
}

// dedentedCloser is typing the closing bracket r at from, when it is the
// first thing on its line: the line's indentation becomes that of the line
// its opener is on.
func (s *State) dedentedCloser(f *openFile, doc buffer.Text, from buffer.Pos, r rune) (editor.Replacement, bool) {
	lang := f.langAt(from)
	if !s.smartIndent() || !syntax.IndentFor(lang).Dedent(r) || doc.Len() > literalBytes {
		return editor.Replacement{}, false
	}
	line := doc.Line(from.Line)
	if from.Col == 0 || strings.TrimLeft(line[:from.Col], " \t") != "" {
		return editor.Replacement{}, false
	}
	if n, ok := f.nestedAt(from); ok { // its own language's text around the closer
		lines := nestedLines(doc.LinesRange(nil, 0, doc.Lines()), 0, n)
		lines[from.Line] = lines[from.Line][:from.Col] + string(r) + lines[from.Line][from.Col:]
		return s.closerBack(doc, lang, strings.Join(lines, "\n"), from, r)
	}
	source := doc.Slice(buffer.Pos{}, from) + string(r) + doc.Slice(from, buffer.Pos{Line: doc.Lines() - 1, Col: len(doc.Line(doc.Lines() - 1))})
	return s.closerBack(doc, lang, source, from, r)
}

// closerBack is dedentedCloser's edit: source is doc with r typed at from,
// as lang reads it.
func (s *State) closerBack(doc buffer.Text, lang, source string, from buffer.Pos, r rune) (editor.Replacement, bool) {
	opener, ok := symbols.OpenerOf(lang, source, from)
	if !ok || opener.Line >= from.Line {
		return editor.Replacement{}, false
	}
	line, at := doc.Line(from.Line), doc.Line(opener.Line)
	indent := editor.Indent(at, len(at))
	if line[:from.Col] == indent {
		return editor.Replacement{}, false
	}
	return editor.Replacement{From: buffer.Pos{Line: from.Line}, To: from, Text: indent + string(r)}, true
}

// backspace is Backspace in file f: a caret between an empty pair of the
// language's brackets or quotes deletes both.
func (s *State) backspace(f *openFile, d *editor.View) (editor.Edit, bool) {
	if !s.autoClose() {
		return d.Backspace()
	}
	doc := d.Text()
	return d.BackspaceSpans(func(p buffer.Pos) (from, to buffer.Pos, ok bool) {
		line := doc.Line(p.Line)
		for _, pair := range s.pairsFor(f.langAt(p)).Auto {
			if strings.HasSuffix(line[:p.Col], pair.Open) && strings.HasPrefix(line[p.Col:], pair.Close) {
				return buffer.Pos{Line: p.Line, Col: p.Col - len(pair.Open)}, buffer.Pos{Line: p.Line, Col: p.Col + len(pair.Close)}, true
			}
		}
		return buffer.Pos{}, buffer.Pos{}, false
	})
}

// opensBlock reports whether the code on the line before from ends in
// something that opens a block (a trailing comment does not count), and
// that last character.
func (s *State) opensBlock(f *openFile, doc buffer.Text, from buffer.Pos, rules syntax.Indent) (bool, rune) {
	before, lang := doc.Line(from.Line)[:from.Col], f.langAt(from)
	if c, ok := syntax.LineComment(lang); ok {
		for i := 0; ; {
			j := strings.Index(before[i:], c)
			if j < 0 {
				break
			}
			at := i + j
			if s.literalAt(f, doc, buffer.Pos{Line: from.Line, Col: at + len(c)}) == symbols.LiteralComment {
				before = before[:at]
				break
			}
			i = at + len(c)
		}
	}
	code := strings.TrimRight(before, " \t")
	last, _ := utf8.DecodeLastRuneInString(code)
	if opens, ok := s.packOpens(lang, code); ok && s.smartIndent() { // the pack's own rule
		return opens, last
	}
	opens := rules.Opening(last)
	if !opens && rules.Labels && last == ':' {
		head := strings.TrimSpace(code)
		opens = strings.HasPrefix(head, "case ") || strings.HasPrefix(head, "default")
	}
	if !opens || s.literalAt(f, doc, buffer.Pos{Line: from.Line, Col: len(code)}) != "" {
		return false, 0
	}
	return true, last
}

// breakAt is Enter at selection sel of doc: the line break, and the
// indentation of the line it breaks, one level deeper after a block's
// opener. Between an opener and its closer the closer goes to a line of
// its own and the caret to the empty line between.
func (s *State) breakAt(f *openFile, doc buffer.Text, sel editor.Sel, rules syntax.Indent, unit func(base string) string) editor.Replacement {
	from, to := sel.Range()
	base := editor.Indent(doc.Line(from.Line), from.Col)
	rep := editor.Replacement{From: from, To: to, Text: "\n" + base}
	if opens, last := s.opensBlock(f, doc, from, rules); opens {
		rep.Text += unit(base)
		if closer := syntax.Closing(last); closer != 0 && strings.HasPrefix(doc.Line(to.Line)[to.Col:], string(closer)) {
			rep.Text += "\n" + base
			rep.Back = 1 + len(base)
		}
	}
	return rep
}

// indentUnit is one level of indentation for the file d shows: base's own
// kind when it has any, else the file's (the first indented lines), else
// the settings'.
func (s *State) indentUnit(d *editor.View, base string) string {
	units := s.indentUnits()
	if base != "" {
		return units.of(base)
	}
	return fileIndentUnit(d.Text(), units)
}

// fileIndentUnit is the indentation step of the lines of doc: a tab when
// the first indented line has one, else the least step between consecutive
// indented lines (2 spaces in a file that nests by 2), else the settings'.
func fileIndentUnit(doc buffer.Text, units indentUnits) string {
	step, prev := 0, 0
	for i := 0; i < min(doc.Lines(), 400); i++ {
		line := doc.Line(i)
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := editor.Indent(line, len(line))
		if strings.HasPrefix(indent, "\t") {
			return "\t"
		}
		if n := len(indent); n > prev && (step == 0 || n-prev < step) && strings.Trim(indent, " ") == "" {
			step = n - prev
		}
		prev = len(indent)
	}
	if step > 0 {
		return strings.Repeat(" ", step)
	}
	return units.setting
}

// reindentPaste is pasted text moved to the indentation of the place it
// lands: target, the whitespace the caret's line has before it. The text's
// own common indentation goes and each following line takes target, so the
// block keeps its shape. A copy that began at a line's start (its first
// line indented) is counted from its first line, else from the lines after.
// first says the text's first line needs target itself (it lands at a
// line's start).
func reindentPaste(text, target string, first bool) string {
	lines := strings.Split(text, "\n")
	if len(lines) < 2 {
		return text
	}
	counted := lines[1:]
	if strings.HasPrefix(lines[0], " ") || strings.HasPrefix(lines[0], "\t") {
		counted = lines
	}
	common, seen := "", false
	for _, l := range counted {
		if strings.TrimSpace(l) == "" {
			continue
		}
		indent := l[:len(l)-len(strings.TrimLeft(l, " \t"))]
		if !seen {
			common, seen = indent, true
			continue
		}
		n := 0
		for n < len(common) && n < len(indent) && common[n] == indent[n] {
			n++
		}
		common = common[:n]
	}
	for i, l := range lines {
		switch {
		case i == 0 && !first && !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, "\t"):
		case strings.TrimSpace(l) == "":
			if i == len(lines)-1 && i > 0 {
				lines[i] = target // what follows the paste goes on at its depth
			} else if i > 0 {
				lines[i] = ""
			}
		case i == 0 && !first:
			lines[i] = strings.TrimPrefix(l, common)
		default:
			lines[i] = target + strings.TrimPrefix(l, common)
		}
	}
	return strings.Join(lines, "\n")
}

// pasteInto pastes text into doc view d of file f: a multi-line paste into
// code, at a line's start or on a blank line, takes the indentation of the
// code there (the line's own, or after a block's opener one level more).
func (s *State) pasteInto(f *openFile, d *editor.View, text string) editor.Edit {
	if edited, ok := s.pasteIndented(f, d, text); ok {
		return d.Insert(edited)
	}
	return d.Insert(text)
}

func (s *State) pasteIndented(f *openFile, d *editor.View, text string) (string, bool) {
	rules := syntax.IndentFor(f.langAt(d.Cursor()))
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	sels, _ := d.Sels()
	if !s.smartIndent() || rules.Opens == "" || len(sels) != 1 || !strings.Contains(strings.TrimSuffix(text, "\n"), "\n") {
		return "", false
	}
	doc := d.Text()
	from, _ := sels[0].Range()
	line := doc.Line(from.Line)
	before := line[:from.Col]
	if strings.TrimLeft(before, " \t") != "" {
		return "", false
	}
	if before != "" {
		return reindentPaste(text, before, false), true
	}
	if strings.TrimSpace(line) != "" {
		return "", false // in front of code at column 0: where it is
	}
	// A blank line: the code above it says how deep.
	for i := from.Line - 1; i >= 0; i-- {
		prev := doc.Line(i)
		if strings.TrimSpace(prev) == "" {
			continue
		}
		target := editor.Indent(prev, len(prev))
		if opens, _ := s.opensBlock(f, doc, buffer.Pos{Line: i, Col: len(prev)}, rules); opens {
			target += s.indentUnit(d, target)
		}
		return reindentPaste(text, target, true), true
	}
	return "", false
}
