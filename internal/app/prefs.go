package app

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/workspace"
)

// frameAppearance is the window's light or dark as set (unknown: the
// system's).
func (st *settingsState) frameAppearance() flatte.Appearance {
	switch st.cfg.Appearance.Mode {
	case config.ModeLight:
		return flatte.AppearanceLight
	case config.ModeDark:
		return flatte.AppearanceDark
	}
	return flatte.AppearanceUnknown
}

// cursorStyleOf is a caret set to shape ("": a bar), steady or blinking;
// nil for the default, a blinking bar, so a terminal keeps its own cursor.
func cursorStyleOf(shape string, steady bool) *flatte.CursorStyle {
	st := &flatte.CursorStyle{Shape: flatte.CursorShapeBar, Blink: !steady}
	switch shape {
	case config.CursorBlock:
		st.Shape = flatte.CursorShapeBlock
	case config.CursorUnderline:
		st.Shape = flatte.CursorShapeUnderline
	default:
		if !steady {
			return nil
		}
	}
	return st
}

// frameCursorStyle is the caret's style for the pane with focus: the
// editor's over code, a terminal's over its screen, else nil.
func (s *State) frameCursorStyle() *flatte.CursorStyle {
	c := s.settings.cfg
	switch s.focused() {
	case PaneEditor:
		if s.currentFile().ready() && s.shownDiff() == nil && s.shownChanges() == nil {
			return cursorStyleOf(c.Editor.Cursor, c.Editor.SteadyCursor)
		}
	case PaneTerminal:
		if s.pane >= 0 && s.pane < len(s.panes) && s.panes[s.pane].terminal() != nil {
			return cursorStyleOf(c.Terminal.Cursor, c.Terminal.SteadyCursor)
		}
	}
	return nil
}

// tabsChanged follows the tab width set: the editor's stops, and lines'
// rows wrapped at the old ones.
func (s *State) tabsChanged() {
	for _, f := range s.files {
		if f.ready() {
			f.doc.SetTabs(s.tabsOf(f))
		}
	}
	s.wraps = &wrapCache{}
	s.wrapChanged()
}

// tabStops is the tab stops the settings give every document.
func (s *State) tabStops() editor.Tabs { return editor.Tabs(s.settings.cfg.Editor.Tabs()) }

// lineNumbersGutter is the gutter's width without line numbers: a margin
// for its marks.
const lineNumbersGutter = 3

// gutterCols is the code view's gutter width for a file of n lines.
func (s *State) gutterCols(n int) int {
	if s.settings.cfg.Editor.HideLineNumbers {
		return lineNumbersGutter
	}
	return gutterWidth(n)
}

// gutterText is line i's gutter, cols wide: its number, or the margin. A
// mark (a diagnostic's) takes the cell before the last two; fold, when not
// "", is a fold's chevron (rendered) in chevronCol's cell, beside it. change is the
// change marker (rendered, "" for none) in the last cell, beside the code.
// Without line numbers the cells are the bookmark's or the chevron's, the
// mark's (or the chevron's beside a bookmark) and the change's.
func (s *State) gutterText(st lipgloss.Style, cols, i int, mark string, markStyle lipgloss.Style, fold, bookmark string, bookmarkStyle lipgloss.Style, change string) string {
	if change == "" {
		change = " "
	}
	if s.settings.cfg.Editor.HideLineNumbers {
		if bookmark != "" {
			bookmark = bookmarkStyle.Render(bookmark)
			switch {
			case mark != "":
				return bookmark + markStyle.Render(mark) + change
			case fold != "":
				return bookmark + fold + change
			}
			return bookmark + " " + change
		}
		switch {
		case fold != "" && mark != "":
			return fold + markStyle.Render(mark) + change
		case fold != "":
			return fold + " " + change
		case mark != "":
			return " " + markStyle.Render(mark) + change
		}
		return strings.Repeat(" ", cols-1) + change
	}
	prefix := st.Render(" ")
	if bookmark != "" {
		prefix = bookmarkStyle.Render(bookmark)
	}
	switch {
	case mark != "" && fold != "":
		return prefix + st.Render(fmt.Sprintf("%*d", cols-4, i+1)) + markStyle.Render(mark) + fold + change
	case mark != "":
		return prefix + st.Render(fmt.Sprintf("%*d ", cols-4, i+1)) + markStyle.Render(mark) + change
	case fold != "":
		return prefix + st.Render(fmt.Sprintf("%*d ", cols-4, i+1)) + fold + change
	}
	return prefix + st.Render(fmt.Sprintf("%*d  ", cols-4, i+1)) + change
}

// tidyForSave trims f's line ends and gives it a final line break, as
// its .editorconfig or the settings say, before it is saved. A save while typing (auto-save after a delay)
// leaves it be: a space just typed would go.
func (s *State) tidyForSave(f *openFile, kind saveKind, fx flatte.Effects[State]) {
	e, st := s.settings.cfg.Editor, s.styleOf(f)
	trim, final := st.TrimTrailing.Or(e.TrimTrailingWhitespace), st.FinalNewline.Or(e.FinalNewline)
	if kind == saveTyping || !trim && !final {
		return
	}
	if ed, ok := f.doc.TidyForSave(trim, final); ok {
		s.afterFileEdit(f, ed, fx)
	}
}

