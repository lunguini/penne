package app

import (
	"sort"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

func multilineSelection(d *editor.View) bool {
	sels, _ := d.Sels()
	for _, sel := range sels {
		from, to := sel.Range()
		if from.Line < to.Line {
			return true
		}
	}
	return false
}

func selectedLines(d *editor.View) []int {
	seen := make(map[int]struct{})
	sels, _ := d.Sels()
	for _, sel := range sels {
		from, to := sel.Range()
		last := to.Line
		if from.Line < last && to.Col == 0 {
			last--
		}
		for line := from.Line; line <= last; line++ {
			seen[line] = struct{}{}
		}
	}
	lines := make([]int, 0, len(seen))
	for line := range seen {
		lines = append(lines, line)
	}
	sort.Ints(lines)
	return lines
}

func replaceLineRanges(d *editor.View, replacements []editor.Replacement) editor.Edit {
	matches := make([]editor.Match, len(replacements))
	texts := make([]string, len(replacements))
	for i, r := range replacements {
		matches[i] = editor.Match{From: r.From, To: r.To}
		texts[i] = r.Text
	}
	return d.ReplaceRanges(matches, texts, true)
}

// indentLines moves d's selected lines, f's, a level in or out; one with
// nothing on it stays empty.
func (s *State) indentLines(f *openFile, d *editor.View, outdent bool) editor.Edit {
	lines := selectedLines(d)
	unit := s.indentOf(f)
	width := indentWidth(unit, d.Tabs())
	replacements := make([]editor.Replacement, 0, len(lines))
	for _, lineNo := range lines {
		line := d.Line(lineNo)
		if line == "" && len(lines) > 1 {
			continue
		}
		if !outdent {
			replacements = append(replacements, editor.Replacement{
				From: buffer.Pos{Line: lineNo}, To: buffer.Pos{Line: lineNo}, Text: unit,
			})
			continue
		}
		remove := 0
		switch {
		case strings.HasPrefix(line, "\t"):
			remove = 1
		default:
			for remove < width && remove < len(line) && line[remove] == ' ' {
				remove++
			}
		}
		if remove > 0 {
			replacements = append(replacements, editor.Replacement{
				From: buffer.Pos{Line: lineNo}, To: buffer.Pos{Line: lineNo, Col: remove},
			})
		}
	}
	return replaceLineRanges(d, replacements)
}

func (s *State) toggleLineComment(fx flatte.Effects[State]) {
	f := s.currentFile()
	d := f.doc
	lines := selectedLines(d)
	if len(lines) == 0 {
		return
	}
	lang := f.lineLang(lines[0])
	prefix, ok := s.lineComment(lang)
	if !ok {
		open, close, ok := s.blockComment(lang)
		if !ok {
			s.notice = "No line comment syntax for " + lang + "."
			return
		}
		s.afterEdit(replaceLineRanges(d, wrapLines(d, lines, open, close)), fx)
		return
	}
	allCommented := len(lines) > 0
	for _, lineNo := range lines {
		line := d.Line(lineNo)
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if !strings.HasPrefix(line[indent:], prefix) {
			allCommented = false
			break
		}
	}
	replacements := make([]editor.Replacement, 0, len(lines))
	for _, lineNo := range lines {
		line := d.Line(lineNo)
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		from := buffer.Pos{Line: lineNo, Col: indent}
		if allCommented {
			to := buffer.Pos{Line: lineNo, Col: indent + len(prefix)}
			if strings.HasPrefix(line[to.Col:], " ") {
				to.Col++
			}
			replacements = append(replacements, editor.Replacement{From: from, To: to})
			continue
		}
		text := prefix
		if indent < len(line) {
			text += " "
		}
		replacements = append(replacements, editor.Replacement{From: from, To: from, Text: text})
	}
	s.afterEdit(replaceLineRanges(d, replacements), fx)
}

// wrapLines is toggling line comments where the language has only block
// ones (CSS, markup): each line that is not blank in one of its own, or out
// of it when all are.
func wrapLines(d *editor.View, lines []int, open, close string) []editor.Replacement {
	type content struct{ line, from, to int }
	var in, out []content // the lines in a comment, and those not
	for _, line := range lines {
		text := d.Line(line)
		c := content{line, len(text) - len(strings.TrimLeft(text, " \t")), len(strings.TrimRight(text, " \t"))}
		switch {
		case c.from >= c.to && len(lines) > 1:
		case c.from < c.to && c.to-c.from >= len(open)+len(close) && strings.HasPrefix(text[c.from:], open) && strings.HasSuffix(text[:c.to], close):
			in = append(in, c)
		default:
			c.to = max(c.from, c.to)
			out = append(out, c)
		}
	}
	at := func(line, from, to int, text string) editor.Replacement {
		return editor.Replacement{From: buffer.Pos{Line: line, Col: from}, To: buffer.Pos{Line: line, Col: to}, Text: text}
	}
	var reps []editor.Replacement
	for _, c := range out {
		reps = append(reps, at(c.line, c.from, c.from, open+" "), at(c.line, c.to, c.to, " "+close))
	}
	if len(out) > 0 {
		return reps
	}
	for _, c := range in {
		text := d.Line(c.line)
		from, to := c.from+len(open), c.to-len(close)
		if from < to && text[from] == ' ' {
			from++
		}
		if from < to && text[to-1] == ' ' {
			to--
		}
		reps = append(reps, at(c.line, c.from, from, ""), at(c.line, to, c.to, ""))
	}
	return reps
}
