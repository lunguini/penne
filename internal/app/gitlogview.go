package app

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/vcs"
)

// logLaneHues are the ANSI colors of the theme the graph's lines take in
// turn: the terminal's own palette, which each theme makes legible.
var logLaneHues = []int{4, 2, 5, 6, 3, 1, 12, 10, 13, 14}

func logLaneColor(pal *theme.Palette, i int) layout.TextStyle {
	if pal == nil {
		return layout.TextStyle{Color: layout.ColorAccent}
	}
	return layout.TextStyle{Fg: pal.ANSI[logLaneHues[i%len(logLaneHues)]]}
}

// logDropdowns are the log's filter dropdowns, choosing reads it again.
func (s *State) logDropdowns() []settingDropdown {
	l := &s.gitLog
	if !l.open {
		return nil
	}
	read := func(_ int, fx flatte.Effects[State]) bool {
		s.readGitLog(fx)
		return false
	}
	return []settingDropdown{
		{idLogBranch, &l.branch, func(i int, fx flatte.Effects[State]) bool {
			if i >= 0 && i < len(l.branchRefs) && l.branchRefs[i] != keySep {
				s.showRefs([]string{l.branchRefs[i]}, false, fx)
			}
			return false
		}, PaneGitLog},
		{idLogAuthor, &l.author, read, PaneGitLog},
		{idLogDate, &l.date, read, PaneGitLog},
	}
}

// measureGitLog is measureLists for the log and its branches.
func (s *State) measureGitLog(points map[string]layout.PointRect) {
	if s.gitLog.open {
		l := &s.gitLog
		s.measureList(&l.lines, points, idLogView, len(l.commits), l.scroll, func(i int) string { return logRowPrefix + strconv.Itoa(i) })
		t := &s.gitLog.tree
		if _, t.shown = s.rects[idLogTree]; t.shown {
			rows := s.logTreeRows().rows
			s.measureList(&t.lines, points, idLogTreeView, len(rows), t.scroll, func(i int) string { return logRefPrefix + rows[i].key })
		} else if t.keys = false; s.gitLog.field == idLogFind {
			s.gitLog.field = ""
		}
	}
}

// logList is the commits, only those in view drawn, their
// authors in a column when asked.
func (s *State) logList(withAuthors, focused, g bool, pal *theme.Palette) layout.Node {
	l := &s.gitLog
	var kids []layout.Node
	switch {
	case errors.Is(l.err, vcs.ErrNoRepo):
		kids = []layout.Node{inset(emptyState("Not in a git repository", "The project is in no git repository, so it has no log.", true))}
	case l.err != nil:
		kids = []layout.Node{inset(emptyState("Could not read the log", l.err.Error(), true))}
	case len(l.commits) == 0 && l.loading:
		kids = []layout.Node{inset(note("Reading the log…"))}
	case len(l.commits) == 0 && !l.asked.All():
		kids = []layout.Node{inset(note("No commits match the filters."))}
	case len(l.commits) == 0:
		kids = []layout.Node{inset(emptyState("No commits", "Commits show here once the repository has some.", true))}
	}
	first, end, per := l.lines.window(len(l.commits), l.scroll.at)
	if len(kids) == 0 {
		lanes, authors, dates := 1, []layout.Run(nil), []layout.Run(nil)
		for i := first; i < end; i++ {
			lanes = max(lanes, len(l.rows[i].Cells))
			if withAuthors {
				authors = append(authors, layout.Run{Text: l.commits[i].Author})
			}
			dates = append(dates, layout.Run{Text: s.logDate(l.commits[i].When)})
		}
		kids = append(kids, s.listSpacer(first, per))
		for i := first; i < end; i++ {
			kids = append(kids, s.logRow(i, lanes, authors, dates, focused, g, pal))
		}
		kids = append(kids, s.listSpacer(len(l.commits)-end, per))
		if l.more && !l.loading {
			n := strconv.Itoa(l.listed())
			kids = append(kids, inset(linkRow(idLogMore, "Show More", "Only the newest "+n+" commits are listed: list "+strconv.Itoa(logPage)+" more")))
		}
	}
	content := layout.Col{NodeBase: layout.NodeBase{ID: idLogContent, W: layout.Grow(1)}, Children: kids}
	return inPane(s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idLogView, W: layout.Grow(1), H: layout.Grow(1)}, Child: content}, l.scroll))
}

