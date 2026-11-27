//go:build !windows

package term

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// output reads p until want appears or the process ends.
func output(t *testing.T, p *Proc, want string) string {
	t.Helper()
	var b bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for !strings.Contains(b.String(), want) {
			n, err := p.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %q; got %q", want, b.String())
	}
	return b.String()
}

func TestProcRunsInATerminal(t *testing.T) {
	in := NewQueue()
	p, err := Start(Spec{Argv: []string{"/bin/sh", "-c", `printf 'tty:'; tty -s && echo yes; stty size; read line; echo "got:$line"; exit 3`}, Cols: 80, Rows: 24}, in)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	out := output(t, p, "24 80")
	if !strings.Contains(out, "tty:yes") {
		t.Fatalf("not a terminal: %q", out)
	}
	in.Push([]byte("hello\r"))
	output(t, p, "got:hello")
	select {
	case <-p.Exited():
	case <-time.After(5 * time.Second):
		t.Fatal("did not exit")
	}
	if p.ExitCode() != 3 {
		t.Fatalf("exit code %d", p.ExitCode())
	}
	buf := make([]byte, 64)
	for {
		if _, err := p.Read(buf); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("after exit: %v, want io.EOF", err)
		}
	}
}

func TestProcResizeReachesTheProgram(t *testing.T) {
	in := NewQueue()
	p, err := Start(Spec{Argv: []string{"/bin/sh", "-c", `stty size; read x; stty size; read y`}, Cols: 80, Rows: 24}, in)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	output(t, p, "24 80")
	if err := p.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	in.Push([]byte("\r"))
	output(t, p, "30 100")
}

// Close hangs up the whole job: a shell and the command it is running.
func TestProcCloseHangsUp(t *testing.T) {
	p, err := Start(Spec{Argv: []string{"/bin/sh", "-c", "sleep 30; echo late"}, Cols: 80, Rows: 24}, NewQueue())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	p.Close()
	select {
	case <-p.Exited():
	case <-time.After(5 * time.Second):
		t.Fatal("still running after Close")
	}
}

// A program that never reads its input cannot stall whoever sends it.
func TestProcInputNeverBlocks(t *testing.T) {
	in := NewQueue()
	p, err := Start(Spec{Argv: []string{"/bin/sh", "-c", "sleep 30"}, Cols: 80, Rows: 24}, in)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	done := make(chan struct{})
	go func() {
		chunk := bytes.Repeat([]byte("x"), 64<<10)
		for range 64 { // 4 MB: far past the PTY's buffer
			in.Push(chunk)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("pushing input blocked")
	}
}
