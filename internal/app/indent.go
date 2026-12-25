package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/codestyle"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
)

// What one level of indentation is in a file: indentOf, for Enter, Tab,
// ⇧Tab, a paste, templates, the guides and what a server formats by. The
// choice made for the file in the status bar goes first; then what its
// language allows (Go has tabs), what its own lines do, what the project
// says (internal/codestyle, read with the file and looked at again with the
// disk), and the settings.

const (
	idIndentStatus  = "status.indent"
	idIndentPanel   = "indent.panel"
	idIndentAnchor  = "indent.anchor" // under the header, as every picker
	indentRowPrefix = "indent:"

	// indentLines are the lines a file's own indentation is looked for in.
	indentLinesRead = 1000
	// indentStepMax is the most columns a step between lines counts as a level.
	indentStepMax = 8
	// indentTab stands for a tab among the levels in spaces (restore.Workspace.Indents).
	indentTab = 0
)

// ownIndent is what the lines of a text do, kept for its version.
type ownIndent struct {
	known   bool
	version uint64
	lines   int
	lang    string
	unit    string // "": nothing to tell from
}

// followsStyle reports whether files and projects are asked before the settings.
func (s *State) followsStyle() bool { return !s.settings.cfg.Editor.NoProjectStyle }

// styleOf is what the project says of f, nothing with that turned off.
func (s *State) styleOf(f *openFile) codestyle.Style {
	if f == nil || !s.followsStyle() {
		return codestyle.Style{}
	}
	return f.style
}

// tabsOf is f's tab stops: the project's, else the settings'.
func (s *State) tabsOf(f *openFile) editor.Tabs { return s.tabsBy(s.styleOf(f)) }

// tabsAt is tabsOf for the file at path wherever it is shown (a diff, a
// preview, a merge): an open one's, else by st, what the project said of it
// as it was read.
func (s *State) tabsAt(path string, st codestyle.Style) editor.Tabs {
	if f := s.files[path]; f.ready() {
		return s.tabsOf(f)
	}
	return s.tabsBy(st)
}

func (s *State) tabsBy(st codestyle.Style) editor.Tabs {
	if n := st.TabWidth; n > 0 && s.followsStyle() {
		return editor.Tabs(n)
	}
	return s.tabStops()
}

// setStyle is f's project saying st of it.
func (s *State) setStyle(f *openFile, st codestyle.Style) {
	if f.style == st {
		return
	}
	f.style = st
	if t := s.tabsOf(f); f.doc.Tabs() != t {
		f.doc.SetTabs(t)
		s.wraps = &wrapCache{}
		s.wrapChanged()
	}
}

// indentOf is one level of indentation in f: a tab, or its spaces.
func (s *State) indentOf(f *openFile) string {
	if n, ok := s.restore.indents[f.path]; ok {
		return indentUnitOf(n)
	}
	return s.detectedIndent(f)
}

// detectedIndent is indentOf without a choice made for the file.
func (s *State) detectedIndent(f *openFile) string {
	return s.indentBy(f.lang, f.style, f.ownIndent)
}

// indentBy is one level in a file in lang whose own lines do as own says
// ("": nothing) and of which the project says st.
func (s *State) indentBy(lang string, st codestyle.Style, own func() string) string {
	set := "\t"
	if s.settings.cfg.Editor.SpacesForTab {
		set = strings.Repeat(" ", s.tabStops().Width())
	}
	if !s.followsStyle() {
		return set
	}
	level := described(lang).Indent
	if level.TabsOnly {
		return "\t"
	}
	if own := own(); own != "" {
		return own
	}
	switch {
	case st.Indent == codestyle.Tabs:
		return "\t"
	case st.Indent == codestyle.Spaces && st.Size > 0:
		return strings.Repeat(" ", st.Size)
	case st.Indent == codestyle.Spaces:
		return strings.Repeat(" ", s.tabStops().Width())
	case set != "\t" && st.Size > 0:
		return strings.Repeat(" ", st.Size)
	case set == "\t" && level.Spaces > 0:
		return strings.Repeat(" ", level.Spaces)
	}
	return set
}

