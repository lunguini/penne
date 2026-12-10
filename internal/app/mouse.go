package app

import (
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
)

func (s *State) mouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	if s.historyMouse(m, fx) {
		return
	}
	if s.diagnosticWheel(m) {
		return
	}
	if m.Action == flatte.MousePress && m.Target != idDiagnosticPanel {
		s.hideDiagnosticOnKey()
	}
	if s.docInfoMouse(m) {
		return
	}
	// A field owns its drag through release, even outside its bounds.
	if s.dragField(m, fx) {
		return
	}
	if m.Action == flatte.MousePress && m.Button == flatte.MouseLeft {
		s.dismissDropdowns(m.Target) // a press elsewhere closes an open one
	}
	s.dismissSettingChoice(m)
	if s.completionMouse(m, fx) || s.quickFixMouse(m, fx) {
		return
	}
	if s.mouseHold(m, fx) {
		return
	}
	// An overlay owns presses before the target beneath it.
	if s.mouseOverlay(m, fx) {
		return
	}
	if s.mouseTreeEdit(m, fx) {
		return
	}
	if s.mouseTabScroll(m) {
		return
	}
	if s.mousePrelude(m, fx) {
		return
	}
	if s.searchClick(m, fx) || s.commitMouse(m, fx) || s.blameMouse(m, fx) || s.mergeClick(m, fx) {
		return
	}
	if m.Button == flatte.MouseLeft && m.Action == flatte.MousePress && s.statusGitClick(m.Target, fx) {
		return
	}
	if s.mouseTreeFind(m, fx) {
		return
	}
	if s.outlineClick(m, fx) || s.problemsClick(m, fx) || s.logClick(m, fx) {
		return
	}
	if s.mouseSplitter(m, fx) {
		return
	}
	if s.mouseChrome(m, fx) || s.paneMouse(&m) || s.stickyMouse(&m, fx) {
		return
	}
	if s.onboardClick(m, fx) || s.mouseActions(m, fx) || s.mouseTab(m, fx) || s.mouseSettings(m, fx) || s.mousePanelClick(m, fx) {
		return
	}
	if s.mouseChangesScroll(m) || s.mouseHistoryScroll(m) || s.mouseAgentsScroll(m) || s.mouseOutlineScroll(m) || s.mouseProblemsScroll(m) || s.mouseSearchScroll(m) || s.logWheel(m) {
		return
	}
	if m.Action == flatte.MousePress && s.termFindMouse(m, fx) {
		return
	}
	if m.Button == flatte.MouseLeft && s.findMouse(m, fx) {
		s.focus.Select(int(PaneEditor))
		return
	}
	if s.mouseEditorArea(m, fx) || s.mouseTreeArea(m, fx) || s.mouseSessionsArea(m) {
		return
	}
	s.mouseTerminalArea(m, fx)
}

func (s *State) dismissSettingChoice(m flatte.MouseEvent) {
	if !s.settingsShown() || m.Action != flatte.MousePress || m.Button != flatte.MouseLeft {
		return
	}
	if s.settings.choiceOpen == "" {
		return
	}
	id := setPrefix + s.settings.choiceOpen
	if m.Target != id && !strings.HasPrefix(m.Target, id+":") {
		s.settings.choiceOpen = ""
	}
}

func (s *State) mouseHold(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	switch m.Action {
	case flatte.MouseRelease:
		s.releaseMouseHolds(m, fx)
		return true
	case flatte.MouseMotion:
		s.mouseMotion(m, fx)
		return true
	}
	return false
}

func (s *State) releaseMouseHolds(m flatte.MouseEvent, fx flatte.Effects[State]) {
	if s.railDrag.hold.held {
		s.dropRailButton(m, fx)
	}
	if s.termMouse != flatte.MouseNone {
		s.terminalMouse(m, s.termMouse)
	}
	s.codeDrag.release()
	s.endColumnDrag()
	s.barDrag, s.barXDrag, s.termBarDrag, s.termMouse = false, false, false, flatte.MouseNone
	if s.tabDrag.hold.release() {
		s.dropTab()
	}
	s.cancelDropSettle()
	resized := s.splitDrag.hold.held || s.sizeDrag.hold.held
	s.splitDrag.hold.release()
	s.sizeDrag.hold.release()
	s.tabDrag, s.drop, s.splitDrag = tabDrag{}, tabDrop{}, splitDrag{}
	s.termSelecting = false
	s.sizeDrag = sizeDrag{}
	if resized {
		s.writeState(fx) // the new sizes are kept now, not at the next autosave
	}
}

