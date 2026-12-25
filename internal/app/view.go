package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/syntax"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// Layout IDs. Panes and bodies are named so the host reports their geometry
// (LayoutEvent) and routes the pointer to them (MouseEvent.Target).
const (
	idTreePane     = "tree"
	idTreeBody     = "tree.body"
	idTreeRows     = "tree.rows" // a window's scrolled rows, under the pinned folders
	idEditorPane   = "editor"
	idEditorBody   = "editor.body"
	idEditorBar    = "editor.bar"
	idSessionsPane = "sessions"
	idAddFolder    = "tree.add"
	treeRowPrefix  = "tree:"
	// treeChevronPrefix is a project row's chevron, which alone folds it
	// on a single click.
	treeChevronPrefix = "tree.chevron:"
	treePinPrefix     = "tree.pin:" // a pinned (sticky) folder at the tree's top
)

// Pane widths in columns (terminal cells; columns of the UI font in a
// window).
const (
	treeMinW, treeMaxW         = 24, 36
	windowTreeW, wideTreeW     = 30, 40 // a window's, by its width (treeWidth)
	wideWindowW                = 140    // where it grows from one to the other
	sessionsMinW, sessionsMaxW = 28, 40
	sessionsHideBelow          = 100 // narrower frames hide the sessions pane
)

// TitleBarPoints is the header's height in a window, which the window
// reserves as its title bar (window.Options.TitleBarHeight), so all of it
// drags the window. It is the height of the compact toolbar AppKit gives
// a strip this tall (40 points on macOS 26), whose middle AppKit puts the
// window buttons in: the project name and branch share that middle line.
const TitleBarPoints = 40

// titleControl is a title bar control's height: the density's control,
// but never closer than 5 points to the fixed strip's top and bottom, so
// a taller control (Regular's and Comfortable's) still sits in the
// strip with room around it, as the window buttons do.
func titleControl() layout.Size { return layout.ControlSize().AtMost(TitleBarPoints - 10) }

// Window chrome, in points. The title bar is hidden (cmd/penne sets
// HideTitleBar), so the header row is the title bar and leaves the window
// buttons' corner clear.
const (
	trafficLightsW  = 78
	separatorPoints = 1
	paneGapPoints   = 6 // between panes, where there is no border
)

var (
	body   = layout.TextStyle{}
	subtle = layout.TextStyle{Role: layout.TextSubtle}
	strong = layout.TextStyle{Bold: true}
)

// View renders the frame as a layout tree. It is pure: it reads state and
// never mutates it.
func View(s *State, ctx flatte.RenderContext) flatte.Frame {
	g, pal := ctx.Graphical, palette(ctx)
	var kids []layout.Node
	switch {
	case s.light:
		kids = s.lightView(ctx, g, pal)
	case s.onNewTab():
		kids = s.newTabView(ctx, g, pal)
	default:
		kids = s.ideView(ctx, g, pal)
	}
	return s.frameWith(kids, ctx, g, pal)
}

// ideView is a workspace's frame below the overlays: the header, the side
// bars and panes around the editors, and the status bar.
func (s *State) ideView(ctx flatte.RenderContext, g bool, pal *theme.Palette) []layout.Node {
	var editorCol = s.workspaceArea(g, pal)
	if bottom := s.bottomArea(ctx.Width, ctx.Height, g, pal); bottom != nil {
		editorCol = layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{editorCol, hsplit(idSplitBottom, g), bottom}}
	}
	var cols []layout.Node
	if g {
		cols = append(cols, s.toolBar(true))
	}
	if side := s.sideColumn(true, ctx.Width, ctx.Height, g, pal); side != nil {
		cols = append(cols, side, vsplit(idSplitTree, g))
	}
	cols = append(cols, editorCol)
	if side := s.sideColumn(false, ctx.Width, ctx.Height, g, pal); side != nil {
		cols = append(cols, vsplit(idSplitSessions, g), side)
	}
	if g {
		if s.railTools(false) || s.railDrag.id != "" {
			cols = append(cols, s.toolBar(false))
		} else { // an empty right bar gives way, but for a button dragged there
			cols = append(cols, layout.Col{NodeBase: layout.NodeBase{W: layout.Points(paneGapPoints), H: layout.Grow(1)}})
		}
	}
	return []layout.Node{
		s.header(g, ctx.FullScreen),
		layout.Row{NodeBase: layout.NodeBase{H: layout.Grow(1)}, Children: cols},
		s.status(g, ctx.Width),
	}
}

