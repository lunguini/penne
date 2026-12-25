package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/vcs"
)

// commitHistoryPanel lists the recent messages under the history button,
// by their subjects.
func (s *State) commitHistoryPanel(frameW int) layout.Node {
	c := &s.commit
	end := min(c.hist.top+commitHistoryRowsShow, len(c.history))
	var rows []kit.ListRow
	for i := c.hist.top; i < end; i++ {
		subject, body, _ := strings.Cut(c.history[i], "\n")
		rows = append(rows, kit.ListRow{ID: commitHistoryPrefix + strconv.Itoa(i), Title: subject, Selected: i == c.hist.cursor, Active: true, Tooltip: strings.TrimSpace(body)})
	}
	return kit.Popover{ID: idCommitHistoryPanel, Anchor: idCommitHistory, Width: popoverWidth(frameW, 64, 30), Rows: rows, Empty: "No commits yet"}.Layout()
}

// commitPane draws the Commit tool window.
func (s *State) commitPane(frameW int, g bool) layout.Node {
	c := &s.commit
	focused := s.focused() == PaneCommit
	short, low := s.commitRoom()
	compact := short || len(c.rows) >= 3 && s.frameH <= 40
	low = low && len(c.rows) > 0
	actions := []layout.Node{
		kit.Action{ID: idCommitFetch, Icon: layout.IconRepeat, Glyph: "⟳", Tooltip: "Fetch"}.Layout(),
		kit.Action{ID: idCommitPull, Icon: layout.IconArrowDown, Glyph: "↓", Tooltip: s.tip("Pull (merges or rebases as git config says)", mPull)}.Layout(),
		kit.Action{ID: idCommitPush, Icon: layout.IconArrowUp, Glyph: "↑", Tooltip: s.tip("Push", mPush)}.Layout(),
	}
	head := kit.PaneHeader{Title: "Commit", Meta: s.commitBranchMeta(), Actions: actions, Bare: true, Active: focused}.Layout()
	kids := []layout.Node{head}
	banner := s.operationBanner(g, compact)
	if banner != nil && !low {
		kids = append(kids, banner)
	}
	var body layout.Node
	switch {
	case c.noRepo:
		body = inset(emptyState("Not in a git repository", "The workspace is in no git repository, so there is nothing to commit.", true))
	case !c.loaded:
		body = inset(note("Reading changes…"))
	case len(c.rows) == 0:
		body = inset(emptyState("No changes", "Edits to files in the repository show here, ready to stage and commit.", true))
	default:
		rows := make([]layout.Node, 0, len(c.rows))
		for i, r := range c.rows {
			rows = append(rows, s.commitRowNode(i, r, focused && !c.typing, g))
		}
		all := []layout.Node{layout.Col{NodeBase: layout.NodeBase{ID: idCommitRows, W: layout.Grow(1)}, Children: rows}}
		if low { // the rest of the form under the list, in its scroll
			if banner != nil {
				all = append(all, banner)
			}
			if failed := s.commitFailedNode(g); failed != nil {
				all = append(all, failed)
			}
			all = append(all, s.commitMessage(focused, g, true)...)
		}
		content := layout.Col{NodeBase: layout.NodeBase{ID: idCommitContent, W: layout.Grow(1)}, Children: all}
		body = s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idCommitView, W: layout.Grow(1), H: layout.Grow(1)}, Child: content}, c.scroll)
	}
	kids = append(kids, layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Children: []layout.Node{body}})
	if c.busy != "" || c.err != "" {
		text, style := c.busy, subtle
		if c.busy == "" {
			text, style = c.err, layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorDanger}
		}
		kids = append(kids, inset(layout.Label{NodeBase: layout.NodeBase{PadTop: 1, PadBottom: 1}, Text: text, Style: style, Wrap: true}))
	}
	if failed := s.commitFailedNode(g); failed != nil && !low {
		kids = append(kids, failed)
	}
	var above []layout.Node // the buttons
	if !low {
		above = s.commitMessage(focused, g, compact)
	}
	kids = append(kids, hrule(g), s.commitForm(above, g, compact))
	return layout.Col{NodeBase: layout.NodeBase{ID: idCommitPane, W: layout.Fixed(s.treeWidth(frameW)), H: layout.Grow(1), Box: s.paneBox()}, Children: kids}
}

