package app

import (
	"fmt"
	"image/color"
	"slices"
	"sort"
	"strings"

	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
)

// diagnostic is one problem on one line of a file, in byte columns of that
// line at the version the server computed it for (from == to: a problem at
// a point, marked in the gutter only).
type diagnostic struct {
	line     int
	from, to int
	severity lsp.Severity
	message  string
	src      lsp.Diagnostic // as the server published it, for code actions
	source   string
	code     string
	origin   string // who found it: "" a server's publish, else pulls or a linter (setFrom)
}

// sameAs reports e as the same problem in the same place.
func (d diagnostic) sameAs(e diagnostic) bool {
	return d.line == e.line && d.from == e.from && d.to == e.to && d.severity == e.severity &&
		d.message == e.message && d.source == e.source && d.code == e.code && d.origin == e.origin
}

// diagnostics is a file's problems for one version of its text, in line
// order. They move with edits to the lines after them and stay on the lines
// edited until the server publishes again, so typing does not blink them.
type diagnostics struct {
	items    []diagnostic
	version  int32
	answered bool   // the server has published for the file at least once
	heard    int32  // the last version of the text the server has said anything of
	awaited  int32  // one it had said nothing of for unheardAfter
	changes  uint64 // counts changes to items, for the Problems window's memo
}

// heardOf reports that the server is not long behind f's text: what it said
// is of the text shown, or will be in a moment.
func (f *openFile) heardOf() bool { return f.diagnostics.heard >= f.diagnostics.awaited }

// hears notes that the server has said something of version.
func (d *diagnostics) hears(version int32) { d.heard = max(d.heard, version) }

// set shows items as computed for text at version, in the text's columns,
// in place of the server's last publish.
func (d *diagnostics) set(items []lsp.Diagnostic, text buffer.Text, version int32) {
	d.setFrom("", items, text, version)
}

// setFrom shows items origin found in text at version in place of what it
// found before; what others found stays.
func (d *diagnostics) setFrom(origin string, items []lsp.Diagnostic, text buffer.Text, version int32) {
	d.version, d.answered = version, true
	d.replace(origin, items, text)
}

// replace shows items in place of what origin found before, leaving the
// version and whether the server answered as they are (a linter's).
func (d *diagnostics) replace(origin string, items []lsp.Diagnostic, text buffer.Text) {
	d.items = slices.DeleteFunc(d.items, func(item diagnostic) bool { return item.origin == origin })
	d.changes++
	for _, item := range items {
		line := int(item.Range.Start.Line)
		if line >= text.Lines() {
			continue
		}
		l := text.Line(line)
		from := lsp.ByteColumn(l, item.Range.Start.Character)
		var to int
		if item.Range.End.Line == item.Range.Start.Line {
			to = lsp.ByteColumn(l, item.Range.End.Character)
		} else {
			to = len(l) // a multi-line problem: its first line, to the end
		}
		d.items = append(d.items, diagnostic{line: line, from: from, to: to, severity: item.Severity, message: item.Message, src: item, source: item.Source, code: item.Code, origin: origin})
	}
	sort.SliceStable(d.items, func(i, j int) bool {
		a, b := d.items[i], d.items[j]
		return a.line < b.line || a.line == b.line && a.from < b.from
	})
}

// leave drops what origin found, and what was found under it.
func (d *diagnostics) leave(origin string) {
	n := len(d.items)
	d.items = slices.DeleteFunc(d.items, func(item diagnostic) bool { return strings.HasPrefix(item.origin, origin) })
	if len(d.items) != n {
		d.changes++
	}
}

// edit follows a change of the text: problems stay with their lines, also
// with one rewritten; those of a line that is gone go.
func (d *diagnostics) edit(hs editor.Hunks) {
	if len(hs) == 0 || len(d.items) == 0 {
		return
	}
	out, moved := d.items[:0], false
	for _, item := range d.items {
		at, fate := hs.At(item.line)
		moved = moved || at != item.line || fate == editor.Gone
		if item.line = at; fate != editor.Gone {
			out = append(out, item)
		}
	}
	d.items = out
	if moved {
		d.changes++
	}
}