// frameWith is the frame of kids (header, body, status bar) with the
// overlays, popovers and drag images that show over them.
func (s *State) frameWith(kids []layout.Node, ctx flatte.RenderContext, g bool, pal *theme.Palette) flatte.Frame {
	kids = s.overlayView(kids, ctx, g, pal)
	if s.activeOverlay() == overlayNone {
		kids = append(kids, s.diagnosticPopover(ctx.Width, g)...)
		kids = append(kids, s.blamePopover(ctx.Width, g)...)
		if panel := s.mergeEditPanel(ctx.Width, g); panel != nil {
			kids = append(kids, panel)
		}
	}
	kids = append(kids, s.completionView(ctx.Width, pal, g)...)
	kids = append(kids, s.quickFixView(g)...)
	kids = append(kids, s.docInfoView(g)...)
	kids = append(kids, s.quickFixBulbView(g)...)
	if ghost := s.dragGhost(g, pal); ghost != nil {
		kids = append(kids, ghost)
	}
	if ghost := s.workTabGhost(g, pal); ghost != nil {
		kids = append(kids, ghost)
	}
	if ghost := s.railGhost(g, pal); ghost != nil {
		kids = append(kids, ghost)
	}
	if ghost := s.treeGhost(g, pal); ghost != nil {
		kids = append(kids, ghost)
	}
	root := layout.Col{Children: kids}
	pointer := flatte.PointerShapeDefault
	if s.terms.hover != nil {
		pointer = flatte.PointerShapeHand
	}
	switch {
	case s.tabDrag.hold.held && s.tabDrag.hold.moved:
		pointer = flatte.PointerShapeGrabbing
	case s.tabDrag.hold.held:
		pointer = flatte.PointerShapeHand
	case s.railDrag.hold.moved, s.treeDrag.hold.moved, s.draggedTab() != nil:
		pointer = flatte.PointerShapeGrabbing
	}
	return flatte.Frame{Root: root, Title: s.title(), Translucency: glassAmount(s.settings.cfg.Appearance), Theme: s.settings.frameTheme(g),
		Appearance: s.settings.frameAppearance(), CursorStyle: s.frameCursorStyle(), Pointer: pointer}
}

func (s *State) title() string {
	if s.shell != nil && !s.light && !s.noFolder && !s.settingsShown() {
		return s.workspaceTitle() // a window tab is a workspace: its name is the tab's
	}
	name := filepath.Base(s.project())
	if s.settingsShown() {
		return "Settings — " + name
	}
	if cl := s.shownChanges(); cl != nil {
		return s.tabName(s.currentFile().path) + " — " + name
	}
	if key, ok := diffOf(s.currentFile().path); ok {
		p, _ := splitDiffKey(key)
		return "Changes: " + s.tildePath(p) + " — " + name
	}
	if s.currentFile().path != "" {
		dot := ""
		if s.currentFile().ready() && s.currentFile().doc.Dirty() {
			dot = "● "
		}
		if s.light { // no project to name
			return dot + baseName(s.currentFile().path) + " — Penne"
		}
		return dot + s.tildePath(s.currentFile().path) + " — " + name
	}
	if s.onNewTab() {
		return "New Tab"
	}
	if s.noFolder {
		return "Penne"
	}
	return name + " — Penne"
}

// headerLead is the room before a window's header: clear of the window
// buttons, or in a full screen, which shows none, in line with the panes.
func headerLead(full bool) layout.Node {
	sp := layout.NewSpacer()
	sp.W = layout.Points(trafficLightsW)
	if full {
		sp.W = layout.Points(paneGapPoints)
	}
	return sp
}

// header is the title bar in a window (taller, clear of the window
// buttons, which a full screen has none of) and a one-line bar in a terminal.
func (s *State) header(g, full bool) layout.Node {
	var info string
	switch {
	case s.noFolder: // nothing to report
	case s.scanning:
		info = "Scanning…"
	case s.scanErr != nil:
		info = "Scan failed"
	default:
		info = s.index.status()
	}
	base := layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}
	var lead []layout.Node
	if g {
		base = layout.NodeBase{H: layout.Points(TitleBarPoints), PadRight: 1} // the strip the window reserved
		lead = append(lead, headerLead(full))
	}
	// The branch is beside the project it is of.
	var left []layout.Node
	if !s.noFolder {
		left = append(left, s.workspaceButton(g))
		if name := filepath.Base(s.project()); name != s.workspaceTitle() { // another folder's row or file is chosen
			left = append(left, layout.Label{NodeBase: layout.NodeBase{Tooltip: s.tildePath(s.project())}, Text: name, Style: strong, Truncate: true})
		}
	}
	if s.branches.info.Top != "" {
		left = append(left, s.branchButton(g))
	}
	news := layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1}, Text: info, Style: subtle, Truncate: true}
	row := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: base, Align: layout.AlignCenter, Children: append(slices.Clip(lead), kids...)}
	}
	if len(s.workTabs()) > 1 {
		return s.tabbedHeader(s.shell.nativeOf(s.shell.windowOf(s)), g, left, news, row)
	}
	names := func(kids []layout.Node) layout.Node {
		names := layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Align: layout.AlignCenter, Children: append(slices.Clip(kids), news)}
		if !g {
			return names
		}
		// Just before the search field, at every width: the names give way.
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Align: layout.AlignCenter, Children: []layout.Node{names, s.historyButtons()}}
	}
	whole := func(kids []layout.Node) layout.Node {
		return row(names(kids), s.goToFileButton(g),
			layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Align: layout.AlignCenter, Children: []layout.Node{
				layout.NewSpacer(), s.titleToolbar(g),
			}},
		)
	}
	// The search field is in the middle, so the names have half of what it
	// leaves; where that is too little for them it is at the end, and where
	// they need its room too, a button there.
	shown := func(kids []layout.Node) layout.Node {
		if g {
			kids = append(slices.Clip(kids), s.historyButtons())
		}
		return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Children: kids}
	}
	if !g {
		if s.shell != nil { // a host of cells with windows
			left = append(left, s.newWorkTabButton(g))
		}
		// A terminal's search field has a key instead: it gives its room to
		// a branch that says it was not pushed.
		if b, ok := currentBranchOf(s.branches.info); ok && b.Unpushed {
			return layout.Fit{Preferred: whole(left), Measure: row(shown(left), shown(left), s.goToFileButton(g)), Fallback: row(names(left), s.toolbar(g))}
		}
		return whole(left)
	}
	icon := titleButton(idGoToFile, layout.IconSearch, "", s.tip("Search anything", mGoToFile), false)
	centred := func(kids []layout.Node, or layout.Node) layout.Node {
		return layout.Fit{Preferred: whole(kids), Measure: row(shown(kids), shown(kids), s.goToFileButton(g)), Fallback: or}
	}
	atEnd := func(kids []layout.Node, search, or layout.Node) layout.Node {
		return layout.Fit{Preferred: row(names(kids), search), Measure: row(shown(kids), search), Fallback: or}
	}
	least := row(names(left), icon)
	if s.shell == nil {
		return centred(left, atEnd(left, s.goToFileButton(g), least))
	}
	// New Tab shows where it moves nothing.
	plus := append(slices.Clip(left), s.newWorkTabButton(g))
	field := atEnd(plus, s.goToFileButton(g), atEnd(left, s.goToFileButton(g), atEnd(plus, icon, least)))
	return centred(plus, centred(left, field))
}

