package vcs

import (
	"bytes"
	"context"
	"os/exec"
	"slices"
	"sync"
)

// Every git process starts here. Starting one stops the window for a few
// milliseconds (the fork copies Penne's page tables), more when several
// start at once: a frame lost beside each.

// command is a git process: an exec.Cmd that waits for its turn (Background)
// and is counted (WatchRuns).
type command struct {
	*exec.Cmd
	run   Run
	turn  context.Context // what it waits for its turn in
	ended func()
	free  func() // ends its turn; more than once does nothing
}

// gitCommand is git with args in dir, in env (nil: this process's).
func gitCommand(ctx context.Context, dir string, env []string, args ...string) *command {
	cmd := exec.CommandContext(ctx, "git", slices.Concat(Quiet, args)...)
	cmd.Dir, cmd.Env = dir, env
	return &command{Cmd: cmd, turn: ctx, run: Run{Dir: dir, Args: args, Background: inBackground(ctx)}}
}

func (c *command) Start() error {
	free, err := takeTurn(c.turn)
	if err != nil {
		return err
	}
	c.free, c.ended = sync.OnceFunc(free), watched(c.run)
	if err := c.Cmd.Start(); err != nil {
		c.ended()
		c.free()
		return err
	}
	return nil
}

func (c *command) Wait() error {
	defer c.free()
	defer c.ended()
	return c.Cmd.Wait()
}

// Output runs the command and is what it wrote to its standard output.
func (c *command) Output() ([]byte, error) {
	var out bytes.Buffer
	c.Stdout = &out
	if err := c.Start(); err != nil {
		return nil, err
	}
	err := c.Wait()
	return out.Bytes(), err
}

// maxBackground is how many git processes run at once for work nobody waits for.
const maxBackground = 2

var backgroundTurns = make(chan struct{}, maxBackground)

type backgroundKey struct{}

// Background is ctx for work nobody waits for (a periodic look, what follows an
// agent's report): of all git processes such work asks for, at most two run
// at once. What the user asked for never waits for them, nor for each other.
func Background(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundKey{}, true)
}

func inBackground(ctx context.Context) bool {
	background, _ := ctx.Value(backgroundKey{}).(bool)
	return background
}

// takeTurn waits until a git process may start in ctx; free ends its turn.
func takeTurn(ctx context.Context) (free func(), err error) {
	if !inBackground(ctx) {
		return func() {}, ctx.Err()
	}
	select {
	case backgroundTurns <- struct{}{}:
		return func() { <-backgroundTurns }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Run is a git process Penne started.
type Run struct {
	Dir        string
	Args       []string
	Background bool // for work nobody waits for
}

var (
	watchMu  sync.Mutex
	watchers = map[*func(Run) func()]bool{}
)

// WatchRuns calls started as each git process starts, and what that returns
// as it ends, on whatever goroutine runs it, until stop: for tests that
// count them.
func WatchRuns(started func(Run) (ended func())) (stop func()) {
	watchMu.Lock()
	defer watchMu.Unlock()
	watchers[&started] = true
	return func() {
		watchMu.Lock()
		defer watchMu.Unlock()
		delete(watchers, &started)
	}
}

func watched(r Run) (ended func()) {
	watchMu.Lock()
	defer watchMu.Unlock()
	var all []func()
	for started := range watchers {
		all = append(all, (*started)(r))
	}
	return func() {
		for _, f := range all {
			f()
		}
	}
}
