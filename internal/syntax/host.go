package syntax

import (
	"strings"

	"github.com/lunguini/penne/internal/buffer"
)

// Some languages hold others: a Vue, Svelte, Astro or HTML file is a
// template around scripts and styles, with expressions in it. Where those
// are is read by one scanner that goes a line at a time and carries a small
// state between lines, not from the host grammar's tree: a chunk in the
// middle of a long script knows its language from the state at its first
// line (see Chunks), a caret's language is found without a parse, and a tag
// half typed ends where the next one starts, where a tree's error recovery
// may take the rest of the file for a string.

// Nested is a range of a host file written in another language, [Start,
// End). Lang is "" when what it says it is has no grammar here.
type Nested struct {
	Start, End buffer.Pos
	Lang       string
	// Expr is an expression in the template (or an event handler's
	// statements), not a script or a style of its own.
	Expr bool
	head string // what the expression follows, which says how it reads: "v-for", "@", "each"
}

// Binds is the part of text, n's, that names what the elements in it are
// given (Vue's v-for and slots): those names are not the script's.
func (n Nested) Binds(text string) string {
	switch n.head {
	case "slot":
		return text
	case "for":
		for _, word := range [...]string{"in", "of"} {
			if i := topWord([]byte(text), word); i >= 0 {
				return text[:i]
			}
		}
		return text
	}
	return ""
}

// Element is an element, block ({#if}…{/if}), comment or frontmatter of a
// host file, over the lines Start to End.
type Element struct{ Start, End int }

// Structure is what a host file's scan finds.
type Structure struct {
	Nested   []Nested
	Elements []Element
}

// Tag is a start tag of a host file: its name, where that is, and its
// attributes.
type Tag struct {
	Name       string
	At         buffer.Pos
	Attributes []Attribute
}

// Attribute is a tag's: its name as written (":x", "@pick.once"), where that
// is, and its value when that is quoted on one line, with the value's place.
type Attribute struct {
	Name    string
	At      buffer.Pos
	Value   string
	ValueAt buffer.Pos
}

// TagsIn is the start tags of lines, a file in lang, in their order.
func TagsIn(lang string, lines []string) []Tag {
	h := hosts[lang]
	if h == nil {
		return nil
	}
	f := &findings{wantTags: true}
	h.scan(h.start(), lineSlice(lines), 0, len(lines), f)
	return f.tags
}

// NestedIn is the nested languages and the elements of lines, a file in
// lang. A language that holds no others has neither.
func NestedIn(lang string, lines []string) Structure {
	h := hosts[lang]
	if h == nil {
		return Structure{}
	}
	f := &findings{elements: true}
	h.scan(h.start(), lineSlice(lines), 0, len(lines), f)
	return Structure{Nested: f.nested, Elements: f.closed}
}

// Holds reports whether lang's files hold other languages.
func Holds(lang string) bool { return hosts[lang] != nil }

// Mask is lines' text with everything outside n blank, so that a parse of
// it in n's language gives places in the whole file.
func Mask(lines []string, n Nested) string {
	size := 0
	for _, l := range lines {
		size += len(l) + 1
	}
	var b strings.Builder
	b.Grow(size)
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		if i < n.Start.Line || i > n.End.Line {
			continue // an empty line: only places inside n are asked for
		}
		from, to := 0, len(l)
		if i == n.Start.Line {
			from = min(n.Start.Col, len(l))
		}
		if i == n.End.Line {
			to = min(n.End.Col, len(l))
		}
		if from > to {
			continue
		}
		b.WriteString(strings.Repeat(" ", from))
		b.WriteString(l[from:to])
	}
	return b.String()
}

// host is how a language holds others.
type host struct {
	name        string
	braces      string // what opens an expression in the text: "{{", "{" or ""
	expr        string // the expressions' language
	script      string // a script's language when its tag names none
	directives  bool   // Vue's :x, @x, #x and v-x attributes hold expressions
	frontmatter bool   // Astro's --- block
	selfClose   bool   // <x /> has no content, whatever x is
	custom      bool   // a tag at the margin naming a lang holds it (Vue's blocks)
}

var hosts = map[string]*host{
	"html":   {name: "html", script: "javascript"},
	"vue":    {name: "vue", script: "javascript", braces: "{{", expr: "typescript", directives: true, selfClose: true, custom: true},
	"svelte": {name: "svelte", script: "javascript", braces: "{", expr: "typescript", selfClose: true},
	"astro":  {name: "astro", script: "typescript", braces: "{", expr: "tsx", frontmatter: true, selfClose: true},
}

