package syntax

import (
	"sort"
	"strings"

	"github.com/lunguini/penne/internal/buffer"
)

// TagMark is a start or end tag of markup, in a host file's template or in
// JSX: what typing in it goes by. "" is a fragment's name.
type TagMark struct {
	Name string
	At   buffer.Pos // of its name
	End  buffer.Pos // after its ">", when Done
	Done bool       // it has its ">"
	// Closing is an end tag, and Alone a start tag that has none ("<br>", "<x />").
	Closing, Alone bool
}

// NameEnd is where its name ends.
func (t TagMark) NameEnd() buffer.Pos {
	return buffer.Pos{Line: t.At.Line, Col: t.At.Col + len(t.Name)}
}

func (f *findings) mark(t TagMark) {
	if f != nil && f.wantMarks {
		f.marks = append(f.marks, t)
	}
}

// markEnd is the ">" of the last tag, alone as it says so itself.
func (f *findings) markEnd(line, col int, alone bool) {
	if f == nil || len(f.marks) == 0 {
		return
	}
	if t := &f.marks[len(f.marks)-1]; !t.Done {
		t.End, t.Done, t.Alone = buffer.Pos{Line: line, Col: col}, true, t.Alone || alone
	}
}

// TagNameAt is the tag's name around col of line, [from, to): what stands
// between a "<" and the first byte no name has. ok is false elsewhere, as
// in an end tag.
func TagNameAt(line string, col int) (from, to int, ok bool) {
	from = min(col, len(line))
	for from > 0 && nameByte(line[from-1]) {
		from--
	}
	return from, nameEnd(line, from), from > 0 && line[from-1] == '<'
}

// HasTags reports a language whose tags TagMarks reads.
func HasTags(lang string) bool { return hosts[lang] != nil || lang == "tsx" || lang == "javascript" }

// TagMarks are the tags of lines, a file in lang, in their order: of a host
// language its template's, of one with JSX the JSX's.
func TagMarks(lang string, lines []string) []TagMark {
	if h := hosts[lang]; h != nil {
		f := &findings{wantMarks: true}
		h.scan(h.start(), lineSlice(lines), 0, len(lines), f)
		return f.marks
	}
	if !HasTags(lang) {
		return nil
	}
	return jsxMarks(lines)
}

// TagPairs is the end tag of each start tag in marks (-1: none), by index.
// An end tag ends the nearest open tag of its name; those open inside it
// have none.
func TagPairs(marks []TagMark) []int {
	pairs := make([]int, len(marks))
	var open []int
	for i, t := range marks {
		pairs[i] = -1
		switch {
		case t.Alone:
		case !t.Closing:
			open = append(open, i)
		default:
			for k := len(open) - 1; k >= 0; k-- {
				if marks[open[k]].Name == t.Name {
					pairs[open[k]], open = i, open[:k]
					break
				}
			}
		}
	}
	return pairs
}

// OpenTags are the start tags around pos, by index, the outermost first.
func OpenTags(marks []TagMark, pos buffer.Pos) []int {
	var open []int
	for i, t := range marks {
		switch {
		case !t.At.Less(pos):
			return open
		case t.Alone:
		case !t.Closing:
			open = append(open, i)
		default:
			for k := len(open) - 1; k >= 0; k-- {
				if marks[open[k]].Name == t.Name {
					open = open[:k]
					break
				}
			}
		}
	}
	return open
}

// NeedsEnd reports whether the start tag i of marks lacks its end tag: none
// is there, or the one there is that of a tag of the same name around it.
func NeedsEnd(marks []TagMark, pairs []int, i int) bool {
	if marks[i].Closing || marks[i].Alone {
		return false
	}
	if pairs[i] < 0 {
		return true
	}
	for _, k := range OpenTags(marks, marks[i].At) {
		if marks[k].Name == marks[i].Name && pairs[k] < 0 {
			return true
		}
	}
	return false
}

// jsxMode is what the reader of JSX is in.
type jsxMode uint8

const (
	jsxCode     jsxMode = iota // code: the file's, or in braces
	jsxTemplate                // a template literal
	jsxTag                     // a tag, after its name
	jsxText                    // an element's content
)