// status is the bottom bar. In a window the caret's place sits under the
// Files pane, in line with its title, and the file's news (a pending
// chord, a notice, saving, problems) follows under the editor; the file's
// language, line endings and encoding are on the right. A terminal, which
// has no menus, keeps one line with the key hints instead.
func (s *State) status(g bool, frameW int) layout.Node {
	var news [][]layout.Run // each item, joined with a gap
	if f := s.currentFile(); f.ready() {
		if size := selectionSize(f.doc); size != "" {
			news = append(news, []layout.Run{{Text: size, Style: subtle}})
		}
	}
	if hint := s.chordHint(); hint != "" {
		news = append(news, []layout.Run{{Text: hint, Style: strong}})
	}
	if s.notice != "" {
		news = append(news, []layout.Run{{Text: s.notice, Style: strong}})
	}
	installs, failed := s.installNews()
	news = append(news, installs...)
	news = append(news, s.serverNews()...)
	news = append(news, s.gitNews()...)
	var caret []layout.Run
	if f := s.currentFile(); f.ready() {
		c := f.doc.Cursor()
		caret = []layout.Run{{Text: fmt.Sprintf("Ln %d, Col %d", c.Line+1, f.doc.DisplayColAt(c.Line, c.Col)+1), Style: subtle}}
		switch {
		case f.saving || f.formatting:
			news = append(news, []layout.Run{{Text: "Saving…", Style: subtle}})
		case f.saveErr != nil:
			news = append(news, []layout.Run{{Text: "Save failed: " + f.saveErr.Error(), Style: strong}})
		}
		news = append(news, s.problemsRuns(f)...)
	}
	if g {
		return s.windowStatus(caret, news, append(s.installActions(failed), s.serverAnswers()...), frameW)
	}
	left := statusRuns(append([][]layout.Run{caret}, news...))
	hints := []string{s.chord(mGoToFile) + " go to file"}
	if leave := s.leaveHint(); leave != "" {
		hints = append(hints, leave)
	}
	hints = append(hints, s.chord(mSave)+" save", s.chord(mShowChanges)+" changes")
	if f := s.currentFile(); f.ready() {
		left = append(left, layout.Run{Text: "   " + syntax.DisplayName(f.lang) + "   " + indentLabel(s.indentOf(f.openFile)) + f.modeLabel(), Style: subtle})
		if s.focused() != PaneTerminal {
			hints = append(hints, s.chord(mLanguage)+" language")
		}
	}
	// The hints that fit whole beside the rest, the most needed first.
	const gap = 3
	room := frameW - 2
	for _, r := range left {
		room -= ansi.StringWidth(r.Text)
	}
	actions := append(s.installActions(failed), s.serverAnswers()...)
	for _, a := range actions {
		if b, ok := a.(layout.Button); ok {
			room -= ansi.StringWidth(b.Label) + 2
		}
	}
	for i, hint := range hints {
		if room -= gap + ansi.StringWidth(hint); room < 0 {
			hints = hints[:i]
			break
		}
	}
	right := strings.Join(hints, "   ")
	kids := append([]layout.Node{layout.Label{Runs: left, Truncate: true}}, actions...)
	kids = append(kids, layout.NewSpacer(), layout.Label{Text: right, Style: subtle, Truncate: true})
	return layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: kids}
}

// leaveHint is the key that takes the keyboard to another pane from where it
// is, in a terminal ("": none to name). In the editor Tab types one.
func (s *State) leaveHint() string {
	switch s.focused() {
	case PaneEditor:
		switch {
		case s.currentFile().path == "":
			return "Tab: switch pane"
		case s.settingsShown() && s.settings.query.Value != "":
			return "Esc: clear"
		case s.settingsShown():
			return "Esc: close"
		case s.findShown() && s.find.focused || !s.visible(PaneTree):
			return ""
		}
		return "Esc: files"
	case PaneTerminal:
		return s.chord(mTerminalFocus) + ": editor"
	case PaneTree, PaneSessions, PaneOutline, PaneProblems:
		return "Tab: switch pane"
	}
	return ""
}

// idStatusCaret is the window's status bar segment under the left side.
const (
	idStatusCaret = "status.caret"
	idStatusPath  = "status.path"
	idStatusFile  = "status.file" // the file's language, line endings and encoding
)

