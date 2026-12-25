package app

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

type diffBarAction struct {
	id, label, tip, glyph string
}

type diffBarFit uint8

const (
	diffBarText diffBarFit = iota
	diffBarIcons
	diffBarOverflow
	diffBarTiny
)

func (s *State) diffBarActions(dv *diffView) []diffBarAction {
	all, allTip := "Expand all", "Show the unchanged lines between changes"
	if dv.all {
		all, allTip = "Collapse", "Fold the unchanged lines between changes"
	}
	mode, modeTip := "Unified", "Show the changes in one column"
	if s.diffUnified {
		mode, modeTip = "Side by side", "Show the old and new file side by side"
	}
	actions := []diffBarAction{
		{idDiffAll, all, allTip, "↕"},
		{idDiffMode, mode, modeTip, "◫"},
	}
	if isConfigPath(dv.path) {
		if dv.configOK {
			label, tip := "Text diff", "Show the changed lines only"
			if s.diffText {
				label, tip = "Key paths", "Show changed key paths and values"
			}
			actions = append(actions, diffBarAction{idDiffText, label, tip, "Δ"})
		}
	} else if dv.semantic == nil || dv.semantic.Why != "language not supported" {
		label, tip := "Text diff", "Show the changed lines only"
		if s.diffText {
			label, tip = "Semantic", "Show what the changes mean: moved, renamed, formatting only"
		}
		if dv.semantic != nil && !dv.semantic.OK {
			switch dv.semantic.Why {
			case "does not parse":
				tip = "A text diff: the file does not parse"
			case "too large":
				tip = "A text diff: the file is too large"
			}
		}
		actions = append(actions, diffBarAction{idDiffText, label, tip, "Δ"})
	}
	if s.semanticActive(dv) && dv.formatCount > 0 {
		label := fmt.Sprintf("Hide formatting %d", dv.formatCount)
		if dv.hideFormatting {
			label = fmt.Sprintf("Show formatting %d", dv.formatCount)
		}
		actions = append(actions, diffBarAction{idDiffHideFormatting, label, "Fold formatting-only changes", "≈"})
	}
	return actions
}

func diffBarFitFor(width int, _ bool, actions []diffBarAction) diffBarFit {
	if width <= 0 {
		return diffBarTiny
	}
	char, gap, pad, icon := 1, 1, 1, 2
	buttons := 2 * icon
	for _, action := range actions {
		buttons += (utf8.RuneCountInString(action.label) + 4) * char
	}
	buttons += (len(actions) + 2) * gap // between the label and every control
	if width >= buttons+2*pad {
		return diffBarText
	}
	icons := 2*icon + len(actions)*icon + (len(actions)+2)*gap + 2*pad
	if width >= icons {
		return diffBarIcons
	}
	overflow := 2*icon + icon + 3*gap + 2*pad
	if width >= overflow {
		return diffBarOverflow
	}
	return diffBarTiny
}

// listedAgainst reports a changes list open against rev, where a branch
// began.
func (s *State) listedAgainst(rev string) bool {
	for _, cl := range s.changes {
		if cl.reviewRev() == rev {
			return true
		}
	}
	return false
}