type hostMode uint8

const (
	inText  hostMode = iota
	inTag            // between a tag's name and its ">"
	inValue          // in a quoted attribute value
	inHTMLComment
	inRaw   // in a script, a style or a custom block
	inExpr  // in an expression, to its closing brace
	atStart // before anything (Astro's frontmatter may follow)
	inFront
)

// hostState is where in a host file a line starts. It is comparable: equal
// states read the text after them alike. The zero state is the template's
// text.
type hostState struct {
	mode    hostMode
	back    hostMode // inExpr: what the expression is in
	quote   byte     // inValue, or an expression in one
	closing bool     // inTag: an end tag
	expr    bool     // inValue: the value is an expression
	depth   int      // inExpr: open braces
	tag     string   // inTag: the tag, when it may hold a language; inRaw: the tag that ends it
	lang    string   // inTag: what lang or type says; inRaw: the language
	head    string   // of an expression
}

func (h *host) start() hostState {
	if h != nil && h.frontmatter {
		return hostState{mode: atStart}
	}
	return hostState{}
}

// hash tells states apart in a chunk's hash: 0 for the zero state.
func (s hostState) hash() uint64 {
	if s == (hostState{}) {
		return 0
	}
	b2 := func(b bool) uint64 {
		if b {
			return 1
		}
		return 0
	}
	h := uint64(fnvOffset)
	for _, v := range [...]uint64{uint64(s.mode), uint64(s.back), uint64(s.quote), b2(s.closing), b2(s.expr), uint64(s.depth)} {
		h = (h ^ v) * fnvPrime
	}
	for _, v := range [...]string{s.tag, s.lang, s.head} {
		h = (fnvString(h, v) ^ 0xff) * fnvPrime
	}
	return h
}

// findings is what a scan gathers; nil when only the state is wanted.
type findings struct {
	nested []Nested
	open   bool // the last of nested has no end yet

	names []hostWord   // tag names and block keywords, for the highlighter
	fixes []buffer.Pos // quotes that were never closed

	elements bool // gather closed
	closed   []Element
	stack    []openElement
	pushed   bool // the start tag being read is on the stack

	wantTags bool // gather tags
	tags     []Tag

	wantMarks bool // gather marks
	marks     []TagMark
}

// hostWord is a word of the host's at [start, end) of a line, and its capture.
type hostWord struct {
	line, start, end int
	capture          string
}

type openElement struct {
	name string
	line int
}

func (f *findings) begin(line, col int, lang, head string, expr bool) {
	if f == nil {
		return
	}
	at := buffer.Pos{Line: line, Col: col}
	f.nested, f.open = append(f.nested, Nested{Start: at, End: at, Lang: lang, Expr: expr, head: head}), true
}

func (f *findings) end(line, col int) {
	if f == nil || !f.open {
		return
	}
	n := &f.nested[len(f.nested)-1]
	n.End, f.open = buffer.Pos{Line: line, Col: col}, false
	if n.End == n.Start {
		f.nested = f.nested[:len(f.nested)-1]
	}
}

// endBefore ends the open range at the end of the line before line n, prev
// long.
func (f *findings) endBefore(n, prev int) {
	if n == 0 {
		f.end(0, 0)
		return
	}
	f.end(n-1, prev)
}

func (f *findings) tag(name string, line, col int) {
	if f != nil && f.wantTags {
		f.tags = append(f.tags, Tag{Name: name, At: buffer.Pos{Line: line, Col: col}})
	}
}

// attribute keeps the attribute name at col of the start tag being read, and
// its value from the quote at quote (-1: it has none here).
func (f *findings) attribute(name, text string, line, col, quote int) {
	if f == nil || len(f.tags) == 0 {
		return
	}
	a := Attribute{Name: name, At: buffer.Pos{Line: line, Col: col}}
	if quote >= 0 {
		if end := strings.IndexByte(text[quote+1:], text[quote]); end >= 0 {
			a.Value, a.ValueAt = text[quote+1:quote+1+end], buffer.Pos{Line: line, Col: quote + 1}
		}
	}
	t := &f.tags[len(f.tags)-1]
	t.Attributes = append(t.Attributes, a)
}

func (f *findings) push(name string, line int) {
	if f != nil && f.elements {
		f.stack = append(f.stack, openElement{name, line})
	}
}