// commitBranchMeta is the header's branch, with how far it is ahead of
// and behind its upstream.
func (s *State) commitBranchMeta() string {
	info := s.branches.info
	if info.Top == "" {
		return ""
	}
	return info.Branch + aheadBehind(info)
}

// aheadBehind is " ↑a ↓b" for the current branch against its upstream, or
// that it was not pushed ("" when even, or there is nothing to push to).
func aheadBehind(info vcs.BranchState) string {
	b, ok := currentBranchOf(info)
	switch {
	case !ok:
		return ""
	case b.Unpushed:
		return " · " + notPushed(b)
	}
	out := ""
	if b.Ahead > 0 {
		out += " ↑" + strconv.Itoa(b.Ahead)
	}
	if b.Behind > 0 {
		out += " ↓" + strconv.Itoa(b.Behind)
	}
	return out
}

// commitRowNode is a group's header (with its count and Stage All or
// Unstage All) or a file (its status letter, name and folder, and its
// stage or unstage button).
func (s *State) commitRowNode(i int, r commitRow, active, g bool) layout.Node {
	id := commitRowPrefix + strconv.Itoa(i)
	act := func(icon layout.IconName, glyph, tip string) layout.Node {
		return kit.Action{ID: id + commitActSuffix, Icon: icon, Glyph: glyph, Tooltip: tip}.Layout()
	}
	stage := func(what string) layout.Node {
		if r.area == vcs.Staged {
			return act(layout.IconMinus, "−", "Unstage "+what)
		}
		if r.area == vcs.Conflicted {
			return act(layout.IconCheck, "✓", "Mark "+what+" resolved (stage it)")
		}
		return act(layout.IconPlus, "+", "Stage "+what)
	}
	if r.header {
		disc := kit.DisclosureOpen
		if s.commit.folded[r.area] {
			disc = kit.DisclosureClosed
		}
		trailing := []layout.Node{kit.Badge{Text: strconv.Itoa(r.count)}.Layout()}
		if r.area != areaStash && r.area != vcs.Conflicted {
			trailing = append(trailing, stage("all"))
		}
		return kit.ListRow{
			ID: id, Title: areaTitle(r.area), Strong: true, Disclosure: disc, Selected: i == s.commit.list.Cursor(), Active: active, Plain: true,
			Trailing: trailing,
		}.Layout()
	}
	if r.area == areaStash {
		return kit.ListRow{
			ID: id, Title: stashTitle(r.stash), Meta: r.stash.Ref, Disclosure: kit.DisclosureLeaf, Selected: i == s.commit.list.Cursor(), Active: active,
			Tooltip:  r.stash.Message + "\n" + r.stash.When.Format(dayTimeLayout),
			Trailing: []layout.Node{act(layout.IconArrowDown, "⤓", "Pop: bring its changes back and drop it")},
		}.Layout()
	}
	name, dir := baseName(r.entry.Path), parentPath(r.entry.Path)
	letter := string(rune(r.entry.Status))
	color := layout.ColorWarning
	switch {
	case r.area == vcs.Conflicted:
		letter, color = "!", layout.ColorDanger
	case r.area == vcs.Untracked:
		letter, color = "U", layout.ColorSuccess
	case r.entry.Status == vcs.Added:
		color = layout.ColorSuccess
	case r.entry.Status == vcs.Deleted:
		color = layout.ColorDanger
	}
	title := name
	if from := r.entry.From; from != "" { // moved, its name kept: the tooltip has the folders
		if title = baseName(from) + " → " + name; baseName(from) == name {
			title = name
			dir = cmp.Or(parentPath(from), ".") + " → " + cmp.Or(dir, ".")
		}
	}
	row := kit.ListRow{
		ID: id, Title: title, Meta: dir, KeepEnd: kit.NameEnd(name), Selected: i == s.commit.list.Cursor(), Active: active,
		Disclosure: kit.DisclosureLeaf, Tooltip: renamedPath(r.entry.From, r.entry.Path), TitleColor: color,
		Trailing: []layout.Node{statusLetter(letter, layout.TextStyle{Role: layout.TextMeta, Color: color}), stage(name)},
	}
	if g {
		row.Icon, row.IconColor = fileIcon(r.entry.Path), s.fileIconColor(r.entry.Path)
	}
	// The name keeps its room: the folder shows only where all fits, the
	// status letter (its colour says it too) only where the name does.
	noDir := row
	noDir.Meta = ""
	bare := noDir
	bare.Trailing = bare.Trailing[1:]
	return layout.Fit{Preferred: row.Layout(), Measure: row.Natural(), Fallback: layout.Fit{
		Preferred: noDir.Layout(), Measure: noDir.Natural(), Fallback: bare.Layout(),
	}}
}