func (s *State) diffBarLabel(dv *diffView, p *theme.Palette) layout.Node {
	base := "HEAD"
	_, _, session := sessionOf(dv.rev)
	switch rev := gitRev(dv.rev); {
	case session && baseKnown(dv.unsure):
		base = "Before the session"
	case session && rev != "HEAD":
		base = "Commit " + shortRev(rev)
	case strings.HasPrefix(rev, "refs/"):
		base = shortRef(rev)
	case rev != "HEAD" && dv.review == "" && !s.listedAgainst(rev):
		base = "Commit " + shortRev(rev)
	case rev != "HEAD":
		base = "Branch start " + shortRev(rev)
	}
	id, _, branch := branchRevOf(dv.rev)
	old := s.renamedFrom(dv.path, dv.rev)
	from, to, pair := revPair(dv.rev)
	what := base + " ↔ Working copy"
	left, _, twoFiles := filesOf(dv.rev)
	switch {
	case branch && dv.base.New:
		what = "New file"
	case branch && dv.gone:
		what = "Deleted file"
	case branch && pair:
		what = shortRev(from) + " ↔ " + branchReviewName(id) + " " + shortRev(to)
	case branch:
		what = shortRev(gitRev(dv.rev)) + " ↔ Working copy"
	case twoFiles:
		what = filesLabel(left, onDisk(s.rootAbs(), dv.path), leftNote(dv), dv.base.New && left == os.DevNull, dv.gone)
	case dv.clip():
		what = "Clipboard ↔ " + baseName(dv.path)
		if c, _ := s.clipOf(dv.rev); c.part {
			what = "Clipboard ↔ Selection in " + baseName(dv.path)
		}
	case dv.rev == indexRev && dv.base.New:
		what = "New file (not staged)"
	case dv.rev == indexRev && dv.gone:
		what = "Staged ↔ Deleted"
	case dv.rev == indexRev:
		what = "Staged ↔ Working copy"
	case dv.rev == stagedRev && dv.base.New:
		what = "New file (staged)"
	case dv.rev == stagedRev && dv.gone:
		what = "HEAD ↔ Deleted (staged)"
	case dv.rev == stagedRev:
		what = "HEAD ↔ Staged"
	case commitOf(dv.rev) != "" && dv.base.New:
		what = "Added in " + shortRev(commitOf(dv.rev))
	case commitOf(dv.rev) != "" && dv.gone:
		what = "Deleted in " + shortRev(commitOf(dv.rev))
	case commitOf(dv.rev) != "":
		what = "Changes in " + shortRev(commitOf(dv.rev))
	case pair:
		what = shortRev(from) + " ↔ " + shortRev(to)
	case dv.rev == diskRev:
		what = "On disk ↔ This version"
	case dv.local():
		t, _, _ := localOf(dv.rev)
		what = "Local " + keptWhen(t) + " ↔ Working copy"
		if dv.gone {
			what = "Local " + keptWhen(t) + " ↔ Deleted"
		}
	case dv.base.New && session && baseKnown(dv.unsure):
		what = "New file (made by the session)"
	case dv.base.New && gitRev(dv.rev) == "HEAD":
		what = "New file (not in HEAD)"
	case dv.base.New && session:
		what = "New file (not in " + shortRev(gitRev(dv.rev)) + ")"
	case dv.base.New && !strings.HasPrefix(base, "Branch start"):
		what = "New file (not in " + base + ")"
	case dv.base.New:
		what = "New file (not at the branch start)"
	case dv.gone:
		what = base + " ↔ Deleted"
	}
	tip := ""
	if old != "" { // the names say more than what is compared
		if what, tip = old+" → "+dv.path, what; parentPath(old) == parentPath(dv.path) {
			what = baseName(old) + " → " + baseName(dv.path)
		}
	}
	// The counts matter most, then what is compared, then the summary: when
	// not all fits, the summary goes, then the end of what is compared.
	runs, counts := []layout.Run{{Text: what, Style: subtle}}, s.diffCounts(dv, p)
	least := append(slices.Clone(runs), counts...)
	runs = append(runs, counts...)
	if !dv.loading && dv.err == nil && s.semanticActive(dv) && dv.semanticSummary != "" {
		runs = append(runs, layout.Run{Text: "  ·  " + dv.semanticSummary, Style: subtle})
	}
	label := func(w layout.Size, runs []layout.Run) layout.Label {
		return layout.Label{NodeBase: layout.NodeBase{W: w, Tooltip: tip}, Runs: runs, Style: subtle, Truncate: true}
	}
	full := label(layout.Grow(1), runs)
	if len(counts) == 0 {
		return full
	}
	return layout.Fit{
		Preferred: full, Measure: layout.Label{Runs: least},
		Fallback: layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), Tooltip: tip}, Text: what, Style: subtle, Truncate: true}, layout.Label{Runs: counts},
		}},
	}
}

// diffCounts are the runs after what dv compares: unsaved edits, how much
// changed.
func (s *State) diffCounts(dv *diffView, p *theme.Palette) []layout.Run {
	var runs []layout.Run
	if f := dv.from; f != nil && dv.rev != diskRev && f.doc.Dirty() {
		runs = append(runs, layout.Run{Text: " (unsaved)", Style: layout.TextStyle{Color: layout.ColorWarning}})
	}
	if !dv.loading && dv.err == nil {
		del, ins := dv.removed, dv.added
		switch {
		case dv.pending != nil:
			runs = append(runs, layout.Run{Text: "  ·  Comparing…", Style: subtle})
		case del+ins == 0 && dv.endings == "" && s.renamedFrom(dv.path, dv.rev) != "":
			runs = append(runs, layout.Run{Text: "  ·  Only its name changed", Style: subtle})
		case del+ins == 0 && dv.endings == "":
			runs = append(runs, layout.Run{Text: "  ·  No changes", Style: subtle})
		case del+ins == 0:
			runs = append(runs, layout.Run{Text: "  ·  " + dv.endings, Style: subtle})
		default:
			dc := diffColorsOf(p)
			runs = append(runs,
				layout.Run{Text: "  ·  ", Style: subtle},
				layout.Run{Text: "−" + fmt.Sprint(del), Style: layout.TextStyle{Fg: dc.delSign.GetForeground()}},
				layout.Run{Text: "  +" + fmt.Sprint(ins), Style: layout.TextStyle{Fg: dc.addSign.GetForeground()}},
			)
			if dv.endings != "" {
				runs = append(runs, layout.Run{Text: "  ·  " + dv.endings, Style: subtle})
			}
		}
	}
	return runs
}