// autoSaveDelay is how long after the last edit auto-save waits.
const autoSaveDelay = time.Second

// autoSave is the pending auto-save after a delay (nil: none).
type autoSave struct{ wait pause }

// noteEditForAutoSave (re)starts the delay after an edit, when auto-save
// waits for one: the edited files are saved once typing stops.
func (s *State) noteEditForAutoSave(fx flatte.Effects[State]) {
	if s.settings.cfg.Editor.AutoSave != config.AutoSaveDelay {
		return
	}
	s.autoSaving.wait.start(fx, "autosave.delay", autoSaveDelay, "", func(s *State) {
		for _, f := range s.dirtyFiles() {
			s.saveFileAs(f, saveTyping, fx)
		}
	})
}

// stopAutoSave drops a pending auto-save.
func (s *State) stopAutoSave() { s.autoSaving.wait.stop() }

// autoSaveLeft saves what focus left, when auto-save is on focus change:
// the file the editor showed (left) once another shows or the editor
// loses focus (wasEditor: it had it).
func (s *State) autoSaveLeft(left *openFile, wasEditor bool, fx flatte.Effects[State]) {
	if s.settings.cfg.Editor.AutoSave != config.AutoSaveFocus || left == nil {
		return
	}
	if left != s.currentFile().openFile || wasEditor && s.focused() != PaneEditor {
		if s.files[left.path] == left && left.ready() && left.doc.Dirty() {
			s.saveFileAs(left, saveLeft, fx)
		}
	}
}

// windowFocus lists the files again as the window comes to the front
// (refreshFileIndex), and saves every edited file as it goes to the back,
// when auto-save is on focus change.
func (s *State) windowFocus(e flatte.FocusEvent, fx flatte.Effects[State]) {
	s.dropdownEvent(e, fx) // an open list closes, as a native one does
	s.settings.choice.Handle(setPrefix+s.settings.control, e)
	if s.shell == nil { // else it says which window is in front (Shell.pace)
		s.setBehind(!e.Focused, fx)
	}
	if e.Focused {
		s.refreshFileIndex(fx) // what changed meanwhile in folders the watch does not see
	}
	if e.Focused || s.settings.cfg.Editor.AutoSave != config.AutoSaveFocus {
		return
	}
	for _, f := range s.dirtyFiles() {
		s.saveFileAs(f, saveLeft, fx)
	}
}

// hiddenEntry reports an entry the files pane leaves out: gitignored, or
// matched by a Hide pattern.
func (s *State) hiddenEntry(e workspace.Entry) bool {
	fc := s.settings.cfg.Files
	if fc.HideIgnored && e.Ignored {
		return true
	}
	return hiddenBy(fc.Hide, e.Path)
}

// hiddenBy reports a path a Hide pattern hides (workspace.MatchTail).
func hiddenBy(patterns []string, p string) bool { return workspace.MatchTail(patterns, p) }

// validPattern reports a Hide pattern path.Match can read.
func validPattern(p string) bool {
	_, err := path.Match(p, "")
	return p != "" && err == nil
}

// termStartDir is where a new terminal starts, as set: the project's
// folder, the shown file's, or home. Either falls back to the project's.
func (s *State) termStartDir() string {
	switch s.settings.cfg.Terminal.StartIn {
	case config.StartFileFolder:
		if s.currentFile().ready() {
			return filepath.Dir(onDisk(s.rootAbs(), s.currentFile().path))
		}
	case config.StartHome:
		if h, err := s.deps.homeDir(); err == nil && h != "" {
			return h
		}
	}
	return s.project()
}

// bellFlash is how long a visual bell shows.
const bellFlash = 150 * time.Millisecond

// ring does what a terminal's bell is set to: nothing, a flash of its
// screen, or the system's alert sound.
func (s *State) ring(tm *terminal, fx flatte.Effects[State]) {
	switch s.settings.cfg.Terminal.Bell {
	case config.BellSound:
		fx.Beep()
	case config.BellVisual:
		if tm.flash != nil {
			tm.flash.Cancel()
		}
		scope := flatte.NewScope(fx, "term.bell."+strconv.Itoa(tm.id))
		tm.flash = scope
		_ = flatte.ScopeEvery(scope, fx, bellFlash, func(*State, time.Time) {
			if tm.flash == scope {
				tm.flash = nil
			}
			scope.Cancel()
		})
	}
}

// sameFiles reports equal Files settings.
func sameFiles(a, b config.Files) bool {
	return slices.Equal(a.Hide, b.Hide) && a.HideIgnored == b.HideIgnored && a.NoGitColors == b.NoGitColors &&
		a.Icons == b.Icons && a.NoFollow == b.NoFollow && a.NoJoinFolders == b.NoJoinFolders
}