// logDate is when a commit was made, as the list shows it: how long ago
// in the last week, else the day.
func (s *State) logDate(when time.Time) string {
	d := s.gitLog.now.Sub(when)
	switch {
	case d < time.Minute:
		return "now"
	case d < 7*24*time.Hour:
		return ago(d) + " ago"
	}
	return when.Format(time.DateOnly)
}

// logRow is commit i's row: its graph (lanes wide), its refs as badges
// (withRefs) and subject, then its author (with authors) and date in
// columns as wide as the rows' in view.
func (s *State) logRow(i, lanes int, authors, dates []layout.Run, focused, g bool, pal *theme.Palette) layout.Node {
	l := &s.gitLog
	c := l.commits[i]
	refs := headFirst(c.Refs)
	row := kit.ListRow{
		ID: logRowPrefix + strconv.Itoa(i), Title: c.Summary, Selected: i == l.list.Cursor(), Active: focused && !l.tree.keys, Plain: true,
		Leading: []layout.Node{s.graphCell(l.rows[i], lanes, g, pal)},
		Tooltip: c.Hash + "\n" + c.Author + " <" + c.Email + ">\n" + c.When.Format(dayTimeLayout) + refNames(refs),
	}
	if len(authors) > 0 {
		row.Trailing = append(row.Trailing, layout.Label{NodeBase: layout.NodeBase{W: layout.Auto().AtMost(logAuthorPoints)}, Text: c.Author, Style: subtle, Reserve: authors, Truncate: true})
	}
	row.Trailing = append(row.Trailing, layout.Label{Text: s.logDate(c.When), Style: subtle, Reserve: dates})
	return withRefs(row, refs, g)
}

// headFirst is refs with the branch checked out (or a detached HEAD) first.
func headFirst(refs []vcs.Ref) []vcs.Ref {
	head := func(r vcs.Ref) int {
		if r.Current || r.Kind == vcs.RefHead {
			return 0
		}
		return 1
	}
	return slices.SortedStableFunc(slices.Values(refs), func(a, b vcs.Ref) int { return head(a) - head(b) })
}

// refNames is refs for a tooltip, each on a line after a break.
func refNames(refs []vcs.Ref) string {
	var out strings.Builder
	for _, r := range refs {
		out.WriteString("\n" + r.Name)
	}
	return out.String()
}

// The refs a row shows as its room allows, from the least: how many, and
// how wide each is at most, in points (0: its whole name).
var logRefWays = []struct{ most, points int }{{1, 56}, {1, 112}, {1, 176}, {1, 0}, {2, 0}, {3, 0}}