// indentAt is a level more on a line indented by base: the file's, or the
// line's own kind where that is the other one.
func (s *State) indentAt(f *openFile, base string) string {
	unit := s.indentOf(f)
	switch {
	case strings.HasPrefix(base, "\t"):
		return "\t"
	case strings.HasPrefix(base, " ") && unit == "\t":
		return strings.Repeat(" ", s.tabsOf(f).Width())
	}
	return unit
}

// indentAtPos is indentAt for the line pos is on, as far as pos.
func (s *State) indentAtPos(f *openFile, pos buffer.Pos) string {
	return s.indentAt(f, editor.Indent(f.doc.Text().Line(pos.Line), pos.Col))
}

// formatQuery asks a server to format f, indented as f is.
func (s *State) formatQuery(f *openFile) lsp.DocumentQuery {
	unit := s.indentOf(f)
	return lsp.DocumentQuery{URI: s.fileURI(f.path), Version: f.lspVersion, TabSize: uint32(indentWidth(unit, s.tabsOf(f))), InsertSpaces: unit != "\t", Lines: uint32(f.doc.Lines())}
}

func indentUnitOf(n int) string {
	if n == indentTab {
		return "\t"
	}
	return strings.Repeat(" ", n)
}

// indentLabel is a level as the status bar and its list say it.
func indentLabel(unit string) string {
	if unit == "\t" {
		return "Tabs"
	}
	return strconv.Itoa(len(unit)) + " " + pluralWord(len(unit), "space", "spaces")
}

// ownIndent is fileIndentUnit of f's text, read once for each version.
func (f *openFile) ownIndent() string {
	o := &f.own
	if v, n := f.doc.Version(), f.doc.Lines(); !o.known || o.version != v || o.lines != n || o.lang != f.lang {
		*o = ownIndent{known: true, version: v, lines: n, lang: f.lang, unit: fileIndentUnit(f.doc.Text(), f.lang)}
	}
	return o.unit
}

// fileIndentUnit is the level the lines of doc are indented by, "" when
// they do not say. Tabs, when as many lines begin with one as with spaces;
// else the step most lines take after one that opens a block, or, without
// any, after any line that does not plainly go on in the next. Comments
// are left out: the lines of a block one begin with a space of their own.
func fileIndentUnit(doc buffer.Text, lang string) string {
	comment, _ := syntax.LineComment(lang)
	tabs, spaces := 0, 0
	var opened, other [indentStepMax + 1]int // lines by the step they take
	prev, before := 0, ""                    // the last line of code: its indentation, and it
	until := ""                              // what ends the block comment the line is in
	for i := range min(doc.Lines(), indentLinesRead) {
		line := doc.Line(i)
		code := strings.TrimSpace(line)
		if until != "" {
			if strings.Contains(code, until) {
				until = ""
			}
			continue
		}
		for _, block := range [][2]string{{"/*", "*/"}, {"<!--", "-->"}} {
			if rest, ok := strings.CutPrefix(code, block[0]); ok {
				if !strings.Contains(rest, block[1]) {
					until = block[1]
				}
				code = "" // code after a comment on its line is as rare as it is unclear
			}
		}
		if code == "" || comment != "" && strings.HasPrefix(code, comment) || strings.HasPrefix(code, "//") {
			continue
		}
		indent := editor.Indent(line, len(line))
		switch {
		case strings.HasPrefix(indent, "\t"):
			tabs++
		case indent != "":
			spaces++
		}
		if step := len(indent) - prev; step > 0 && step <= indentStepMax && strings.Trim(indent, " ") == "" {
			if opensLevel(before) {
				opened[step]++
			} else if step > 1 && !goesOn(before, code) {
				other[step]++
			}
		}
		prev, before = len(indent), code
	}
	if tabs > 0 && tabs >= spaces {
		return "\t"
	}
	for _, steps := range [][indentStepMax + 1]int{opened, other} {
		if n := slices.Index(steps[:], slices.Max(steps[:])); n > 0 { // the least of those as common
			return strings.Repeat(" ", n)
		}
	}
	return ""
}

// opensLevel reports whether the line after code belongs a level in: it
// ends in a bracket, a tag or a colon. An arrow and a parenthesis may be
// followed by a line set in further.
func opensLevel(code string) bool {
	if code == "" || strings.HasSuffix(code, "=>") || strings.HasSuffix(code, "->") {
		return false
	}
	return strings.ContainsRune("{[:>", rune(code[len(code)-1]))
}

