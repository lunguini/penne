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
	// comment is, for a comment on an agent's changes, where they are
	// (nil: Rename); session is the agent session it is typed to.
	comment *agentRef
	session string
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
	switch {
	case p.comment != nil:
		s.sendComment(p, fx)
	case p.ask == askBranch || p.ask == askTag:
		s.nameAtCommit(p.ask, p.commit, strings.TrimSpace(p.query.Value), fx)
	case p.ask == askBranchRename:
		if name := strings.TrimSpace(p.query.Value); name != "" && name != p.commit {
			s.branchRename(p.commit, name, fx)
		}
	case p.ask == askNewWorkspace || p.ask == askWorkspaceName:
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
		s.notice = "Rename needs an active language server"
		return
	}
	s.syncLanguageText(svc, f)
	version := f.doc.Version()
	root, pane := s.root, s.pane
	query := lsp.RenameQuery{PositionQuery: lsp.PositionQuery{URI: s.fileURI(f.path), Version: f.lspVersion, At: lsp.TextPosition(f.doc.Text(), p.name)}, NewName: name}
	service := svc.service
	flatte.Latest(fx, "edit.rename", func(ctx context.Context) (lsp.WorkspaceEdit, error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		return service.Rename(ctx, query)
	}, func(s *State, edit lsp.WorkspaceEdit, err error) {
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
			line := f.doc.Line(p.name.Line)
			start, end, _ := wordRange(line, p.name.Col)
			old = line[start:end]
		}
		if s.previewRename(edit, p.path) {
			s.prepareRenamePreview(edit, f, version, old, name, fx)
			return
		}
		s.applyWorkspaceEdit(edit, editBase{file: f, version: version, label: "Rename " + old + " → " + name}, fx, func(s *State, applied bool, reason string) {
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
	if s.prompt.comment != nil {
		if sess := s.agents.sessions[s.prompt.session]; sess != nil {
			return "Enter types it into “" + sessionTitle(sess) + "”'s terminal, without sending it"
		}
		return ""
	}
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
	if s.prompt.comment != nil {
		in.Placeholder = "Comment on the picked changes"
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

// popoverWidth is a popover's width at its anchor: cols columns, less in a
// frame narrower than cols and a margin, never under least.
func popoverWidth(frameW, cols, least int) layout.Size {
	return layout.Fixed(min(cols, max(frameW-4, least)))
}
