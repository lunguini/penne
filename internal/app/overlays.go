package app

import (
	"slices"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// overlay is what shows over the window and has the keys and the pointer
// (a picker, a dialog, a popup list), or overlayNone.
type overlay int

const (
	overlayNone overlay = iota
	overlayQuick
	overlayLanguage
	overlayIndent // the file's indentation (indent.go)
	overlayBranches
	overlaySymbols
	overlayRefPick // a branch to review, or to compare one with (branchpick.go)
	overlayFont
	overlayDiffOverflow
	overlayFindWin
	overlayNavigation
	overlayRenamePreview
	overlayPrompt        // a one-line prompt: Rename
	overlayHierarchy     // a call or type hierarchy (hierarchy.go)
	overlayCommitHistory // the Commit pane's recent messages (commit.go)
	overlaySwitcher      // the workspace switcher (workspaceswitch.go)
	overlayLogBranch     // the actions of a branch in the Git Log's tree (logbranches.go)
	overlayCrumbs        // a breadcrumb's sibling list (crumbs.go)
	overlayComment       // a comment being written (commentbox.go)
	overlaySend          // a review's comments as one message (commentsend.go)
	overlayOpinion       // asking another agent to check a review (opinion.go)
	overlayPeek          // a change marker's popover (changepeek.go)
	overlayWaiting       // who waits for the user, and what they ask (waiting.go)
	overlayMover         // the folder a file goes to (moveto.go)
	overlayWorkList      // a window's workspaces, its tabs too many to show (worktablist.go)
)

// overlayDef is everything the app asks of an overlay: adding one is an
// entry in overlayTable, nothing else.
type overlayDef struct {
	kind  overlay
	open  func(s *State) bool
	close func(s *State)
	// field is the text field that has the keyboard while it is open (nil:
	// none; an empty ID: none just now).
	field func(s *State) (string, *flatui.TextField)
	// area is the same for a text area.
	area func(s *State) (string, *flatui.Textarea)
	// key handles k and reports whether it used it (most use every key).
	key   func(s *State, k flatte.KeyEvent, fx flatte.Effects[State]) bool
	mouse func(s *State, m flatte.MouseEvent, fx flatte.Effects[State])
	// view adds the overlay to the frame's kids.
	view func(s *State, kids []layout.Node, ctx flatte.RenderContext, g bool, pal *theme.Palette) []layout.Node
	// own are the commands that act while it is open, besides those of
	// every overlay (commandNow): the ones that open or steer it.
	own []string
	// pass marks one that keeps no command back, a small popover: it takes
	// those it means itself (true), and any other closes it and runs.
	pass func(s *State, id string, fx flatte.Effects[State]) bool
}

// overlayTable is the overlays, the first open one in this order being the
// one that shows. It is set at initialisation: the entries reach code that
// reads it (activeOverlay), which a direct read would make an
// initialisation cycle.
var overlayTable []overlayDef

// every wraps a key handler that uses every key.
func every(f func(s *State, k flatte.KeyEvent, fx flatte.Effects[State])) func(*State, flatte.KeyEvent, flatte.Effects[State]) bool {
	return func(s *State, k flatte.KeyEvent, fx flatte.Effects[State]) bool { f(s, k, fx); return true }
}

// panel adds a node built from the frame's width.
func panel(f func(s *State, w int, g bool) layout.Node) func(*State, []layout.Node, flatte.RenderContext, bool, *theme.Palette) []layout.Node {
	return func(s *State, kids []layout.Node, ctx flatte.RenderContext, g bool, _ *theme.Palette) []layout.Node {
		return append(kids, f(s, ctx.Width, g))
	}
}

// anchored puts a picker's anchor under the header, as wide as the
// picker, then the picker.
func anchored(id string, width func(w int, g bool) layout.Size, f func(s *State, w int, g bool, pal *theme.Palette) layout.Node) func(*State, []layout.Node, flatte.RenderContext, bool, *theme.Palette) []layout.Node {
	return func(s *State, kids []layout.Node, ctx flatte.RenderContext, g bool, pal *theme.Palette) []layout.Node {
		kids = slices.Insert(kids, 1, pickerAnchor(id, width(ctx.Width, g)))
		return append(kids, f(s, ctx.Width, g, pal))
	}
}

func init() {
	overlayTable = []overlayDef{
		{
			kind:  overlayComment,
			own:   []string{mComment}, // keeps it
			open:  func(s *State) bool { return s.commentBox.open },
			close: (*State).closeCommentBox,
			area: func(s *State) (string, *flatui.Textarea) {
				if s.commentBox.focus != idCommentText {
					return "", nil
				}
				return idCommentText, &s.commentBox.text
			},
			key:   every((*State).commentKey),
			mouse: (*State).commentMouse,
			view: func(s *State, kids []layout.Node, ctx flatte.RenderContext, g bool, _ *theme.Palette) []layout.Node {
				return s.commentView(kids, ctx.Width, g)
			},
		},
		{
			kind:  overlaySend,
			open:  func(s *State) bool { return s.send.open },
			close: (*State).closeSend,
			area: func(s *State) (string, *flatui.Textarea) {
				if s.send.focus != idSendText {
					return "", nil
				}
				return idSendText, &s.send.text
			},
			key:   every((*State).sendKey),
			mouse: (*State).sendMouse,
			view:  anchored(idSendAnchor, sendWidth, func(s *State, w int, g bool, _ *theme.Palette) layout.Node { return s.sendView(w, g) }),
		},
		{
			kind:  overlayOpinion,
			own:   []string{mAskOpinion},
			open:  func(s *State) bool { return s.opinion.open },
			close: (*State).closeOpinion,
			field: func(s *State) (string, *flatui.TextField) {
				if s.opinion.at != idOpinionFocus {
					return "", nil
				}
				return idOpinionFocus, &s.opinion.focus
			},
			key:   every((*State).opinionKey),
			mouse: (*State).opinionMouse,
			view:  anchored(idOpinionAnchor, opinionWidth, func(s *State, w int, g bool, _ *theme.Palette) layout.Node { return s.opinionView(w, g) }),
		},
		{
			kind:  overlayWaiting,
			own:   []string{mNextWaiting},
			open:  func(s *State) bool { return s.waiting.open },
			close: (*State).closeWaiting,
			field: func(s *State) (string, *flatui.TextField) {
				if s.waiting.focus != idWaitingReason {
					return "", nil
				}
				return idWaitingReason, &s.waiting.reason
			},
			key:   every((*State).waitingKey),
			mouse: (*State).waitingMouse,
			view: anchored(idWaitingAnchor, waitingWidth, func(s *State, w int, g bool, _ *theme.Palette) layout.Node {
				return s.waitingView(w, g)
			}),
		},
		{
			kind:  overlayPeek,
			open:  func(s *State) bool { return s.peek.valid(s) },
			close: func(s *State) { s.peek = changePeek{} },
			key:   (*State).peekKey,
			pass:  (*State).peekCommand,
			mouse: (*State).peekMouse,
			view: func(s *State, kids []layout.Node, ctx flatte.RenderContext, g bool, pal *theme.Palette) []layout.Node {
				return s.peekView(kids, ctx.Width, g, pal)
			},
		},
		{
			kind:  overlayDiffOverflow,
			open:  func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.diffOverflow },
			close: func(s *State) { s.shownDiff().diffOverflow = false },
			key:   func(s *State, k flatte.KeyEvent, fx flatte.Effects[State]) bool { return s.diffOverflowKey(k, fx) },
			mouse: func(s *State, m flatte.MouseEvent, fx flatte.Effects[State]) { s.diffOverflowMouse(m, fx) },
			view:  panel(func(s *State, w int, g bool) layout.Node { return s.diffOverflowPanel(w, g, s.shownDiff()) }),
		},
		{
			kind:  overlaySymbols,
			open:  (*State).diffSymbolsOpen,
			close: func(s *State) { s.closeDiffSymbols(s.shownDiff()) },
			field: func(s *State) (string, *flatui.TextField) {
				return s.id(idDiffSymbolsQuery), &s.shownDiff().symbols.query
			},
			key: every(func(s *State, k flatte.KeyEvent, fx flatte.Effects[State]) { s.diffSymbolsKey(s.shownDiff(), k, fx) }),
			mouse: func(s *State, m flatte.MouseEvent, fx flatte.Effects[State]) {
				s.diffSymbolsMouse(s.shownDiff(), m, fx)
			},
			view: func(s *State, kids []layout.Node, ctx flatte.RenderContext, g bool, pal *theme.Palette) []layout.Node {
				return append(kids, s.diffSymbolsPanel(ctx.Width, g, pal, s.shownDiff()))
			},
		},
		{
			kind:  overlayBranches,
			own:   []string{mBranches, mSave, mSaveAll}, // it asks for files to be saved
			open:  func(s *State) bool { return s.branches.open },
			close: (*State).closeBranches,
			field: func(s *State) (string, *flatui.TextField) {
				switch {
				case s.branches.busy != nil || s.branches.confirming != nil:
					return "", nil
				case s.branches.mode != "":
					return idBranchInput, &s.branches.input
				}
				return idBranchQuery, &s.branches.query
			},
			key:   every((*State).branchKey),
			mouse: (*State).branchMouse,
			view: func(s *State, kids []layout.Node, ctx flatte.RenderContext, _ bool, _ *theme.Palette) []layout.Node {
				kids = append(kids, s.branchPanel(ctx.Width))
				if sub := s.branchSubmenu(); sub != nil {
					kids = append(kids, sub)
				}
				return kids
			},
		},
		{
			kind:  overlayWorkList,
			open:  func(s *State) bool { return s.workList.open },
			close: func(s *State) { s.workList.open = false },
			key:   every((*State).workListKey),
			mouse: (*State).workListMouse,
			view:  panel(func(s *State, w int, _ bool) layout.Node { return s.workListPanel(w) }),
		},
		{
			kind:  overlaySwitcher,
			own:   []string{mSwitchWorkspace},
			open:  func(s *State) bool { return s.switcher.open },
			close: (*State).closeSwitcher,
			field: func(s *State) (string, *flatui.TextField) { return idSpaceQuery, &s.switcher.query },
			key:   every((*State).switcherKey),
			mouse: (*State).switcherMouse,
			view:  panel(func(s *State, w int, _ bool) layout.Node { return s.switcherPanel(w) }),
		},
		{
			kind:  overlayLanguage,
			own:   []string{mLanguage},
			open:  func(s *State) bool { return s.language.open },
			close: (*State).closeLanguage,
			field: func(s *State) (string, *flatui.TextField) { return idLanguageQuery, &s.language.query },
			key:   every((*State).languageKey),
			mouse: (*State).languageMouse,
			view:  anchored(idLanguageAnchor, pickerWidth, (*State).languagePanel),
		},
		{
			kind:  overlayMover,
			own:   []string{mMoveFile},
			open:  func(s *State) bool { return s.mover.open },
			close: (*State).closeMover,
			field: func(s *State) (string, *flatui.TextField) { return idMoverQuery, &s.mover.query },
			key:   every((*State).moverKey),
			mouse: (*State).moverMouse,
			view:  anchored(idMoverAnchor, pickerWidth, (*State).moverPanel),
		},
		{
			kind:  overlayIndent,
			own:   []string{mIndentation},
			open:  func(s *State) bool { return s.indent.open },
			close: (*State).closeIndent,
			key:   every((*State).indentKey),
			mouse: (*State).indentMouse,
			view:  anchored(idIndentAnchor, pickerWidth, (*State).indentPanel),
		},
		{
			kind:  overlayRefPick,
			own:   []string{mReviewBranch, mReviewPull},
			open:  func(s *State) bool { return s.refPick.open },
			close: (*State).closeRefPick,
			field: func(s *State) (string, *flatui.TextField) { return idRefPickQuery, &s.refPick.query },
			key:   every((*State).refPickKey),
			mouse: (*State).refPickMouse,
			view:  anchored(idRefPickAnchor, pickerWidth, (*State).refPickPanel),
		},
		{
			kind:  overlayFont,
			open:  func(s *State) bool { return s.settings.fontPick.key != "" && s.settingsShown() },
			close: (*State).closeFontPicker,
			field: func(s *State) (string, *flatui.TextField) { return idFontQuery, &s.settings.fontPick.query },
			key:   every((*State).fontKey),
			mouse: (*State).fontMouse,
			view:  panel((*State).fontPanel),
		},
		{
			kind:  overlayQuick,
			own:   []string{mGoToFile, mCommandPalette, mGoToSymbol, mGoToLine, mRecentFiles},
			open:  func(s *State) bool { return s.quick.open },
			close: (*State).closeQuick,
			field: func(s *State) (string, *flatui.TextField) { return idQuickOpenQuery, &s.quick.query },
			key:   every((*State).quickKey),
			mouse: (*State).quickMouse,
			view: anchored(idQuickAnchor, launcherWidth, func(s *State, w int, g bool, _ *theme.Palette) layout.Node {
				return s.quickPanel(w, g)
			}),
		},
		{
			kind:  overlayFindWin,
			own:   []string{mFindInFiles, mFindFiles, mReplaceInFiles},
			open:  func(s *State) bool { return s.findWin.open },
			close: (*State).closeFindWindow,
			field: func(s *State) (string, *flatui.TextField) {
				sr := &s.findWin.search
				return s.sid(sr, sr.field), sr.fieldOf(sr.field)
			},
			key:   every((*State).findWinKey),
			mouse: (*State).findWinMouse,
			view: func(s *State, kids []layout.Node, ctx flatte.RenderContext, g bool, pal *theme.Palette) []layout.Node {
				return append(kids, s.findWinPanel(ctx.Width, ctx.Height, g, pal))
			},
		},
		{
			kind:  overlayNavigation,
			own:   []string{mRecentLocations, mShowBookmarks},
			open:  func(s *State) bool { return s.navigation != nil },
			close: (*State).closeNavigation,
			key:   every(func(s *State, k flatte.KeyEvent, fx flatte.Effects[State]) { s.navigationKey(k, fx) }),
			mouse: (*State).navigationMouse,
			view: func(s *State, kids []layout.Node, ctx flatte.RenderContext, g bool, pal *theme.Palette) []layout.Node {
				return append(kids, s.navigationView(ctx.Width, g, pal)...)
			},
		},
		{
			kind:  overlayRenamePreview,
			open:  func(s *State) bool { return s.renamePreview != nil && s.renamePreview.open },
			close: (*State).closeRenamePreview,
			key:   every((*State).renamePreviewKey),
			mouse: func(s *State, m flatte.MouseEvent, fx flatte.Effects[State]) { s.renamePreviewMouse(m, fx) },
			view: func(s *State, kids []layout.Node, ctx flatte.RenderContext, _ bool, _ *theme.Palette) []layout.Node {
				return append(kids, s.renamePreviewView(ctx.Width)...)
			},
		},
		{
			kind:  overlayPrompt,
			open:  func(s *State) bool { return s.prompt.open },
			close: (*State).closePrompt,
			field: func(s *State) (string, *flatui.TextField) { return idPromptField, &s.prompt.query },
			key:   every((*State).promptKey),
			mouse: (*State).promptMouse,
			view: anchored(idPromptAnchor, func(w int, g bool) layout.Size { return panelWidth(w, g, promptColumns, promptPoints) },
				func(s *State, w int, g bool, _ *theme.Palette) layout.Node { return s.promptPanel(w, g) }),
		},
		{
			kind:  overlayHierarchy,
			open:  func(s *State) bool { return s.hierarchy != nil },
			close: (*State).closeHierarchy,
			key:   every((*State).hierarchyKey),
			mouse: (*State).hierarchyMouse,
			view: func(s *State, kids []layout.Node, _ flatte.RenderContext, g bool, _ *theme.Palette) []layout.Node {
				return append(kids, s.hierarchyView(g)...)
			},
		},
		{
			kind:  overlayCommitHistory,
			open:  func(s *State) bool { return s.commit.histOpen },
			close: func(s *State) { s.commit.histOpen = false },
			key:   every(func(s *State, k flatte.KeyEvent, _ flatte.Effects[State]) { s.commitHistoryKey(k) }),
			mouse: func(s *State, m flatte.MouseEvent, _ flatte.Effects[State]) { s.commitHistoryMouse(m) },
			view:  panel(func(s *State, w int, _ bool) layout.Node { return s.commitHistoryPanel(w) }),
		},
		{
			kind:  overlayLogBranch,
			open:  func(s *State) bool { return s.gitLog.tree.menu.anchor != "" },
			close: func(s *State) { s.gitLog.tree.menu = branchMenu{} },
			key:   every((*State).logMenuKey),
			mouse: (*State).logMenuMouse,
			view: panel(func(s *State, _ int, _ bool) layout.Node {
				m := &s.gitLog.tree.menu
				return branchActionsPopover(idLogMenu, m.anchor, logMenuPrefix, m.items, m.cursor)
			}),
		},
		{
			kind:  overlayCrumbs,
			open:  func(s *State) bool { return s.crumbs.open },
			close: (*State).closeCrumbs,
			key:   every((*State).crumbsKey),
			mouse: (*State).crumbsMouse,
			view:  panel(func(s *State, w int, _ bool) layout.Node { return s.crumbsView(w) }),
		},
	}
}

