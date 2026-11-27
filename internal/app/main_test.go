package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lunguini/penne/internal/vcs"

	"github.com/lunguini/flatte/window"

	"github.com/lunguini/penne/internal/agent"
)

// fakeReceiver is a receiver whose events the test sends; closed, its
// stream ends (so flatest's Settle, which runs streams out, returns).
type fakeReceiver struct{ ch chan agent.Event }

func (f fakeReceiver) URL() string                { return "http://127.0.0.1:9/hook/test" }
func (f fakeReceiver) Events() <-chan agent.Event { return f.ch }
func (f fakeReceiver) Close() error               { return nil }

// TestMain keeps tests off the user's real Claude Code settings and off the
// network: settings live in a temporary directory, and the receiver is a
// closed fake unless a test installs its own.
func TestMain(m *testing.M) {
	// The fixtures are in Penne's own repository, on whatever branch.
	listBranches = func(context.Context, string) (vcs.BranchState, error) { return vcs.BranchState{}, vcs.ErrNoRepo }
	dir, err := os.MkdirTemp("", "penne-settings")
	if err != nil {
		panic(err)
	}
	settingsPath = func() (string, error) { return filepath.Join(dir, "settings.json"), nil }
	stateDir = func() (string, error) { return "", nil } // off: tests share roots (the fixture)
	configPath = func() (string, error) { return filepath.Join(dir, "penne", "settings.json"), nil }
	listenAgents = func() (receiver, error) {
		ch := make(chan agent.Event)
		close(ch)
		return fakeReceiver{ch}, nil
	}
	listAgents = func(context.Context, string) ([]agent.Listed, error) { return nil, errors.New("off in tests") }
	installedFonts = func() []window.FontFamily { return nil } // the fonts tests set their own
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
