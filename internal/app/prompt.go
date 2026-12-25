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
	"github.com/lunguini/penne/internal/restore"
)

// A one-line prompt under the title bar, where the launcher's field is,
// with what it does said under it: Rename (⇧F6 in IntelliJ's keymap) for
// the name the caret is on. Enter renames; Escape closes. (Go to Line is
// the launcher's ":".)
const (
	idPromptAnchor = "prompt.anchor"
	idPromptPanel  = "prompt.panel"
	idPromptField  = "prompt.field"
	promptColumns  = 60 // the prompt's width, at most
	promptPoints   = 420
)

type prompt struct {
	open bool
	// ask is what the prompt names for a commit (the log's New Branch and
	// New Tag) or a workspace: askRename otherwise.
	ask    promptAsk
	commit string // the commit or branch it names a branch or tag at
	// workspace is the workspace renamed ("" the one open), folders a new
	// one's.
	workspace string
	folders   []string
	path      string
	name      buffer.Pos // Rename: where the name to rename starts
	old       string
	query     flatui.TextField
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
		s.notice = s.needsServer("Rename")
		return
	}
	s.closeOverlay()
	s.focus.Select(int(PaneEditor))
	p := prompt{open: true, path: f.path, name: at, old: word}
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

// promptAsk is what a prompt asks for.
type promptAsk uint8

const (
	askRename        promptAsk = iota
	askBranch                  // a branch's name, at prompt.commit
	askTag                     // a tag's
	askBranchRename            // the branch prompt.commit's new name
	askNewWorkspace            // a new workspace's name (its folders chosen)
	askWorkspaceName           // a workspace's new name
)

// promptAccept does what the prompt asks: renames, names a branch or a
// tag, or names a workspace.
func (s *State) promptAccept(fx flatte.Effects[State]) {
	p := s.prompt
	s.closePrompt()
	switch p.ask {
	case askBranch, askTag:
		s.nameAtCommit(p.ask, p.commit, strings.TrimSpace(p.query.Value), fx)
	case askBranchRename:
		if name := strings.TrimSpace(p.query.Value); name != "" && name != p.commit {
			s.branchRename(p.commit, name, fx)
		}
	case askNewWorkspace, askWorkspaceName:
		s.nameWorkspace(p, fx)
	default:
		s.renameTo(p, fx)
	}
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
		s.notice = s.needsServer("Rename")
		return
	}
	s.syncLanguageText(svc, f)
	base := s.askedOf(f, "")
	version := base.version
	root, pane := s.root, s.pane
	query := lsp.RenameQuery{PositionQuery: lsp.PositionQuery{URI: s.fileURI(f.path), Version: f.lspVersion, At: lsp.TextPosition(f.doc.Text(), p.name)}, NewName: name}
	service := svc.service
	var script *scriptAsk // to look for the name in .vue files the server does not know
	line := f.doc.Line(p.name.Line)
	start, end, _ := wordRange(line, p.name.Col)
	word := line[start:end]
	if s.blindToVue(f) {
		script = s.scriptAsk(f, p.name)
	}
	type renamed struct {
		lsp.WorkspaceEdit
		unseen int
	}
	flatte.Latest(fx, "edit.rename", func(ctx context.Context) (out renamed, err error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		if out.WorkspaceEdit, err = service.Rename(ctx, query); err == nil && script != nil {
			out.unseen = script.naming(ctx, word)
			err = ctx.Err()
		}
		return out, err
	}, func(s *State, out renamed, err error) {
		edit := out.WorkspaceEdit
		if s.root != root || s.pane != pane || s.files[p.path] != f || f.doc.Version() != version {
			return
		}
		if err != nil {
			s.notice = "Rename failed: " + err.Error()
			return
		}
		if len(edit.Files) == 0 {
			s.notice = "Nothing to rename"
			return
		}
		old := p.old
		if old == "" {
			old = word
		}
		if out.unseen > 0 || s.previewRename(edit, p.path) { // a file left with the old name is said, whatever the setting
			s.prepareRenamePreview(edit, base, old, name, out.unseen, fx)
			return
		}
		base.label = "Rename " + old + " → " + name
		s.applyWorkspaceEdit(edit, base, fx, func(s *State, applied bool, reason string) {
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

// promptHint is what the prompt says under its field: what is renamed,
// or where a branch or tag goes.
func (s *State) promptHint() string {
	switch s.prompt.ask {
	case askBranchRename:
		return "Renames " + s.prompt.commit
	case askBranch, askTag:
		return s.commitPromptHint()
	case askNewWorkspace:
		return "Names the new workspace of " + s.workspaceDetail(restore.Info{Root: s.prompt.folders[0], Folders: s.prompt.folders[1:]})
	case askWorkspaceName:
		return "Renames the workspace"
	}
	f := s.files[s.prompt.path]
	if f == nil || !f.ready() || s.prompt.name.Line >= f.doc.Lines() {
		return ""
	}
	line := f.doc.Line(s.prompt.name.Line)
	return "Renames " + line[s.prompt.name.Col:wordEnd(line, s.prompt.name.Col)] + " everywhere it is used"
}

// promptPanel is the prompt: its field, and the hint under it.
func (s *State) promptPanel(frameW int, g bool) layout.Node {
	in := s.prompt.query.Layout(idPromptField, true)
	in.Placeholder = map[promptAsk]string{askRename: "New name", askBranch: "Branch name", askTag: "Tag name", askBranchRename: "Branch name",
		askNewWorkspace: "Workspace name", askWorkspaceName: "Workspace name"}[s.prompt.ask]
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

// popoverWidth is a popover's width at its anchor: cols columns, less in a
// frame narrower than cols and a margin, never under least.
func popoverWidth(frameW, cols, least int) layout.Size {
	return layout.Fixed(popoverCells(frameW, cols, least))
}

// popoverCells is popoverWidth in cells.
func popoverCells(frameW, cols, least int) int {
	return min(cols, max(frameW-4, least))
}
