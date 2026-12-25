package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lang"
	"github.com/lunguini/penne/internal/lsp"
)

// Format on save: Settings ▸ Editor ▸ Format on save (and each language's
// own choice) has the file's language server organize a Go file's imports
// and format the text just before it is written, each a separate undo
// step. A save never waits long for it: past formatSaveBudget, or when the
// server cannot (a syntax error stops gopls), the file is saved as it is
// and a notice says so.
const formatSaveBudget = 2 * time.Second

// fixesOnSave reports whether saving f has a linter's server fix what it can
// in it: the setting, and one that does beside its own, which is not the one
// that formats it anyway.
func (s *State) fixesOnSave(f *openFile) bool {
	if !s.settings.cfg.Editor.FixOnSave {
		return false
	}
	svc := s.servingService(f)
	return svc != nil && slices.ContainsFunc(svc.also, func(one *languageService) bool {
		return fixes(one) && (one != svc.formatter || !s.formatsOnSave(f))
	})
}

// fixes reports whether svc's server fixes all it can in a file.
func fixes(svc *languageService) bool {
	d := described(svc.key.lang).Server
	return d != nil && d.FixAll != ""
}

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
		if !s.formatsOnSave(f) {
			finish(s, notice)
			return
		}
		s.editForSave(f, deadline, (*lsp.Service).Formatting, fx, func(s *State, more string) { finish(s, firstNotice(notice, more)) })
	}
	if s.fixesOnSave(f) {
		formatted := format
		format = func(s *State, notice string) {
			s.editForSave(f, deadline, (*lsp.Service).FixAll, fx, func(s *State, more string) { formatted(s, firstNotice(notice, more)) })
		}
	}
	if !s.formatsOnSave(f) {
		format(s, "")
		return
	}
	if server := lang.For(f.lang).Server; server != nil && server.OrganizeImportsOnSave {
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

// editForSave asks f's servers for edits of the text (its format, a linter's
// fixes) and applies them before done runs, unless the file was edited
// meanwhile.
func (s *State) editForSave(f *openFile, deadline time.Time, ask func(*lsp.Service, context.Context, lsp.DocumentQuery) ([]lsp.TextEdit, error), fx flatte.Effects[State], done formatDone) {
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
	query := s.formatQuery(f)
	service := svc.service
	text := f.doc.Text()
	flatte.Go(fx, "file.format:"+f.path, func(ctx context.Context) ([]editor.Replacement, error) {
		ctx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		edits, err := ask(service, ctx, query)
		if err != nil {
			return nil, err
		}
		return formatEdits(ctx, text, edits)
	}, func(s *State, reps []editor.Replacement, err error) {
		switch {
		case s.files[f.path] != f || !f.ready():
			done(s, "")
		case err != nil:
			done(s, formatFailure(err))
		case f.doc.Version() != version || len(reps) == 0:
			done(s, "") // typed in meanwhile, or already formatted
		default:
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