type jsxFrame struct {
	mode jsxMode
	mark int // jsxTag, jsxText: the tag
}

// jsxMarks reads code for its JSX, a character at a time and without a
// tree: what is being typed does not parse. A "<" begins a tag where an
// expression may begin, not after a value (a comparison, a type's
// arguments), nor as a function's type parameters.
func jsxMarks(lines []string) []TagMark {
	src := strings.Join(lines, "\n")
	starts := make([]int, len(lines))
	for i, at := 0, 0; i < len(lines); i++ {
		starts[i] = at
		at += len(lines[i]) + 1
	}
	pos := func(at int) buffer.Pos {
		line := sort.SearchInts(starts, at+1) - 1
		return buffer.Pos{Line: line, Col: at - starts[line]}
	}
	var marks []TagMark
	stack := []jsxFrame{{mode: jsxCode}}
	push := func(m jsxMode, mark int) { stack = append(stack, jsxFrame{m, mark}) }
	pop := func() {
		if len(stack) > 1 {
			stack = stack[:len(stack)-1]
		}
	}
	// startTag reads the start tag whose "<" is at i, and what comes next.
	startTag := func(i int) int {
		if src[i+1] == '>' {
			marks = append(marks, TagMark{At: pos(i + 1), End: pos(i + 2), Done: true})
			push(jsxText, len(marks)-1)
			return i + 2
		}
		end := nameEnd(src, i+1)
		marks = append(marks, TagMark{Name: src[i+1 : end], At: pos(i + 1), Alone: voidTags[src[i+1:end]]})
		if end < len(src) && src[end] == '<' { // <List<string> items={…}>
			end = typeArgumentsEnd(src, end)
		}
		push(jsxTag, len(marks)-1)
		return end
	}
	value := false // code: a value, or a name, comes before
	for i := 0; i < len(src); {
		c, top := src[i], stack[len(stack)-1]
		rest := src[i:]
		switch top.mode {
		case jsxTemplate:
			switch {
			case c == '\\':
				i++
			case c == '`':
				pop()
				value = true
			case strings.HasPrefix(rest, "${"):
				push(jsxCode, 0)
				value = false
				i++
			}
			i++
		case jsxTag:
			switch {
			case strings.HasPrefix(rest, "/>"):
				t := &marks[top.mark]
				t.End, t.Done, t.Alone = pos(i+2), true, true
				pop()
				value = true
				i += 2
			case c == '>':
				t := &marks[top.mark]
				t.End, t.Done = pos(i+1), true
				pop()
				if t.Alone {
					value = true
				} else {
					push(jsxText, top.mark)
				}
				i++
			case c == '"' || c == '\'':
				end := strings.IndexByte(src[i+1:], c)
				if end < 0 {
					return marks
				}
				i += end + 2
			case c == '{':
				push(jsxCode, 0)
				value = false
				i++
			case c == '<' && (startsTag(rest) || strings.HasPrefix(rest, "<>")): // the tag before it was not finished
				pop()
				push(jsxText, top.mark)
			case c == '}' || c == ')' || c == ';': // nor here
				pop()
				value = true
			default:
				i++
			}
		case jsxText:
			switch {
			case strings.HasPrefix(rest, "</"):
				end := nameEnd(src, i+2)
				t := TagMark{Name: src[i+2 : end], At: pos(i + 2), Closing: true}
				if after := len(src[end:]) - len(strings.TrimLeft(src[end:], " \t\n")); end+after < len(src) && src[end+after] == '>' {
					t.End, t.Done = pos(end+after+1), true
					end += after + 1
				}
				marks = append(marks, t)
				for k := len(stack) - 1; k > 0 && stack[k].mode == jsxText; k-- {
					if marks[stack[k].mark].Name == t.Name {
						stack = stack[:k]
						break
					}
				}
				value = true
				i = end
			case c == '<' && len(rest) > 1 && (letter(rest[1]) || rest[1] == '>'):
				i = startTag(i)
			case c == '{':
				push(jsxCode, 0)
				value = false
				i++
			case c == '}': // of the code around an element without its end
				for len(stack) > 1 && stack[len(stack)-1].mode != jsxCode {
					pop()
				}
			default:
				i++
			}
		case jsxCode:
			switch {
			case c == ' ' || c == '\t' || c == '\n' || c == '\r':
				i++
			case strings.HasPrefix(rest, "//"):
				i += cutOr(rest, "\n", len(rest))
			case strings.HasPrefix(rest, "/*"):
				i += min(cutOr(rest, "*/", len(rest))+2, len(rest))
			case c == '"' || c == '\'':
				i += quotedEnd(rest)
				value = true
			case c == '`':
				push(jsxTemplate, 0)
				i++
			case c == '/' && !value:
				i += regexpEnd(rest)
				value = true
			case c == '{':
				push(jsxCode, 0)
				value = false
				i++
			case c == '}':
				pop()
				value = stack[len(stack)-1].mode != jsxCode // a block's end, or an object's: "<" after either is no comparison
				i++
			case c == '<' && !value && startsJSX(src, i):
				i = startTag(i)
			case c == ')' || c == ']':
				value = true
				i++
			case nameByte(c) && c != ':' && c != '.' && c != '-' || c == '$':
				end := i
				for end < len(src) && (nameByte(src[end]) && strings.IndexByte(":.-", src[end]) < 0 || src[end] == '$') {
					end++
				}
				value = !beforeValue[src[i:end]]
				i = end
			default:
				value = false
				i++
			}
		}
	}
	return marks
}

