package app

import (
	"fmt"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/search"
)

// Find Usages shows a popover for the quick look; "Open in Pane" keeps the
// list in the pane Find in Files uses: the declaration apart, then the
// usages by file. The rows are a search's, so they fold, open and step as
// its results do (searchState.usages says what they are of); leaving them
// brings the pane's own search back.

const (
	idUsagesKeep  = "navigation.keep" // the popover's Open in Pane
	idUsagesClose = "search.usages.close"
)

// usageList is whose usages the Find in Files pane shows.
type usageList struct {
	name    string
	total   int // the usages found, the declaration not counted
	clipped bool
}

// The sections of a usages list, as rows' section keys.
const (
	usageDeclared = "\x00declaration"
	usageUsed     = "\x00usages"
)

// showUsages shows the usages r of name in the popover at at.
func (s *State) showUsages(name string, at buffer.Pos, r navigationResult) {
	declared, used := splitDeclaration(r)
	if len(used) == 0 {
		s.notice = "No usages of " + name + " found"
		return
	}
	total := r.total - len(declared)
	s.openNavigationPopup(navigationReferences, at, append(declared, used...), total, r.clipped)
	s.navigation.name, s.navigation.declared = name, len(declared)
	s.navigation.rows = nil
	last := ""
	for i, target := range s.navigation.targets {
		group := s.navigationLabel(target.path)
		if i < len(declared) {
			group = "Declaration"
		}
		if group != last {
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
	count := fmt.Sprintf("%d", n.total)
	if n.clipped {
		count = fmt.Sprintf("first %d of %d", len(n.targets)-n.declared, n.total)
	}
	return []layout.Node{
		layout.Label{Text: "Usages of " + n.name + " · " + count, Style: layout.TextStyle{Role: layout.TextStrong}, Truncate: true},
		layout.NewSpacer(),
		layout.Button{NodeBase: layout.NodeBase{ID: idUsagesKeep, Tooltip: "Keep them in the Find in Files pane  ⌘↩", Box: layout.Box{Round: true, Interactive: true}},
			Label: "Open in Pane", Style: subtle, Plain: true},
	}
}

// keepUsages moves the popover's usages into the Find in Files pane, the
// one picked still picked.
func (s *State) keepUsages() {
	n, sr := s.navigation, &s.search
	if n == nil || n.kind != navigationReferences {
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
		usages: &usageList{name: n.name, total: n.total, clipped: n.clipped},
		done:   searchDone{ended: true, truncated: n.clipped, hits: n.total}}
	section, file := "", -1
	for i, t := range n.targets {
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
		col := min(t.col, len(t.text))
		m := editor.Match{From: buffer.Pos{Line: t.line, Col: col}, To: buffer.Pos{Line: t.line, Col: wordEnd(t.text, col)}}
		sr.rows = append(sr.rows, searchRow{kind: searchHit, section: in, path: t.path, hit: search.HitIn(t.text, m)})
	}
	s.closeNavigation()
	s.setTool(toolSearch, true)
	s.focus.Select(int(PaneSearch))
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
// search's fields.
func usagesControls(u *usageList) layout.Node {
	return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), PanePadding: true, Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: "Usages of " + u.name, Truncate: true},
		kit.Action{ID: idUsagesClose, Icon: layout.IconClose, Tooltip: "Back to searching"}.Layout(),
	}}
}

// usagesStatus counts the usages, the declaration apart.
func (sr *searchState) usagesStatus() string {
	u, d := sr.usages, sr.done
	what := fmt.Sprintf("%d usage%s in %d file%s", u.total, plural(u.total), d.files, plural(d.files))
	if u.clipped {
		what = fmt.Sprintf("Showing the first %d usages of %d", navigationLimit, u.total)
	}
	return what
}

// shiftUsages keeps the usages at their lines as the files they are in are
// edited: they are worked through while the code changes.
func (s *State) shiftUsages(path string, e editor.Edit) {
	if s.search.usages == nil || e.Delta() == 0 {
		return
	}
	for i := range s.search.rows {
		r := &s.search.rows[i]
		if r.kind != searchHit || r.path != path {
			continue
		}
		if line, ok := e.Moved(r.hit.Match.From.Line); ok {
			r.hit.Match.From.Line, r.hit.Match.To.Line = line, line
		}
	}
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
