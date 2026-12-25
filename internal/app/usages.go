package app

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/syntax"
)

// Find Usages shows a popover for the quick look; "Open in Pane" keeps the
// list in the pane Find in Files uses: the declaration apart, then the
// usages by file. The rows are a search's, so they fold, open and step as
// its results do (searchState.usages says what they are of); leaving them
// brings the pane's own search back.

const (
	idUsagesKeep  = "navigation.keep" // the popover's Open in Pane
	idUsagesClose = "search.usages.close"
	idUsagesVue   = "search.usages.vue" // the pane's word on .vue files no server looked in
)

// usageList is whose usages the Find in Files pane shows.
type usageList struct {
	name    string
	total   int // the usages found, the declaration not counted
	clipped bool
	unseen  int // the .vue files with the name that no server looked in
}

// The sections of a usages list, as rows' section keys.
const (
	usageDeclared = "\x00declaration"
	usageUsed     = "\x00usages"
)

// showUsages shows the usages r of name in the popover at at.
func (s *State) showUsages(name string, at buffer.Pos, r navigationResult) {
	declared, used := splitDeclaration(r)
	if len(used) == 0 && r.unseen == 0 {
		s.notice = "No usages of " + name + " found"
		return
	}
	total := max(r.total-len(declared), 0)
	targets := slices.Concat(declared, used)
	if r.unseen > 0 {
		targets = append(targets, navigationTarget{vue: true, label: unseenLabel(r.unseen)})
	}
	s.openNavigationPopup(navigationReferences, at, targets, total, r.clipped)
	s.navigation.name, s.navigation.declared, s.navigation.unseen = name, len(declared), r.unseen
	s.navigation.rows = nil
	last := ""
	for i, target := range s.navigation.targets {
		group := s.navigationLabel(target.path)
		if i < len(declared) {
			group = "Declaration"
		}
		if group != last && !target.vue {
			s.navigation.rows = append(s.navigation.rows, navigationRow{group: group, target: -1})
			last = group
		}
		s.navigation.rows = append(s.navigation.rows, navigationRow{target: i})
	}
	s.navigation.cursor = len(declared)
}

// splitDeclaration is r's targets that declare the name, and the others.
func splitDeclaration(r navigationResult) (declared, used []navigationTarget) {
	for _, t := range r.targets {
		is := false
		for _, d := range r.declared {
			is = is || t.path == d.path && t.line == d.line && t.col == d.col
		}
		if is {
			declared = append(declared, t)
		} else {
			used = append(used, t)
		}
	}
	return declared, used
}

// usagesHeader heads the popover of usages.
func (s *State) usagesHeader(n *navigationPopup) []layout.Node {
	count, listed := fmt.Sprintf("%d", n.total), len(n.targets)-n.declared
	if n.unseen > 0 {
		listed-- // the row that says so
	}
	if n.clipped {
		count = fmt.Sprintf("first %d of %d", listed, n.total)
	}
	title := []layout.Node{
		layout.Label{Text: "Usages of " + n.name + " · " + count, Style: layout.TextStyle{Role: layout.TextStrong}, Truncate: true},
		layout.NewSpacer(),
	}
	if n.total == 0 {
		return title
	}
	return append(title,
		layout.Button{NodeBase: layout.NodeBase{ID: idUsagesKeep, Tooltip: "Keep them in the Find in Files pane  " + applyKeys(s.inWindow()), Box: layout.Box{Round: true, Interactive: true}},
			Label: "Open in Pane", Style: subtle, Plain: true})
}

