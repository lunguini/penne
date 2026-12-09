package app

import (
	"context"

	"github.com/lunguini/flatte"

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
	if !s.hideProblems {
		s.pullWorkspaceProblems(fx)
	}
	s.lintOnSave(f, fx)
}

// lintOnSave runs the linters set to run on save for f's language.
func (s *State) lintOnSave(*openFile, flatte.Effects[State]) {}
