package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/vcs"
)

const (
	idBranchButton  = "branch.button"
	idBranchPanel   = "branch.panel"
	idBranchQuery   = "branch.query"
	idBranchInput   = "branch.input"
	branchRowPrefix = "branch.row:"
	// A row's › opens its actions (<prefix><row index>); the submenu's
	// rows are <subActPrefix><action index>.
	branchSubPrefix    = "branch.sub:"
	branchSubActPrefix = "branch.subact:"
	idBranchSubmenu    = "branch.submenu"
	branchRows         = 10
	branchWidth        = 60
)

const (
	actBranchCheckout = "branch.checkout"
	actBranchNew      = "branch.new"
	actBranchMerge    = "branch.merge"
	actBranchRebase   = "branch.rebase"
	actBranchCompare  = "branch.compare"
	actBranchRename   = "branch.rename"
	actBranchDelete   = "branch.delete"
)

type branchesState struct {
	workspace string
	info      vcs.BranchState
	open      bool
	loading   bool
	polling   bool
	idle      int // polls let pass outside a repository
	query     flatui.TextField
	input     flatui.TextField
	listScroll
	mode       string
	start      string
	target     string
	busy       *string // also identifies the command that owns this label
	err        string
	confirming *flatte.AlertDialog
	pending    *branchAction
	saving     bool
	// sub is the row whose actions submenu is open (-1: none), subCursor
	// the action highlighted in it.
	sub, subCursor int
}

type branchChoice struct {
	branch vcs.Branch
	remote bool
}

type branchAction struct {
	kind   string
	name   string
	start  string
	top    string
	remote bool
}

func (s *State) watchBranches(fx flatte.Effects[State]) {
	s.loadBranches(fx)
	_ = flatte.Every(fx, "branches.watch", 2*time.Second, func(s *State, _ time.Time) { s.branchTick(fx) })
}

func (s *State) loadBranches(fx flatte.Effects[State]) {
	if s.noFolder {
		return
	}
	root := s.project()
	if s.branchesHeld() && s.branches.workspace != "" {
		root = s.branches.workspace
	}
	if s.branches.workspace != root { // what was known of it shows at once
		s.cancelFieldPaste(&s.branches.query, &s.branches.input)
		s.branches = branchesState{workspace: root, info: s.branchesSeen[root]}
	}
	s.branches.loading = true
	listBranches := s.deps.listBranches
	flatte.Latest(fx, "branches.list",
		func(ctx context.Context) (vcs.BranchState, error) { return listBranches(ctx, root) },
		func(s *State, state vcs.BranchState, err error) {
			if s.branches.workspace != root {
				return
			}
			s.branches.loading = false
			if errors.Is(err, vcs.ErrNoRepo) {
				s.branches.info, s.branches.err = vcs.BranchState{}, ""
				return
			}
			if err != nil {
				s.branches.err = err.Error()
				return
			}
			moved := false
			if was := s.branches.info; was.Top == state.Top && was.Commit != "" && was.Commit != state.Commit && !s.branchWriteActive {
				s.reloadDiffBases(state.Top, fx) // moved outside Penne since the last look
				s.refreshChanges(state.Top, fx)
				moved = true
			}
			s.branches.info = state
			if s.gitLog.open {
				s.syncLogBranches()
			}
			if moved {
				s.reloadGitLog(fx)
			}
			if s.branchesSeen == nil {
				s.branchesSeen = map[string]vcs.BranchState{}
			}
			s.branchesSeen[root] = state
			s.branchClamp()
		})
}

func (s *State) branchTick(fx flatte.Effects[State]) {
	if s.branches.workspace == "" {
		s.loadBranches(fx)
		return
	}
	if s.branches.loading {
		return
	}
	if s.branches.info.Top == "" { // no repository: look now and then for one
		if s.branches.idle++; s.branches.idle%15 == 0 {
			s.loadBranches(fx)
		}
		return
	}
	if s.branchWriteActive || s.branches.busy != nil || s.branches.polling {
		return
	}
	s.branches.polling = true
	root, dir := s.root, s.branches.info.Top
	gitDir := s.branches.info.GitDir
	flatte.Go(fx, "branches.head",
		func(ctx context.Context) (vcs.BranchState, error) { return vcs.PollHead(ctx, dir, gitDir) },
		func(s *State, state vcs.BranchState, err error) {
			if s.root != root {
				return
			}
			s.branches.polling = false
			if s.branches.info.Top != dir || s.branchWriteActive || s.branches.busy != nil {
				return
			}
			if err != nil { // the repository is gone, or another
				s.loadBranches(fx)
				return
			}
			old := s.branches.info
			changed := old.Branch != state.Branch || old.Head != state.Head || old.Operation != state.Operation
			moved := old.Commit != state.Commit
			s.branches.info.Branch, s.branches.info.Head, s.branches.info.Commit = state.Branch, state.Head, state.Commit
			s.branches.info.Operation = state.Operation
			s.branches.info.Detached = state.Detached
			if changed {
				s.loadBranches(fx)
			}
			if moved { // committed, reset or checked out outside Penne
				s.reblame(dir, fx)
				s.reloadDiffBases(dir, fx)
				s.refreshChanges(dir, fx)
			}
		})
}

