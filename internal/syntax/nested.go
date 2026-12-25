package syntax

import (
	"bytes"
	"strings"
	"sync"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/buffer"
)

// highlight is the captures of src, lines of a host file that start in st:
// the host's own over the template, and over each nested range those of its
// language. src is lines joined, with a last line break.
func (h *host) highlight(hl *highlighter, src []byte, lines []string, st hostState) []gotreesitter.HighlightRange {
	f := &findings{}
	h.scan(st, lineSlice(lines), 0, len(lines), f)
	starts := make([]int, len(lines)+1)
	for i, l := range lines {
		starts[i+1] = starts[i] + len(l) + 1
	}
	at := func(p buffer.Pos) int { return starts[p.Line] + p.Col }

	// The host's grammar reads the file with its nested ranges neutral and
	// what was half typed mended, so neither can upset the rest.
	own := bytes.Clone(src)
	for _, p := range f.fixes {
		own[at(p)] = ' '
	}
	for _, n := range f.nested {
		from, to := at(n.Start), at(n.End)
		fill := byte(' ')
		if n.Expr { // one word, where the spaces around it stay
			fill = 'x'
			text := src[from:to]
			to -= len(text) - len(bytes.TrimRight(text, " \t\r\n"))
			from = min(from+len(text)-len(bytes.TrimLeft(text, " \t\r\n")), to)
		}
		for i := from; i < to; i++ {
			if own[i] != '\n' && own[i] != '\r' {
				own[i] = fill
			}
		}
		if !n.Expr && !bytes.HasPrefix(src[to:], []byte("</")) && !bytes.HasPrefix(src[to:], []byte("---")) {
			// Its end tag is missing: one in its place keeps what follows.
			for _, end := range [...]string{"</script>", "</style>"} {
				if open := bytes.LastIndexByte(own[:from], '<'); open >= 0 && to-from >= len(end) && bytes.HasPrefix(own[open+1:], []byte(end[2:len(end)-1])) {
					copy(own[to-len(end):to], end)
				}
			}
		}
	}
	prefix := h.opening(st)
	all := hl.ranges(h.name, append([]byte(prefix), own...))
	host := make([]gotreesitter.HighlightRange, 0, len(all))
	for _, r := range all {
		if int(r.EndByte) <= len(prefix) {
			continue
		}
		r.StartByte = uint32(max(int(r.StartByte)-len(prefix), 0))
		r.EndByte -= uint32(len(prefix))
		host = append(host, r)
	}
	if len(f.nested) > 0 {
		clear := make([]gotreesitter.HighlightRange, 0, len(f.nested))
		for _, n := range f.nested {
			clear = append(clear, gotreesitter.HighlightRange{StartByte: uint32(at(n.Start)), EndByte: uint32(at(n.End)), Capture: "none"})
		}
		host = overlay(host, clear)
	}
	for _, n := range f.nested {
		from, to := at(n.Start), at(n.End)
		if n.Expr {
			for _, p := range expressionParts(h.name, n.head, src[from:to]) {
				host = append(host, partRanges(n.Lang, p, from)...)
			}
			continue
		}
		host = append(host, partRanges(n.Lang, part{end: to - from, text: src[from:to]}, from)...)
	}
	// The end tag of an element that began in an earlier chunk is an error
	// to the grammar, as some of Svelte's blocks are: their words are
	// colored all the same.
	for _, name := range f.names {
		from, to := starts[name.line]+name.start, starts[name.line]+name.end
		host = append(host, gotreesitter.HighlightRange{StartByte: uint32(from), EndByte: uint32(to), Capture: name.capture})
	}
	return host
}

// opening is text that brings the host's grammar from a file's start to s.
func (h *host) opening(s hostState) string {
	mode, lead := s.mode, ""
	if mode == inExpr {
		mode, lead = s.back, h.braces
	}
	switch mode {
	case inTag:
		if s.closing {
			return "<x></x "
		}
		return "<x " + lead
	case inValue:
		return "<x x=" + string(rune(s.quote)) + lead
	case inHTMLComment:
		return "<!--"
	case inRaw:
		return "<" + s.tag + ">"
	case inFront:
		return "---\n"
	}
	return lead
}

// part is a piece of an expression, [start, end) of it, and how it is
// written to be read alone: text between before and after. text is as long
// as the piece.
type part struct {
	start, end    int
	before, after string
	text          []byte
}