// line is the problems on line i.
func (d *diagnostics) line(i int) []diagnostic {
	lo := sort.Search(len(d.items), func(k int) bool { return d.items[k].line >= i })
	hi := lo
	for hi < len(d.items) && d.items[hi].line == i {
		hi++
	}
	return d.items[lo:hi]
}

// mark is the strongest problem on line i, if any.
func (d *diagnostics) mark(i int) (lsp.Severity, bool) {
	items := d.line(i)
	if len(items) == 0 {
		return 0, false
	}
	worst := items[0].severity
	for _, item := range items[1:] {
		if item.severity < worst {
			worst = item.severity
		}
	}
	return worst, true
}

// covering is the problem covering byte column col of line i.
func (d *diagnostics) covering(i, col int) (diagnostic, bool) {
	for _, item := range d.line(i) {
		if col >= item.from && col <= item.to {
			return item, true
		}
	}
	return diagnostic{}, false
}

// at is the problem covering byte column col of line i, else the first on
// the line.
func (d *diagnostics) at(i, col int) (diagnostic, bool) {
	if item, ok := d.covering(i, col); ok {
		return item, true
	}
	if items := d.line(i); len(items) > 0 {
		return items[0], true
	}
	return diagnostic{}, false
}

// severities is how each diagnostic severity looks and is counted: its
// theme color (underline, gutter mark and status bar alike) and the noun
// the status bar counts it by, strongest first. Every other place reads it.
var severities = []struct {
	severity lsp.Severity
	color    layout.TextColor
	noun     string
	icon     layout.IconName // its mark beside a count or a row
	tone     kit.Tone        // a count's badge
}{
	{lsp.SeverityError, layout.ColorDanger, "error", layout.IconError, kit.ToneDanger},
	{lsp.SeverityWarning, layout.ColorWarning, "warning", layout.IconWarning, kit.ToneWarning},
	{lsp.SeverityInformation, layout.ColorInfo, "note", layout.IconInfo, kit.ToneInfo},
	{lsp.SeverityHint, layout.ColorSecondary, "hint", layout.IconCircle, kit.ToneNeutral},
}

// severityAt is severity's row of the table (a hint's for one the protocol
// does not name).
func severityAt(severity lsp.Severity) int {
	for i, row := range severities {
		if row.severity == severity {
			return i
		}
	}
	return len(severities) - 1
}

// severityColor is the theme text color of a diagnostic severity.
func severityColor(severity lsp.Severity) layout.TextColor {
	return severities[severityAt(severity)].color
}

// severityInk is that color in palette p.
func severityInk(p *theme.Palette, severity lsp.Severity) color.Color {
	return layout.TextColorOf(p, layout.TextStyle{Color: severityColor(severity)})
}

// level is the item's severity (a problem's too, which embeds it).
func (d diagnostic) level() lsp.Severity { return d.severity }

// severityCounts is how many items of all groups there are of each
// severity, in the severities table's order: a file's diagnostics, the
// Problems window's.
func severityCounts[T interface{ level() lsp.Severity }](groups ...[]T) []int {
	counts := make([]int, len(severities))
	for _, items := range groups {
		for _, item := range items {
			counts[severityAt(item.level())]++
		}
	}
	return counts
}

// problemsCount is "no problems", "1 error", "2 errors, 1 warning"…
func problemsCount(items []diagnostic) string {
	return countsText(severityCounts(items))
}

// countsText says counts (severityCounts) in words.
func countsText(counts []int) string {
	var parts []string
	for i, n := range counts {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, severities[i].noun+plural(n)))
		}
	}
	if len(parts) == 0 {
		return "no problems"
	}
	return strings.Join(parts, ", ")
}

// strongest is the lowest severity among the items (0: none).
func strongest(items []diagnostic) lsp.Severity {
	worst := lsp.Severity(0)
	for _, item := range items {
		if worst == 0 || item.severity < worst {
			worst = item.severity
		}
	}
	return worst
}

