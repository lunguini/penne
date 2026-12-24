package app

import (
	"context"
	"errors"
	"testing"

	"github.com/lunguini/flatte"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// Stash Changes on a clean tree says so, and makes no stash.
func TestStashWithNothingToStashSaysSo(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "one\n"}, nil)
	d := launch(t, root)
	d.Resize(160, 60)
	openCommitPane(t, d)
	clickTarget(t, d, idCommitStash)
	waitFor(t, d, "the stash", func(s *State) bool { return s.commit.busy == "" && s.notice != "" })
	if got := d.State().notice; got != "Nothing to stash" {
		t.Fatalf("notice %q", got)
	}
	if got := gitOut(t, root, "stash", "list"); got != "" {
		t.Fatalf("stashes:\n%s", got)
	}
}

// Push with no remote says so, and asks nothing.
func TestPushWithNoRemoteSaysSo(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	clickTarget(t, d, "branch.push")
	waitFor(t, d, "the push", func(s *State) bool { return s.branches.busy == nil && s.branches.err != "" })
	if _, ok := d.Dialog(); ok {
		t.Fatal("asked to set an upstream")
	}
	if got := d.State().branches.err; got != "This repository has no remote" {
		t.Fatalf("error %q", got)
	}
}

// ⌥⌘B where there is no name says so as Go to Definition does, not the
// server's words.
func TestGoToImplementationOffANameSaysToPlaceTheCaret(t *testing.T) {
	t.Parallel()
	root := languageFixture(t)
	fake := lsptest.New()
	fake.Implements = true
	fake.Implementation = func(context.Context, *protocol.ImplementationParams) (protocol.DefinitionResult, error) {
		return nil, errors.New("no identifier found") // gopls
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 3, Col: 1}, false) // the blank line
	d.Send(cmdKey('b', flatte.ModAlt))
	d.Settle()
	fake.WaitFor(t, "textDocument/implementation", 1)
	d.Settle()
	if got := s.notice; got != "Place the caret on a name" {
		t.Fatalf("notice %q", got)
	}
}
