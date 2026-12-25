package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lint"
	"github.com/lunguini/penne/internal/lsp"
)

// What fills the Problems window beyond the open files' diagnostics:
// servers' publishes for any file (languageDiagnostics), their workspace
// reports when they give them (pullWorkspaceProblems), and the project
// linters (problemslint.go). Each runs off the loop and folds into
// problemsState.found.

// pullWorkspaceProblems asks each running server that gives every file's
// diagnostics for them, one ask per server at a time.
func (s *State) pullWorkspaceProblems(fx flatte.Effects[State]) {
	if s.light {
		return // no project to report on
	}
	for key, svc := range s.servers.services {
		if s.problems.pulling[key] || !svc.service.WorkspaceDiagnosticsServed() {
			continue
		}
		if s.problems.pulling == nil {
			s.problems.pulling = map[serviceKey]bool{}
		}
		s.problems.pulling[key] = true
		service, origin := svc.service, svc.origin()+"/pull"
		flatte.Go(fx, "problems.pull", func(ctx context.Context) ([]lsp.Diagnostics, error) {
			return service.WorkspaceDiagnostics(ctx)
		}, func(s *State, all []lsp.Diagnostics, err error) {
			delete(s.problems.pulling, key)
			if err != nil || s.servers.services[key] != svc {
				return
			}
			for _, d := range all {
				if path, ok := s.problemPath(d.URI, key.root); ok {
					s.problems.found(path, origin, d.Items)
				}
			}
		})
	}
}

// problemsSaved looks for problems again once f is saved: the servers'
// workspace reports while the window shows, the linters that run on save.
func (s *State) problemsSaved(f *openFile, fx flatte.Effects[State]) {
	if s.toolOn(toolProblems) {
		s.pullWorkspaceProblems(fx)
	}
	s.lintOnSave(f, fx)
}

// lintTimeout bounds one linter's run over the project.
const lintTimeout = 3 * time.Minute

// lintOrigin is what a linter's findings are kept under.
func lintOrigin(name string) string { return "lint:" + name }

// lintMode is where the settings keep when linter name runs (nil: no
// such linter).
func (s *State) lintMode(name string) *string {
	c := &s.settings.cfg.Linters
	switch name {
	case "golangci-lint":
		return &c.GolangciLint
	case "eslint":
		return &c.ESLint
	case "ruff":
		return &c.Ruff
	case "shellcheck":
		return &c.ShellCheck
	}
	return nil
}

// lintOnSave runs the linters set to run on save that check f's language.
func (s *State) lintOnSave(f *openFile, fx flatte.Effects[State]) {
	for _, l := range lint.Linters {
		if mode := s.lintMode(l.Name); mode != nil && *mode == config.LintOnSave && l.Checks(f.lang) {
			s.runLinter(l, fx)
		}
	}
}

// runLinters runs every linter the settings turn on (Run Linters).
func (s *State) runLinters(fx flatte.Effects[State]) {
	ran := false
	for _, l := range lint.Linters {
		if mode := s.lintMode(l.Name); mode != nil && *mode != "" {
			s.runLinter(l, fx)
			ran = true
		}
	}
	if !ran {
		s.notice = "No linter is on: Settings ▸ Languages ▸ Linters"
	}
}

// lintersOn reports whether any linter runs, on save or when asked.
func (s *State) lintersOn() bool {
	for _, l := range lint.Linters {
		if mode := s.lintMode(l.Name); mode != nil && *mode != "" {
			return true
		}
	}
	return false
}

// runLinter runs l over the project off the loop: one run of it at a
// time, a run asked meanwhile starting once it lands.
func (s *State) runLinter(l lint.Linter, fx flatte.Effects[State]) {
	if s.light {
		return // linters run over a project
	}
	if s.problems.linting[l.Name] {
		s.problems.lintAgain[l.Name] = true
		return
	}
	if s.problems.linting == nil {
		s.problems.linting, s.problems.lintAgain = map[string]bool{}, map[string]bool{}
	}
	s.problems.linting[l.Name] = true
	root, run := s.rootAbs(), s.deps.lint
	flatte.Go(fx, "problems.lint", func(ctx context.Context) (map[string][]lsp.Diagnostic, error) {
		ctx, cancel := context.WithTimeout(ctx, lintTimeout)
		defer cancel()
		return lint.Run(ctx, l, root, run)
	}, func(s *State, found map[string][]lsp.Diagnostic, err error) {
		if s.rootAbs() != root {
			return // another workspace's (its state was reset)
		}
		delete(s.problems.linting, l.Name)
		switch {
		case errors.Is(err, lint.ErrNotInstalled):
			s.notice = l.Name + " is not installed: " + l.Install
		case err != nil:
			s.notice = err.Error()
		default:
			s.lintFound(l, root, found)
		}
		if s.problems.lintAgain[l.Name] {
			delete(s.problems.lintAgain, l.Name)
			s.runLinter(l, fx)
		}
	})
}

// lintFound shows what l found in the project at root (absolute paths),
// in place of what it found before: in the Problems window, and in the
// open files' diagnostics.
func (s *State) lintFound(l lint.Linter, root string, found map[string][]lsp.Diagnostic) {
	origin := lintOrigin(l.Name)
	s.problems.forget(origin)
	byPath := map[string][]lsp.Diagnostic{}
	for path, items := range found {
		if rel, ok := within(root, path); ok {
			byPath[rel] = items
			s.problems.found(rel, origin, items)
		}
	}
	for path, f := range s.files {
		if !f.ready() || f.stale() || !l.Checks(f.lang) && byPath[path] == nil {
			continue
		}
		items := byPath[path]
		if s.checksLive(f, l) {
			items = nil
		}
		f.diagnostics.replace(origin, items, f.doc.Text())
		s.recheckDiagnosticHover(f)
	}
}

// checksLive reports whether a server running beside f's own says of it what
// l finds: as it is typed, and not twice.
func (s *State) checksLive(f *openFile, l lint.Linter) bool {
	svc := s.servingService(f)
	return svc != nil && l.Server != "" && slices.ContainsFunc(svc.also, func(one *languageService) bool { return one.server == l.Server && one.ready })
}

// lintedLive drops what a linter found in f that svc, beside its own server,
// says too.
func (s *State) lintedLive(f *openFile, svc *languageService) {
	for _, l := range lint.Linters {
		if l.Server == svc.server {
			f.diagnostics.leave(lintOrigin(l.Name))
		}
	}
}

// seedProblems gives a file just opened what the linters found in it,
// as they found it on disk; the servers' come as they answer.
func (s *State) seedProblems(f *openFile) {
	for origin, items := range s.problems.elsewhere[f.path] {
		if strings.HasPrefix(origin, lintOrigin("")) {
			f.diagnostics.replace(origin, items, f.doc.Text())
		}
	}
}
