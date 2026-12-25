package term

import (
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
)

// Link is a file named in the terminal's output; Line and Col count from 1
// (0: not given).
type Link struct {
	Path      string
	Line, Col int
}

// LinksAt is what the text at p may name, the likeliest first. Which of
// them is a file is for the caller to find out.
func (s *Screen) LinksAt(p Pos) []Link {
	row := s.lineAt(p.Line)
	if p.Col < 0 || p.Col >= len(row) {
		return nil
	}
	// The program said (OSC 8).
	if u, err := url.Parse(row[p.Col].Link.URL); err == nil && u.Scheme == "file" && filepath.IsAbs(u.Path) {
		l := Link{Path: u.Path}
		if m := fragment.FindStringSubmatch(u.Fragment); m != nil {
			l.Line, _ = strconv.Atoi(m[1])
		}
		return []Link{l}
	}
	first, last := s.wrapped(p)
	text := func(from, to int) ([]rune, int) { return s.rowsText(from, to, p) }
	links := linksIn(text(first, last))
	if first != last {
		for _, l := range linksIn(text(p.Line, p.Line)) {
			if !slices.Contains(links, l) {
				links = append(links, l)
			}
		}
	}
	return links
}

// Placed is a place a line of text names with its line number, between
// runes From and To.
type Placed struct {
	From, To int
	Links    []Link // what it may name, the likeliest first
}

// PlacesIn are the places line names, as a compiler or a test prints them
// (a.go:12:3, "a.py", line 4), for text that is on no screen.
func PlacesIn(line string) []Placed {
	text := []rune(line)
	var out []Placed
	for i := 0; i < len(text); i++ {
		if unicode.IsSpace(text[i]) || strings.ContainsRune(pathSplits, text[i]) {
			continue
		}
		from, to := pathRangeAt(text, i)
		if to <= i {
			continue
		}
		links := linksIn(text, i)
		// a.ts(12,3): the position in brackets is part of the place.
		if to < len(text) && text[to] == '(' {
			if end := slices.Index(text[to:], ')'); end > 0 && parse(string(text[from:to+end+1])).Line > 0 {
				to += end + 1
			}
		}
		token := string(text[from:to])
		links = slices.DeleteFunc(links, func(l Link) bool {
			return l.Line == 0 || !strings.ContainsAny(l.Path, "./\\") || !strings.Contains(token, l.Path)
		})
		if len(links) > 0 {
			out = append(out, Placed{From: from, To: to, Links: links})
		}
		i = to - 1
	}
	return out
}

// wrapped is the rows the line at p runs over: a row whose last cell is
// taken runs on into one whose first is.
func (s *Screen) wrapped(p Pos) (first, last int) {
	first, last = p.Line, p.Line
	for first > s.firstLine && s.softWrappedLine(first-1) {
		first--
	}
	for s.HasLine(Pos{Line: last + 1}) && s.softWrappedLine(last) {
		last++
	}
	return first, last
}

func (s *Screen) softWrappedLine(line int) bool {
	if s.hardBreaks.has(line) || !s.HasLine(Pos{Line: line}) || !s.HasLine(Pos{Line: line + 1}) {
		return false
	}
	return runsOn(s.lineAt(line), s.lineAt(line+1), s.emu.Width())
}

// runsOn reports whether row (not ended by a newline) runs on into next:
// its last cell is taken and next has text.
func runsOn(row, next uv.Line, width int) bool {
	if len(row) != width || len(next) == 0 {
		return false
	}
	for _, cell := range next {
		if !blank(cell.Content) {
			return true
		}
	}
	return false
}

// rowsText is rows from to to as text, and the index in it of p's cell.
func (s *Screen) rowsText(from, to int, p Pos) ([]rune, int) {
	text, _, at := s.rowsTextPositions(from, to, p)
	return text, at
}

func (s *Screen) rowsTextPositions(from, to int, p Pos) ([]rune, []Pos, int) {
	return cellText(s.lineAt, from, to, p)
}

// cellText is rows from to to (row gives each) as text, each rune's cell,
// and the index in it of p's cell: a wide character's second cell is
// left out, an empty cell is a space.
func cellText(row func(int) uv.Line, from, to int, p Pos) ([]rune, []Pos, int) {
	var out []rune
	var positions []Pos
	at := 0
	for i := from; i <= to; i++ {
		line := row(i)
		for x, c := range line {
			if i == p.Line && x == p.Col {
				at = len(out)
			}
			if c.Width == 0 && c.Content == "" && len(out) > 0 && x > 0 && line[x-1].Width == 2 {
				continue // a wide character's second cell
			}
			if c.Content == "" {
				out = append(out, ' ')
				positions = append(positions, Pos{Line: i, Col: x})
				continue
			}
			for _, r := range c.Content {
				out = append(out, r)
				positions = append(positions, Pos{Line: i, Col: x})
			}
		}
	}
	return out, positions, at
}