func (s *State) openBranches(fx flatte.Effects[State]) {
	if s.branches.info.Top == "" {
		return
	}
	if !s.branches.open {
		s.closeOverlay()
	}
	s.branches.open = true
	s.branches.mode = ""
	s.branches.query = flatui.TextField{}
	s.branches.input = flatui.TextField{}
	s.branches.err = ""
	s.branches.cursor, s.branches.top = 0, 0
	s.branches.sub = -1
	s.loadBranches(fx)
}

// closeBranches closes the popover; a switch waiting for files to be saved
// is off.
func (s *State) closeBranches() {
	s.cancelFieldPaste(&s.branches.query, &s.branches.input)
	s.branches.open = false
	s.branches.saving, s.branches.pending = false, nil
}

// branchLabel is the most characters of a branch's name in the title bar.
const branchLabel = 48

func (s *State) branchButton(g bool) layout.Node {
	name := s.branches.info.Branch
	label := name
	if r := []rune(name); len(r) > branchLabel {
		label = string(r[:branchLabel-1]) + "…"
	}
	if s.branches.info.Operation != "" {
		label += " · " + s.branches.info.Operation
	}
	tip := s.tip("Branch "+name+": switch, create, merge, pull, push", mBranches)
	if !g {
		return layout.Button{
			NodeBase: layout.NodeBase{ID: idBranchButton, H: layout.Fixed(1), PadLeft: 1, PadRight: 1, Tooltip: tip, Box: layout.Box{Round: true, Interactive: true}},
			Label:    label + " ▾", Plain: true, Style: subtle,
		}
	}
	// A window's selector is a quiet title bar button, as the project's
	// name beside it is text: the branch icon, the name, a small chevron;
	// the hover wash (or its open popover's selection) shows it is one.
	// The search field next to it is the filled one: fields fill, buttons
	// stay quiet.
	return titleButton(idBranchButton, layout.IconBranch, label, tip, s.branches.open,
		layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(10)}, Name: layout.IconChevronDown, Text: "▾", Style: subtle})
}

func (s *State) branchChoices() []branchChoice {
	var locals, remotes []branchChoice
	var localNames, remoteNames []string
	for _, b := range s.branches.info.Local {
		locals = append(locals, branchChoice{branch: b})
		localNames = append(localNames, b.Name)
	}
	for _, b := range s.branches.info.Remote {
		remotes = append(remotes, branchChoice{branch: b, remote: true})
		remoteNames = append(remoteNames, b.Name)
	}
	var choices []branchChoice
	for _, h := range fuzzy.Rank(s.branches.query.Value, localNames, 0) {
		choices = append(choices, locals[h.Index])
	}
	for _, h := range fuzzy.Rank(s.branches.query.Value, remoteNames, 0) {
		choices = append(choices, remotes[h.Index])
	}
	return choices
}

func (s *State) branchClamp() {
	choices := s.branchChoices()
	if len(choices) == 0 {
		s.branches.cursor, s.branches.top = 0, 0
		return
	}
	s.branches.cursor = min(max(s.branches.cursor, 0), len(choices)-1)
	rows := s.branchVisibleRows()
	s.branches.reveal(s.branches.cursor, rows)
	s.branches.top = max(min(s.branches.top, len(choices)-rows), 0)
}

func (s *State) branchVisibleRows() int {
	return max(1, min(branchRows, s.frameH-9))
}

func (s *State) branchMove(n int) {
	s.branches.sub = -1
	choices := s.branchChoices()
	if len(choices) == 0 {
		return
	}
	s.branches.cursor = min(max(s.branches.cursor+n, 0), len(choices)-1)
	s.branchClamp()
}

func (s *State) branchKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	b := &s.branches
	if b.confirming != nil || b.busy != nil {
		if k.Key == flatte.KeyEscape && b.busy == nil {
			b.confirming = nil
		}
		return
	}
	if b.mode != "" {
		switch k.Key {
		case flatte.KeyEscape:
			s.cancelFieldPaste(&b.input)
			b.mode, b.start, b.target, b.input = "", "", "", flatui.TextField{}
		case flatte.KeyEnter:
			s.branchSubmit(fx)
		default:
			s.inputEvent(k, fx)
		}
		return
	}
	if b.sub >= 0 && s.branchSubKey(k, fx) {
		return
	}
	switch {
	case k.Key == flatte.KeyEscape:
		s.closeBranches()
	case k.Key == flatte.KeyRight && b.query.Cursor >= len(b.query.Value): // the selected branch's actions
		s.openBranchSub(b.cursor)
	case k.Key == flatte.KeyEnter:
		choices := s.branchChoices()
		if b.cursor < len(choices) {
			s.requestBranchCheckout(branchAction{kind: actBranchCheckout, name: choices[b.cursor].branch.Name, remote: choices[b.cursor].remote}, fx)
		}
	case k.Key == flatte.KeyUp || k.Key == flatte.KeyCharacter && k.Mod == flatte.ModCtrl && k.Rune == 'k':
		s.branchMove(-1)
	case k.Key == flatte.KeyDown || k.Key == flatte.KeyCharacter && k.Mod == flatte.ModCtrl && k.Rune == 'j':
		s.branchMove(1)
	case k.Key == flatte.KeyPageUp:
		s.branchMove(-s.branchVisibleRows())
	case k.Key == flatte.KeyPageDown:
		s.branchMove(s.branchVisibleRows())
	default:
		b.sub = -1 // a new filter: the rows move under it
		s.inputEvent(k, fx)
	}
}