// windowStatus is the window's bottom bar, laid out in the columns above
// it: past the left side bar, the caret's place at the Files pane's width
// and inset (when that side shows), then the news across the rest.
func (s *State) windowStatus(caret []layout.Run, news [][]layout.Run, actions []layout.Node, frameW int) layout.Node {
	pad := layout.NodeBase{H: layout.Grow(1), PadLeft: 2}
	lead := layout.Points(toolBarPoints)
	if s.light { // no side bar: in line with the panes' gap
		lead = layout.Points(paneGapPoints)
	}
	kids := []layout.Node{layout.Col{NodeBase: layout.NodeBase{W: lead}}}
	if s.leftShown(frameW) {
		at := pad
		at.ID, at.W = idStatusCaret, layout.Fixed(s.treeWidth(frameW))
		kids = append(kids,
			layout.Row{NodeBase: at, Align: layout.AlignCenter, Children: []layout.Node{layout.Label{Runs: caret, Truncate: true}}},
			layout.Col{NodeBase: layout.NodeBase{W: layout.Points(paneGapPoints)}})
	}
	rest := pad
	rest.W, rest.Gap = layout.Grow(1), 3
	var row []layout.Node
	if !s.leftShown(frameW) {
		row = append(row, layout.Label{Runs: caret})
	}
	path, dismiss := s.statusPath(), s.statusGitDismiss()
	if dismiss != nil {
		actions = append(slices.Clip(actions), dismiss)
	}
	var file layout.Node
	if f := s.currentFile(); f.ready() {
		eol := "LF"
		if f.doc.Text().CRLF() {
			eol = "CRLF"
		}
		file = layout.Row{NodeBase: layout.NodeBase{ID: idStatusFile, PadRight: 2}, Align: layout.AlignCenter, Children: []layout.Node{
			layout.Button{NodeBase: layout.NodeBase{ID: idLanguageStatus, Tooltip: s.tip("Choose language", mLanguage)}, Label: syntax.DisplayName(f.lang), Chevron: layout.IconChevronDown, Plain: true, Style: subtle},
			layout.Button{NodeBase: layout.NodeBase{ID: idIndentStatus, Tooltip: s.tip("Choose indentation", mIndentation)}, Label: indentLabel(s.indentOf(f.openFile)), Chevron: layout.IconChevronDown, Plain: true, Style: subtle},
			layout.Label{Text: f.modeLabel() + "   " + eol + "   UTF-8", Style: subtle},
		}}
	}
	// The right end in line with the panes' contents, as the caret is on
	// the left: past the right tool bar when it shows, else the gap the
	// window leaves.
	edge := layout.Points(paneGapPoints)
	if s.railTools(false) && !s.light {
		edge = layout.Points(toolBarPoints)
	}
	// bar is the bar with the parts that are not nil; least, what those need
	// (the news no more than its start).
	bar := func(least bool, path, file layout.Node) layout.Node {
		rest, row := rest, slices.Clone(row)
		if path != nil {
			row = append(row, path)
		}
		if runs := statusRuns(news); len(runs) > 0 {
			label := layout.Label{Runs: runs, Truncate: true}
			if least {
				label = leastText(plainRuns(runs), body).(layout.Label)
			}
			row = append(row, label)
		}
		if least {
			rest.W = layout.Auto()
		}
		out := append(slices.Clone(kids), layout.Row{NodeBase: rest, Align: layout.AlignCenter, Children: append(row, actions...)})
		for _, part := range []layout.Node{file, layout.Col{NodeBase: layout.NodeBase{W: edge}}} {
			if part != nil {
				out = append(out, part)
			}
		}
		// The bar height every other bar has.
		return layout.Row{NodeBase: layout.NodeBase{H: layout.BarSize()}, Align: layout.AlignCenter, Children: out}
	}
	// In a narrow window what the window shows elsewhere goes first: the
	// file's folder and name, then its language.
	node := bar(false, nil, nil)
	for _, path := range []layout.Node{nil, path} {
		node = layout.Fit{Preferred: bar(false, path, file), Measure: bar(true, path, file), Fallback: node}
	}
	return node
}

// plainRuns is the text of runs.
func plainRuns(runs []layout.Run) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

// statusPath is the shown file's place, under the editor in the status
// bar: its folder (from the project it is in) and name, the name kept when
// the folder must shorten; nil without a file, or with the breadcrumbs,
// which say it.
func (s *State) statusPath() layout.Node {
	path := s.currentFile().path
	if path == "" || isPage(path) {
		return nil
	}
	if above, below := s.crumbsAt(); above || below {
		return nil
	}
	name := baseName(path)
	text := name
	if dir := s.trail(path); dir != "" {
		text = dir + "/" + name
	}
	return layout.Label{NodeBase: layout.NodeBase{ID: idStatusPath, Tooltip: s.tildePath(s.copyPath(path))}, Text: text,
		Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorSecondary}, Truncate: true, KeepEnd: len(name)}
}

// selectionCountLines is the most lines selectionSize counts characters
// in, each frame; past it the status bar gives the lines alone.
const selectionCountLines = 5000