// pop ends the nearest open element called name, and those left open in it.
// An end with no start is passed over.
func (f *findings) pop(name string, line int) {
	if f == nil || !f.elements {
		return
	}
	for i := len(f.stack) - 1; i >= 0; i-- {
		if f.stack[i].name != name {
			continue
		}
		if line > f.stack[i].line {
			f.closed = append(f.closed, Element{Start: f.stack[i].line, End: line})
		}
		f.stack = f.stack[:i]
		return
	}
}

func (f *findings) name(line, start, end int, capture string) {
	if f != nil && start < end {
		f.names = append(f.names, hostWord{line, start, end, capture})
	}
}

// voidTags are HTML's elements without content.
var voidTags = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true,
	"link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true,
}

// scan reads t's lines [from, to) from st and is the state after them. What
// it finds goes to f, its lines counted from from.
func (h *host) scan(st hostState, t Lines, from, to int, f *findings) hostState {
	switch st.mode { // what the first line starts inside
	case inRaw, inFront:
		f.begin(0, 0, st.lang, "", false)
	case inExpr:
		f.begin(0, 0, h.expr, st.head, true)
	case inValue:
		if st.expr {
			f.begin(0, 0, h.expr, st.head, true)
		}
	}
	prev := 0
	quote := buffer.Pos{Line: -1} // where the open value's quote is
	for i := from; i < to; i++ {
		line := strings.TrimSuffix(t.Line(i), "\r")
		st = h.line(st, line, i-from, prev, f, &quote)
		prev = len(line)
	}
	if f != nil && to > from {
		f.end(to-from-1, prev)
	}
	return st
}

// line reads one line, n lines into the scan; prev is the length of the
// line before it.
func (h *host) line(st hostState, line string, n, prev int, f *findings, quote *buffer.Pos) hostState {
	st = h.recover(st, line, n, prev, f, *quote)
	for i := 0; i < len(line) || i == 0; {
		switch st.mode {
		case atStart:
			switch trimmed := strings.TrimSpace(line); trimmed {
			case "":
			case "---":
				f.push("---", n)
				f.begin(n, len(line), "typescript", "", false)
				st = hostState{mode: inFront, lang: "typescript"}
			default:
				st = hostState{}
				continue
			}
			return st
		case inFront:
			if strings.TrimSpace(line) == "---" {
				f.end(n, 0)
				f.pop("---", n)
				st = hostState{}
			}
			return st
		case inText:
			st, i = h.text(st, line, n, i, f)
		case inTag:
			st, i = h.tag(st, line, n, i, f, quote)
		case inValue:
			st, i = h.value(st, line, n, i, f)
		case inHTMLComment:
			end := strings.Index(line[i:], "-->")
			if end < 0 {
				return st
			}
			f.pop("<!--", n)
			st, i = hostState{}, i+end+3
		case inRaw:
			end := closeOf(line[i:], st.tag)
			if end < 0 {
				return st
			}
			f.end(n, i+end)
			st, i = hostState{}, i+end // the end tag is read as any other
		case inExpr:
			st, i = h.expression(st, line, n, i, f)
		}
		if i >= len(line) {
			break
		}
	}
	return st
}

// recover ends what a half-typed line above left open, where line can only
// start something new.
func (h *host) recover(st hostState, line string, n, prev int, f *findings, quote buffer.Pos) hostState {
	switch st.mode {
	case inRaw, inFront:
		// A script or a style at the margin ends one whose end tag is
		// missing, and a tag there ends the frontmatter.
		if blockTag(line) || st.mode == inFront && len(line) > 1 && line[0] == '<' && letter(line[1]) {
			f.endBefore(n, prev)
			if st.mode == inFront {
				f.pop("---", n-1)
			}
			return hostState{}
		}
	case inTag, inValue:
		if !startsTag(strings.TrimLeft(line, " \t")) {
			return st
		}
		if st.mode == inValue {
			f.endBefore(n, prev)
			if f != nil && quote.Line >= 0 {
				f.fixes = append(f.fixes, quote)
			}
		}
		return hostState{}
	case inExpr:
		// Astro's expressions hold tags; the others' never do.
		trimmed := strings.TrimLeft(line, " \t")
		if h.name != "astro" && startsTag(trimmed) || blockTag(line) {
			f.endBefore(n, prev)
			if f != nil && st.back == inValue && quote.Line >= 0 {
				f.fixes = append(f.fixes, quote)
			}
			return hostState{}
		}
	}
	return st
}

