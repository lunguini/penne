package app

import (
	"slices"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/editor"
)

type pasteTarget struct {
	id      string
	field   *flatui.TextField
	area    *flatui.Textarea // the commit message or a merge's result
	file    *openFile
	term    *terminal
	pane    int
	sels    []editor.Sel
	primary int
	version uint64
	compare *heldClip // to compare with, not to paste (compare.go)
}

func (s *State) pasteTarget() pasteTarget {
	if id, field := s.textInput(); field != nil {
		return pasteTarget{id: id, field: field}
	}
	if id, a := s.typingArea(); a != nil {
		return pasteTarget{id: id, area: a}
	}
	if s.activeOverlay() != overlayNone {
		return pasteTarget{}
	}
	switch s.focused() {
	case PaneTerminal:
		if tm := s.terms.current(); tm != nil && !tm.exited {
			return pasteTarget{term: tm}
		}
	case PaneEditor:
		if s.currentFile().ready() {
			return pasteTarget{file: s.currentFile().openFile, pane: s.pane}
		}
	}
	return pasteTarget{}
}

func (s *State) requestPaste(fx flatte.Effects[State]) {
	// Replies name no request: one belongs to the newest (a terminal may
	// never have answered the one before).
	p := s.pasteTarget()
	if p.field == nil && p.file == nil && p.term == nil && p.area == nil {
		return
	}
	if p.file != nil {
		p.sels, p.primary = s.currentFile().doc.Sels()
		p.version = p.file.doc.Version()
	}
	s.clipboardPaste = &p
	fx.ReadClipboard()
}

func (s *State) cancelFieldPaste(fields ...*flatui.TextField) {
	if p := s.clipboardPaste; p != nil && p.field != nil && slices.Contains(fields, p.field) {
		*p = pasteTarget{}
	}
}

// cancelAreaPaste is cancelFieldPaste for a text area.
func (s *State) cancelAreaPaste(a *flatui.Textarea) {
	if p := s.clipboardPaste; p != nil && p.area == a {
		*p = pasteTarget{}
	}
}

func (s *State) pasteClipboard(text string, fx flatte.Effects[State]) {
	p := s.clipboardPaste
	s.clipboardPaste = nil
	if p != nil && p.compare != nil {
		s.compareClip(*p.compare, text, fx)
		return
	}
	if p == nil || text == "" {
		return
	}
	switch {
	case p.field != nil:
		if s.pasteFieldAt(p.id) == p.field {
			s.pasteField(p.id, p.field, text, fx)
		}
	case p.area != nil:
		if _, a := s.typingArea(); a == p.area {
			s.areaEvent(p.id, a, flatte.PasteEvent{Text: text}, fx)
		}
	case p.file != nil:
		s.pasteInTab(*p, text, fx)
	case p.term != nil && !p.term.exited && slices.Contains(s.terms.list, p.term):
		s.answeredInTerminal(p.term)
		p.term.screen.Paste(text)
	}
}

// pasteFieldAt is the field with node ID id, while it is there, focused or
// not.
func (s *State) pasteFieldAt(id string) *flatui.TextField {
	if at, f := s.textInput(); f != nil && at == id {
		return f
	}
	return s.paneInputAt(id)
}

// pasteText is a paste delivered directly by the host.
func (s *State) pasteText(text string, fx flatte.Effects[State]) {
	if text == "" {
		return
	}
	p := s.pasteTarget()
	switch {
	case p.field != nil:
		s.pasteField(p.id, p.field, text, fx)
	case p.area != nil:
		s.areaEvent(p.id, p.area, flatte.PasteEvent{Text: text}, fx)
	case p.file != nil:
		s.pasteFile(p.file, text, fx)
	case p.term != nil:
		s.answeredInTerminal(p.term)
		p.term.screen.Paste(text)
	}
}

func (s *State) pasteInTab(p pasteTarget, text string, fx flatte.Effects[State]) {
	f := p.file
	if s.files[f.path] != f || !f.ready() {
		return
	}
	var v *paneState
	tabs := s.activeTabs()
	if p.pane != s.pane {
		if p.pane >= len(s.panes) {
			return
		}
		v = &s.panes[p.pane]
		tabs = v.tabs
	}
	i := slices.IndexFunc(tabs, func(t paneTab) bool { return t.terminal == nil && t.path == f.path })
	if i < 0 {
		return
	}
	if v == nil && s.showsFile(f) {
		s.pasteFile(f, text, fx)
		return
	}
	viewID := s.panes[p.pane].viewID
	doc := f.doc.View(viewID)
	if doc == nil {
		return
	}
	if s.panes[p.pane].shownPath() != f.path && f.doc.Version() != p.version {
		return // the tab has no current selection, and the text changed
	}
	if s.panes[p.pane].shownPath() != f.path {
		doc.SetSels(p.sels, p.primary)
	}
	e := s.pasteInto(f, doc, text)
	tabs[i].preview = false
	s.afterFileEdit(f, e, fx)
}

func (s *State) pasteFile(f *openFile, text string, fx flatte.Effects[State]) {
	doc := s.viewForFile(f)
	if doc == nil {
		return
	}
	s.linkingTags(f, doc, fx, func() { s.afterFileEdit(f, s.pasteInto(f, doc, text), fx) })
	if s.showsFile(f) {
		s.ensureVisible()
	}
}
