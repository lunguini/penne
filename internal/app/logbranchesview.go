package app

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/vcs"
)

// Columns the log's parts need in a terminal, and points in a window, for
// choosing which of them show: the commits' messages come first, then their
// details, and the branches give way first.
const (
	minLogCommits = 50 // the commits beside the tree
	lessCommits   = 40 // beside a tree the user asked for
	authorCommits = 70 // with their authors
	lessDetails   = 36
	leastDetails  = 60 // the commits and their details without the tree
	allLogFilters = 72 // every filter on one line, the branch's too
	scopeChars    = 32 // what the log shows, in its header

	// A window's list gives a message 240 points at least, and 320 beside
	// the authors, past a graph of a few lanes, the date and the insets.
	logCommitsPoints       = 440
	logAuthorCommitsPoints = 630
)

// logArrangement is one way to lay the log out, and the room it needs.
type logArrangement struct {
	min  layout.Size
	node layout.Node
}

// gitLogPane is the log tool window: its header, then the branches, the
// commits under their filters, and the selected commit's details beside
// them at the bottom (a third of their room at most), under them on a side. Without room for the branches
// a dropdown among the filters has them, and a control in the header shows
// the tree in the details' place.
func (s *State) gitLogPane(frameW int, g bool, pal *theme.Palette) layout.Node {
	l := &s.gitLog
	focused, bottom := s.focused() == PaneGitLog, s.groupOf("log").bottom()
	treeW, detailW := s.logTreeWidth(), min(logDetailsColumns, frameW/3)
	details := s.logDetails(focused, pal)
	full, compact := s.logList(true, focused, g, pal), s.logList(false, focused, g, pal)

	// commits is the filters over the list, with details beside or under it
	// (detail nil: none).
	commits := func(list layout.Node, tree bool, detail *layout.Size) layout.Node {
		body := list
		switch {
		case detail == nil:
		case bottom:
			d := details
			d.W = *detail
			wide := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(2), H: layout.Grow(1)}, Children: []layout.Node{list}}
			body = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{wide, vrule(g), d}}
		default:
			d := details
			d.H = layout.Fixed(logDetailsRows)
			body = layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{list, hrule(g), d}}
		}
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1.5), H: layout.Grow(1)}, Children: []layout.Node{s.logFilters(tree, focused), hrule(g), body}}
	}
	// arrange is the whole window: tree beside commits, or commits alone;
	// toggle, the header's control for the tree. It needs points in a
	// window, columns in a terminal.
	arrange := func(points, columns int, tree, toggle bool, commits layout.Node) logArrangement {
		body := commits
		if tree {
			body = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{
				s.logTreePane(treeW, focused, g), hairSplit(idSplitLogTree, g), commits,
			}}
		}
		return logArrangement{layout.Points(points).Cells(columns), layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{
			s.logHeader(tree, toggle, focused), hrule(g), body,
		}}}
	}
	column, _ := s.cellSize(g)
	treeP, detailP := int(float64(treeW)*column)+paneGapPoints, int(float64(detailW)*column)
	var ways []logArrangement
	// add is the ways with the tree or without it, the roomiest first, none
	// in less than leastP points and leastC columns.
	add := func(tree, toggle bool, leastP, leastC int) {
		beforeP, beforeC := 0, 0
		if tree {
			beforeP, beforeC = treeP, treeW+1
		}
		way := func(points, columns int, list layout.Node, detail layout.Size) {
			ways = append(ways, arrange(max(beforeP+points, leastP), max(beforeC+columns, leastC), tree, toggle, commits(list, tree, &detail)))
		}
		if !bottom {
			way(logAuthorCommitsPoints, authorCommits, full, layout.Size{})
			way(logCommitsPoints, minLogCommits, compact, layout.Size{})
			return
		}
		least := minLogCommits + lessDetails + 1
		if !tree {
			least = leastDetails
		}
		third := layout.Grow(1)
		way(max(logAuthorCommitsPoints+detailP, 3*detailP), authorCommits+detailW+1, full, layout.Fixed(detailW))
		way(logAuthorCommitsPoints*3/2, authorCommits+lessDetails+1, full, third)
		way(max(logCommitsPoints+detailP, 3*detailP), minLogCommits+detailW+1, compact, layout.Fixed(detailW))
		way(logCommitsPoints*3/2, least, compact, third)
	}
	if l.tree.open == nil || *l.tree.open {
		add(true, true, 0, 0)
	}
	// Asked for or dragged, the tree stays, and the details give way to it.
	forced := l.tree.open != nil && *l.tree.open
	leastP, leastC := treeP+logCommitsPoints, treeW+minLogCommits+1
	if bottom {
		leastP, leastC = treeP+lessCommits*13/2, treeW+lessCommits+1
	}
	if forced && bottom || s.sizes.logTreeW > 0 && (l.tree.open == nil || forced) {
		var under *layout.Size
		if !bottom {
			under = new(layout.Size)
		}
		ways = append(ways, arrange(treeP+lessCommits*13/2, treeW+lessCommits+1, true, true, commits(compact, true, under)))
	}
	if !forced {
		add(false, true, leastP, leastC) // that much room shows the tree when asked
	}
	add(false, false, 0, 0)
	last := commits(compact, false, nil) // too narrow for both: the commits, whose Enter opens their changes
	if !bottom {
		last = commits(compact, false, new(layout.Size))
	}
	if !forced {
		ways = append(ways, arrange(leastP, leastC, false, true, last))
	}
	node := arrange(0, 0, false, false, last).node
	for _, way := range slices.Backward(ways) {
		node = layout.Fit{Preferred: way.node, Fallback: node, MinWidth: way.min}
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: idLogPane, W: layout.Grow(1), H: layout.Grow(1), Box: s.paneBox()}, Children: []layout.Node{node}}
}