// selectionSize is the status bar's word on what is selected: its
// characters, and lines when it spans several ("12 characters", "340
// characters, 9 lines"), counting every selection, with how many there are
// when more than one; "" when nothing is.
func selectionSize(v *editor.View) string {
	sels, _ := v.Sels()
	n, chars, lines := 0, 0, 0
	for _, sel := range sels {
		if sel.Empty() {
			continue
		}
		from, to := sel.Range()
		n++
		lines += to.Line - from.Line + 1
		if lines > selectionCountLines {
			chars = -1
		}
		if chars < 0 {
			continue
		}
		for i := from.Line; i <= to.Line; i++ {
			line := v.Line(i)
			a, z := 0, len(line)
			if i == from.Line {
				a = min(from.Col, len(line))
			}
			if i == to.Line {
				z = min(to.Col, len(line))
			} else {
				chars++ // its line break
			}
			chars += utf8.RuneCountInString(line[a:max(a, z)])
		}
	}
	if n == 0 {
		return ""
	}
	var out string
	switch {
	case chars < 0:
		out = fmt.Sprintf("%d lines", lines)
	case lines > n:
		out = fmt.Sprintf("%d character%s, %d lines", chars, plural(chars), lines)
	default:
		out = fmt.Sprintf("%d character%s", chars, plural(chars))
	}
	if n > 1 {
		out = fmt.Sprintf("%d selections: %s", n, out)
	}
	return out + " selected"
}

// statusRuns joins the status bar's items, the empty ones left out, with
// a gap between them.
func statusRuns(items [][]layout.Run) []layout.Run {
	var out []layout.Run
	for _, it := range items {
		if len(it) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, layout.Run{Text: "   ", Style: subtle})
		}
		out = append(out, it...)
	}
	return out
}

// problemsRuns is the status bar's word on the file's problems: their count
// in the strongest one's color, and the message of the one under the
// pointer, else of the caret's line.
func (s *State) problemsRuns(f *paneFileView) [][]layout.Run {
	if len(f.diagnostics.items) == 0 {
		return nil
	}
	color := severityColor(strongest(f.diagnostics.items))
	out := [][]layout.Run{{{Text: problemsCount(f.diagnostics.items), Style: layout.TextStyle{Color: color}}}}
	item, ok := diagnostic{}, false
	if h := s.hoverCode; h.file == f.openFile {
		item, ok = f.diagnostics.covering(h.pos.Line, h.pos.Col)
	}
	if !ok {
		c := f.doc.Cursor()
		item, ok = f.diagnostics.at(c.Line, c.Col)
	}
	if ok && item.message != "" {
		out = append(out, []layout.Run{{Text: item.message, Style: layout.TextStyle{Color: severityColor(item.severity)}}})
	}
	return out
}

func plural(n int) string {
	return pluralWord(n, "", "s")
}

func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (s *State) treePane(frameW int, g bool) layout.Node {
	w := layout.Fixed(s.treeWidth(frameW))
	focused := s.focused() == PaneTree
	tree := s.filesTree()
	var rows []layout.Node
	switch {
	case s.noFolder:
		open := layout.Button{NodeBase: layout.NodeBase{ID: welcomePrefix + mOpenFolder}, Label: "Open a folder", Default: true}
		rows = append([]layout.Node{emptyState("No folder open", "Open a folder to see its files.", true, open)}, s.recentRows()...)
	case s.scanning:
		rows = []layout.Node{note("Scanning…")}
	case s.scanErr != nil:
		rows = []layout.Node{note("Cannot read folder: " + s.scanErr.Error())}
	case s.treeFind.active && s.treeFind.pending:
		rows = []layout.Node{note("Searching…")}
	case s.treeFind.active && len(tree.VisibleRows()) == 0:
		rows = []layout.Node{note("No matching files")}
	case len(tree.VisibleRows()) == 0:
		if s.treeEdit != nil && s.treeEdit.kind != treeRename {
			rows = []layout.Node{s.treeEditNode(0, g, focused)}
		} else {
			rows = []layout.Node{note("Empty folder")}
		}
	default:
		rows = s.treeRowNodes(g, focused)
	}
	if s.narrowed() {
		rows = append([]layout.Node{s.narrowNote()}, rows...)
	}
	var actions []layout.Node
	if !s.noFolder {
		if g { // a terminal has their keys, and few columns
			actions = s.treeActions()
		}
		actions = append(actions, kit.Action{ID: idAddFolder, Icon: layout.IconPlus, Glyph: "+", Tooltip: "Add a folder of another project"}.Layout())
	}
	if narrow := s.narrowAction(); narrow != nil {
		actions = append([]layout.Node{narrow}, actions...)
	}
	children := []layout.Node{kit.PaneHeader{Title: s.filesTitle(), Bare: true, Active: focused, Actions: actions}.Layout()}
	if s.treeFind.active {
		children = append(children, s.treeFindField(g))
	}
	children = append(children, layout.Col{NodeBase: layout.NodeBase{ID: idTreeBody, W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Children: rows})
	return layout.Col{NodeBase: layout.NodeBase{ID: idTreePane, W: w, Box: s.paneBox()}, Children: children}
}

func (s *State) treeRowNodes(g, focused bool) []layout.Node {
	tree := s.filesTree()
	visible := tree.VisibleRows()
	start := min(tree.Offset(), len(visible))
	limit := s.treeRows
	if limit <= 0 {
		limit = maxRenderedLines
	}
	end := min(start+limit, len(visible))
	cursor := tree.CursorID()
	rows := make([]layout.Node, 0, end-start)
	// The folders of the rows at the top that scrolled above them stay
	// pinned there, over the rows they replace.
	pinned := tree.Pinned()
	for _, row := range pinned {
		rows = append(rows, s.treeRowFit(row, treePinPrefix, cursor, g, focused))
		if s.treeEdit != nil && s.treeEdit.kind != treeRename && s.treeEdit.parent == row.ID {
			rows = append(rows, s.treeEditNode(row.Depth+1, g, focused))
		}
	}
	if g && len(pinned) > 0 {
		// A hairline under the pins tells them from the rows scrolling by.
		rows = append(rows, layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(separatorPoints), Box: layout.Box{Fill: layout.FillSeparator}}})
	}
	if s.treeEdit != nil && s.treeEdit.kind != treeRename && s.treeEdit.parent == "" {
		rows = append(rows, s.treeEditNode(0, g, focused))
	}
	fixed, shift := len(rows), s.treeShift()
	if shift > 0 {
		end = min(end+1, len(visible)) // the row coming in at the bottom
	}
	for _, row := range visible[min(start+len(pinned), end):end] {
		rows = append(rows, s.treeRowFit(row, treeRowPrefix, cursor, g, focused))
		if s.treeEdit != nil && s.treeEdit.kind != treeRename && s.treeEdit.parent == row.ID {
			rows = append(rows, s.treeEditNode(row.Depth+1, g, focused))
		}
	}
	if !g {
		return rows
	}
	// In a window the rows glide under the pinned folders: a Scroll shows
	// them shift points up, clipped at the pins and the body's inset.
	moving := layout.Scroll{NodeBase: layout.NodeBase{ID: idTreeRows, W: layout.Grow(1), H: layout.Grow(1)}, OffsetPoints: shift,
		Child: layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: rows[fixed:]}}
	return append(rows[:fixed:fixed], moving)
}