// withRefs is a commit's row with as many of its refs as leave its subject
// at least the room they take, or all it needs: the first cut in its middle
// before that, the others counted, and all of them where none has room.
func withRefs(row kit.ListRow, refs []vcs.Ref, g bool) layout.Node {
	if len(refs) == 0 {
		return row.Layout()
	}
	graph, subject := row.Leading, row.Title
	badges := func(most, points int) []layout.Node {
		var out []layout.Node
		for _, r := range refs[:most] {
			b := kit.Badge{Text: r.Name, Tone: refTone(r)}.Layout().(layout.Label)
			b.Truncate, b.KeepEnd, b.Tooltip = true, refEnd(r.Name), r.Name
			need := (utf8.RuneCountInString(r.Name) + 2) * layout.PointsPerColumn // its padding too
			if g {
				need = need * 3 / 4 // a window's letters are narrower than a column
			}
			if points > 0 && need > points {
				b.W = layout.Points(points).Cells(points / layout.PointsPerColumn)
			}
			out = append(out, b)
		}
		if rest := refs[most:]; len(rest) > 0 {
			tone := kit.ToneNeutral
			if most == 0 { // no name says it: the count of the branch checked out is in its accent
				tone = refTone(refs[0])
			}
			b := kit.Badge{Text: "+" + strconv.Itoa(len(rest)), Tone: tone}.Layout().(layout.Label)
			b.Tooltip = strings.TrimPrefix(refNames(rest), "\n")
			out = append(out, b)
		}
		return out
	}
	with := func(title string, leading ...[]layout.Node) kit.ListRow {
		r := row
		r.Title, r.Leading = title, slices.Concat(append([][]layout.Node{graph}, leading...)...)
		return r
	}
	node := with(subject, badges(0, 0)).Layout()
	for _, way := range logRefWays {
		if way.most > len(refs) {
			break
		}
		show := badges(way.most, way.points)
		preferred := with(subject, show).Layout()
		node = layout.Fit{Preferred: preferred, Measure: with("", show, show).Natural(), Fallback: node}
		if way.points == 0 { // a short subject needs less
			node = layout.Fit{Preferred: preferred, Measure: with(subject, show).Natural(), Fallback: node}
		}
	}
	return node
}

// refEnd is what a cut-off ref keeps of its end, in bytes: names from one
// team start alike.
func refEnd(name string) int {
	r := []rune(name)
	return len(string(r[max(len(r)-6, 0):]))
}

// refTone is a ref's badge: the branch checked out in the accent, other
// branches neutral, remotes as information, tags as a warning's tint.
func refTone(r vcs.Ref) kit.Tone {
	switch {
	case r.Current || r.Kind == vcs.RefHead:
		return kit.ToneAccent
	case r.Kind == vcs.RefRemote:
		return kit.ToneInfo
	case r.Kind == vcs.RefTag:
		return kit.ToneWarning
	}
	return kit.ToneNeutral
}

// graphCell draws a row of the graph lanes wide: in a window, lines and a
// dot in points, so the lines meet the rows above and below; in a
// terminal, box-drawing characters. It is never wider than logGraphLanes:
// a window draws more of them closer together, and those that still do not
// fit are left out, their commits' dots in one last column.
func (s *State) graphCell(r vcs.GraphRow, lanes int, g bool, pal *theme.Palette) layout.Node {
	most, width := logGraphLanes, logLanePoints
	if g && lanes > most {
		width = max(logGraphLanes*logLanePoints/lanes, logNodePoints)
		most = logGraphLanes * logLanePoints / width
	}
	if lanes > most {
		r, lanes = foldLanes(r, most), most
	}
	if !g {
		var runs []layout.Run
		text := []rune(r.Text())
		for i, ch := range text {
			lane := min(i/2, len(r.Cells)-1)
			color := r.Cells[lane].Color
			if i%2 == 1 || !r.Cells[lane].Up && !r.Cells[lane].Down {
				color = r.Cells[lane].Across
			}
			if i == 2*r.Node {
				color = r.Color
			}
			runs = append(runs, layout.Run{Text: string(ch), Style: logLaneColor(pal, color)})
		}
		return layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(2*lanes - 1)}, Runs: runs}
	}
	cells := make([]layout.Node, lanes)
	for i := range lanes {
		var c vcs.LaneCell
		if i < len(r.Cells) {
			c = r.Cells[i]
		}
		cells[i] = laneNode(c, i == r.Node, r.Color, width, pal)
	}
	return layout.Row{NodeBase: layout.NodeBase{H: layout.Grow(1), NoPadding: true}, Children: cells}
}

// foldLanes is r in most lanes: the last one is empty but for the dot of a
// commit on a lane left out.
func foldLanes(r vcs.GraphRow, most int) vcs.GraphRow {
	if last := most - 1; len(r.Cells) > last {
		r.Cells = append(slices.Clone(r.Cells[:last]), vcs.LaneCell{})
		r.Node = min(r.Node, last)
	}
	return r
}

