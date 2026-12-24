package app

import (
	"context"
	"errors"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
)

// Format on save: Settings ▸ Editor ▸ Format on save (and each language's
// own choice) has the file's language server organize a Go file's imports
// and format the text just before it is written, each a separate undo
// step. A save never waits long for it: past formatSaveBudget, or when the
// server cannot (a syntax error stops gopls), the file is saved as it is
// and a notice says so.
const formatSaveBudget = 2 * time.Second

// formatsOnSave reports whether saving f formats it: the setting for its
// language, and a language server running for it.
func (s *State) formatsOnSave(f *openFile) bool {
	return f.lang != "" && s.settings.cfg.Editor.FormatsOnSave(f.lang) && s.servingService(f) != nil
}

// formatThenSave formats f, then writes it (writeFile).
func (s *State) formatThenSave(f *openFile, fx flatte.Effects[State]) {
	f.formatting = true
	s.runsSave(f)
	deadline := time.Now().Add(s.deps.formatBudget)
	finish := func(s *State, notice string) {
		f.formatting = false
		delete(s.savesRun, f.fileDoc)
		w, g := s.keeperOf(f.fileDoc, fx) // its tab here may be closed since
		if !g.ready() {
			s.savesEnded(fx)
			return
		}
		if notice != "" {
			w.s.notice = notice
		}
		w.s.writeFile(g, saveAsked, w.fx)
	}
	format := func(s *State, notice string) {
		s.formatForSave(f, deadline, fx, func(s *State, more string) { finish(s, firstNotice(notice, more)) })
	}
	if f.lang == "go" {
		s.organizeForSave(f, deadline, fx, format)
		return
	}
	format(s, "")
}

// firstNotice is the first of two notices there is.
func firstNotice(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// formatDone is what a step of formatting for a save reports: a notice for
// the save, "" when all went well or there was nothing to do.
type formatDone = func(s *State, notice string)

// formatFailure is the notice for a step that did not format.
func formatFailure(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "Formatting took too long: saved as it was"
	case errors.Is(err, lsp.ErrFormattingUnsupported), errors.Is(err, lsp.ErrCodeActionsUnsupported):
		return ""
	}
	return "Saved without formatting: " + err.Error()
}

// formatForSave asks f's server to format the text and applies the answer
// before done runs, unless the file was edited meanwhile.
func (s *State) formatForSave(f *openFile, deadline time.Time, fx flatte.Effects[State], done formatDone) {
	svc := s.servingService(f)
	if svc == nil {
		done(s, "")
		return
	}
	if time.Now().After(deadline) { // the step before took all the time
		done(s, formatFailure(context.DeadlineExceeded))
		return
	}
	s.syncLanguageText(svc, f)
	version := f.doc.Version()
	query := lsp.DocumentQuery{URI: s.fileURI(f.path), Version: f.lspVersion, TabSize: uint32(s.tabStops().Width()), InsertSpaces: s.settings.cfg.Editor.SpacesForTab}
	service := svc.service
	flatte.Go(fx, "file.format:"+f.path, func(ctx context.Context) ([]lsp.TextEdit, error) {
		ctx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		return service.Formatting(ctx, query)
	}, func(s *State, edits []lsp.TextEdit, err error) {
		switch {
		case s.files[f.path] != f || !f.ready():
			done(s, "")
		case err != nil:
			done(s, formatFailure(err))
		case f.doc.Version() != version || len(edits) == 0:
			done(s, "") // typed in meanwhile, or already formatted
		default:
			text := f.doc.Text()
			reps := make([]editor.Replacement, len(edits))
			for i, te := range edits {
				reps[i] = editor.Replacement{From: lsp.TextPos(text, te.Range.Start), To: lsp.TextPos(text, te.Range.End), Text: te.NewText}
			}
			s.replaceInFile(f, reps, fx)
			done(s, "")
		}
	})
}

// organizeForSave applies f's server's organize-imports action before done
// runs, as Optimize Imports does.
func (s *State) organizeForSave(f *openFile, deadline time.Time, fx flatte.Effects[State], done formatDone) {
	svc := s.servingService(f)
	if svc == nil {
		done(s, "")
		return
	}
	if time.Now().After(deadline) { // the step before took all the time
		done(s, formatFailure(context.DeadlineExceeded))
		return
	}
	s.syncLanguageText(svc, f)
	base := s.askedOf(f, "")
	version := base.version
	text := f.doc.Text()
	query := s.codeActionQuery(f, s.viewForFile(f))
	query.Range = lsp.Range{Start: lsp.TextPosition(text, buffer.Pos{}), End: lsp.TextPosition(text, buffer.Pos{Line: f.doc.Lines() - 1, Col: len(f.doc.Line(f.doc.Lines() - 1))})}
	query.Only = []string{organizeImports}
	service := svc.service
	flatte.Go(fx, "file.organize:"+f.path, func(ctx context.Context) (lsp.CodeAction, error) {
		ctx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		actions, err := service.CodeActions(ctx, query)
		if err != nil {
			return lsp.CodeAction{}, err
		}
		for _, a := range actions {
			if a.Disabled == "" && a.Kind == organizeImports {
				if a.Edit == nil {
					return service.ResolveCodeAction(ctx, a)
				}
				return a, nil
			}
		}
		return lsp.CodeAction{}, nil
	}, func(s *State, a lsp.CodeAction, err error) {
		switch {
		case s.files[f.path] != f || !f.ready():
			done(s, "")
		case err != nil:
			done(s, formatFailure(err))
		case a.Edit == nil || f.doc.Version() != version:
			done(s, "")
		default:
			s.applyWorkspaceEdit(*a.Edit, base, fx, func(s *State, applied bool, reason string) {
				if !applied {
					done(s, "Imports not organized: "+reason)
					return
				}
				done(s, "")
			})
		}
	})
}