// keepUsages moves the popover's usages into the Find in Files pane, the
// one picked still picked.
func (s *State) keepUsages() {
	n, sr := s.navigation, &s.search
	if n == nil || n.kind != navigationReferences || n.total == 0 {
		return
	}
	if sr.job != nil {
		s.notice = "Still replacing in the pane"
		return
	}
	if sr.scope != nil {
		sr.scope.Cancel()
	}
	// The search's fields and toggles stay, for when the usages are left.
	*sr = searchState{query: sr.query, repl: sr.repl, include: sr.include, exclude: sr.exclude, opts: sr.opts, lines: sr.lines, sel: -1,
		usages: &usageList{name: n.name, total: n.total, clipped: n.clipped, unseen: n.unseen},
		done:   searchDone{ended: true, truncated: n.clipped, hits: n.total}}
	section, file := "", -1
	for i, t := range n.targets {
		if t.vue {
			continue // the pane's head says it
		}
		in, label := usageUsed, "Usages"
		if i < n.declared {
			in, label = usageDeclared, "Declaration"
		}
		if in != section {
			section, file = in, -1
			sr.rows = append(sr.rows, searchRow{kind: searchSection, section: in, label: label})
		}
		if file < 0 || sr.rows[file].path != t.path {
			file = len(sr.rows)
			sr.rows = append(sr.rows, searchRow{kind: searchFile, section: in, path: t.path, label: s.navigationLabel(t.path), disk: onDisk(s.rootAbs(), t.path)})
			if in == usageUsed {
				sr.done.files++
			}
		}
		sr.rows[file].count++
		if i == n.cursor {
			sr.sel = len(sr.rows)
		}
		sr.rows = append(sr.rows, searchRow{kind: searchHit, section: in, path: t.path, hit: t.hit()})
	}
	s.closeNavigation()
	s.setTool(toolSearch, true)
	s.focus.Select(int(PaneSearch))
}

// hit is the target as a search's hit: the name on its line.
func (t navigationTarget) hit() search.Hit {
	col := min(t.col, len(t.text))
	return search.Hit{Text: t.text, Match: editor.Match{From: buffer.Pos{Line: t.line, Col: col}, To: buffer.Pos{Line: t.line, Col: wordEnd(t.text, col)}}}
}

// usageColored is the longest line of a usage that is highlighted.
const usageColored = 1000

// colorUsages highlights the popover's lines off the loop, each by itself:
// its file may not be open, and is not read whole for it.
func (s *State) colorUsages(fx flatte.Effects[State]) {
	n := s.navigation
	if n == nil || n.kind != navigationReferences {
		return
	}
	targets := slices.Clone(n.targets)
	flatte.Latest(fx, "navigation.colors", func(ctx context.Context) ([][]syntax.Span, error) {
		spans := make([][]syntax.Span, len(targets))
		for i, t := range targets {
			if ctx.Err() != nil {
				break
			}
			if len(t.text) <= usageColored {
				spans[i] = lineSpans(t.path, t.text)
			}
		}
		return spans, ctx.Err()
	}, func(s *State, spans [][]syntax.Span, err error) {
		if err != nil || s.navigation != n || len(n.targets) != len(spans) {
			return
		}
		for i := range n.targets {
			n.targets[i].spans = spans[i]
		}
	})
}

// lineSpans highlights a line of path's by itself. A line of a file whose
// language holds others (Vue) is its script's unless it starts with a tag.
func lineSpans(path, line string) []syntax.Span {
	lang, ok := syntax.Language(path)
	if !ok {
		return nil
	}
	if syntax.Holds(lang) && !strings.HasPrefix(strings.TrimSpace(line), "<") {
		lang = "typescript"
	}
	if r, ok := syntax.HighlightLanguage(path, lang, []string{line}); ok && len(r.Lines) > 0 {
		return r.Lines[0]
	}
	return nil
}

// usageRow is a usage in the popover: its line's number, then its code in
// the editor's font and colors, cut around the name as a search's hit is.
func (s *State) usageRow(t navigationTarget, digits int, r kit.ListRow, kinds map[syntax.Kind]lipgloss.Style) layout.Node {
	meta := layout.TextStyle{Role: layout.TextMeta}
	r.Code = true
	r.Leading = []layout.Node{layout.Label{Align: layout.AlignEnd, Text: strconv.Itoa(t.line + 1), Style: meta, Reserve: []layout.Run{{Text: strings.Repeat("8", digits), Style: meta}}}}
	if r.Selected { // plain on the selection's fill
		kinds = nil
	}
	h := t.hit()
	return hitRowFit(r, h, func(text string, from, to int) []layout.Run {
		return codeRuns(text, h.Match.From.Col-from, t.spans, kinds, from, to)
	})
}

