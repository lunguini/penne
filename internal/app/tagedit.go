package app

import (
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/syntax"
)

// Tags as they are typed, in Vue, HTML, Svelte, Astro and JSX: the ">" of a
// start tag adds its end tag, "</" writes the open tag's name, Enter after
// a start tag goes a level in, and a start tag's name typed anew changes
// its end tag's. What the tags are is syntax.TagMarks, read from the text
// as it is: a server or a tree is behind while one types.

// tagCarets is the most carets tags are closed at: each reads the file.
const tagCarets = 16

// tagsAt are the tags of the markup pos (a caret) is in: the template's of
// a file that is one, or the JSX's of the code there.
func (s *State) tagsAt(f *openFile, doc buffer.Text, pos buffer.Pos) []syntax.TagMark {
	if !s.syntaxOn(f) || doc.Len() > literalBytes {
		return nil
	}
	holds := syntax.Holds(f.lang)
	if !holds && !syntax.HasTags(f.lang) {
		return nil
	}
	lines := doc.LinesRange(nil, 0, doc.Lines())
	if holds {
		// The nested range that starts at pos is not the caret's yet: the
		// tag before it has just been typed.
		if n, ok := syntax.NestedIn(f.lang, lines).At(pos); ok && n.Start.Less(pos) && syntax.HasTags(n.Lang) {
			return syntax.TagMarks(n.Lang, nestedLines(lines, 0, n))
		}
	}
	return syntax.TagMarks(f.lang, lines)
}

// tagEndingAt is the start tag of marks whose ">" is just before pos, by
// index, or -1.
func tagEndingAt(marks []syntax.TagMark, pos buffer.Pos) int {
	for i, m := range marks {
		if m.Done && m.End == pos && !m.Closing && !m.Alone {
			return i
		}
	}
	return -1
}

// closeTags writes what r, just typed at d's carets, calls for: the end tag
// after a start tag's ">", or the rest of an end tag after "</". It is an
// undo step of its own, so that one Undo leaves what was typed.
func (s *State) closeTags(f *openFile, d *editor.View, r rune, fx flatte.Effects[State]) {
	if r != '>' && r != '/' || !s.autoClose() {
		return
	}
	sels, _ := d.Sels()
	if len(sels) > tagCarets {
		return
	}
	doc := d.Text()
	reps := make([]editor.Replacement, len(sels))
	any, over := false, false
	for i, sel := range sels {
		reps[i] = editor.Replacement{From: sel.Cursor, To: sel.Cursor}
		if !sel.Empty() {
			return
		}
		line := doc.Line(sel.Cursor.Line)
		before, after := line[:sel.Cursor.Col], line[sel.Cursor.Col:]
		switch {
		case r == '>' && strings.HasSuffix(before, ">") && !strings.HasSuffix(before, "/>"):
			marks := s.tagsAt(f, doc, sel.Cursor)
			k := tagEndingAt(marks, sel.Cursor)
			if k < 0 {
				continue
			}
			end := "</" + marks[k].Name + ">"
			if !strings.HasPrefix(after, end) && syntax.NeedsEnd(marks, syntax.TagPairs(marks), k) {
				reps[i].Text, reps[i].Back, any = end, len(end), true
			}
		case r == '/' && strings.HasSuffix(before, "</"):
			name, ok := s.tagToEnd(f, doc, sel.Cursor, after)
			switch {
			case !ok:
			case strings.HasPrefix(after, "</"+name+">"): // it is there: go over it
				reps[i].From.Col -= len("</")
				reps[i].To.Col += len("</" + name + ">")
				reps[i].Text, any, over = "</"+name+">", true, true
			default:
				reps[i].Text, any = name+">", true
			}
		}
	}
	switch {
	case over:
		s.afterEdit(d.TypeEach(reps), fx)
	case any:
		s.afterEdit(d.ReplaceEach(reps, nil), fx)
	}
}

// tagToEnd is the name of the tag that "</" typed before pos ends: the
// nearest around it, when its end tag is what follows or is nowhere.
func (s *State) tagToEnd(f *openFile, doc buffer.Text, pos buffer.Pos, after string) (string, bool) {
	marks := s.tagsAt(f, doc, pos)
	typed := -1
	for i, m := range marks {
		if m.Closing && m.At == pos && m.Name == "" {
			typed = i
		}
	}
	if typed < 0 {
		return "", false // in a string, a script or a name
	}
	marks = append(marks[:typed:typed], marks[typed+1:]...)
	open := syntax.OpenTags(marks, pos)
	if len(open) == 0 {
		return "", false
	}
	k := open[len(open)-1]
	name := marks[k].Name
	return name, strings.HasPrefix(after, "</"+name+">") || syntax.NeedsEnd(marks, syntax.TagPairs(marks), k)
}