// treeShift is how far, in points, the tree's rows are past its top row: a
// window's trackpad scrolls them smoothly. None at the end, where no row
// comes in below.
func (s *State) treeShift() float64 {
	if s.treeFrac <= 0 || s.treeRowPts <= 0 || s.treeAtEnd() {
		return 0
	}
	return s.treeFrac * s.treeRowPts
}

// treeAtEnd reports the tree scrolled as far as it goes.
func (s *State) treeAtEnd() bool {
	tree := s.filesTree()
	return tree.Offset() >= len(tree.VisibleRows())-max(s.treeRows, 1)
}

// overTreeBody reports a target in the tree's body off its rows.
func overTreeBody(target string) bool { return target == idTreeBody || target == idTreeRows }

// treeRowFit is treeRowNode; where the whole name does not fit, a folder of
// the workspace gives up its branch and an agent's mark takes the place of
// the file's icon.
func (s *State) treeRowFit(row flatui.TreeRow, prefix, cursor string, g, focused bool) layout.Node {
	n := s.treeRowNode(row, prefix, cursor, g, focused)
	l, ok := n.(layout.Row)
	branch, mark := len(s.sectionTrailing(row.ID)), s.touchMark(row, s.touchMarks())
	if !g || !ok || branch == 0 && len(mark) == 0 {
		return n
	}
	whole, short := l, l
	whole.Children = slices.Clone(l.Children)
	for i, c := range whole.Children {
		if name, ok := c.(layout.Label); ok && name.Truncate { // at its own width
			name.W, name.Truncate = layout.Auto(), false
			whole.Children[i] = name
		}
	}
	whole.W = layout.Auto()
	short.Children = l.Children[:len(l.Children)-branch]
	if len(mark) > 0 {
		r := s.treeRow(row, prefix, cursor, g, focused)
		r.Mark, r.Trailing = mark[0], r.Trailing[:len(r.Trailing)-branch-len(mark)]
		short, _ = s.treeRowLaid(r, row, g).(layout.Row)
	}
	return layout.Fit{Preferred: l, Measure: whole, Fallback: short}
}

// treeRowNode is one row of the file tree, ID'd prefix + its path.
func (s *State) treeRowNode(row flatui.TreeRow, prefix, cursor string, g, focused bool) layout.Node {
	return s.treeRowLaid(s.treeRow(row, prefix, cursor, g, focused), row, g)
}