// startsTag reports text that begins with a tag or a comment.
func startsTag(s string) bool {
	return len(s) > 1 && s[0] == '<' && (letter(s[1]) || s[1] == '/' || s[1] == '!')
}

// blockTag reports a line that starts a file's part at the margin.
func blockTag(line string) bool {
	if line == "" || line[0] != '<' {
		return false
	}
	for _, tag := range [...]string{"<script", "<style", "<template"} {
		if len(line) >= len(tag) && strings.EqualFold(line[:len(tag)], tag) && (len(line) == len(tag) || !nameByte(line[len(tag)])) {
			return true
		}
	}
	return false
}

func letter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// nameByte reports a byte of a tag's name.
func nameByte(c byte) bool {
	return letter(c) || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == ':' || c >= 0x80
}

// closeOf is where tag's end tag starts in s, or -1.
func closeOf(s, tag string) int {
	for at := 0; ; {
		i := strings.Index(s[at:], "</")
		if i < 0 {
			return -1
		}
		at += i
		rest := s[at+2:]
		if len(rest) >= len(tag) && strings.EqualFold(rest[:len(tag)], tag) && (len(rest) == len(tag) || !nameByte(rest[len(tag)])) {
			return at
		}
		at += 2
	}
}

// text reads the template's text from i to the next thing in it.
func (h *host) text(st hostState, line string, n, i int, f *findings) (hostState, int) {
	stops := "<"
	if h.braces != "" {
		stops = "<{"
	}
	at := strings.IndexAny(line[i:], stops)
	if at < 0 {
		return st, len(line)
	}
	i += at
	rest := line[i:]
	switch {
	case rest[0] == '{':
		if strings.HasPrefix(rest, h.braces) {
			return h.brace(st, line, n, i, f)
		}
		return st, i + 1
	case strings.HasPrefix(rest, "<!--"):
		f.push("<!--", n)
		return hostState{mode: inHTMLComment}, i + 4
	case len(rest) > 1 && rest[1] == '!':
		return hostState{mode: inTag, closing: true}, i + 2 // a doctype
	case strings.HasPrefix(rest, "<>"):
		f.push("", n)
		f.mark(TagMark{At: buffer.Pos{Line: n, Col: i + 1}, End: buffer.Pos{Line: n, Col: i + 2}, Done: true})
		return st, i + 2
	case strings.HasPrefix(rest, "</>"):
		f.pop("", n)
		f.mark(TagMark{At: buffer.Pos{Line: n, Col: i + 2}, End: buffer.Pos{Line: n, Col: i + 3}, Closing: true, Done: true})
		return st, i + 3
	case strings.HasPrefix(rest, "</"):
		end := nameEnd(line, i+2)
		f.name(n, i+2, end, "tag")
		f.mark(TagMark{Name: line[i+2 : end], At: buffer.Pos{Line: n, Col: i + 2}, Closing: true})
		if end > i+2 {
			f.pop(line[i+2:end], n)
		}
		return hostState{mode: inTag, closing: true}, end
	case len(rest) > 1 && letter(rest[1]):
		end := nameEnd(line, i+1)
		name := line[i+1 : end]
		f.name(n, i+1, end, "tag")
		f.tag(name, n, i+1)
		f.mark(TagMark{Name: name, At: buffer.Pos{Line: n, Col: i + 1}, Alone: voidTags[name] || h.name == "html" && voidTags[strings.ToLower(name)]})
		next := hostState{mode: inTag}
		lower := strings.ToLower(name)
		switch {
		case lower == "script" || lower == "style":
			next.tag = lower
		case h.custom && i == 0:
			next.tag = name // holds a language only if it names one
		}
		if f != nil {
			f.pushed = !voidTags[name]
			if f.pushed {
				f.push(name, n)
			}
		}
		return next, end
	}
	return st, i + 1
}

func nameEnd(line string, i int) int {
	for i < len(line) && nameByte(line[i]) {
		i++
	}
	return i
}