// logRoom is the room columns of text need: in a window most letters are
// narrower than the column its panes are measured in.
func logRoom(columns int) layout.Size { return layout.Points(columns * 13 / 2).Cells(columns) }

// logTreeWidth is the branches' width: as dragged, else their own.
func (s *State) logTreeWidth() int {
	if s.sizes.logTreeW > 0 {
		return clamp(s.sizes.logTreeW, minLogTreeW, maxLogTreeW)
	}
	return logTreeColumns
}

// logHeader is the log's header: how many commits, what they are of (a
// press goes back to every branch; without the tree the dropdown says it)
// and whether the main branch's are left out.
func (s *State) logHeader(tree, toggle, focused bool) layout.Node {
	l := &s.gitLog
	meta := ""
	switch {
	case l.loading && len(l.commits) > 0 && !l.stale:
		meta = strconv.Itoa(len(l.commits)) + "…"
	case l.more:
		meta = strconv.Itoa(len(l.commits)) + "+"
	case len(l.commits) > 0:
		meta = strconv.Itoa(len(l.commits))
	}
	var chips []layout.Node
	if name := s.scopeName(); name != "" && tree {
		if r := []rune(name); len(r) > scopeChars {
			name = "…" + string(r[len(r)-scopeChars+1:])
		}
		chips = append(chips, kit.Chip{ID: idLogScope, Text: name, Icon: layout.IconClose, Glyph: "×", Tooltip: "Show all branches"}.Layout())
	}
	if trunk := s.ownTrunk(); trunk != "" {
		own := kit.Chip{ID: idLogOwn, Text: "Not in " + trunk, Tooltip: "Only the commits " + trunk + " does not have"}
		if l.own {
			own.Icon, own.Glyph, own.Tone, own.Tooltip = layout.IconCheck, "✓", kit.ToneAccent, "Also show the commits "+trunk+" has"
		}
		chips = append(chips, own.Layout())
	}
	var actions []layout.Node
	if toggle {
		tip := "Show Branches"
		if tree {
			tip = "Hide Branches"
		}
		actions = append(actions, kit.Action{ID: idLogTreeToggle, Icon: layout.IconSidebarLeft, Glyph: "◧", Tooltip: tip}.Layout())
	}
	actions = append(actions, kit.Action{ID: idLogRefresh, Icon: layout.IconRepeat, Glyph: "⟳", Tooltip: "Refresh"}.Layout())
	return kit.PaneHeader{Title: "Git Log", Meta: meta, Active: focused, Bare: true, Actions: actions,
		Body: layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Align: layout.AlignCenter, Children: append(chips, layout.NewSpacer())},
	}.Layout()
}

