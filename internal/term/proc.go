package term

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"

	pty "github.com/aymanbagabas/go-pty"
)

// Process is a program running on a pseudo-terminal as the rest of Penne
// sees it. Proc is the real one; a test can supply its own, without a PTY.
type Process interface {
	Read(b []byte) (int, error)
	Resize(cols, rows int) error
	Exited() <-chan struct{}
	ExitCode() int
	Directory() string
	Pid() int
	Close()
}

// Proc is a process attached to a pseudo-terminal. Read its output with
// Read (on a goroutine of its own); send it input through the queue it was
// started with, which never blocks: a writer goroutine drains it into the
// PTY.
type Proc struct {
	pty  pty.Pty
	cmd  *pty.Cmd
	in   *Queue
	wait chan struct{} // closed when the process has exited
	err  error         // exit error, set before wait closes

	closeOnce sync.Once
}

// Spec is what to run: argv (argv[0] looked up in PATH), its directory and
// extra environment (added to Penne's own), and the initial size.
type Spec struct {
	Argv       []string
	Dir        string
	Env        []string
	Cols, Rows int
}

// Start runs spec in a new pseudo-terminal. in carries the input (a
// Screen's queue); Start owns it from now on and closes it on exit.
func Start(spec Spec, in *Queue) (*Proc, error) {
	if len(spec.Argv) == 0 {
		return nil, errors.New("term: nothing to run")
	}
	p, err := pty.New()
	if err != nil {
		return nil, err
	}
	if err := p.Resize(max(spec.Cols, 1), max(spec.Rows, 1)); err != nil {
		p.Close()
		return nil, err
	}
	cmd := p.CommandContext(context.Background(), spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Dir
	cmd.Env = append(os.Environ(), append([]string{"TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=Penne"}, spec.Env...)...)
	if err := cmd.Start(); err != nil {
		p.Close()
		return nil, err
	}
	pr := &Proc{pty: p, cmd: cmd, in: in, wait: make(chan struct{})}
	go func() { // input: queue → PTY, never on the loop
		for {
			b, ok := in.Pop()
			if !ok {
				return
			}
			if _, err := p.Write(b); err != nil {
				in.Close()
				return
			}
		}
	}()
	go func() {
		pr.err = cmd.Wait()
		close(pr.wait)
	}()
	return pr, nil
}

// Read reads output. It returns io.EOF once the process has exited and its
// output is drained (a PTY reports that as an error on some systems).
func (p *Proc) Read(b []byte) (int, error) {
	n, err := p.pty.Read(b)
	if err != nil && n == 0 {
		select {
		case <-p.wait:
			return 0, io.EOF
		default:
		}
		if errors.Is(err, os.ErrClosed) {
			return 0, io.EOF
		}
	}
	return n, err
}

// Resize sets the terminal size; the program gets SIGWINCH.
func (p *Proc) Resize(cols, rows int) error { return p.pty.Resize(max(cols, 1), max(rows, 1)) }

// Exited is closed when the process has exited; then Err is its result.
func (p *Proc) Exited() <-chan struct{} { return p.wait }

// Err is the exit result (nil for status 0), valid after Exited closes.
func (p *Proc) Err() error { return p.err }

// ExitCode is the exit status, or -1 while running or when killed by a
// signal.
func (p *Proc) ExitCode() int {
	select {
	case <-p.wait:
	default:
		return -1
	}
	if p.cmd.ProcessState == nil {
		return -1
	}
	return p.cmd.ProcessState.ExitCode()
}

// Directory returns the running shell's current directory where supported.
func (p *Proc) Directory() string {
	if p == nil {
		return ""
	}
	select {
	case <-p.wait:
		return ""
	default:
		return processDirectory(p.Pid())
	}
}

// Pid is the process id.
func (p *Proc) Pid() int {
	if p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

// Close ends the process (SIGHUP, as closing a terminal window does, then
// kill if it lingers) and releases the PTY.
func (p *Proc) Close() {
	p.closeOnce.Do(func() {
		select {
		case <-p.wait: // already exited: nothing to signal
		default:
			hangup(p.cmd.Process, p.wait)
		}
		p.in.Close()
		p.pty.Close()
	})
}