// tag reads a start or end tag from i: its end, or the next attribute.
func (h *host) tag(st hostState, line string, n, i int, f *findings, quote *buffer.Pos) (hostState, int) {
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) {
		return st, i
	}
	switch c := line[i]; {
	case c == '>':
		f.markEnd(n, i+1, false)
		return h.opened(st, n, i+1, f), i + 1
	case strings.HasPrefix(line[i:], "/>"):
		f.markEnd(n, i+2, h.selfClose)
		if h.selfClose && !st.closing {
			if f != nil && f.pushed && len(f.stack) > 0 {
				f.pop(f.stack[len(f.stack)-1].name, n)
			}
			return hostState{}, i + 2
		}
		return h.opened(st, n, i+2, f), i + 2
	case startsTag(line[i:]):
		return hostState{}, i // the tag before it was not finished
	case c == '{' && h.braces == "{":
		return h.brace(st, line, n, i, f)
	case c == '"' || c == '\'':
		*quote = buffer.Pos{Line: n, Col: i}
		st.mode, st.quote, st.expr = inValue, c, false
		return st, i + 1
	case c == '=' || c == '/' || c == '<' || c == '{' || c == '}':
		return st, i + 1
	}
	from := i
	for i < len(line) && !strings.ContainsRune(" \t=>\"'<{", rune(line[i])) && !strings.HasPrefix(line[i:], "/>") {
		i++
	}
	name, nameAt := line[from:i], from
	keep := func(quote int) {
		if !st.closing {
			f.attribute(name, line, n, nameAt, quote)
		}
	}
	eq := i
	for eq < len(line) && (line[eq] == ' ' || line[eq] == '\t') {
		eq++
	}
	if eq >= len(line) || line[eq] != '=' {
		keep(-1)
		return st, max(i, from+1)
	}
	i = eq + 1
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) {
		keep(-1)
		return st, i
	}
	if c := line[i]; c == '"' || c == '\'' {
		keep(i)
		*quote = buffer.Pos{Line: n, Col: i}
		if head := h.directive(name); head != "" {
			f.begin(n, i+1, h.expr, head, true)
			st.mode, st.quote, st.expr, st.head = inValue, c, true, head
			return st, i + 1
		}
		if end := strings.IndexByte(line[i+1:], c); end >= 0 && st.tag != "" {
			st.lang = attributeLang(st, name, line[i+1:i+1+end])
			return st, i + end + 2
		}
		st.mode, st.quote, st.expr = inValue, c, false
		return st, i + 1
	} else if keep(-1); c == '{' && h.braces == "{" {
		return st, i
	}
	from = i
	for i < len(line) && !strings.ContainsRune(" \t>", rune(line[i])) {
		i++
	}
	if st.tag != "" {
		st.lang = attributeLang(st, name, line[from:i])
	}
	return st, i
}

// directive is what kind of expression a Vue attribute holds, "" for a
// plain attribute.
func (h *host) directive(name string) string {
	if !h.directives || name == "" {
		return ""
	}
	switch {
	case name[0] == '@' || strings.HasPrefix(name, "v-on:"):
		return "@"
	case name[0] == '#' || strings.HasPrefix(name, "v-slot"):
		return "slot"
	case name == "v-for":
		return "for"
	case name[0] == ':' || name[0] == '.' || strings.HasPrefix(name, "v-"):
		return ":"
	}
	return ""
}

// plainLang is a tag that names a language there is no grammar for.
const plainLang = "?"

// attributeLang is the language of a tag after an attribute of it: lang
// wins over type.
func attributeLang(st hostState, name, value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	switch strings.ToLower(name) {
	case "lang":
		return namedLang(value)
	case "type":
		if st.lang != "" || st.tag != "script" && st.tag != "style" {
			return st.lang
		}
		value, _, _ = strings.Cut(value, ";")
		value = strings.TrimSpace(value)
		switch value {
		case "":
			return st.lang
		case "module":
			return "javascript"
		case "importmap", "speculationrules":
			return "json"
		case "text/x-template", "text/html", "text/x-handlebars-template", "text/ng-template":
			return "html"
		}
		_, sub, ok := strings.Cut(value, "/")
		if !ok {
			return plainLang
		}
		if strings.HasSuffix(sub, "+json") {
			return "json"
		}
		return namedLang(strings.TrimPrefix(sub, "x-"))
	}
	return st.lang
}

// langNames are the names a tag gives languages that are not the grammars'.
var langNames = map[string]string{
	"ts": "typescript", "js": "javascript", "jsx": "javascript", "babel": "javascript", "ecmascript": "javascript",
	"mjs": "javascript", "postcss": "css", "pcss": "css", "yml": "yaml", "md": "markdown", "htm": "html",
}