// logFilters is the filters' line; where not all fit, those not in use are
// left out.
func (s *State) logFilters(tree, focused bool) layout.Node {
	l := &s.gitLog
	query := l.query.Layout(idLogQuery, focused && l.field == idLogQuery)
	query.Placeholder, query.W = "Text or hash", layout.Grow(2)
	path := l.path.Layout(idLogPath, focused && l.field == idLogPath)
	path.Placeholder, path.W = "Paths", layout.Grow(1)
	line := func(all bool) layout.Node {
		kids := []layout.Node{query}
		if !tree {
			kids = append(kids, l.branch.LayoutWithButton(layout.Button{NodeBase: layout.NodeBase{ID: idLogBranch, W: layout.Auto().AtMost(logBranchPoints)}}))
			if len(l.shown) > 0 {
				kids = append(kids, kit.Action{ID: idLogScope, Icon: layout.IconClose, Glyph: "×", Tooltip: "Show all branches"}.Layout())
			}
		}
		if all || l.author.Selected() > 0 {
			kids = append(kids, l.author.Layout(idLogAuthor, false))
		}
		if all || l.date.Selected() > 0 {
			kids = append(kids, l.date.Layout(idLogDate, false))
		}
		if all || l.path.Value != "" || l.field == idLogPath {
			kids = append(kids, path)
		}
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), PanePadding: true, PadBottom: 1, Gap: 1}, Align: layout.AlignCenter, Children: kids}
	}
	if tree {
		return layout.Fit{Preferred: line(true), Fallback: line(false), MinWidth: logRoom(minLogCommits)}
	}
	return layout.Fit{Preferred: line(true), Fallback: line(false), MinWidth: logRoom(allLogFilters)}
}

// logBranchPoints is the branch dropdown's width at most.
const logBranchPoints = 180

// logTreePane is the branches: the field that finds one, over the tree,
// only the rows in view drawn.
func (s *State) logTreePane(width int, focused, g bool) layout.Node {
	l, t := &s.gitLog, &s.gitLog.tree
	find := t.find.Layout(idLogFind, focused && l.field == idLogFind)
	find.Placeholder, find.W = "Find a branch", layout.Grow(1)
	rows := s.logTreeRows().rows
	first, end, per := t.lines.window(len(rows), t.scroll.at)
	kids := []layout.Node{s.listSpacer(first, per)}
	active := focused && t.keys && l.field == ""
	for _, r := range rows[first:end] {
		kids = append(kids, s.logTreeRow(r, active))
	}
	kids = append(kids, s.listSpacer(len(rows)-end, per))
	if len(rows) == 0 && !errors.Is(l.err, vcs.ErrNoRepo) {
		text := "Reading the branches…"
		switch {
		case s.branches.err != "" && s.branches.tree == nil:
			text = "Could not read the branches: " + s.branches.err
		case t.find.Value != "" && s.branches.tree != nil:
			text = "No branch matches."
		}
		kids = append(kids, inset(note(text)))
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: idLogTree, W: layout.Fixed(width), H: layout.Grow(1)}, Children: []layout.Node{
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), PanePadding: true, PadBottom: 1}, Align: layout.AlignCenter, Children: []layout.Node{find}},
		hrule(g),
		inPane(s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idLogTreeView, W: layout.Grow(1), H: layout.Grow(1)},
			Child: layout.Col{NodeBase: layout.NodeBase{ID: idLogTreeContent, W: layout.Grow(1)}, Children: kids}}, t.scroll)),
	}}
}