// codeRuns is text, a piece of a line whose byte 0 is the line's byte at,
// in the colors of the line's spans (resolved as renderRange does, a style
// a run and never a byte), with [from, to) bold.
func codeRuns(text string, at int, spans []syntax.Span, kinds map[syntax.Kind]lipgloss.Style, from, to int) []layout.Run {
	cuts, styled := []int{0, from, to, len(text)}, make([]styRun, 0, len(spans))
	for _, sp := range spans {
		st, ok := kinds[sp.Kind]
		a, z := min(max(sp.Start-at, 0), len(text)), min(max(sp.End-at, 0), len(text))
		if !ok || a >= z {
			continue
		}
		cuts, styled = append(cuts, a, z), append(styled, styRun{start: a, end: z, style: st, styled: true})
	}
	slices.Sort(cuts)
	slices.SortFunc(styled, func(a, b styRun) int { return a.start - b.start })
	var runs []layout.Run
	next := 0 // the styled run holding a cut, or the first one after it
	for i, a := range cuts[:len(cuts)-1] {
		if z := cuts[i+1]; a < z {
			style := layout.TextStyle{Role: layout.TextCode, Bold: a >= from && a < to}
			for next < len(styled) && styled[next].end <= a {
				next++
			}
			if next < len(styled) && styled[next].start <= a {
				style.Fg, style.Italic, style.Underline = styled[next].style.GetForeground(), styled[next].style.GetItalic(), styled[next].style.GetUnderline()
			}
			runs = append(runs, layout.Run{Text: text[a:z], Style: style})
		}
	}
	return runs
}

// leaveUsages gives the pane back to Find in Files, its last query run
// again.
func (s *State) leaveUsages(fx flatte.Effects[State]) {
	sr := &s.search
	sr.usages = nil
	sr.rows, sr.collapsed, sr.sel, sr.done, sr.scroll, sr.field = nil, nil, -1, searchDone{}, glide{}, idSearchQuery
	sr.query.SelectAll()
	s.searchNow(sr, fx)
}

// usagesControls is the pane's head while it shows usages, in place of the
// search's fields: whose they are, how many, and the way back.
func (sr *searchState) usagesControls() layout.Node {
	u, files := sr.usages, sr.done.files
	what := fmt.Sprintf("%d usage%s of %s in %d file%s", u.total, plural(u.total), u.name, files, plural(files))
	if u.clipped {
		what = fmt.Sprintf("The first %d of %d usages of %s", navigationLimit, u.total, u.name)
	}
	head := layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), PanePadding: true, Gap: 1, PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), Tooltip: what}, Text: what, Truncate: true},
		kit.Action{ID: idUsagesClose, Icon: layout.IconClose, Tooltip: "Back to searching"}.Layout(),
	}}
	if u.unseen == 0 {
		return head
	}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{head,
		kit.ListRow{ID: idUsagesVue, Title: unseenLabel(u.unseen), Plain: true}.Layout()}}
}

// canStepResults reports whether the Find in Files pane shows results to
// step through.
func (s *State) canStepResults() bool {
	return s.toolOn(toolSearch) && s.activeOverlay() == overlayNone && s.search.nextResult(-1, 1) >= 0
}

// nextResult is the first hit's row from i, d rows at a time; -1 for none.
func (sr *searchState) nextResult(i, d int) int {
	for j := i + d; j >= 0 && j < len(sr.rows); j += d {
		if sr.rows[j].kind == searchHit {
			return j
		}
	}
	return -1
}

// stepResult opens the result after (d 1) or before (-1) the one picked in
// the Find in Files pane, whatever has the keyboard.
func (s *State) stepResult(d int, fx flatte.Effects[State]) {
	if !s.canStepResults() {
		s.notice = "No results to step through"
		return
	}
	sr := &s.search
	next := sr.nextResult(sr.sel, d)
	if next < 0 {
		s.notice = map[int]string{1: "That was the last result", -1: "That was the first result"}[d]
		return
	}
	s.openSearchRow(next, true, fx)
	s.revealSearchRow()
}

// usageKey reports the popover's key that keeps the usages: ⌘↩, as the
// Find window's.
func usageKey(n *navigationPopup, k flatte.KeyEvent) bool {
	return n.kind == navigationReferences && k.Key == flatte.KeyEnter && primary(k)
}

// usageSection reports a section key of a usages list.
func usageSection(section string) bool { return strings.HasPrefix(section, "\x00") }