// semanticTokens is what a server said about a file's identifiers, as
// spans by line for the version they were asked for, and the line ranges
// it answered. Edits move both; the lines an edit replaced lose their
// coverage, so they are asked for again.
type semanticTokens struct {
	version int32
	lines   map[int][]syntax.Span
	covered [][2]int // sorted, disjoint [first, end)
	pending bool     // a request for more is out
}

// uncovered is the first part of lines [first, end) with no answer (ok is
// false when all of it is covered).
func (t *semanticTokens) uncovered(first, end int) ([2]int, bool) {
	at := first
	for _, c := range t.covered {
		if c[1] <= at {
			continue
		}
		if c[0] >= end {
			break
		}
		if c[0] > at {
			return [2]int{at, min(c[0], end)}, true
		}
		if at = c[1]; at >= end {
			return [2]int{}, false
		}
	}
	if at < end {
		return [2]int{at, end}, true
	}
	return [2]int{}, false
}

// outdated has the tokens asked for again; they show until then.
func (t *semanticTokens) outdated() { t.covered = nil }

// merge shows tokens as the answer for lines [first, end) of version.
func (t *semanticTokens) merge(tokens []lsp.Token, text buffer.Text, first, end int, version int32) {
	if t.lines == nil {
		t.lines = map[int][]syntax.Span{}
	}
	if t.version != version {
		clear(t.lines)
		t.covered = t.covered[:0]
		t.version = version
	}
	for line := first; line < end; line++ {
		delete(t.lines, line)
	}
	for line, spans := range lsp.Spans(tokens, text) {
		if line >= first && line < end {
			t.lines[line] = spans
		}
	}
	t.covered = append(t.covered, [2]int{first, end})
	sort.Slice(t.covered, func(i, j int) bool { return t.covered[i][0] < t.covered[j][0] })
	merged := t.covered[:1]
	for _, c := range t.covered[1:] {
		if last := &merged[len(merged)-1]; c[0] <= last[1] {
			last[1] = max(last[1], c[1])
		} else {
			merged = append(merged, c)
		}
	}
	t.covered = merged
}

// edit follows a change of the text: spans move with their lines, those on
// a line it replaced are dropped, as is the coverage of it.
func (t *semanticTokens) edit(hs editor.Hunks) {
	if len(hs) == 0 {
		return
	}
	lines := map[int][]syntax.Span{}
	for line, spans := range t.lines {
		if at, fate := hs.At(line); fate == editor.Kept {
			lines[at] = spans
		}
	}
	t.lines = lines
	var covered [][2]int
	for _, c := range t.covered {
		covered = append(covered, hs.Unchanged(c[0], c[1])...)
	}
	t.covered = covered
}

// line is the spans on line i.
func (t *semanticTokens) line(i int) []syntax.Span { return t.lines[i] }

// over layers line i's tokens over the grammar's spans base: the server's
// kinds win where they are more specific. A plain variable is the one kind
// that is not: a grammar that calls the identifier a property, a parameter
// or anything else knows more (gopls, for one, reports fields and
// receivers as variables).
func (t *semanticTokens) over(base []syntax.Span, i int) []syntax.Span {
	tokens := t.lines[i]
	if len(tokens) == 0 {
		return base
	}
	kept := make([]syntax.Span, 0, len(tokens))
	for _, tok := range tokens {
		if tok.Kind != syntax.KindVariable || !spansCover(base, tok) {
			kept = append(kept, tok)
		}
	}
	return syntax.Overlay(base, kept)
}

// spansCover reports whether a span of base with a kind of its own
// overlaps tok.
func spansCover(base []syntax.Span, tok syntax.Span) bool {
	for _, b := range base {
		if b.Start < tok.End && tok.Start < b.End && b.Kind != syntax.KindNone && b.Kind != syntax.KindVariable {
			return true
		}
	}
	return false
}