// tagBreak is Enter at from, after a start tag: the new line a level
// deeper than the line the tag starts on, and an end tag that follows at to
// on a line of its own. The blocks of a Vue file that are code are not set
// in.
func (s *State) tagBreak(f *openFile, doc buffer.Text, from, to buffer.Pos, unit func(base string) string) (editor.Replacement, bool) {
	line := doc.Line(from.Line)
	code := strings.TrimRight(line[:from.Col], " \t")
	if !s.smartIndent() || !strings.HasSuffix(code, ">") {
		return editor.Replacement{}, false
	}
	at := buffer.Pos{Line: from.Line, Col: len(code)}
	marks := s.tagsAt(f, doc, at)
	k := tagEndingAt(marks, at)
	if k < 0 {
		return editor.Replacement{}, false
	}
	m := marks[k]
	start := doc.Line(m.At.Line)
	base := editor.Indent(start, len(start))
	rep := editor.Replacement{From: from, To: to, Text: "\n" + base}
	if f.lang != "vue" || m.At.Col > 1 || m.Name == "template" {
		rep.Text += unit(base)
	}
	if strings.HasPrefix(doc.Line(to.Line)[to.Col:], "</"+m.Name) {
		rep.Text += "\n" + base
		rep.Back = 1 + len(base)
	}
	return rep, true
}

// tagLink is a start tag's name being changed and its end tag's, which
// follows: where both are in the text at version, so that a name emptied on
// the way is still known.
type tagLink struct {
	path         string
	version      uint64
	at, end      buffer.Pos // of the two names
	name         string
	lines, width int // the text's lines, and the length of the line at is on
}

// tagLinked is the link for an edit of f at d's caret or selection, when
// that is in the name of a start tag that has an end tag.
func (s *State) tagLinked(f *openFile, d *editor.View) (tagLink, bool) {
	sels, _ := d.Sels()
	if s.settings.cfg.Editor.NoTagRename || len(sels) != 1 || !f.ready() {
		return tagLink{}, false
	}
	a, b := sels[0].Range()
	line := d.Line(a.Line)
	from, to, ok := syntax.TagNameAt(line, a.Col)
	if !ok || a.Line != b.Line || b.Col > to {
		return tagLink{}, false
	}
	at := buffer.Pos{Line: a.Line, Col: from}
	if l := s.tagLink; l.path == f.path && l.version == d.Version() && l.at == at {
		return l, true
	}
	marks := s.tagsAt(f, d.Text(), a)
	for i, m := range marks {
		if m.At != at || m.Closing || m.Alone || !m.Done {
			continue
		}
		pairs := syntax.TagPairs(marks)
		if syntax.NeedsEnd(marks, pairs, i) {
			break // the end tag it would change is another's
		}
		return tagLink{path: f.path, version: d.Version(), at: at, end: marks[pairs[i]].At, name: m.Name, lines: d.Lines(), width: len(line)}, true
	}
	return tagLink{}, false
}

// linkingTags runs edit, an edit of f at d's caret, and has the end tag of a
// start tag whose name it changed follow, in the same undo step.
func (s *State) linkingTags(f *openFile, d *editor.View, fx flatte.Effects[State], edit func()) {
	l, ok := s.tagLinked(f, d)
	edit()
	if !ok || d.Version() == l.version {
		return
	}
	s.tagLink = tagLink{}
	if d.Lines() != l.lines {
		return
	}
	line := d.Line(l.at.Line)
	from, to, ok := syntax.TagNameAt(line, l.at.Col)
	if l.end.Line == l.at.Line {
		l.end.Col += len(line) - l.width
	}
	last := buffer.Pos{Line: l.end.Line, Col: l.end.Col + len(l.name)}
	if !ok || from != l.at.Col || last.Col > len(d.Line(last.Line)) || d.Text().Slice(l.end, last) != l.name {
		return
	}
	if name := line[from:to]; name != l.name {
		s.afterFileEdit(f, d.Also(l.end, last, name), fx)
		l.name = name
	}
	l.version, l.width = d.Version(), len(d.Line(l.at.Line))
	s.tagLink = l
}

// editsAtCaret reports a key that types or deletes.
func editsAtCaret(k flatte.KeyEvent) bool {
	return k.Key == flatte.KeyCharacter || k.Key == flatte.KeyBackspace || k.Key == flatte.KeyDelete
}