func (s *State) branchMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	if m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown { // only then rank the choices
		s.branches.wheel(m, len(s.branchChoices()), s.branchVisibleRows())
		return
	}
	if m.Button != flatte.MouseLeft || m.Action != flatte.MousePress {
		return
	}
	if s.branches.confirming != nil || s.branches.busy != nil {
		return
	}
	switch {
	case m.Target == idBranchButton: // its button again: a toggle
		s.closeBranches()
	case m.Target == idBranchPanel:
		s.branches.sub = -1
	case m.Target == idBranchQuery, m.Target == idBranchInput:
		s.inputEvent(m, fx)
	case m.Target == "branch.new":
		s.branchNew("HEAD")
	case m.Target == "branch.fetch":
		s.branchWrite("Fetching…", vcs.Fetch, nil, false, fx)
	case m.Target == "branch.pull":
		s.branchWrite("Pulling…", vcs.Pull, nil, true, fx)
	case m.Target == "branch.push":
		s.branchPush(fx)
	case m.Target == "branch.abort":
		s.confirmBranchAbort(fx)
	case strings.HasPrefix(m.Target, branchSubPrefix): // a row's ›: its actions, or closed again
		if i, err := strconv.Atoi(strings.TrimPrefix(m.Target, branchSubPrefix)); err == nil {
			if s.branches.sub == i {
				s.branches.sub = -1
			} else {
				s.openBranchSub(i)
			}
		}
	case strings.HasPrefix(m.Target, branchSubActPrefix):
		if n, err := strconv.Atoi(strings.TrimPrefix(m.Target, branchSubActPrefix)); err == nil {
			s.runBranchSub(n, fx)
		}
	case m.Target == idBranchSubmenu:
	case strings.HasPrefix(m.Target, branchRowPrefix):
		if i, err := strconv.Atoi(strings.TrimPrefix(m.Target, branchRowPrefix)); err == nil {
			choices := s.branchChoices()
			if i >= 0 && i < len(choices) {
				s.branches.cursor = i
				s.requestBranchCheckout(branchAction{kind: actBranchCheckout, name: choices[i].branch.Name, remote: choices[i].remote}, fx)
			}
		}
	case strings.HasPrefix(m.Target, "branch."):
	default:
		s.closeBranches()
	}
}

// branchPanel is the branch popover (kit.Popover): the filter as its
// field, a line of chips for the repository's actions, the local and
// remote branches as rows — the current one checked, ahead and behind at
// their end, Merge and Rebase on the selected one — and what Enter does
// in its footer. Its other actions are the rows' context menu.
func (s *State) branchPanel(frameW, frameH int) layout.Node {
	b := &s.branches
	field := b.query.Layout(idBranchQuery, b.mode == "")
	field.Placeholder = "Filter branches"
	field.W = layout.Grow(1)
	var children []layout.Node
	if b.mode != "" {
		in := b.input.Layout(idBranchInput, true)
		in.W, in.Placeholder = layout.Grow(1), "Branch name"
		if b.mode == "rename" {
			in.Placeholder = "New name for " + b.target
		}
		children = append(children, layout.Row{NodeBase: layout.NodeBase{H: layout.ControlSize()}, Align: layout.AlignCenter, Children: []layout.Node{in}})
	}
	children = append(children, layout.Row{NodeBase: layout.NodeBase{H: layout.ControlSize(), Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		kit.Chip{ID: "branch.new", Text: "New branch…", Icon: layout.IconPlus, Glyph: "+"}.Layout(),
		layout.NewSpacer(),
		// The remote's actions as quiet icons, the one accent being New branch.
		kit.Action{ID: "branch.fetch", Icon: layout.IconRepeat, Glyph: "⟳", Tooltip: "Fetch from the remotes"}.Layout(),
		kit.Action{ID: "branch.pull", Icon: layout.IconArrowDown, Glyph: "↓", Tooltip: "Pull " + b.info.Branch}.Layout(),
		kit.Action{ID: "branch.push", Icon: layout.IconArrowUp, Glyph: "↑", Tooltip: "Push " + b.info.Branch}.Layout(),
	}})
	busy := ""
	if b.busy != nil {
		busy = *b.busy
	} else if s.gitBusy() {
		busy = "Git operation finishing…"
	}
	if busy != "" {
		children = append(children, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize()}, Text: busy, Style: subtle})
	}
	if b.err != "" {
		children = append(children, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize()}, Text: b.err, Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorWarning}, Truncate: true})
	}
	if b.info.Operation != "" {
		op := "Abort " + operationName(b.info.Operation)
		children = append(children, layout.Row{NodeBase: layout.NodeBase{H: layout.ControlSize(), Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: b.info.Operation, Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorWarning}},
			kit.Chip{ID: "branch.abort", Text: op, Tone: kit.ToneWarning}.Layout(),
		}})
	}
	choices := s.branchChoices()
	visible := max(1, min(branchRows, frameH-9))
	start, end := b.top, min(b.top+visible, len(choices))
	rows := make([]kit.ListRow, 0, max(end-start, 0))
	for i := start; i < end; i++ {
		rows = append(rows, s.branchRow(i, choices[i], i == b.cursor))
	}
	empty := "No branches"
	if b.query.Value != "" {
		empty = "No matching branches"
	}
	if b.loading {
		empty = "Loading branches…"
	}
	footer := "↩ check out · → actions"
	return kit.Popover{ID: idBranchPanel, Anchor: idBranchButton, Width: popoverWidth(frameW, branchWidth, 36).AtMost(branchPoints),
		Field: field, FieldIcon: layout.IconSearch, Inset: true, Children: children, Rows: rows, Empty: empty, Footer: footer}.Layout()
}