// beforeValue are the words an expression follows.
var beforeValue = map[string]bool{"return": true, "default": true, "yield": true, "await": true, "case": true, "else": true, "do": true, "typeof": true, "void": true, "in": true, "of": true}

// startsJSX reports whether the "<" at i, where an expression may begin,
// begins a tag rather than type parameters.
func startsJSX(src string, i int) bool {
	rest := src[i:]
	if strings.HasPrefix(rest, "<>") {
		return true
	}
	if len(rest) < 2 || !letter(rest[1]) {
		return false
	}
	end := nameEnd(rest, 1)
	name, after := rest[1:end], strings.TrimLeft(rest[end:], " \t")
	if strings.HasPrefix(after, ",") || strings.HasPrefix(after, "=") || strings.HasPrefix(after, "extends ") {
		return false
	}
	if strings.HasPrefix(after, ">") && typeParameter(name) {
		return false
	}
	line := strings.TrimLeft(src[strings.LastIndexByte(src[:i], '\n')+1:i], " \t")
	line = strings.TrimPrefix(strings.TrimPrefix(line, "export "), "declare ")
	return !strings.HasPrefix(line, "type ")
}

// typeParameter reports a name as type parameters have: T, K2, TValue.
func typeParameter(name string) bool {
	upper := func(c byte) bool { return c >= 'A' && c <= 'Z' }
	switch {
	case !upper(name[0]):
		return false
	case len(name) == 1:
		return true
	case len(name) == 2 && name[1] >= '0' && name[1] <= '9':
		return true
	}
	return name[0] == 'T' && upper(name[1])
}

// typeArgumentsEnd is after the ">" that ends the type arguments at i, or i
// past the "<" when nothing does.
func typeArgumentsEnd(src string, i int) int {
	depth := 0
	for k := i; k < len(src) && src[k] != '\n'; k++ {
		switch src[k] {
		case '<':
			depth++
		case '>':
			if depth--; depth == 0 {
				return k + 1
			}
		}
	}
	return i + 1
}

// cutOr is where sep is in s, or n.
func cutOr(s, sep string, n int) int {
	if i := strings.Index(s, sep); i >= 0 {
		return i
	}
	return n
}

// quotedEnd is after the quote that ends the string s begins with, or its
// line's end.
func quotedEnd(s string) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\n':
			return i
		case s[0]:
			return i + 1
		}
	}
	return len(s)
}

// regexpEnd is after the regular expression s begins with, or after its "/"
// when it does not end on its line.
func regexpEnd(s string) int {
	class := false
	for i := 1; i < len(s) && s[i] != '\n'; i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				return i + 1
			}
		}
	}
	return 1
}