// URLAt is the web address at p: the program's hyperlink (OSC 8), or one
// written out (http, https); "" for none.
func (s *Screen) URLAt(p Pos) string {
	row := s.lineAt(p.Line)
	if p.Col < 0 || p.Col >= len(row) {
		return ""
	}
	if u, err := url.Parse(row[p.Col].Link.URL); err == nil && webScheme(u.Scheme) && u.Host != "" {
		return u.String()
	}
	first, last := s.wrapped(p)
	return urlIn(s.rowsText(first, last, p))
}

func webScheme(scheme string) bool { return scheme == "http" || scheme == "https" }

// LinkSpanAt is the clickable text under p: a web URL, OSC 8 hyperlink, or
// file path. The returned span includes the whole link across wrapped rows.
func (s *Screen) LinkSpanAt(p Pos) (Span, bool) {
	row := s.lineAt(p.Line)
	if p.Col < 0 || p.Col >= len(row) {
		return Span{}, false
	}
	if raw := row[p.Col].Link.URL; raw != "" && validLinkURL(raw) {
		return s.hyperlinkSpan(p, raw)
	}

	first, last := s.wrapped(p)
	text, positions, at := s.rowsTextPositions(first, last, p)
	if _, from, to := urlRangeAt(text, at); to > from {
		return s.runeSpan(positions, from, to), true
	}
	if len(s.LinksAt(p)) == 0 {
		return Span{}, false
	}
	from, to := pathRangeAt(text, at)
	if to <= from {
		return Span{}, false
	}
	return s.runeSpan(positions, from, to), true
}

func validLinkURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return webScheme(u.Scheme) && u.Host != "" || u.Scheme == "file" && filepath.IsAbs(u.Path)
}

func (s *Screen) hyperlinkSpan(p Pos, raw string) (Span, bool) {
	first, last := s.wrapped(p)
	var cells []Pos
	for line := first; line <= last; line++ {
		for col := range s.lineAt(line) {
			cells = append(cells, Pos{Line: line, Col: col})
		}
	}
	at := -1
	for i, cell := range cells {
		if cell == p {
			at = i
			break
		}
	}
	if at < 0 {
		return Span{}, false
	}
	linked := func(pos Pos) bool {
		row := s.lineAt(pos.Line)
		return pos.Col >= 0 && pos.Col < len(row) && row[pos.Col].Link.URL == raw
	}
	from, to := at, at+1
	for from > 0 && linked(cells[from-1]) {
		from--
	}
	for to < len(cells) && linked(cells[to]) {
		to++
	}
	endCell := cells[to-1]
	end := endCell.Col + max(s.lineAt(endCell.Line)[endCell.Col].Width, 1)
	return Span{From: cells[from], To: Pos{Line: endCell.Line, Col: end}}, true
}

func (s *Screen) runeSpan(positions []Pos, from, to int) Span {
	if from < 0 || from >= to || to > len(positions) {
		return Span{}
	}
	last := positions[to-1]
	cell := s.lineAt(last.Line)[last.Col]
	return Span{From: positions[from], To: Pos{Line: last.Line, Col: last.Col + max(cell.Width, 1)}}
}

var webURL = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)

// urlIn is the web address written in text over rune i, less the
// punctuation that ends a sentence or closes a bracket it did not open.
func urlIn(text []rune, i int) string {
	u, _, _ := urlRangeAt(text, i)
	return u
}

func urlRangeAt(text []rune, i int) (string, int, int) {
	if i < 0 || i >= len(text) {
		return "", 0, 0
	}
	str := string(text)
	u, from, to := URLIn(str, len(string(text[:i])))
	from = utf8.RuneCountInString(str[:from])
	return u, from, from + utf8.RuneCountInString(str[to-len(u):to])
}

// URLIn is the web address written in str over byte b, and the bytes it
// takes ("" and none: there is none), less the punctuation that ends a
// sentence or closes a bracket it did not open.
func URLIn(str string, b int) (u string, from, to int) {
	for _, m := range webURL.FindAllStringIndex(str, -1) {
		if b < m[0] || b >= m[1] {
			continue
		}
		u := trimURL(str[m[0]:m[1]])
		if b >= m[0]+len(u) {
			return "", 0, 0 // on the punctuation after it
		}
		if p, err := url.Parse(u); err != nil || p.Host == "" {
			return "", 0, 0
		}
		return u, m[0], m[0] + len(u)
	}
	return "", 0, 0
}

// pathSplits end a path written in text, as spaces do.
const pathSplits = "()[]{}<>\"'`,;=|*"

