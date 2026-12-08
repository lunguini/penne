package app

import (
	"context"
	"time"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
)

// The code actions a chord runs at once (IntelliJ's ⌥⌘L and ⌃⌥O): the
// server's answer to a request is applied as choosing it in the quick
// fixes would be, one undo step per file.

// sourceTimeout bounds asking the server and resolving its action.
const sourceTimeout = 5 * time.Second

// organizeImports is the code-action kind of Optimize Imports.
const organizeImports = string(protocol.CodeActionKindSourceOrganizeImports)

// reformat asks the language server to format the whole file with the
// editor's tab size and spaces, and applies what it answers (IntelliJ's
// ⌥⌘L): one undo step, the carets where their text moved.
func (s *State) reformat(fx flatte.Effects[State]) {
	f := s.currentFile().openFile
	if f == nil || !f.ready() {
		return
	}
	svc := s.servingService(f)
	if svc == nil {
		s.notice = "Reformat needs an active language server"
		return
	}
	s.syncLanguageText(svc, f)
	version, pane := f.doc.Version(), s.pane
	query := lsp.DocumentQuery{URI: s.fileURI(f.path), Version: f.lspVersion, TabSize: uint32(s.tabStops().Width()), InsertSpaces: s.settings.cfg.Editor.SpacesForTab}
	service := svc.service
	flatte.Latest(fx, "edit.format", func(ctx context.Context) ([]lsp.TextEdit, error) {
		ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		defer cancel()
		return service.Formatting(ctx, query)
	}, func(s *State, edits []lsp.TextEdit, err error) {
		if err != nil || s.files[f.path] != f || f.doc.Version() != version || s.pane != pane {
			if err != nil && s.files[f.path] == f {
				s.notice = "Reformat failed: " + err.Error()
			}
			return
		}
		if len(edits) == 0 {
			s.notice = "Already formatted"
			return
		}
		text := f.doc.Text()
		reps := make([]editor.Replacement, len(edits))
		for i, te := range edits {
			reps[i] = editor.Replacement{From: lsp.TextPos(text, te.Range.Start), To: lsp.TextPos(text, te.Range.End), Text: te.NewText}
		}
		s.replaceInFile(f, reps, fx)
		s.ensureVisible()
	})
}

// optimizeImports asks for the file's source action of that kind and
// applies it (IntelliJ's ⌃⌥O).
func (s *State) optimizeImports(fx flatte.Effects[State]) {
	f := s.currentFile().openFile
	if f == nil || !f.ready() {
		return
	}
	svc := s.servingService(f)
	if svc == nil {
		s.notice = "Optimize Imports needs an active language server"
		return
	}
	s.syncLanguageText(svc, f)
	version, pane := f.doc.Version(), s.pane
	text := f.doc.Text()
	query := s.codeActionQuery(f, s.currentFile().doc)
	query.Range = lsp.Range{Start: lsp.TextPosition(text, buffer.Pos{}), End: lsp.TextPosition(text, buffer.Pos{Line: f.doc.Lines() - 1, Col: len(f.doc.Line(f.doc.Lines() - 1))})}
	query.Only = []string{organizeImports}
	service := svc.service
	flatte.Latest(fx, "edit.organizeImports", func(ctx context.Context) ([]lsp.CodeAction, error) {
		ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		defer cancel()
		return service.CodeActions(ctx, query)
	}, func(s *State, actions []lsp.CodeAction, err error) {
		if err != nil || s.files[f.path] != f || f.doc.Version() != version || s.pane != pane {
			if err != nil && s.files[f.path] == f {
				s.notice = "Optimize Imports failed: " + err.Error()
			}
			return
		}
		for _, a := range actions {
			if a.Disabled == "" && (a.Kind == organizeImports || a.Kind == string(protocol.CodeActionKindSource)) {
				s.applySourceAction(svc, a, f, version, fx)
				return
			}
		}
		s.notice = "Nothing to organize"
	})
}

// applySourceAction applies a server's action to the text it was asked
// about (f at version): its edit, then its command; one without either is
// resolved first, as choosing it in the quick fixes does.
func (s *State) applySourceAction(svc *languageService, a lsp.CodeAction, f *openFile, version uint64, fx flatte.Effects[State]) {
	if a.Edit != nil || a.Command != nil {
		s.applyCodeAction(svc, a, f, version, fx)
		return
	}
	service := svc.service
	flatte.Go(fx, "sourceaction.resolve", func(ctx context.Context) (lsp.CodeAction, error) {
		ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		defer cancel()
		return service.ResolveCodeAction(ctx, a)
	}, func(s *State, resolved lsp.CodeAction, err error) {
		if err != nil {
			s.notice = a.Title + ": " + err.Error()
			return
		}
		s.applyCodeAction(svc, resolved, f, version, fx)
	})
}

// hasServer reports whether the current file has a language server to
// ask: what the chords of Reformat and Optimize Imports need.
func (s *State) hasServer() bool {
	return s.servingService(s.currentFile().openFile) != nil
}
