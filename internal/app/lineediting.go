package app

import (
	"sort"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/syntax"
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

func (s *State) indentLines(d *editor.View, outdent bool) editor.Edit {
	lines := selectedLines(d)
	width := s.tabStops().Width()
	unit := "\t"
	if s.settings.cfg.Editor.SpacesForTab {
		unit = strings.Repeat(" ", width)
	}
	replacements := make([]editor.Replacement, 0, len(lines))
	for _, lineNo := range lines {
		line := d.Line(lineNo)
		if !outdent {
			replacements = append(replacements, editor.Replacement{
				From: buffer.Pos{Line: lineNo}, To: buffer.Pos{Line: lineNo}, Text: unit,
			})
			continue
		}
		if line == "" {
			continue
		}
		remove := 0
		switch line[0] {
		case '\t':
			remove = 1
		case ' ':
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
	prefix, ok := syntax.LineComment(f.lang)
	if !ok {
		s.notice = "No line comment syntax for " + f.lang + "."
		return
	}
	d := f.doc
	lines := selectedLines(d)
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