// diffBarButtonWidth is a text button's width: its label's in a window
// (a column's points per character left a wide gap after short labels and
// cut the summary before them), and fixed cells in a terminal, as
// diffBarFitFor counts them.
func diffBarButtonWidth(label string, graphical bool) layout.Size {
	if graphical {
		return layout.Auto()
	}
	return layout.Fixed(utf8.RuneCountInString(label) + 4)
}

func diffBarTextButton(id string, action diffBarAction, graphical bool) layout.Node {
	h := layout.Fixed(1)
	if graphical {
		h = layout.ControlSize()
	}
	return layout.Button{
		NodeBase: layout.NodeBase{ID: id, W: diffBarButtonWidth(action.label, graphical), H: h, PadLeft: 1, PadRight: 1, Tooltip: action.tip, Box: layout.Box{Round: true, Interactive: true}},
		Label:    action.label, Style: subtle, Plain: true,
	}
}

func diffBarIconButton(id, glyph, tip string) layout.Node {
	return kit.Action{ID: id, Icon: layout.IconNone, Glyph: glyph, Tooltip: tip}.Layout()
}

func (s *State) diffOverflowItems(dv *diffView) []diffBarAction {
	return append([]diffBarAction{
		{idDiffPrev, "Previous change", s.tip("Previous change", mPrevChange), "↑"},
		{idDiffNext, "Next change", s.tip("Next change", mNextChange), "↓"},
	}, s.diffBarActions(dv)...)
}

func (s *State) diffOverflowPanel(frameW int, graphical bool, dv *diffView) layout.Node {
	items := s.diffOverflowItems(dv)
	children := make([]layout.Node, 0, len(items))
	h := layout.Fixed(1)
	width := popoverWidth(frameW, 34, 0)
	anchor := s.id(idDiffOverflow)
	anchorX := s.editorBody.X + s.editorBody.W - 3
	if s.editorBody.W <= 0 {
		anchorX = frameW - 3
	}
	if anchorX+34 > frameW {
		anchor = ""
	}
	if graphical {
		h = layout.ControlSize()
		width = layout.Points(272).AtMost(max(frameW-4, 0) * layout.PointsPerColumn)
	}
	for i, item := range items {
		children = append(children, layout.Button{
			NodeBase: layout.NodeBase{ID: s.id(item.id), W: layout.Grow(1), H: h, PadLeft: 1, PadRight: 1, Tooltip: item.tip, Box: layout.Box{Round: true, Interactive: true, Selected: i == dv.overflowCursor}},
			Label:    item.label, Style: subtle, Plain: true,
		})
	}
	return kit.Popover{ID: s.id(idDiffOverflowPanel), Anchor: anchor, Width: width, Children: children}.Layout()
}

func (s *State) diffOverflowMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	dv := s.shownDiff()
	if dv == nil || m.Action != flatte.MousePress || m.Button != flatte.MouseLeft {
		return
	}
	if m.Target == s.id(idDiffOverflowPanel) {
		return
	}
	if m.Target == s.id(idDiffOverflow) {
		dv.diffOverflow = false
		return
	}
	for _, item := range s.diffOverflowItems(dv) {
		if m.Target == s.id(item.id) {
			dv.diffOverflow = false
			s.diffClick(item.id, fx)
			return
		}
	}
	dv.diffOverflow = false
}

func (s *State) diffOverflowKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	dv := s.shownDiff()
	if dv == nil {
		return false
	}
	items := s.diffOverflowItems(dv)
	switch k.Key {
	case flatte.KeyEscape:
		dv.diffOverflow = false
		return true
	case flatte.KeyUp:
		dv.overflowCursor = max(dv.overflowCursor-1, 0)
		return true
	case flatte.KeyDown:
		dv.overflowCursor = min(dv.overflowCursor+1, len(items)-1)
		return true
	case flatte.KeyEnter:
		if dv.overflowCursor >= 0 && dv.overflowCursor < len(items) {
			id := items[dv.overflowCursor].id
			dv.diffOverflow = false
			s.diffClick(id, fx)
		}
		return true
	default:
		dv.diffOverflow = false
		return false
	}
}