// goesOn reports a line that is the rest of the one before it, which may
// be set in by any amount.
func goesOn(before, code string) bool {
	return before == "" || strings.ContainsRune(",=+-*/&|?<.\\", rune(before[len(before)-1])) || strings.ContainsRune(".?:&|+-*/=", rune(code[0]))
}

// reindentText is text, whose lines go in by from, going in by to.
func reindentText(text, from, to string) string {
	if from == "" || from == to {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		indent := editor.Indent(line, len(line))
		n := 0
		for strings.HasPrefix(indent[n*len(from):], from) {
			n++
		}
		lines[i] = strings.Repeat(to, n) + line[n*len(from):]
	}
	return strings.Join(lines, "\n")
}

// indentPicker is the list of levels to choose from for the file shown.
type indentPicker struct {
	open  bool
	path  string
	items []indentItem
	listScroll
}

// indentItem is one choice: columns of spaces, a tab (indentTab), or what
// is found without one (detect).
type indentItem struct {
	n      int
	detect bool
}

func (s *State) openIndent() {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	s.closeOverlay()
	q := indentPicker{open: true, path: f.path}
	sizes := []int{2, 4, 8}
	n := indentTab
	if unit := s.indentOf(f.openFile); unit != "\t" {
		n = len(unit)
	}
	if n != indentTab && !slices.Contains(sizes, n) {
		sizes = append(sizes, n)
		slices.Sort(sizes)
	}
	q.items = []indentItem{{detect: true}, {n: indentTab}}
	for _, size := range sizes {
		q.items = append(q.items, indentItem{n: size})
	}
	if _, chosen := s.restore.indents[f.path]; chosen {
		q.cursor = slices.Index(q.items, indentItem{n: n})
	}
	s.indent = q
}

func (s *State) closeIndent() { s.indent = indentPicker{} }

func (s *State) indentKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	q := &s.indent
	switch {
	case k.Key == flatte.KeyEnter && k.Mod == 0:
		s.chooseIndent(q.cursor, fx)
	case k.Key == flatte.KeyHome:
		q.move(-len(q.items), len(q.items))
	case k.Key == flatte.KeyEnd:
		q.move(len(q.items), len(q.items))
	default:
		if n, ok := listStep(k, len(q.items)); ok {
			q.move(n, len(q.items))
			return
		}
		s.closeIndent() // Escape, or a key the list has no use for
	}
}

func (s *State) indentMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	if m.Action != flatte.MousePress || m.Button != flatte.MouseLeft {
		return
	}
	if i, ok := listRowOf(m.Target, indentRowPrefix); ok {
		s.chooseIndent(i, fx)
	} else if m.Target != idIndentPanel {
		s.closeIndent()
	}
}

// chooseIndent makes the list's row i the level of its file. The text
// stays as it is: what is typed from now on follows.
func (s *State) chooseIndent(i int, fx flatte.Effects[State]) {
	q := s.indent
	s.closeIndent()
	if i < 0 || i >= len(q.items) || s.currentFile().path != q.path {
		return
	}
	if q.items[i].detect {
		delete(s.restore.indents, q.path)
	} else {
		if s.restore.indents == nil {
			s.restore.indents = map[string]int{}
		}
		s.restore.indents[q.path] = q.items[i].n
	}
	s.writeState(fx)
}

func (s *State) indentPanel(frameW int, g bool, _ *theme.Palette) layout.Node {
	q := &s.indent
	f := s.currentFile()
	n, chosen := s.restore.indents[q.path]
	var rows []kit.ListRow
	for i, item := range q.items {
		row := kit.ListRow{ID: indentRowPrefix + strconv.Itoa(i), Title: indentLabel(indentUnitOf(item.n)), Selected: i == q.cursor, Glyph: " "}
		if item.detect {
			row.Title = "Detect automatically"
			if f.ready() {
				row.Title += "  ·  " + indentLabel(s.detectedIndent(f.openFile))
			}
		}
		if item.detect && !chosen || !item.detect && chosen && item.n == n {
			row.Icon = layout.IconCheck
		}
		rows = append(rows, row)
	}
	return kit.Popover{ID: idIndentPanel, Anchor: idIndentAnchor, Width: pickerWidth(frameW, g), Rows: rows}.Layout()
}