// branchPoints is the branch popover's width in a window, at most.
const branchPoints = 400

// branchRow is one branch as a popover row: the current one checked (the
// others with the branch icon), remotes in secondary text, ahead and
// behind at its end; the selected one also offers Merge and Rebase onto
// it, as its context menu does.
func (s *State) branchRow(i int, choice branchChoice, selected bool) kit.ListRow {
	group := "Local"
	if choice.remote {
		group = "Remote"
	}
	row := kit.ListRow{ID: branchRowPrefix + strconv.Itoa(i), Icon: layout.IconBranch, Title: choice.branch.Name, Group: group,
		Selected: selected, Active: true}
	if choice.remote {
		row.TitleColor = layout.ColorSecondary
	}
	if choice.branch.Current {
		row.Icon, row.Glyph = layout.IconCheck, "✓"
	}
	var counts []string
	if choice.branch.Ahead > 0 {
		counts = append(counts, fmt.Sprintf("↑%d", choice.branch.Ahead))
	}
	if choice.branch.Behind > 0 {
		counts = append(counts, fmt.Sprintf("↓%d", choice.branch.Behind))
	}
	if len(counts) > 0 {
		row.Trailing = append(row.Trailing, layout.Label{Text: strings.Join(counts, " "), Style: layout.TextStyle{Role: layout.TextMeta}})
	}
	// Its actions behind a ›, as IntelliJ's branch rows: → or a click on
	// it opens them beside the row.
	color := layout.ColorMuted
	if selected || s.branches.sub == i {
		color = layout.ColorSecondary
	}
	row.Trailing = append(row.Trailing, kit.Action{ID: branchSubPrefix + strconv.Itoa(i), Icon: layout.IconChevronRight, Glyph: "›",
		Tooltip: "Actions for " + choice.branch.Name, Color: color}.Layout())
	return row
}

// branchMenuItem is one action a branch offers, in its submenu and its
// context menu alike.
type branchMenuItem struct {
	kind, arg, label string
	disabled         bool
	sepBefore        bool // a context menu's separator before it
}

// branchActions is what choice offers: check it out, branch from it,
// merge it in, rebase onto it, compare with it; a local one is renamed and
// deleted too. The current branch cannot be merged, rebased onto, compared
// with or deleted.
func (s *State) branchActions(choice branchChoice) []branchMenuItem {
	ref, cur := branchRef(choice), !choice.remote && choice.branch.Current
	items := []branchMenuItem{
		{kind: actBranchCheckout, arg: ref, label: "Checkout"},
		{kind: actBranchNew, arg: ref, label: "New Branch from Here…"},
		{kind: actBranchMerge, arg: ref, label: "Merge into Current", disabled: cur, sepBefore: true},
		{kind: actBranchRebase, arg: ref, label: "Rebase Current onto This", disabled: cur},
		{kind: actBranchCompare, arg: choice.branch.Name, label: "Compare with Current", disabled: cur},
	}
	if !choice.remote {
		items = append(items,
			branchMenuItem{kind: actBranchRename, arg: choice.branch.Name, label: "Rename…", sepBefore: true},
			branchMenuItem{kind: actBranchDelete, arg: choice.branch.Name, label: "Delete…", disabled: cur})
	}
	return items
}

// openBranchSub opens row i's actions, its first enabled one highlighted.
func (s *State) openBranchSub(i int) {
	choices := s.branchChoices()
	if i < 0 || i >= len(choices) {
		return
	}
	s.branches.cursor, s.branches.sub, s.branches.subCursor = i, i, 0
	s.moveBranchSub(0)
}