// shownOverlay is the overlay that shows, the first open in overlayTable;
// nil when none is.
func (s *State) shownOverlay() *overlayDef {
	for i := range overlayTable {
		if overlayTable[i].open(s) {
			return &overlayTable[i]
		}
	}
	return nil
}

func (s *State) activeOverlay() overlay {
	if o := s.shownOverlay(); o != nil {
		return o.kind
	}
	return overlayNone
}

func (s *State) closeOverlay() {
	if o := s.shownOverlay(); o != nil {
		o.close(s)
	}
}

// commandNow reports whether command id acts now. Behind an open overlay
// none does, however it is asked for (its chord, the menu bar), but the
// overlay's own, its text field's editing commands and Quit; Close Tab
// closes the overlay (menu). One that passes commands on (pass) keeps none.
func (s *State) commandNow(id string) bool {
	o := s.shownOverlay()
	return o == nil || id == mQuit || fieldMenuCommands[id] != "" || slices.Contains(o.own, id) || o.pass != nil && id != mCloseTab
}

// overlayKey gives k to the overlay that shows; it reports whether it used
// it. ⌘W closes it (a terminal's ⌃W is the text field's: it deletes a
// word), and a ⌘ chord of a command kept back does nothing.
func (s *State) overlayKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	o := s.shownOverlay()
	if o == nil {
		return false
	}
	if k.Mod.Contains(flatte.ModSuper) && s.is(k, mCloseTab) {
		s.closeOverlay()
		return true
	}
	return o.key(s, k, fx)
}

func (s *State) mouseOverlay(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	o := s.shownOverlay()
	if o == nil {
		return false
	}
	o.mouse(s, m, fx)
	return true
}

// overlayView adds the overlay that shows to the frame's kids.
func (s *State) overlayView(kids []layout.Node, ctx flatte.RenderContext, g bool, pal *theme.Palette) []layout.Node {
	if o := s.shownOverlay(); o != nil {
		return o.view(s, kids, ctx, g, pal)
	}
	return kids
}
