package app

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"go.lsp.dev/jsonrpc2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/modules"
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
	refused   string // Rename: why the name cannot be ("": it can, or it is not known)
	query     flatui.TextField
}

// openRename asks for a new name for the name at the caret, which the
// language server renames wherever it is used.
func (s *State) openRename(fx flatte.Effects[State]) {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	word, at, ok := wordUnderCaret(f.doc)
	own := false // a name in a string or a template, which Penne renames itself
	if f.lang == langVue {
		line, caret := f.doc.Line(f.doc.Cursor().Line), f.doc.Cursor()
		from, to, is := modelName(line, caret.Col) // a model's: update:open
		if !is {
			from, to, is = hyphened(line, caret.Col) // an event's: change-lang
		}
		if is {
			word, at, ok, own = line[from:to], buffer.Pos{Line: caret.Line, Col: from}, true, true
		}
	}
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
	if !own {
		s.prepareRename(f.openFile, p, fx)
	}
}

// prepareRename asks the server what a rename at p's name renames: the field
// starts with that, or the prompt says why nothing can be, unless the user
// typed meanwhile.
func (s *State) prepareRename(f *openFile, p prompt, fx flatte.Effects[State]) {
	svc := s.servingService(f)
	s.syncLanguageText(svc, f)
	service, version, script := svc.service, f.doc.Version(), s.scriptAsk(f, p.name)
	query := lsp.PositionQuery{URI: s.fileURI(f.path), Version: f.lspVersion, At: lsp.TextPosition(f.doc.Text(), p.name)}
	flatte.Latest(fx, "edit.rename.prepare", func(ctx context.Context) (lsp.RenameSpot, error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		spot, err := service.PrepareRename(ctx, query)
		if err != nil && refusedRename(err) && script != nil && script.under(ctx).renames() {
			return lsp.RenameSpot{Word: true}, nil // an event, which no server renames
		}
		return spot, err
	}, func(s *State, spot lsp.RenameSpot, err error) {
		q := &s.prompt
		if !q.open || q.ask != askRename || q.path != p.path || q.name != p.name || s.files[p.path] != f || f.doc.Version() != version {
			return
		}
		if err != nil {
			if refusedRename(err) {
				q.refused = refusalWords(err)
			}
			return // else the rename itself says it
		}
		text := spot.Text
		if text == "" && !spot.Word && spot.Range.Start.Line == spot.Range.End.Line {
			from, to := lsp.TextPos(f.doc.Text(), spot.Range.Start), lsp.TextPos(f.doc.Text(), spot.Range.End)
			text = f.doc.Line(from.Line)[from.Col:max(from.Col, to.Col)]
		}
		if f.lang == "go" && strings.Contains(text, "/") {
			q.refused = "A package is renamed with its folder, in " + s.filesTitle()
			return
		}
		if text == "" || text == q.old || !isName(text) {
			return
		}
		untouched := q.query.Value == q.old
		q.old = text
		if untouched {
			q.query = flatui.TextField{}
			q.query.InsertText(text)
			q.query.SelectAll()
		}
	})
}

// refusedRename reports a server's word that there is nothing to rename, not
// that it could not say.
func refusedRename(err error) bool {
	var said *jsonrpc2.Error
	return errors.Is(err, lsp.ErrNotRenamed) || errors.As(err, &said) && said.Code != jsonrpc2.MethodNotFound
}