// moveBranchSub moves the submenu's highlight n actions, over disabled
// ones (0: onto the first enabled one from where it is).
func (s *State) moveBranchSub(n int) {
	b := &s.branches
	choices := s.branchChoices()
	if b.sub < 0 || b.sub >= len(choices) {
		return
	}
	items := s.branchActions(choices[b.sub])
	enabled := func(i int) bool { return i >= 0 && i < len(items) && !items[i].disabled }
	step, count := 1, n
	if n < 0 {
		step, count = -1, -n
	}
	i := b.subCursor
	if n == 0 {
		for i < len(items) && !enabled(i) {
			i++
		}
		if enabled(i) {
			b.subCursor = i
		}
		return
	}
	for range count {
		j := i + step
		for j >= 0 && j < len(items) && !enabled(j) {
			j += step
		}
		if !enabled(j) {
			break
		}
		i = j
	}
	b.subCursor = i
}

// branchSubKey handles a key while a submenu is open; false leaves it to
// the popover (typing goes to the filter, closing the submenu).
func (s *State) branchSubKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	b := &s.branches
	switch k.Key {
	case flatte.KeyUp:
		s.moveBranchSub(-1)
	case flatte.KeyDown:
		s.moveBranchSub(1)
	case flatte.KeyEnter:
		s.runBranchSub(b.subCursor, fx)
	case flatte.KeyLeft, flatte.KeyEscape:
		b.sub = -1
	default:
		return false
	}
	return true
}

// runBranchSub runs the open submenu's action n (a disabled one does
// nothing) and closes the submenu.
func (s *State) runBranchSub(n int, fx flatte.Effects[State]) {
	b := &s.branches
	choices := s.branchChoices()
	if b.sub < 0 || b.sub >= len(choices) {
		return
	}
	items := s.branchActions(choices[b.sub])
	if n < 0 || n >= len(items) || items[n].disabled {
		return
	}
	b.sub = -1
	s.branchContextAction(items[n].kind, items[n].arg, fx)
}

// branchSubmenu is the open submenu beside its row, or nil.
func (s *State) branchSubmenu() layout.Node {
	b := &s.branches
	choices := s.branchChoices()
	if !b.open || b.sub < 0 || b.sub >= len(choices) || b.sub < b.top || b.sub >= b.top+s.branchVisibleRows() {
		return nil
	}
	items := s.branchActions(choices[b.sub])
	rows := make([]kit.ListRow, len(items))
	for n, it := range items {
		rows[n] = kit.ListRow{ID: branchSubActPrefix + strconv.Itoa(n), Icon: branchActionIcon(it.kind), Title: it.label,
			Disabled: it.disabled, Selected: n == b.subCursor && !it.disabled, Active: true}
	}
	return kit.Popover{ID: idBranchSubmenu, Anchor: branchRowPrefix + strconv.Itoa(b.sub), Beside: true, Rows: rows}.Layout()
}

// branchActionIcon is an action's icon in the submenu.
func branchActionIcon(kind string) layout.IconName {
	switch kind {
	case actBranchCheckout: // the branch icon: a check would read as "current"
		return layout.IconBranch
	case actBranchNew:
		return layout.IconPlus
	case actBranchMerge:
		return layout.IconArrowDown
	case actBranchRebase:
		return layout.IconRepeat
	case actBranchCompare:
		return layout.IconEqualizer
	case actBranchRename:
		return layout.IconText
	case actBranchDelete:
		return layout.IconClose
	}
	return layout.IconBlank
}

// branchRef is a choice's full ref, as the context menu's actions take it.
func branchRef(choice branchChoice) string {
	if choice.remote {
		return "refs/remotes/" + choice.branch.Name
	}
	return "refs/heads/" + choice.branch.Name
}

func (s *State) branchNew(start string) {
	s.cancelFieldPaste(&s.branches.input)
	s.branches.mode, s.branches.start, s.branches.target, s.branches.input = "new", start, "", flatui.TextField{}
}

func (s *State) branchSubmit(fx flatte.Effects[State]) {
	b := &s.branches
	name := strings.TrimSpace(b.input.Value)
	if name == "" {
		b.err = "Enter a branch name"
		return
	}
	a := branchAction{kind: b.mode, name: name, start: b.start, remote: false}
	if b.mode == "rename" {
		a.kind, a.start = actBranchRename, b.target
	}
	s.cancelFieldPaste(&b.input)
	b.mode, b.start, b.target, b.input = "", "", "", flatui.TextField{}
	if a.kind == "new" {
		a.kind = actBranchNew
	}
	switch a.kind {
	case actBranchNew:
		s.requestBranchCheckout(a, fx)
	case actBranchRename:
		s.branchRename(a.start, a.name, fx)
	}
}

// gitBusy reports a git write under way, from the Commit pane or the
// branches: git takes one at a time, so neither starts another.
func (s *State) gitBusy() bool {
	return s.commit.busy != "" || s.branchWriteActive
}

func (s *State) branchAvailable() bool {
	b := &s.branches
	return !s.gitBusy() && b.busy == nil && b.confirming == nil && !b.saving && b.info.Top != ""
}

func (s *State) startBranchBusy(label string) *string {
	s.branches.busy, s.branches.err = &label, ""
	return &label
}

func (s *State) finishBranchBusy(label *string, dir string) bool {
	if s.branches.busy != label {
		return false
	}
	s.branches.busy = nil
	return s.branches.info.Top == dir
}