// expressionParts is how the text after head in host's template reads as
// code: an object or a list of names is only one in the right place.
func expressionParts(host, head string, text []byte) []part {
	whole := func(before, after string) []part {
		return []part{{end: len(text), before: before, after: after, text: text}}
	}
	switch host + " " + head {
	case "vue @":
		return whole("", "")
	case "vue slot":
		return whole("((", ") => 0)")
	case "vue for":
		if i := topWord(text, "of"); i >= 0 { // reads as "in", which is a word of expressions
			text = bytes.Clone(text)
			copy(text[i:], "in")
		}
	case "svelte snippet":
		return whole("function ", "{}")
	case "svelte const", "svelte let":
		return whole("let ", "")
	case "svelte each":
		// items as item, i (key)
		as := topWord(text, "as")
		if as < 0 {
			break
		}
		end := len(text)
		key := -1
		if bytes.HasSuffix(bytes.TrimSpace(text), []byte(")")) {
			key = bytes.LastIndex(text, []byte(" ("))
		}
		if key > as {
			end = key
		}
		parts := []part{
			{end: as, before: "(", after: ")", text: text[:as]},
			{start: as, end: as + 2, text: text[as : as+2]},
			{start: as + 2, end: end, before: "((", after: ") => 0)", text: text[as+2 : end]},
		}
		if key > as {
			parts = append(parts, part{start: key, end: len(text), text: text[key:]})
		}
		return parts
	case "svelte await":
		if then := topWord(text, "then"); then >= 0 {
			return []part{
				{end: then, before: "(", after: ")", text: text[:then]},
				{start: then, end: then + 4, text: []byte("else")},
				{start: then + 4, end: len(text), before: "(", after: ")", text: text[then+4:]},
			}
		}
	}
	if host == "astro" || len(bytes.TrimSpace(text)) > 3 && bytes.HasPrefix(bytes.TrimSpace(text), []byte("...")) {
		return whole("[", "]") // {...rest}
	}
	return whole("(", ")")
}

// topWord is where word stands alone in text, outside brackets and
// strings, or -1.
func topWord(text []byte, word string) int {
	line, depth := string(text), 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '"', '\'', '`':
			if end := closing(line, i); end >= 0 {
				i = end
			}
		default:
			if depth == 0 && strings.HasPrefix(line[i:], word) && i > 0 && !wordByte(line[i-1]) &&
				(i+len(word) == len(line) || !wordByte(line[i+len(word)])) {
				return i
			}
		}
	}
	return -1
}

// partRanges is p's captures in lang, moved to where it is: p's piece of
// what starts at base.
func partRanges(lang string, p part, base int) []gotreesitter.HighlightRange {
	if lang == "" || len(p.text) > MaxBytes || len(bytes.TrimSpace(p.text)) == 0 {
		return nil
	}
	if (string(p.text) == "as" || string(p.text) == "else") && p.before == "" { // the host's own words
		return []gotreesitter.HighlightRange{{StartByte: uint32(base + p.start), EndByte: uint32(base + p.end), Capture: "keyword"}}
	}
	var out []gotreesitter.HighlightRange
	for _, r := range readParts.captures(lang, p) {
		r.StartByte += uint32(base + p.start)
		r.EndByte += uint32(base + p.start)
		out = append(out, r)
	}
	return out
}

// partCaptures is partRanges' captures, counted from p's text.
func partCaptures(lang string, p part) []gotreesitter.HighlightRange {
	code := make([]byte, 0, len(p.before)+len(p.text)+len(p.after)+1)
	code = append(append(append(append(code, p.before...), p.text...), p.after...), '\n')
	var rs []gotreesitter.HighlightRange
	hl, name, ok := highlighterForName(lang)
	if !ok {
		return nil
	}
	if h := hosts[name]; h != nil {
		// The host reads src, so its lines are split as src holds them, what
		// was put before and after with the part: else its ranges land
		// before the part.
		lines := strings.Split(string(code[:len(code)-1]), "\n")
		rs = h.highlight(hl, code, lines, h.start())
	} else {
		rs = hl.ranges(name, code)
	}
	out := rs[:0]
	lead := len(p.before)
	for _, r := range rs {
		from, to := max(int(r.StartByte)-lead, 0), min(int(r.EndByte)-lead, len(p.text))
		if from >= to {
			continue
		}
		r.StartByte, r.EndByte = uint32(from), uint32(to)
		out = append(out, r)
	}
	return out
}

const (
	partMemoText = 256  // the longest part kept: an expression, not a script
	partMemoSize = 2048 // the parts kept, twice over
)

// partMemo keeps the captures of the parts read last. A template has
// hundreds of expressions, each a parse of its own, and a key typed in one
// of them has the whole chunk read again.
type partMemo struct {
	mu         sync.Mutex
	now, older map[partKey][]gotreesitter.HighlightRange
	parsed     int // parts that were read (tests)
}

type partKey struct{ lang, before, after, text string }

var readParts partMemo

// captures is partCaptures, shared: not to be written to.
func (m *partMemo) captures(lang string, p part) []gotreesitter.HighlightRange {
	if len(p.text) > partMemoText {
		return partCaptures(lang, p)
	}
	key := partKey{lang, p.before, p.after, string(p.text)}
	m.mu.Lock()
	rs, ok := m.now[key]
	if !ok {
		rs, ok = m.older[key]
	}
	m.mu.Unlock()
	if !ok {
		rs = partCaptures(lang, p)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !ok {
		m.parsed++
	}
	if len(m.now) >= partMemoSize {
		m.older, m.now = m.now, nil
	}
	if m.now == nil {
		m.now = map[partKey][]gotreesitter.HighlightRange{}
	}
	m.now[key] = rs
	return rs
}