func namedLang(name string) string {
	if to, ok := langNames[name]; ok {
		return to
	}
	if canonical, ok := ResolveLanguage(name); ok && canonical != PlainText {
		return canonical
	}
	return plainLang
}

// opened is the state after a tag's ">": its content, which a script, a
// style or a block with a language of its own has.
func (h *host) opened(st hostState, n, col int, f *findings) hostState {
	if st.closing || st.tag == "" {
		return hostState{}
	}
	lang := st.lang
	switch {
	case st.tag != "script" && st.tag != "style" && (lang == "" || st.tag == "template" && lang == "html"):
		return hostState{}
	case lang == plainLang && (st.tag == "script" || st.tag == "style" || st.tag == "template"):
		lang = ""
	case lang == plainLang: // <article lang="en">
		return hostState{}
	case lang == "" && st.tag == "script":
		lang = h.script
	case lang == "":
		lang = "css"
	}
	f.begin(n, col, lang, "", false)
	return hostState{mode: inRaw, tag: st.tag, lang: lang}
}

// value reads a quoted attribute value from i.
func (h *host) value(st hostState, line string, n, i int, f *findings) (hostState, int) {
	stops := string(rune(st.quote))
	if h.braces == "{" {
		stops += "{"
	}
	at := strings.IndexAny(line[i:], stops)
	if at < 0 {
		return st, len(line)
	}
	i += at
	if line[i] == '{' {
		return h.brace(st, line, n, i, f)
	}
	if st.expr {
		f.end(n, i)
	}
	st.mode, st.quote, st.expr, st.head = inTag, 0, false, ""
	return st, i + 1
}

// brace starts the expression whose opening brace is at i. A Svelte block's
// keyword is the host's: the expression follows it.
func (h *host) brace(st hostState, line string, n, i int, f *findings) (hostState, int) {
	i += len(h.braces)
	head := ""
	if h.name == "svelte" && i < len(line) && strings.IndexByte("#:/@", line[i]) >= 0 {
		mark := line[i]
		end := nameEnd(line, i+1)
		head = line[i+1 : end]
		switch mark {
		case '#':
			f.push("{#"+head, n)
		case '/':
			f.pop("{#"+head, n)
		}
		f.name(n, i, i+1, "tag.delimiter")
		word := "keyword"
		switch head {
		case "if", "else", "each":
			word = "keyword.conditional"
		}
		f.name(n, i+1, end, word)
		i = end
		if head == "else" && strings.HasPrefix(line[i:], " if") {
			f.name(n, i+1, i+3, word)
			i += len(" if")
		}
	}
	f.begin(n, i, h.expr, head, true)
	st.back, st.mode, st.depth, st.head = st.mode, inExpr, 0, head
	return st, i
}

// expression reads an expression from i to the brace that closes it.
func (h *host) expression(st hostState, line string, n, i int, f *findings) (hostState, int) {
	closed := func(at, next int) (hostState, int) {
		f.end(n, at)
		st.mode, st.back, st.depth, st.head = st.back, 0, 0, ""
		return st, next
	}
	if h.braces == "{{" {
		end := strings.Index(line[i:], "}}")
		if end < 0 {
			if cut := strings.Index(line[i:], "</"); cut >= 0 { // "{{ na</p>": not finished
				return closed(i+cut, i+cut)
			}
			return st, len(line)
		}
		for end += i; end+2 < len(line) && line[end+2] == '}'; {
			end++ // "{{ {a: 1}}}": the last two close it
		}
		return closed(end, end+2)
	}
	for ; i < len(line); i++ {
		switch c := line[i]; c {
		case '{':
			st.depth++
		case '}':
			if st.depth == 0 {
				return closed(i, i+1)
			}
			st.depth--
		case '"', '\'', '`':
			if end := closing(line, i); end >= 0 {
				i = end
			}
		case '<':
			if h.name != "astro" && strings.HasPrefix(line[i:], "</") {
				return closed(i, i)
			}
		}
	}
	return st, i
}

// nestedAt is the range around at, a caret: its ends count.
func nestedAt(ns []Nested, at buffer.Pos) (Nested, bool) {
	for i := len(ns) - 1; i >= 0; i-- {
		if n := ns[i]; !at.Less(n.Start) && !n.End.Less(at) {
			return n, true
		}
	}
	return Nested{}, false
}

// At is the nested range around pos, a caret: its ends count.
func (s Structure) At(pos buffer.Pos) (Nested, bool) { return nestedAt(s.Nested, pos) }