func (s *State) branchConfirm(fx flatte.Effects[State], name string, dialog flatte.AlertDialog, confirm func(*State)) {
	s.branchChoose(fx, name, dialog, confirm)
}

// branchChoose asks dialog and runs the action of the button chosen (by
// its place; a button with no action, or past them, does nothing).
func (s *State) branchChoose(fx flatte.Effects[State], name string, dialog flatte.AlertDialog, actions ...func(*State)) {
	dir := s.branches.info.Top
	s.branches.confirming = &dialog
	flatte.Alert(fx, name, dialog, func(s *State, button int, err error) {
		if s.branches.confirming != &dialog {
			return
		}
		s.branches.confirming = nil
		if s.branches.info.Top != dir {
			return
		}
		if err != nil {
			s.branches.err = err.Error()
		} else if button >= 0 && button < len(actions) && actions[button] != nil {
			actions[button](s)
		}
	})
}

func (s *State) requestBranchCheckout(a branchAction, fx flatte.Effects[State]) {
	if !s.branchAvailable() {
		return
	}
	if a.kind == actBranchCheckout && !a.remote && a.name == s.branches.info.Branch {
		return
	}
	if len(s.branchDirtyBuffers()) > 0 {
		s.branchConfirm(fx, "branches.save", flatte.AlertDialog{Title: "Save changes before switching?", Message: "Save All and Switch saves open files in this repository before changing branches.", Buttons: []string{"Save All and Switch", "Cancel"}}, func(s *State) {
			a.top = s.branches.info.Top
			s.branches.saving, s.branches.pending = true, &a
			for _, f := range s.branchDirtyBuffers() {
				s.saveFile(f, fx)
			}
			s.continueBranchAfterSave(fx)
		})
		return
	}
	s.checkBranchDisk(a, fx)
}

func (s *State) branchDirtyBuffers() []*openFile {
	top := s.branches.info.Top
	if top == "" {
		return nil
	}
	var out []*openFile
	for _, f := range s.dirtyFiles() {
		path := onDisk(s.root, f.path)
		if inTree(path, top) {
			out = append(out, f)
		}
	}
	return out
}

func (s *State) continueBranchAfterSave(fx flatte.Effects[State]) {
	if !s.branches.saving || s.branches.pending == nil {
		return
	}
	if s.branches.pending.top != s.branches.info.Top {
		s.branches.saving, s.branches.pending = false, nil
		return
	}
	dirty := s.branchDirtyBuffers()
	for _, f := range dirty {
		if f.saveErr != nil {
			s.branches.saving, s.branches.pending = false, nil
			s.branches.err = "Could not save " + baseName(f.path) + ": " + f.saveErr.Error()
			return
		}
	}
	for _, f := range dirty {
		if f.saving {
			return
		}
		if f.doc.Dirty() {
			s.saveFile(f, fx)
			return
		}
	}
	a := *s.branches.pending
	s.branches.saving, s.branches.pending = false, nil
	s.checkBranchDisk(a, fx)
}

func (s *State) checkBranchDisk(a branchAction, fx flatte.Effects[State]) {
	dir := s.branches.info.Top
	busy := s.startBranchBusy("Checking out…")
	flatte.Go(fx, "branches.checkout-check",
		func(ctx context.Context) (bool, error) { return vcs.WorkingTreeDirty(ctx, dir) },
		func(s *State, dirty bool, err error) {
			if !s.finishBranchBusy(busy, dir) {
				return
			}
			if err != nil {
				s.branches.err = err.Error()
				return
			}
			if len(s.branchDirtyBuffers()) > 0 {
				s.requestBranchCheckout(a, fx)
				return
			}
			if !dirty {
				s.branchWriteAction(a, fx)
				return
			}
			s.branchConfirm(fx, "branches.disk", flatte.AlertDialog{Title: "Uncommitted changes", Message: "Git will carry these changes over or refuse the switch.", Buttons: []string{"Switch anyway", "Cancel"}}, func(s *State) {
				if len(s.branchDirtyBuffers()) > 0 {
					s.requestBranchCheckout(a, fx)
				} else {
					s.branchWriteAction(a, fx)
				}
			})
		})
}

func (s *State) branchWriteAction(a branchAction, fx flatte.Effects[State]) {
	s.branchWrite("Checking out…", func(ctx context.Context, dir string) error {
		if a.kind == actLogCheckout { // a commit, from the log
			return vcs.CheckoutRevision(ctx, dir, a.start)
		}
		if a.kind == actBranchNew {
			return vcs.CreateBranch(ctx, dir, a.name, a.start)
		}
		if a.remote {
			return vcs.CheckoutRemote(ctx, dir, a.name)
		}
		return vcs.Checkout(ctx, dir, a.name)
	}, nil, true, fx)
}

func (s *State) branchRename(old, name string, fx flatte.Effects[State]) {
	s.branchWrite("Renaming…", func(ctx context.Context, dir string) error { return vcs.RenameBranch(ctx, dir, old, name) }, nil, false, fx)
}