// refusalWords is why, without the name of the request that servers put
// before it.
func refusalWords(err error) string {
	text := err.Error()
	var said *jsonrpc2.Error
	if errors.As(err, &said) {
		text = said.Message
	}
	if _, after, ok := strings.Cut(text, "failed with message: "); ok {
		text = after
	}
	text = sayLine(text)
	if text == "" {
		return "This cannot be renamed"
	}
	return strings.ToUpper(text[:1]) + text[1:]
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
	if p.refused != "" {
		s.notice = "Nothing renamed: " + p.refused
		return
	}
	name := strings.TrimSpace(p.query.Value)
	f := s.files[p.path]
	hyphens := f != nil && f.lang == langVue && strings.Contains(name, "-") // an event may have them, nothing else
	if !isName(name) && (!hyphens || !isName(modules.Camel(name, false))) {
		s.notice = "Not a name: " + strconv.Quote(name)
		return
	}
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
	script := s.scriptAsk(f, p.name)
	word, blind := p.old, s.blindToVue(f)
	methods := s.methodAsk(f, service, query, p.old)
	asked := make(map[string]uint64, len(s.files))
	for path, f := range s.files {
		if f.ready() {
			asked[path] = f.doc.Version()
		}
	}
	says := "Renaming " + word + "…"
	s.renameWait.start(fx, "edit.rename.wait", navigationPatience, "", func(s *State) { s.notice = says })
	flatte.Latest(fx, "edit.rename", func(ctx context.Context) (renamed, error) {
		if methods != nil {
			ctx, cancel := context.WithTimeout(ctx, widenTimeout)
			defer cancel()
			if out, ok, err := methods.rename(ctx); ok || err != nil {
				return renamed{WorkspaceEdit: out.edit, methods: out}, err
			}
		}
		return renameEverywhere(ctx, service, query, script, word, blind)
	}, func(s *State, out renamed, err error) {
		s.renameWait.stop()
		if s.notice == says {
			s.notice = ""
		}
		edit := out.WorkspaceEdit
		if s.root != root || s.pane != pane || s.files[p.path] != f || f.doc.Version() != version {
			return
		}
		if refused := (errNotRenamed{}); errors.As(err, &refused) {
			s.notice = "Nothing renamed: " + refused.Error()
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			s.notice = "Nothing renamed: the language server did not answer in time"
			return
		}
		if err != nil {
			s.notice = "Rename failed: " + err.Error()
			return
		}
		for _, file := range edit.Files {
			path := s.uriPath(file.URI)
			if open := s.files[path]; open != nil && open.ready() && open.doc.Version() != asked[path] {
				s.notice = "Nothing renamed: " + s.tabName(path) + " changed meanwhile"
				return
			}
		}
		if len(edit.Files) == 0 {
			s.notice = "Nothing to rename"
			return
		}
		if out.unseen > 0 || len(out.methods.also)+len(out.methods.outside) > 0 || s.previewRename(edit, p.path) { // what is left with the old name, or taken along, is said whatever the setting
			s.prepareRenamePreview(out, base, word, name, fx)
			return
		}
		base.label = "Rename " + word + " → " + name
		s.applyWorkspaceEdit(edit, base, fx, func(s *State, applied bool, reason string) {
			switch {
			case !applied:
				s.notice = "Rename was not applied: " + reason
			case out.kept > 0:
				s.notice = strconv.Itoa(out.kept) + " " + pluralWord(out.kept, "place keeps ", "places keep ") + word + " beside the new name"
			}
		})
	})
}

// renamed is a rename's edit and what it leaves: the .vue files that go on
// with the old name, and the places that say it beside the new one.
type renamed struct {
	lsp.WorkspaceEdit
	unseen, kept int
	methods      methodRename // a Go method's
}

// renameEverywhere asks for the rename of word: a component's event in the
// files themselves, any other name of the server, with what goes along with
// it in a script. blind: the server says nothing of .vue files.
func renameEverywhere(ctx context.Context, service *lsp.Service, query lsp.RenameQuery, script *scriptAsk, word string, blind bool) (out renamed, err error) {
	if script != nil {
		asking, cancel := context.WithTimeout(ctx, widenTimeout)
		defer cancel()
		if out, ok, err := script.under(asking).modelEdit(asking, service, query.NewName); ok || err != nil {
			return out, err
		}
		if edit, unsure, ok := script.under(ctx).eventEdit(query.NewName); ok {
			return renamed{WorkspaceEdit: edit, unseen: unsure}, nil
		}
	}
	if !isName(query.NewName) {
		return out, errors.New("only an event's name has hyphens")
	}
	asking, cancel := context.WithTimeout(ctx, quickFixTimeout)
	defer cancel()
	if out.WorkspaceEdit, err = service.Rename(asking, query); err != nil || script == nil {
		return out, err
	}
	widening, cancel := context.WithTimeout(ctx, widenTimeout)
	defer cancel()
	if out, err = script.widen(widening, service, out.WorkspaceEdit, query.NewName); err != nil {
		return out, err
	}
	if blind {
		out.unseen = max(out.unseen, script.naming(ctx, word))
	}
	return out, ctx.Err()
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
	if s.prompt.refused != "" {
		return s.prompt.refused
	}
	f := s.files[s.prompt.path]
	if f == nil || !f.ready() || s.prompt.name.Line >= f.doc.Lines() {
		return ""
	}
	return "Renames " + s.prompt.old + " everywhere it is used"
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
