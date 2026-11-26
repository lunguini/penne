package term

import (
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Link is a file named in the terminal's output; Line and Col count from 1
// (0: not given).
type Link struct {
	Path      string
	Line, Col int
}

// maxWrapped is how many rows a path is followed across when a program's
// output ran past the terminal's edge.
const maxWrapped = 4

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

// wrapped is the rows the line at p runs over: a row whose last cell is
// taken runs on into one whose first is.
func (s *Screen) wrapped(p Pos) (first, last int) {
	first, last = p.Line, p.Line
	full := func(i int) bool {
		l := s.lineAt(i)
		return len(l) > 0 && len(l) == s.emu.Width() && !blank(l[len(l)-1].Content)
	}
	begun := func(i int) bool { l := s.lineAt(i); return len(l) > 0 && !blank(l[0].Content) }
	for first > 0 && p.Line-first < maxWrapped && full(first-1) && begun(first) {
		first--
	}
	for last-p.Line < maxWrapped && full(last) && begun(last+1) {
		last++
	}
	return first, last
}

// rowsText is rows from to to as text, and the index in it of p's cell.
func (s *Screen) rowsText(from, to int, p Pos) ([]rune, int) {
	var out []rune
	at := 0
	for i := from; i <= to; i++ {
		for x, c := range s.lineAt(i) {
			if i == p.Line && x == p.Col {
				at = len(out)
			}
			if c.Width == 0 && c.Content == "" && len(out) > 0 && x > 0 && s.lineAt(i)[x-1].Width == 2 {
				continue // a wide character's second cell
			}
			if c.Content == "" {
				out = append(out, ' ')
			}
			out = append(out, []rune(c.Content)...)
		}
	}
	return out, at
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

var webURL = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)

// urlIn is the web address written in text over rune i, less the
// punctuation that ends a sentence or closes a bracket it did not open.
func urlIn(text []rune, i int) string {
	if i < 0 || i >= len(text) {
		return ""
	}
	str := string(text)
	b := len(string(text[:i]))
	for _, m := range webURL.FindAllStringIndex(str, -1) {
		if b < m[0] || b >= m[1] {
			continue
		}
		u := trimURL(str[m[0]:m[1]])
		if b >= m[0]+len(u) {
			return "" // on the punctuation after it
		}
		if p, err := url.Parse(u); err != nil || p.Host == "" {
			return ""
		}
		return u
	}
	return ""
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