func (s *State) branchDelete(name string, force bool, fx flatte.Effects[State]) {
	s.branchWrite("Deleting…", func(ctx context.Context, dir string) error { return vcs.DeleteBranch(ctx, dir, name, force) }, func(err error, fx flatte.Effects[State]) {
		var notMerged *vcs.NotMergedError
		if !force && errors.As(err, &notMerged) {
			s.branchConfirm(fx, "branches.delete", flatte.AlertDialog{Title: "Branch is not merged", Message: notMerged.Error(), Buttons: []string{"Force Delete", "Cancel"}}, func(s *State) {
				s.branchDelete(name, true, fx)
			})
		}
	}, false, fx)
}

func (s *State) branchPush(fx flatte.Effects[State]) {
	if !s.branchAvailable() {
		return
	}
	branch := s.branches.info.Branch
	if branch == "" || strings.HasPrefix(branch, "detached ") {
		s.branches.err = "Check out a local branch before pushing"
		return
	}
	dir := s.branches.info.Top
	busy := s.startBranchBusy("Preparing push…")
	flatte.Go(fx, "branches.push-target",
		func(ctx context.Context) (struct {
			remote, branch string
			setUpstream    bool
		}, error) {
			remote, target, set, err := vcs.PushTarget(ctx, dir, branch)
			return struct {
				remote, branch string
				setUpstream    bool
			}{remote, target, set}, err
		},
		func(s *State, target struct {
			remote, branch string
			setUpstream    bool
		}, err error) {
			if !s.finishBranchBusy(busy, dir) || s.branches.info.Branch != branch {
				return
			}
			if err != nil {
				s.branches.err = err.Error()
				return
			}
			push := func(s *State) {
				if s.branches.info.Branch != branch {
					return
				}
				s.branchWrite("Pushing…", func(ctx context.Context, dir string) error {
					return vcs.Push(ctx, dir, target.remote, branch, target.branch, target.setUpstream)
				}, nil, false, fx)
			}
			if !target.setUpstream {
				push(s)
				return
			}
			s.branchConfirm(fx, "branches.push-confirm", flatte.AlertDialog{Title: "Set branch upstream", Message: "Push " + branch + " to " + target.remote + "/" + target.branch + " and set its upstream?", Buttons: []string{"Push", "Cancel"}}, push)
		})
}

func (s *State) branchWrite(label string, work func(context.Context, string) error, onError func(error, flatte.Effects[State]), refresh bool, fx flatte.Effects[State]) {
	if !s.branchAvailable() {
		return
	}
	dir := s.branches.info.Top
	busy := s.startBranchBusy(label)
	s.branchWriteActive = true
	flatte.Go(fx, "branches.write",
		func(ctx context.Context) (struct{}, error) { return struct{}{}, work(ctx, dir) },
		func(s *State, _ struct{}, err error) {
			s.branchWriteActive = false
			if !s.finishBranchBusy(busy, dir) {
				return
			}
			s.readOpenGitLog(fx) // its refs and commits may have moved
			if err != nil {
				s.branches.err = err.Error()
				s.loadBranches(fx)
				var conflict *vcs.ConflictError
				if errors.As(err, &conflict) {
					s.refreshAfterBranchChange(fx)
					s.refreshBranchPlaces(fx)
					s.branchConflict(conflict, fx)
				} else if onError != nil {
					onError(err, fx)
				}
				return
			}
			if refresh {
				s.refreshAfterBranchChange(fx)
			} else {
				s.loadBranches(fx)
			}
			s.refreshBranchPlaces(fx)
		})
}

func (s *State) branchConflict(conflict *vcs.ConflictError, fx flatte.Effects[State]) {
	op := vcs.OperationState(conflict.Operation)
	name := operationName(op)
	s.branchChoose(fx, "branches.conflict", flatte.AlertDialog{
		Title: conflict.Error(), Message: abortWarning, Buttons: []string{"Abort " + name, "Resolve Conflicts"},
	}, func(s *State) { s.branchAbort(op, fx) }, func(s *State) { s.resolveConflicts(fx) })
}

const abortWarning = "Aborting discards staged and unstaged conflict resolutions."

func (s *State) confirmBranchAbort(fx flatte.Effects[State]) {
	dir, op := s.branches.info.Top, s.branches.info.Operation
	if !s.branchAvailable() || op == "" || !s.branchAbortReady() {
		return
	}
	label := "Abort " + operationName(op)
	busy := s.startBranchBusy("Checking changes…")
	flatte.Go(fx, "branches.abort-check",
		func(ctx context.Context) ([]string, error) { return vcs.TrackedChanges(ctx, dir) },
		func(s *State, paths []string, err error) {
			if !s.finishBranchBusy(busy, dir) || s.branches.info.Operation != op {
				return
			}
			if err != nil {
				s.branches.err = err.Error()
				return
			}
			message := abortWarning
			if len(paths) > 0 {
				message += "\n\nTracked files with changes"
				const shown = 8
				for _, path := range paths[:min(len(paths), shown)] {
					message += "\n" + strconv.Quote(path)
				}
				if len(paths) > shown {
					message += fmt.Sprintf("\n… and %d more", len(paths)-shown)
				}
			}
			s.branchConfirm(fx, "branches.abort", flatte.AlertDialog{Title: label + "?", Message: message, Buttons: []string{label, "Cancel"}}, func(s *State) {
				if s.branches.info.Operation == op {
					s.branchAbort(op, fx)
				}
			})
		})
}