func (s *State) mouseMotion(m flatte.MouseEvent, fx flatte.Effects[State]) {
	s.blameMouse(m, fx)
	s.terminalHover(m)
	s.hoverFoldGutter(m)
	// An open overlay owns pointer motion; an existing drag remains held.
	if s.activeOverlay() != overlayNone {
		return
	}
	switch {
	case s.termMouse != flatte.MouseNone:
		s.terminalMouse(m, s.termMouse)
	case s.termSelecting:
		s.dragTermSelection(m)
	case s.termBarDrag:
		s.termBarTo(m)
	case s.sizeDrag.hold.held:
		s.dragSplit(m)
	case s.railDrag.hold.held:
		s.dragRailButton(m)
	case s.tabDrag.hold.held:
		if m.Button == flatte.MouseLeft {
			s.dragTab(m, fx)
		} else {
			s.cancelTabDrag()
		}
	case s.splitDrag.hold.held:
		s.dragSplitBorder(m)
	case s.barXDrag:
		s.scrollToBarX(m)
	case s.barDrag:
		if dv := s.shownDiff(); dv != nil {
			s.diffToBar(dv, m)
		} else {
			s.scrollToBar(m)
		}
	case s.codeDrag.held:
		s.codeDrag.move(m)
		s.dragCode(s.codeCell(m, s.editorBody))
		s.hoverDiffNote(m)
	default:
		s.hoverDiffNote(m)
	}
	s.hoverDiagnosticAt(m, fx)
}

// codeHover is the text position under the pointer in the current file
// (file nil: the pointer is elsewhere).
type codeHover struct {
	file *openFile
	pos  buffer.Pos
}

func (s *State) mouseOverlay(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	switch s.activeOverlay() {
	case overlayDiffOverflow:
		s.diffOverflowMouse(m)
	case overlayNavigation:
		s.navigationMouse(m, fx)
	case overlayRenamePreview:
		s.renamePreviewMouse(m, fx)
	case overlayHierarchy:
		s.hierarchyMouse(m, fx)
	case overlayLanguage:
		s.languageMouse(m, fx)
	case overlayFont:
		s.fontMouse(m, fx)
	case overlaySymbols:
		s.diffSymbolsMouse(s.shownDiff(), m, fx)
	case overlayQuick:
		s.quickMouse(m, fx)
	case overlayFindWin:
		s.findWinMouse(m, fx)
	case overlayBranches:
		s.branchMouse(m, fx)
	case overlaySwitcher:
		s.switcherMouse(m, fx)
	case overlayPrompt:
		s.promptMouse(m, fx)
	case overlayCommitHistory:
		s.commitHistoryMouse(m)
	case overlayCrumbs:
		s.crumbsMouse(m, fx)
	default:
		return false
	}
	return true
}

func (s *State) mouseTreeEdit(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Target != idTreeEditName {
		return false
	}
	if m.Button == flatte.MouseLeft {
		s.focus.Select(int(PaneTree))
		s.inputEvent(m, fx)
	}
	return true
}

func (s *State) mousePrelude(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	wheel := m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown
	if !wheel && !overTabs(m.Target) {
		s.releaseTabs("") // terminals do not report when the pointer leaves a strip
	}
	mousePress := m.Button == flatte.MouseLeft || m.Button == flatte.MouseMiddle || m.Button == flatte.MouseRight
	if m.Action == flatte.MousePress && mousePress && s.treeEdit != nil && m.Target != idTreeEditName {
		if !s.commitTreeEdit(true, fx) {
			return true
		}
	}
	if m.Button == flatte.MouseLeft && s.agents.renaming != "" && m.Target != idAgentName {
		s.commitName()
	}
	return false
}

func (s *State) mouseChrome(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Button != flatte.MouseLeft {
		return false
	}
	return s.chromeClick(m.Target, fx) || s.languageStatusClick(m.Target) || m.Action == flatte.MousePress && s.serverStatusClick(m.Target, fx)
}

func (s *State) mouseActions(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	return m.Button == flatte.MouseLeft && (s.liveToggle(m) || s.crumbClick(m) || s.problemsWidgetClick(m) || s.toolClick(m) || s.agentChangesClick(m.Target, fx) || s.agentClick(m, fx) || s.welcomeClick(m.Target, fx))
}

func (s *State) mousePanelClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	return m.Button == flatte.MouseLeft && (s.diskClick(m.Target, fx) || s.largeClick(m.Target, fx) || s.stageBarClick(m.Target, fx) || s.reviewBarClick(m.Target, fx) || s.historyClick(m.Target, fx) || s.diffClick(m.Target) || s.changesClick(m.Target, fx))
}
