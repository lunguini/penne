package app

import (
	"context"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
)

// A one-line prompt under the title bar, with what it names shown under
// it: Go to Line (⌘L) for "12" or "12:34", and Rename (⇧F6 in IntelliJ's
// keymap) for the name the caret is on. Enter is the jump or the rename;
// Escape closes.
const (
	idPromptAnchor = "prompt.anchor"
	idPromptPanel  = "prompt.panel"
	idPromptField  = "prompt.field"
	promptColumns  = 60 // the prompt's width, at most
	promptPoints   = 420
)

type promptKind uint8

const (
	promptLine promptKind = iota + 1
	promptRename
)

type prompt struct {
	kind  promptKind
	open  bool
	path  string
	name  buffer.Pos // Rename: where the name to rename starts
	query flatui.TextField
}

// openGoToLine asks for a line of the current file.
func (s *State) openGoToLine(_ flatte.Effects[State]) {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	s.closeOverlay()
	s.focus.Select(int(PaneEditor))
	s.prompt = prompt{kind: promptLine, open: true, path: f.path}
}

// openRename asks for a new name for the name at the caret, which the
// language server renames wherever it is used.
func (s *State) openRename(_ flatte.Effects[State]) {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	word, at, ok := wordUnderCaret(f.doc)
	if !ok {
		s.notice = "Place the caret on a name"
		return
	}
	if s.servingService(f.openFile) == nil {
		s.notice = "Rename needs an active language server"
		return
	}
	s.closeOverlay()
	s.focus.Select(int(PaneEditor))
	p := prompt{kind: promptRename, open: true, path: f.path, name: at}
	p.query.InsertText(word)
	p.query.SelectAll()
	s.prompt = p
}

func (s *State) closePrompt() {
	s.cancelFieldPaste(&s.prompt.query)
	s.prompt = prompt{}
}

func (s *State) promptKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	switch {
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		s.closePrompt()
	case k.Key == flatte.KeyEnter && k.Mod == 0:
		s.promptAccept(fx)
	default:
		s.inputEvent(k, fx)
	}
}

func (s *State) promptMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	switch {
	case m.Target == idPromptField:
		s.inputEvent(m, fx)
	case m.Button != flatte.MouseLeft:
	case m.Action != flatte.MousePress && m.Action != flatte.MouseRelease:
	case m.Target == idPromptPanel:
	default:
		s.closePrompt()
	}
}

// promptAccept goes where the prompt says: to the line, or through the
// rename.
func (s *State) promptAccept(fx flatte.Effects[State]) {
	p := s.prompt
	s.closePrompt()
	if p.kind == promptRename {
		s.renameTo(p, fx)
		return
	}
	f := s.currentFile()
	if !f.ready() || strings.TrimSpace(p.query.Value) == "" {
		return
	}
	line, col, ok := parseLineQuery(p.query.Value, f.doc.Lines())
	if !ok {
		s.notice = "Go to Line takes a line number, or line:column"
		return
	}
	if col > 0 {
		col = f.doc.Tabs().ColAt(f.doc.Line(line-1), col-1) + 1 // a display column, as the line shows it
	}
	s.openAt(place{path: p.path, line: line, col: col}, fx)
}

// renameTo renames the name at p.name to what the prompt says; the
// server's edits, in every file that refers to it, are applied as a quick
// fix's are.
func (s *State) renameTo(p prompt, fx flatte.Effects[State]) {
	name := strings.TrimSpace(p.query.Value)
	if !isName(name) {
		s.notice = "Not a name: " + strconv.Quote(name)
		return
	}
	f := s.files[p.path]
	svc := s.servingService(f)
	if f == nil || !f.ready() || svc == nil {
		s.notice = "Rename needs an active language server"
		return
	}
	s.syncLanguageText(svc, f)
	version := f.doc.Version()
	query := lsp.RenameQuery{PositionQuery: lsp.PositionQuery{URI: s.fileURI(f.path), Version: f.lspVersion, At: lsp.TextPosition(f.doc.Text(), p.name)}, NewName: name}
	service := svc.service
	flatte.Latest(fx, "edit.rename", func(ctx context.Context) (lsp.WorkspaceEdit, error) {
		ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		defer cancel()
		return service.Rename(ctx, query)
	}, func(s *State, edit lsp.WorkspaceEdit, err error) {
		if err != nil {
			s.notice = "Rename failed: " + err.Error()
			return
		}
		if len(edit.Files) == 0 {
			s.notice = "Nothing to rename"
			return
		}
		s.applyWorkspaceEdit(edit, editBase{file: f, version: version}, fx, func(s *State, applied bool, reason string) {
			if !applied {
				s.notice = "Rename was not applied: " + reason
			}
		})
	})
}

// isName reports whether s can name a symbol: word characters, not
// starting with a digit.
func isName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if !buffer.WordRune(r) || i == 0 && r >= '0' && r <= '9' {
			return false
		}
	}
	return true
}

// parseLineQuery reads "12" or "12:34" (a dot for the colon too) as the
// line and the display column, both from 1, the line kept to the lines
// there are (col 0: none).
func parseLineQuery(text string, lines int) (line, col int, ok bool) {
	text = strings.TrimSpace(text)
	if i := strings.IndexAny(text, ":."); i >= 0 {
		var err error
		if col, err = strconv.Atoi(text[i+1:]); err != nil || col < 0 {
			return 0, 0, false
		}
		text = text[:i]
	}
	line, err := strconv.Atoi(text)
	if err != nil || line < 0 {
		return 0, 0, false
	}
	return min(max(line, 1), lines), col, true
}

// promptHint is what the prompt says under its field: the line the query
// names and its text, or why it names none; for a rename, what is renamed.
func (s *State) promptHint() string {
	p := &s.prompt
	f := s.currentFile()
	if !f.ready() {
		return ""
	}
	if p.kind == promptRename {
		line := f.doc.Line(p.name.Line)
		return "Rename " + line[p.name.Col:wordEnd(line, p.name.Col)] + " everywhere it is used"
	}
	text := strings.TrimSpace(p.query.Value)
	if text == "" {
		return "Line " + strconv.Itoa(f.doc.Cursor().Line+1) + " of " + strconv.Itoa(f.doc.Lines())
	}
	line, col, ok := parseLineQuery(text, f.doc.Lines())
	if !ok {
		return "A line number, or line:column"
	}
	hint := "Line " + strconv.Itoa(line) + " of " + strconv.Itoa(f.doc.Lines())
	if col > 0 {
		hint += ", column " + strconv.Itoa(col)
	}
	if source := strings.TrimSpace(f.doc.Line(line - 1)); source != "" {
		hint += "  ·  " + source
	}
	return hint
}

// promptPanel is the prompt: its field, and the hint under it.
func (s *State) promptPanel(frameW int, g bool) layout.Node {
	in := s.prompt.query.Layout(idPromptField, true)
	in.Placeholder = "Line, or line:column"
	if s.prompt.kind == promptRename {
		in.Placeholder = "New name"
	}
	return kit.Popover{ID: idPromptPanel, Anchor: idPromptAnchor, Width: panelWidth(frameW, g, promptColumns, promptPoints), Field: in, Footer: s.promptHint()}.Layout()
}

// panelWidth is the width of a prompt's or a panel's kind: cols columns,
// less in a narrow frame, and at most points in a window.
func panelWidth(frameW int, g bool, cols, points int) layout.Size {
	w := layout.Fixed(min(cols, max(frameW-8, 20)))
	if g {
		w = w.AtMost(points)
	}
	return w
}
