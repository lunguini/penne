package app

import (
	"errors"
	"strconv"
	"strings"
	"time"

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
		{idLogBranch, &l.branch, read, PaneGitLog},
		{idLogAuthor, &l.author, read, PaneGitLog},
		{idLogDate, &l.date, read, PaneGitLog},
	}
}

// measureGitLog records the list's height and a row's from the layout.
func (s *State) measureGitLog() {
	if s.gitLog.open {
		s.gitLog.lines = s.measureList(len(s.gitLog.commits), idLogView, idLogContent)
	}
}

// gitLogPane is the log tool window: its header, the filters, then the
// list beside the selected commit's details at the bottom, over them on
// a side.
func (s *State) gitLogPane(frameW int, g bool, pal *theme.Palette) layout.Node {
	l := &s.gitLog
	focused := s.focused() == PaneGitLog
	meta := ""
	switch {
	case l.loading && len(l.commits) > 0:
		meta = strconv.Itoa(len(l.commits)) + "…"
	case l.more:
		meta = strconv.Itoa(len(l.commits)) + "+"
	case len(l.commits) > 0:
		meta = strconv.Itoa(len(l.commits))
	}
	header := kit.PaneHeader{Title: "Git Log", Meta: meta, Active: focused, Bare: true, Actions: []layout.Node{
		kit.Action{ID: idLogRefresh, Icon: layout.IconRepeat, Glyph: "⟳", Tooltip: "Refresh"}.Layout(),
	}}.Layout()
	query := l.query.Layout(idLogQuery, focused && l.field == idLogQuery)
	query.Placeholder, query.W = "Text or hash", layout.Grow(2)
	path := l.path.Layout(idLogPath, focused && l.field == idLogPath)
	path.Placeholder, path.W = "Paths", layout.Grow(1)
	filters := layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), PanePadding: true, PadBottom: 1, Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		query,
		l.branch.Layout(idLogBranch, false),
		l.author.Layout(idLogAuthor, false),
		l.date.Layout(idLogDate, false),
		path,
	}}
	list := s.logList(focused, g, pal)
	details := s.logDetails(focused, pal)
	var body layout.Node
	if s.groupOf("log").bottom() {
		details.W = layout.Fixed(min(logDetailsColumns, frameW/3))
		body = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{list, vrule(g), details}}
	} else {
		details.H = layout.Fixed(logDetailsRows)
		body = layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{list, hrule(g), details}}
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: idLogPane, W: layout.Grow(1), H: layout.Grow(1), Box: s.paneBox()}, Children: []layout.Node{
		header, filters, hrule(g), body,
	}}
}

// logList is the commits, only those in view drawn.
func (s *State) logList(focused, g bool, pal *theme.Palette) layout.Node {
	l := &s.gitLog
	var kids []layout.Node
	switch {
	case errors.Is(l.err, vcs.ErrNoRepo):
		kids = []layout.Node{inset(emptyState("Not in a git repository", "The project is in no git repository, so it has no log.", true))}
	case l.err != nil:
		kids = []layout.Node{inset(emptyState("Could not read the log", l.err.Error(), true))}
	case len(l.commits) == 0 && l.loading:
		kids = []layout.Node{inset(note("Reading the log…"))}
	case len(l.commits) == 0 && l.asked != (vcs.LogFilter{}):
		kids = []layout.Node{inset(note("No commits match the filters."))}
	case len(l.commits) == 0:
		kids = []layout.Node{inset(emptyState("No commits", "Commits show here once the repository has some.", true))}
	}
	first, end, per := l.lines.window(len(l.commits), l.scroll.at)
	if len(kids) == 0 {
		lanes, authors, dates := 1, []layout.Run(nil), []layout.Run(nil)
		for i := first; i < end; i++ {
			lanes = max(lanes, len(l.rows[i].Cells))
			authors = append(authors, layout.Run{Text: l.commits[i].Author})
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
	return s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idLogView, W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Child: content}, l.scroll)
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
// and subject, then its author and date in columns as wide as the rows'
// in view.
func (s *State) logRow(i, lanes int, authors, dates []layout.Run, focused, g bool, pal *theme.Palette) layout.Node {
	l := &s.gitLog
	c := l.commits[i]
	var leading []layout.Node
	for _, ref := range c.Refs {
		leading = append(leading, kit.Badge{Text: ref.Name, Tone: refTone(ref)}.Layout())
	}
	row := kit.ListRow{
		ID: logRowPrefix + strconv.Itoa(i), Title: c.Summary, Selected: i == l.list.Cursor(), Active: focused, Plain: true,
		Leading: append([]layout.Node{s.graphCell(l.rows[i], lanes, g, pal)}, leading...),
		Tooltip: c.Hash + "\n" + c.Author + " <" + c.Email + ">\n" + c.When.Format(dayTimeLayout),
		Trailing: []layout.Node{
			layout.Label{NodeBase: layout.NodeBase{W: layout.Auto().AtMost(logAuthorPoints)}, Text: c.Author, Style: subtle, Reserve: authors, Truncate: true},
			layout.Label{Text: s.logDate(c.When), Style: subtle, Reserve: dates},
		},
	}
	return row.Layout()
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
// terminal, box-drawing characters.
func (s *State) graphCell(r vcs.GraphRow, lanes int, g bool, pal *theme.Palette) layout.Node {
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
		cells[i] = laneNode(c, i == r.Node, r.Color, pal)
	}
	return layout.Row{NodeBase: layout.NodeBase{H: layout.Grow(1), NoPadding: true}, Children: cells}
}

// laneNode is one lane of a row in a window: its line from the top and to
// the bottom, the line across its middle, and the commit's dot on its
// own lane.
func laneNode(c vcs.LaneCell, node bool, nodeColor int, pal *theme.Palette) layout.Node {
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
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Points(logLanePoints), H: layout.Grow(1)}, Children: []layout.Node{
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
	view := s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idLogDetails, W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Child: content}, d.scroll)
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{view}}
}
