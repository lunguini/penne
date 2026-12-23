//go:build !windows

package term

import (
	"bytes"
	"testing"

	"github.com/lunguini/penne/internal/testwait"
)

// A shell at its prompt is not busy; one running a command is.
func TestProcBusy(t *testing.T) {
	q := NewQueue()
	p, err := Start(Spec{Argv: []string{"/bin/sh", "-i"}, Cols: 80, Rows: 24}, q)
	if err != nil {
		t.Skip("no pty:", err)
	}
	defer p.Close()
	up := make(chan struct{})
	go func() {
		var out []byte
		b := make([]byte, 4096)
		for said := false; ; {
			n, err := p.Read(b)
			if err != nil {
				return
			}
			if out = append(out, b[:n]...); !said && bytes.Contains(out, []byte("up!")) {
				said = true
				close(up)
			}
		}
	}()
	// The shell is busy from the moment it forks, but until the command
	// itself runs a Ctrl+C is lost: wait for its word (which the typed line
	// does not hold).
	q.Push([]byte("/bin/sh -c 'printf \"up%s\" !; exec sleep 30'\n"))
	testwait.Recv(t, up, "the command to run")
	testwait.Until(t, "busy", p.Busy)
	q.Push([]byte{3}) // Ctrl+C: back at the prompt
	testwait.Until(t, "idle", func() bool { return !p.Busy() })
	var nilProc *Proc
	if nilProc.Busy() {
		t.Fatal("nil is busy")
	}
}