// statusLetter is a changed file's letter; all are as wide as the widest,
// so what follows them lines up.
func statusLetter(letter string, style layout.TextStyle) layout.Node {
	word := map[string]string{"M": "modified", "A": "added", "D": "deleted", "R": "renamed", "U": "new", "!": "in conflict"}[letter]
	return layout.Label{NodeBase: layout.NodeBase{Access: layout.Access{Label: word}}, Text: letter, Style: style, Reserve: []layout.Run{{Text: "M", Style: layout.TextStyle{Role: style.Role, Bold: style.Bold}}, {Text: "M "}}}
}

// commitRoom reports whether the pane is too short for the whole form
// beside three rows of the list, and even for the compact one.
func (s *State) commitRoom() (short, low bool) {
	const listRows = 3
	room := s.paneRoom(toolCommit) - s.commitFailedRoom()
	if s.line <= 0 { // the header, the message, the options and the buttons, a line each
		return room < 4+commitMessageLines-2+listRows, room < 4+listRows
	}
	size := s.design().Size
	compact := size.Bar + 3*size.Control + listRows*size.Row + s.design().Space[1]
	if s.branches.info.Operation != "" { // its banner
		compact += 2 * size.Control
	}
	roomy := compact + commitMessageLines*s.line + 3*size.Control // its paddings, and a banner on more lines
	return room < roomy, room < compact
}

// commitForm is the commit buttons under what is above them: the message and
// its options, but in a low pane.
func (s *State) commitForm(above []layout.Node, g, compact bool) layout.Node {
	base := layout.NodeBase{W: layout.Grow(1), PanePadding: true, Gap: 1, PadTop: 1, PadBottom: 1}
	if compact {
		base.PanePadding = false
		base.Gap, base.PadTop, base.PadBottom = 0, 0, 0
		if g { // off the pane's edges, as the list is
			base.PadLeft, base.PadRight, base.PadBottom = 1, 1, 1
		}
	}
	return layout.Col{NodeBase: base, Children: append(above, s.commitButtons(g))}
}

