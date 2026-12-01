package lsp

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// A helper process: run with the argument "penne-lsp-helper=<text>", the
// test binary prints text and exits at once, as a server that says a last
// word and goes.
func TestMain(m *testing.M) {
	for _, arg := range os.Args[1:] {
		if text, ok := strings.CutPrefix(arg, "penne-lsp-helper="); ok {
			_, _ = os.Stdout.WriteString(text)
			os.Exit(0)
		}
	}
	os.Exit(m.Run())
}

// What a server wrote before it exited is still read after Wait returns:
// Wait must not close the pipe the connection reads (os/exec's StdoutPipe
// would), or a server's last message is lost.
func TestProcessKeepsOutputPastWait(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, err := StartProcess(exe, []string{"penne-lsp-helper=last word"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Wait(); err != nil {
		t.Fatalf("wait: %v", err)
	}
	got, err := io.ReadAll(p)
	if err != nil || string(got) != "last word" {
		t.Fatalf("read after wait = %q, %v", got, err)
	}
}

// A server that ran well for a while and then crashed starts a fresh count
// of restarts: a long day's few crashes do not use up the budget.
func TestServiceRefillsRestartsAfterAHealthyRun(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	root := t.TempDir()
	service := NewService(Server{Command: "fake"}, root, func(command string, args []string, root string) (Process, error) {
		return fake.Start(command, args, root)
	})
	service.healthyRun = 0 // every session that got ready counts as healthy
	events := make(chan Event, 64)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); <-service.Done() }()
	go service.Run(ctx, func(e Event) { events <- e })
	waitEvent(t, events, EventReady)
	for crash := 1; crash <= maxRestarts+2; crash++ {
		fake.Crash()
		restart := waitEvent(t, events, EventRestarting)
		if restart.Attempt != 1 {
			t.Fatalf("crash %d: restart attempt %d, want a fresh count", crash, restart.Attempt)
		}
		waitEvent(t, events, EventReady)
	}
}