func (s *State) branchAbortReady() bool { return s.branchBuffersSaved("aborting") }

// branchBuffersSaved reports no open file in the repository with unsaved
// changes; otherwise it says to save them before doing what it names.
func (s *State) branchBuffersSaved(before string) bool {
	if len(s.branchDirtyBuffers()) > 0 {
		s.branches.err = "Save open changes in this repository before " + before + "."
		return false
	}
	return true
}

// operationName is an operation under way (BranchState.Operation) as a
// button names it: "Merge" for "merging".
func operationName(state string) string {
	verb := vcs.OperationVerb(state)
	if verb == "" {
		return ""
	}
	return strings.ToUpper(verb[:1]) + verb[1:]
}

func (s *State) branchAbort(op string, fx flatte.Effects[State]) {
	if s.branchAbortReady() {
		s.branchWrite("Aborting…", func(ctx context.Context, dir string) error { return vcs.Abort(ctx, dir, op) }, nil, true, fx)
	}
}

func (s *State) confirmBranchRebase(ref string, fx flatte.Effects[State]) {
	if !s.branchAvailable() {
		return
	}
	current := s.branches.info.Branch
	target, local := strings.CutPrefix(ref, "refs/heads/")
	if !local {
		target = strings.TrimPrefix(ref, "refs/remotes/")
	}
	s.branchConfirm(fx, "branches.rebase", flatte.AlertDialog{
		Title:   "Rebase " + current + " onto " + target + "?",
		Message: "Rebasing can rewrite the current branch’s commit history.",
		Buttons: []string{"Rebase", "Cancel"},
	}, func(s *State) {
		if s.branches.info.Branch != current {
			return
		}
		s.branchWrite("Rebasing…", func(ctx context.Context, dir string) error { return vcs.Rebase(ctx, dir, ref) }, nil, true, fx)
	})
}

func (s *State) refreshAfterBranchChange(fx flatte.Effects[State]) {
	s.loadBranches(fx)
	s.scan(fx)
	var files []*openFile
	for _, f := range s.files {
		files = append(files, f)
	}
	s.checkDiskAfterBranch(files, fx)
	for _, dv := range s.diffs {
		if !dv.loading {
			s.loadDiff(dv.path, dv.rev, fx)
		}
	}
	s.refreshDiffs(fx)
	s.refreshChanges(s.branches.info.Top, fx)
	for _, f := range s.folders {
		if inTree(f.path, s.branches.info.Top) || inTree(s.branches.info.Top, f.path) {
			s.scanFolder(f, fx)
		}
	}
}

func (s *State) refreshBranchPlaces(fx flatte.Effects[State]) {
	for _, sess := range s.agents.sessions {
		refresh := inTree(sess.Cwd, s.branches.info.Top)
		if !refresh {
			for _, p := range sess.Places {
				if inTree(p.Top, s.branches.info.Top) {
					refresh = true
					break
				}
			}
		}
		if refresh {
			s.locate(sess, fx)
		}
	}
}

func (s *State) branchContextMenu(target string) []flatte.MenuItem {
	i, err := strconv.Atoi(strings.TrimPrefix(target, branchRowPrefix))
	choices := s.branchChoices()
	if err != nil || i < 0 || i >= len(choices) {
		return nil
	}
	var items []flatte.MenuItem
	for _, it := range s.branchActions(choices[i]) {
		if it.sepBefore {
			items = append(items, menuSep)
		}
		item := action(it.kind, it.arg, it.label)
		item.Disabled = it.disabled
		items = append(items, item)
	}
	return items
}

func (s *State) branchContextAction(kind, arg string, fx flatte.Effects[State]) {
	switch kind {
	case actBranchCheckout:
		if ref, ok := strings.CutPrefix(arg, "refs/remotes/"); ok {
			s.requestBranchCheckout(branchAction{kind: kind, name: ref, remote: true}, fx)
		} else if name, ok := strings.CutPrefix(arg, "refs/heads/"); ok {
			s.requestBranchCheckout(branchAction{kind: kind, name: name}, fx)
		}
	case actBranchNew:
		s.branchNew(arg)
	case actBranchMerge:
		s.branchWrite("Merging…", func(ctx context.Context, dir string) error { return vcs.Merge(ctx, dir, arg) }, nil, true, fx)
	case actBranchRebase:
		s.confirmBranchRebase(arg, fx)
	case actBranchRename:
		s.cancelFieldPaste(&s.branches.input)
		s.branches.mode, s.branches.target, s.branches.input = "rename", arg, flatui.TextField{}
	case actBranchDelete:
		s.branchDelete(arg, false, fx)
	case actBranchCompare:
		s.closeBranches()
		s.openCompare(arg, fx)
	}
}