// treeRow is treeRowNode before it is laid out.
func (s *State) treeRow(row flatui.TreeRow, prefix, cursor string, g, focused bool) kit.ListRow {
	placeholder := strings.HasSuffix(row.ID, placeholderSuffix)
	// kit.ListRow: the chevron and icon inside the row's padding, the
	// selection strong while the pane has focus and quiet otherwise;
	// files in secondary text, ignored entries and placeholders dimmed.
	r := kit.ListRow{
		ID: prefix + row.ID, Title: row.Label, Level: row.Depth + 1,
		Selected: row.ID == cursor || row.ID == s.pair.first && cursor == s.pair.second, Active: focused,
		Disclosure: kit.DisclosureLeaf, Italic: placeholder,
		Plain: true, // the selection is its fill, not bold text
	}
	if s.treeFind.active {
		if from, to, ok := treeFindRange(row.Label, s.treeFind.query.Value); ok {
			r.Runs = treeFindRuns(row.Label, from, to)
		}
	}
	r.ShowWhole = true
	if g {
		r.LitLevel = s.litLevel(row)
	}
	folder := row.Expandable || s.dirs[row.ID] // an empty one has no chevron
	if i := strings.LastIndexByte(row.Label, '/'); folder && i >= 0 {
		r.KeepEnd = len(row.Label) - i // joined folders: the last is the one that has something
	}
	if !folder {
		r.TitleColor = layout.ColorSecondary
		r.KeepEnd = s.nameEnd(row, g)
	}
	if s.ignored[row.ID] || placeholder {
		r.TitleColor = ignoredStyle().Color
	}
	if s.dropsInto(row.ID) {
		r.Selected, r.Active = true, true
	}
	// Changed in git: a file's name in the change's color and its letter
	// after it. A folder with changes in it has only a dot after its name in
	// a window, so that the changed files are what stands out.
	if c, ok := gitColor(s.gitStates[row.ID]); ok && !placeholder {
		if s.settings.cfg.Files.NoGitColors {
			c = layout.ColorSecondary // the letter alone says it
		} else if !folder || !g {
			r.TitleColor = c
		}
		if folder && g && !row.Expanded { // an open one's rows show them
			r.Trailing = append(r.Trailing, layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(8)}, Name: layout.IconDot, Text: "●", Style: layout.TextStyle{Color: c}})
		}
		if letter := gitLetter(s.gitStates[row.ID]); !folder && letter != "" {
			r.Trailing = append(r.Trailing, layout.Label{Text: letter, Style: layout.TextStyle{Color: c}})
		}
	}
	if !placeholder {
		r.Trailing = append(r.Trailing, s.touchMark(row, s.touchMarks())...)
		r.Trailing = append(r.Trailing, s.sectionTrailing(row.ID)...)
	}
	if row.Expandable {
		r.Disclosure = kit.DisclosureClosed
		if row.Expanded {
			r.Disclosure = kit.DisclosureOpen
		}
	}
	repo := s.repos[row.ID]
	if !g && repo { // a terminal has the chevrons only
		r.Meta = "⎇"
	}
	if g {
		switch {
		case repo:
			r.Icon = layout.IconBranch
		case placeholder:
			r.Icon = layout.IconBlank
		case folder:
			r.Icon, r.IconColor = layout.IconFolderClosed, s.folderIconColor()
			if row.Expanded {
				r.Icon = layout.IconFolderOpen
			}
		default:
			r.Icon, r.IconColor = fileIcon(row.Label), s.fileIconColor(row.Label)
		}
	}
	if s.treeCut != "" && row.ID == s.treeCut {
		r.TitleColor, r.Italic = ignoredStyle().Color, true
	}
	if s.treeEdit != nil && s.treeEdit.kind == treeRename && s.treeEdit.target == row.ID {
		r.Field = s.treeEdit.name.Layout(idTreeEditName, focused && !s.treeEdit.committing)
	}
	if row.Expandable && s.isProject(row.ID) {
		r.DisclosureID = treeChevronPrefix + row.ID
	}
	return r
}

// treeRowLaid lays out row's r, with what is shown and said of it.
func (s *State) treeRowLaid(r kit.ListRow, row flatui.TreeRow, g bool) layout.Node {
	n := r.Layout()
	if l, ok := n.(layout.Row); ok && s.isSection(row.ID) {
		l.Tooltip = s.tildePath(s.copyPath(row.ID))
		n = l
	}
	if l, ok := n.(layout.Row); ok && g && !strings.HasSuffix(row.ID, placeholderSuffix) {
		n = s.treeRowSays(l, row, row.Expandable || s.dirs[row.ID])
	}
	return n
}

// treeRowSays gives a tree row what a screen reader says of it: its name,
// then what it is and how it changed, in place of the marks drawn for that.
func (s *State) treeRowSays(l layout.Row, row flatui.TreeRow, folder bool) layout.Row {
	says := []string{"file"}
	if folder {
		says[0] = "folder"
		if !row.Expandable {
			says = append(says, "empty")
		}
	}
	l.Access.Level, l.Access.Expandable, l.Access.Expanded = row.Depth+1, row.Expandable, row.Expanded
	if s.ignored[row.ID] {
		says = append(says, "ignored")
	}
	if word := gitWord(s.gitStates[row.ID], folder); word != "" {
		says = append(says, word)
	}
	for _, n := range s.sectionTrailing(row.ID) {
		says = append(says, n.(layout.Label).Tooltip)
	}
	for _, n := range s.touchMark(row, s.touchMarks()) {
		says = append(says, n.(layout.Icon).Tooltip)
	}
	l.Access.Label, l.Access.Value = row.Label, strings.Join(says, ", ")
	hideParts(l.Children)
	return l
}

// hideParts keeps a row's labels and icons from a screen reader, which has
// been told what they say.
func hideParts(nodes []layout.Node) {
	for i, n := range nodes {
		switch c := n.(type) {
		case layout.Label:
			c.Access.Role = layout.AccessHidden
			nodes[i] = c
		case layout.Icon:
			c.Access.Role = layout.AccessHidden
			nodes[i] = c
		case layout.Row: // its lines, chevron and icon
			hideParts(c.Children)
		}
	}
}

// isProject reports a tree row that is a project: a repository or a
// whole folder. Its name selects it; its chevron or a double-click folds it.
func (s *State) isProject(id string) bool { return s.repos[id] || s.isSection(id) }

func (s *State) editorPane(g bool, p *theme.Palette) layout.Node {
	return s.paneView(s.pane).editorPane(g, p)
}

func (s *State) sessionsPane(frameW int, g bool) layout.Node {
	w := layout.Fixed(s.sessionsWidth(frameW))
	return layout.Col{NodeBase: layout.NodeBase{ID: idSessionsPane, W: w, Box: s.paneBox()}, Children: []layout.Node{
		sectionTitle("Agents", s.focused() == PaneSessions),
		s.agentsBody(g),
	}}
}