// laneNode is one lane of a row in a window, width points wide: its line from the top and to
// the bottom, the line across its middle, and the commit's dot on its
// own lane.
func laneNode(c vcs.LaneCell, node bool, nodeColor, width int, pal *theme.Palette) layout.Node {
	fill := func(on bool, color int) layout.Box {
		if !on {
			return layout.Box{}
		}
		return layout.Box{Background: logLaneColor(pal, color).Fg}
	}
	bar := func(on bool) layout.Node { // half a lane's line, top or bottom
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{
			layout.NewSpacer(),
			layout.Col{NodeBase: layout.NodeBase{W: layout.Points(logLineThickness), H: layout.Grow(1), Box: fill(on, c.Color)}},
			layout.NewSpacer(),
		}}
	}
	across := func(on bool) layout.Node { // half the line across
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(logNodePoints)}, Children: []layout.Node{
			layout.NewSpacer(),
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(logLineThickness), Box: fill(on, c.Across)}},
			layout.NewSpacer(),
		}}
	}
	var mid layout.Node
	if node {
		dot := fill(true, nodeColor)
		dot.Round = true
		mid = layout.Col{NodeBase: layout.NodeBase{W: layout.Points(logNodePoints), H: layout.Points(logNodePoints), Box: dot}}
	} else {
		// The line's middle: the lane's color where it runs on, else the
		// line across's.
		color, on := c.Color, c.Up || c.Down
		if !on {
			color, on = c.Across, c.Left || c.Right
		}
		mid = layout.Col{NodeBase: layout.NodeBase{W: layout.Points(logLineThickness), H: layout.Points(logNodePoints)}, Children: []layout.Node{
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), Box: fill(c.Up, c.Color)}},
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(logLineThickness), Box: fill(on, color)}},
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), Box: fill(c.Down, c.Color)}},
		}}
	}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Points(width), H: layout.Grow(1)}, Children: []layout.Node{
		bar(c.Up),
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(logNodePoints)}, Children: []layout.Node{across(c.Left), mid, across(c.Right)}},
		bar(c.Down),
	}}
}

// logDetails is the selected commit: its subject and message, who made it
// and when, its parents and refs, then its files.
func (s *State) logDetails(focused bool, pal *theme.Palette) layout.Col {
	l := &s.gitLog
	d := &l.detail
	c, ok := s.selectedCommit()
	var kids []layout.Node
	switch {
	case !ok:
		kids = []layout.Node{inset(note("Select a commit to see what it changed."))}
	case d.err != nil:
		kids = []layout.Node{inset(emptyState("Could not read the commit", d.err.Error(), true))}
	default:
		message := d.message
		if message == "" {
			message = c.Summary
		}
		var parents []string
		for _, p := range c.Parents {
			parents = append(parents, (vcs.CommitInfo{Hash: p}).Short())
		}
		facts := c.Short() + " · " + c.Author + " <" + c.Email + "> · " + c.When.Format(dayTimeLayout)
		if len(parents) > 0 {
			facts += " · " + pluralWord(len(parents), "parent", "parents") + " " + strings.Join(parents, ", ")
		}
		kids = append(kids,
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1}, Text: message, Wrap: true, Selectable: true},
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1, PadTop: 1, PadBottom: 1}, Text: facts, Style: subtle, Wrap: true, Selectable: true},
		)
		switch {
		case d.loading:
			kids = append(kids, inset(note("Reading the files…")))
		case len(d.files) == 0:
			kids = append(kids, inset(note("No files changed.")))
		}
		dc := diffColorsOf(pal)
		for i, f := range d.files {
			kids = append(kids, changeFileRow(logFilePrefix+strconv.Itoa(i), f.Change, i == d.sel, focused, dc))
		}
	}
	content := layout.Col{NodeBase: layout.NodeBase{ID: idLogDetailsBody, W: layout.Grow(1)}, Children: kids}
	view := inPane(s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idLogDetails, W: layout.Grow(1), H: layout.Grow(1)}, Child: content}, d.scroll))
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{view}}
}