// commitMessage is the message field and the line of options under it.
func (s *State) commitMessage(focused, g, compact bool) []layout.Node {
	c := &s.commit
	in := c.msg.Layout(idCommitMessage, focused && c.typing)
	in.W, in.H = layout.Grow(1), layout.Fixed(commitMessageLines)
	if !g { // a terminal's lines are scarcer than a window's
		in.H = layout.Fixed(commitMessageLines - 2)
	}
	if compact {
		in.H = layout.Fixed(1)
		if g {
			in.H = layout.ControlSize()
		}
	}
	in.Placeholder = "Commit message"
	subject, rest, _ := strings.Cut(c.msg.Value(), "\n")
	var hint layout.Node = &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}}
	if n := utf8.RuneCountInString(subject); n > 0 {
		// The whole hint where it fits, else its short form: the count alone.
		text, short, color, tip := strconv.Itoa(n)+" / "+strconv.Itoa(commitSubjectAdvised), strconv.Itoa(n), layout.ColorMuted, "The subject's length: git tools cut it past "+strconv.Itoa(commitSubjectAdvised)
		if n > commitSubjectAdvised {
			text, color = strconv.Itoa(n)+" / "+strconv.Itoa(commitSubjectAdvised)+": shorten the subject", layout.ColorWarning
		}
		if line2, _, _ := strings.Cut(rest, "\n"); strings.TrimSpace(line2) != "" {
			text, short, color, tip = "Leave a blank line after the subject", "Blank line", layout.ColorWarning, "Git reads the first paragraph as the subject: leave a blank line after it"
		}
		label := func(text string, grow bool) layout.Node {
			l := layout.Label{NodeBase: layout.NodeBase{Tooltip: tip}, Text: text, Style: layout.TextStyle{Role: layout.TextMeta, Color: color}, Truncate: grow}
			if grow {
				l.W = layout.Grow(1)
			}
			return l
		}
		hint = layout.Fit{Preferred: label(text, true), Measure: label(text, false), Fallback: label(short, true)}
	}
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	amend := c.amend.Layout(idCommitAmend, layout.ToggleCheckbox, "Amend", false) // no keyboard focus of its own
	amend.Tooltip = "Replace the last commit with this one"
	options := layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: h, Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		amend,
		hint,
		kit.Action{ID: idCommitStash, Icon: layout.IconLibrary, Glyph: "⇣", Tooltip: s.tip("Stash every change, untracked files too, named by the message", mStash)}.Layout(),
		kit.Action{ID: idCommitHistory, Icon: layout.IconClock, Glyph: "⌚", Tooltip: "Recent messages"}.Layout(),
	}}
	return []layout.Node{in, options}
}

// commitButtons are Commit and Commit and Push.
func (s *State) commitButtons(g bool) layout.Node {
	c := &s.commit
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	label := "Commit"
	switch {
	case s.branches.info.Operation == "rebasing":
		label = "Continue Rebase"
	case s.branches.info.Operation == "merging":
		label = "Commit Merge"
	case c.amend.Checked:
		label = "Amend"
	}
	// A commit waits for every conflict to be resolved.
	disabled := c.busy != "" || slices.ContainsFunc(c.work.Entries, func(e vcs.Entry) bool { return e.Area == vcs.Conflicted })
	commit := layout.Button{NodeBase: layout.NodeBase{ID: idCommitButton, PadLeft: 1, PadRight: 1, Tooltip: s.tip(label+" what is staged", mCommit)}, Label: label, Default: true, Disabled: disabled}
	pushTip := label + ", then push"
	row := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: h, Gap: 1}, Align: layout.AlignCenter, Children: kids}
	}
	natural := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{H: h, Gap: 1}, Align: layout.AlignCenter, Children: kids}
	}
	// Both buttons with their words where they fit; else Commit and an
	// icon that pushes after it.
	spacer := &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}}
	push := layout.Button{NodeBase: layout.NodeBase{ID: idCommitPushButton, PadLeft: 1, PadRight: 1, Tooltip: pushTip}, Label: label + " and Push", Disabled: disabled}
	var buttons layout.Node = layout.Fit{
		Measure:   natural(commit, push),
		Preferred: row(commit, push, spacer),
		Fallback:  row(commit, kit.Action{ID: idCommitPushButton, Icon: layout.IconArrowUp, Glyph: "↑", Tooltip: pushTip}.Layout(), spacer),
	}
	if s.branches.info.Operation == "rebasing" { // the rebase's commits keep their messages
		buttons = row(commit, spacer)
	}
	return buttons
}