func pathRangeAt(text []rune, i int) (int, int) {
	if i < 0 || i >= len(text) || unicode.IsSpace(text[i]) {
		return 0, 0
	}
	for _, quote := range []rune{'"', '\'', '`'} {
		if count(text[:i], quote)%2 == 0 {
			continue
		}
		from, to := i, i
		for from > 0 && text[from-1] != quote {
			from--
		}
		for to < len(text) && text[to] != quote {
			to++
		}
		if from > 0 && to < len(text) {
			return from, to
		}
	}
	from, to := i, i+1
	for from > 0 && !unicode.IsSpace(text[from-1]) && !strings.ContainsRune(pathSplits, text[from-1]) {
		from--
	}
	for to < len(text) && !unicode.IsSpace(text[to]) && !strings.ContainsRune(pathSplits, text[to]) {
		to++
	}
	for to > from && strings.ContainsRune(".,;:!?", text[to-1]) {
		to--
	}
	return from, to
}

func trimURL(u string) string {
	for u != "" {
		last := u[len(u)-1]
		if strings.IndexByte(".,;:!?'\"*", last) >= 0 {
			u = u[:len(u)-1]
			continue
		}
		open := map[byte]byte{')': '(', ']': '[', '}': '{'}[last]
		if open != 0 && strings.Count(u, string(open)) < strings.Count(u, string(last)) {
			u = u[:len(u)-1]
			continue
		}
		break
	}
	return u
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

var (
	fragment = regexp.MustCompile(`^L?(\d+)`)
	position = regexp.MustCompile(`^(.+?)(?::(\d+)(?::(\d+))?(?:-\d+)?|\((\d+)(?:,\s*(\d+))?\)|#L(\d+)(?:-L?\d+)?)$`)
	pyLine   = regexp.MustCompile(`^["'],? line (\d+)`)
)

// linksIn is what the text at rune i may name: the quoted text around it,
// then the run without spaces, less its punctuation, then the part of it
// between brackets and the like ("Update(a.go)").
func linksIn(text []rune, i int) []Link {
	if i < 0 || i >= len(text) || unicode.IsSpace(text[i]) && !quotedAt(text, i) {
		return nil
	}
	var out []Link
	add := func(l Link) {
		if l.Path != "" && l.Path != "/" && strings.Trim(l.Path, ".") != "" && !strings.Contains(l.Path, "://") && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	for _, q := range []rune{'"', '\'', '`'} {
		from, to := i-1, i
		for from >= 0 && text[from] != q {
			from--
		}
		for to < len(text) && text[to] != q {
			to++
		}
		if from < 0 || to >= len(text) || text[i] == q || count(text[:i], q)%2 == 0 {
			continue
		}
		l := parse(string(text[from+1 : to]))
		if m := pyLine.FindStringSubmatch(string(text[to:])); m != nil && l.Line == 0 {
			l.Line, _ = strconv.Atoi(m[1])
		}
		add(l)
	}
	run := func(stop func(rune) bool) string {
		from, to := i, i
		for from > 0 && !stop(text[from-1]) {
			from--
		}
		for to < len(text) && !stop(text[to]) {
			to++
		}
		return string(text[from:to])
	}
	if unicode.IsSpace(text[i]) {
		return out
	}
	whole := run(unicode.IsSpace)
	trimmed := strings.TrimRight(whole, ".,;:!?")
	add(parse(trimmed))
	bare := strings.Trim(trimmed, "()[]{}<>\"'`*,;:!?")
	add(parse(strings.TrimRight(bare, ".,;:!?")))
	const splits = "()[]{}<>\"'`,;=|*"
	if !strings.ContainsRune(splits, text[i]) {
		part := run(func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(splits, r) })
		add(parse(strings.TrimRight(part, ".:!?")))
	}
	return out
}

func quotedAt(text []rune, i int) bool {
	for _, q := range []rune{'"', '\'', '`'} {
		if count(text[:i], q)%2 == 1 && count(text[i:], q) > 0 {
			return true
		}
	}
	return false
}

func count(text []rune, q rune) (n int) {
	for _, r := range text {
		if r == q {
			n++
		}
	}
	return n
}

// parse splits a position off a path: a.go:12, a.go:12:3, a.go:12-20,
// a.ts(12,3) or a.go#L12.
func parse(s string) Link {
	m := position.FindStringSubmatch(s)
	if m == nil {
		return Link{Path: s}
	}
	l := Link{Path: m[1]}
	for _, n := range []string{m[2], m[4], m[6]} {
		if n != "" {
			l.Line, _ = strconv.Atoi(n)
		}
	}
	for _, n := range []string{m[3], m[5]} {
		if n != "" {
			l.Col, _ = strconv.Atoi(n)
		}
	}
	return l
}
