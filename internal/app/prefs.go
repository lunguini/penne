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
	t := s.tabStops()
	for _, f := range s.files {
		if f.ready() {
			f.doc.SetTabs(t)
		}
	}
	s.wraps = &wrapCache{}
	s.wrapChanged()
}

// tabStops is the tab stops the settings give every document.
func (s *State) tabStops() editor.Tabs { return editor.Tabs(s.settings.cfg.Editor.Tabs()) }

// lineNumbersGutter is the gutter's width without line numbers: a margin.
const lineNumbersGutter = 2

// gutterCols is the code view's gutter width for a file of n lines.
func (s *State) gutterCols(n int) int {
	if s.settings.cfg.Editor.HideLineNumbers {
		return lineNumbersGutter
	}
	return gutterWidth(n)
}

// gutterText is line i's gutter, cols wide: its number, or the margin. A
// mark (a diagnostic's) takes the cell before the last; fold, when not 0,
// is a fold's chevron in chevronCol's cell, which with line numbers is the
// mark's own: the mark then steps one cell left, beside it.
func (s *State) gutterText(st lipgloss.Style, cols, i int, mark string, markStyle lipgloss.Style, fold rune) string {
	chevron := ""
	if fold != 0 {
		chevron = st.Render(string(fold))
	}
	if s.settings.cfg.Editor.HideLineNumbers {
		switch {
		case fold != 0:
			return chevron + " "
		case mark != "":
			return " " + markStyle.Render(mark)
		}
		return strings.Repeat(" ", cols)
	}
	switch {
	case mark != "" && fold != 0:
		return st.Render(fmt.Sprintf(" %*d", cols-4, i+1)) + markStyle.Render(mark) + chevron + st.Render(" ")
	case mark != "":
		return st.Render(fmt.Sprintf(" %*d ", cols-4, i+1)) + markStyle.Render(mark) + " "
	case fold != 0:
		return st.Render(fmt.Sprintf(" %*d ", cols-4, i+1)) + chevron + st.Render(" ")
	}
	return st.Render(fmt.Sprintf(" %*d   ", cols-4, i+1))
}

// tidyForSave trims f's line ends and gives it a final line break, as
// set, before it is saved. A save while typing (auto-save after a delay)
// leaves it be: a space just typed would go.
func (s *State) tidyForSave(f *openFile, typing bool, fx flatte.Effects[State]) {
	e := s.settings.cfg.Editor
	if typing || !e.TrimTrailingWhitespace && !e.FinalNewline {
		return
	}
	if ed, ok := f.doc.TidyForSave(e.TrimTrailingWhitespace, e.FinalNewline); ok {
		s.afterFileEdit(f, ed, fx)
	}
}

// autoSaveDelay is how long after the last edit auto-save waits.
const autoSaveDelay = time.Second

// autoSave is the pending auto-save after a delay (nil: none).
type autoSave struct{ scope *flatte.Scope }

// noteEditForAutoSave (re)starts the delay after an edit, when auto-save
// waits for one: the edited files are saved once typing stops.
func (s *State) noteEditForAutoSave(fx flatte.Effects[State]) {
	if s.settings.cfg.Editor.AutoSave != config.AutoSaveDelay {
		return
	}
	s.stopAutoSave()
	scope := flatte.NewScope(fx, "autosave.delay")
	s.autoSaving.scope = scope
	_ = flatte.ScopeEvery(scope, fx, autoSaveDelay, func(s *State, _ time.Time) {
		if s.autoSaving.scope != scope {
			return
		}
		s.stopAutoSave()
		for _, f := range s.dirtyFiles() {
			s.saveFileAs(f, true, fx)
		}
	})
}

// stopAutoSave drops a pending auto-save.
func (s *State) stopAutoSave() {
	if s.autoSaving.scope != nil {
		s.autoSaving.scope.Cancel()
		s.autoSaving.scope = nil
	}
}

// autoSaveLeft saves what focus left, when auto-save is on focus change:
// the file the editor showed (left) once another shows or the editor
// loses focus (wasEditor: it had it).
func (s *State) autoSaveLeft(left *openFile, wasEditor bool, fx flatte.Effects[State]) {
	if s.settings.cfg.Editor.AutoSave != config.AutoSaveFocus || left == nil {
		return
	}
	if left != s.currentFile().openFile || wasEditor && s.focused() != PaneEditor {
		if s.files[left.path] == left && left.ready() && left.doc.Dirty() {
			s.saveFile(left, fx)
		}
	}
}

// windowFocus saves every edited file as the window goes to the back,
// when auto-save is on focus change.
func (s *State) windowFocus(e flatte.FocusEvent, fx flatte.Effects[State]) {
	if e.Focused || s.settings.cfg.Editor.AutoSave != config.AutoSaveFocus {
		return
	}
	for _, f := range s.dirtyFiles() {
		s.saveFile(f, fx)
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

// hiddenBy reports a path a pattern hides: one matching its name, or the
// end of its path ("build/out" hides every build/out).
func hiddenBy(patterns []string, p string) bool {
	if len(patterns) == 0 {
		return false
	}
	parts := strings.Split(filepath.ToSlash(p), "/")
	for _, pat := range patterns {
		pat = strings.Trim(strings.TrimSpace(pat), "/")
		if pat == "" {
			continue
		}
		n := strings.Count(pat, "/") + 1
		if n > len(parts) {
			continue
		}
		if ok, err := path.Match(pat, strings.Join(parts[len(parts)-n:], "/")); err == nil && ok {
			return true
		}
	}
	return false
}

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
	return slices.Equal(a.Hide, b.Hide) && a.HideIgnored == b.HideIgnored && a.NoGitColors == b.NoGitColors
}