// logTreeRow is one row of the branches, selected when the log shows it;
// the keyboard's own row, when that is another, is marked quietly.
func (s *State) logTreeRow(r logTreeRow, active bool) layout.Node {
	l, info := &s.gitLog, &s.branches.info
	shown := slices.Contains(l.shown, r.key) || r.kind == logRowAll && len(l.shown) == 0
	row := kit.ListRow{ID: logRefPrefix + r.key, Title: r.title, Indent: 2 * r.depth, Disclosure: kit.DisclosureLeaf, Plain: true, Selected: shown, Active: active}
	branch := func(b vcs.Branch) {
		row.Tooltip = b.Name
		if b.Upstream != "" && !b.Gone {
			row.Tooltip += "\nFollows " + b.Upstream
		}
		if b.Worktree != "" {
			row.Meta = "worktree"
			row.Tooltip += "\nChecked out in " + s.tildePath(b.Worktree)
		}
		if counts := branchCounts(b); b.Worktree != "" && b.Unpushed { // the name keeps the room
			row.Tooltip += "\nNo remote has this branch"
			if b.Counted && b.Ahead > 0 {
				row.Tooltip += ": " + commitCount(b.Ahead) + " to push"
			}
		} else if counts != nil {
			row.Trailing = append(row.Trailing, counts)
		}
	}
	switch r.kind {
	case logRowHead:
		row.Strong = true
		row.Leading = []layout.Node{layout.Icon{NodeBase: layout.NodeBase{W: layout.IconSize(), Tooltip: "Checked out here"}, Name: layout.IconCheck, Text: "✓", Style: layout.TextStyle{Color: layout.ColorAccent}}}
		if choice, ok := s.logChoice(refHead); ok {
			branch(choice.branch)
		}
		switch {
		case info.Commit == "":
			row.Meta = "no commits"
		case info.Rebasing == "":
			row.Meta = info.Operation
		}
	case logRowGroup:
		row.Disclosure = kit.DisclosureClosed
		if r.open {
			row.Disclosure = kit.DisclosureOpen
		}
		if r.depth == 0 {
			row.TitleColor = layout.ColorSecondary
		}
	case logRowRef:
		row.Tooltip = shortRef(r.key)
		if strings.HasPrefix(r.key, refsLocal) && r.at < len(info.Local) {
			branch(info.Local[r.at])
		}
	case logRowWorktree:
		if r.at < len(info.Worktrees) {
			w := info.Worktrees[r.at]
			row.Tooltip = s.tildePath(w.Top)
			switch {
			case w.Gone:
				row.Meta, row.Tooltip = "missing", row.Tooltip+"\nThis folder no longer exists"
			case w.Branch == "":
				row.Meta = "detached"
			case w.Branch != r.title && !strings.HasSuffix(w.Branch, "/"+r.title):
				row.Meta = w.Branch
			}
		}
	case logRowSession:
		if sess := s.agents.sessions[r.session]; sess != nil {
			row.Title, row.Leading = sessionTitle(sess), []layout.Node{stateDot(sess.State)}
			row.Disclosure = kit.DisclosureNone // its dot is where a branch's name starts
			row.Tooltip = stateLabel(sess.State) + ": " + row.Title + "\n" + agent.AdapterOf(sess.Agent).Name + ", in " + s.tildePath(sess.Cwd)
		}
	}
	n, ok := row.Layout().(layout.Row)
	if !ok {
		return row.Layout()
	}
	if active && !shown && r.key == l.tree.cursor {
		n.Box.Fill = layout.FillSelectionInactive
	}
	if chevron, ok := n.Children[0].(layout.Icon); ok && r.kind == logRowGroup {
		chevron.ID = logFoldPrefix + r.key
		n.Children[0] = chevron
	}
	return n
}