// sectionTitle is a pane's header (kit.PaneHeader): its caption at the bar
// height, brighter while the pane has focus.
func sectionTitle(text string, focused bool) layout.Node {
	return kit.PaneHeader{Title: text, Bare: true, Active: focused}.Layout()
}

func note(text string) layout.Node {
	return layout.Label{NodeBase: layout.NodeBase{PadLeft: 1}, Text: text, Style: subtle, Wrap: true}
}

// emptyState is a pane with nothing to show (kit.EmptyState): inline at
// the top of a sidebar, centered in a page.
func emptyState(title, hint string, inline bool, actions ...layout.Node) layout.Node {
	return kit.EmptyState{Title: title, Hint: hint, Inline: inline, Actions: actions}.Layout()
}

// paneBox is the one surface of every view (files, editor, agents,
// terminals). underTabs is it below a strip of tabs, which stand on its top.
func (s *State) paneBox() layout.Box {
	return layout.Box{Fill: s.paneFill(), Round: true, Tight: true}
}

func (s *State) underTabs() layout.Box {
	return layout.Box{Fill: s.paneFill(), Round: true, Flat: layout.SideTop}
}

// paneFill is the panes' surface: Penne's own look, the window's ground
// lifted into an island (FillShade), in Flatte's theme and whenever the
// window is translucent (the lift covers the blur too); a chosen theme's
// own content surface otherwise, so the editor sits on the ground its
// scheme was made for.
func (s *State) paneFill() layout.Fill {
	a := s.settings.shownAppearance()
	if _, themed := s.settings.baseTheme(a); themed && glassAmount(a) == 0 {
		return layout.FillContent
	}
	return layout.FillShade
}

// hrule separates the bars of one pane: a hairline in
// the theme's separator colour in a window, nothing in a terminal.
func hrule(g bool) layout.Node {
	if g {
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(separatorPoints), Box: layout.Box{Fill: layout.FillSeparator}}}
	}
	return layout.Col{NodeBase: layout.NodeBase{H: layout.Fixed(0)}}
}

// vrule separates side-by-side parts of one pane: a hairline in a window,
// a column of │ in a terminal.
func vrule(g bool) layout.Node {
	if g {
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Points(separatorPoints), H: layout.Grow(1), Box: layout.Box{Fill: layout.FillSeparator}}}
	}
	return rule{NodeBase: layout.NodeBase{W: layout.Fixed(1), H: layout.Grow(1)}, glyph: "│"}
}

// rule is a terminal divider drawn from its solved rect.
type rule struct {
	layout.NodeBase
	glyph  string
	across bool
}

func (r rule) Render(rc layout.Rect) string {
	line := layout.TextStyle{Color: layout.ColorDisabled}.Render(r.glyph)
	if r.across {
		return strings.TrimSuffix(strings.Repeat(strings.Repeat(line, max(rc.W, 0))+"\n", max(rc.H, 0)), "\n")
	}
	return strings.TrimSuffix(strings.Repeat(line+"\n", max(rc.H, 0)), "\n")
}

// maxRenderedLines bounds the rows rendered per frame before the first
// LayoutEvent reports the real height; the compositor clips the excess.
const maxRenderedLines = 400

func baseName(p string) string {
	p = strings.TrimRight(strings.ReplaceAll(p, "\\", "/"), "/")
	if p == "" {
		return "/"
	}
	return pathBase(p)
}

// ignoredStyle dims gitignored entries below the theme's secondary text:
// still readable, clearly not project source.
func ignoredStyle() layout.TextStyle { return layout.TextStyle{Color: layout.ColorDisabled} }

// welcome is the editor with no file open: the ways to open one, as
// buttons (kit.EmptyState) naming their shortcut.
func (s *State) welcome(g bool) layout.Node {
	return s.welcomeAt(g, s.editorBody.W)
}

func (s *State) welcomeAt(g bool, width int) layout.Node {
	type way struct{ id, what string }
	ways := []way{{mGoToFile, "Go to file"}, {mOpen, "Open a file"}, {mOpenFolder, "Open a folder"}, {mToggleTerm, "Terminal"}}
	hint := "Open a file, or pick one in the sidebar."
	if !g {
		ways = ways[:2]
		hint = "Open a file to start, or press Enter on one in the sidebar."
	}
	var buttons []layout.Node
	for i, w := range ways {
		buttons = append(buttons, layout.Button{NodeBase: layout.NodeBase{ID: welcomePrefix + w.id}, Label: w.what + "  " + s.chord(w.id), Default: i == 0})
	}
	var actions []layout.Node
	switch {
	case width <= 0 || width < welcomePairCols:
		actions = append(actions, layout.Col{NodeBase: layout.NodeBase{Gap: 1}, Children: buttons})
	case width < welcomeRowCols && len(buttons) > 2:
		actions = append(actions, layout.Col{NodeBase: layout.NodeBase{Gap: 1}, Children: []layout.Node{
			layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Children: buttons[:2]},
			layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Children: buttons[2:]},
		}})
	default:
		actions = buttons
	}
	return emptyState("No file open", hint, false, actions...)
}

const (
	welcomePairCols = 39
	welcomeRowCols  = 78
)

// welcomePrefix marks a Welcome action: the menu command it runs.
const welcomePrefix = "welcome:"

// welcomeClick runs a Welcome action's menu command.
func (s *State) welcomeClick(target string, fx flatte.Effects[State]) bool {
	id, ok := strings.CutPrefix(target, welcomePrefix)
	if ok {
		s.menu(id, fx)
	}
	return ok
}
