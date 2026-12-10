//go:build !windows

package term

import (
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
	go func() {
		b := make([]byte, 4096)
		for {
			if _, err := p.Read(b); err != nil {
				return
			}
		}
	}()
	q.Push([]byte("sleep 30\n"))
	testwait.Until(t, "busy", p.Busy)
	q.Push([]byte{3}) // Ctrl+C: back at the prompt
	testwait.Until(t, "idle", func() bool { return !p.Busy() })
	var nilProc *Proc
	if nilProc.Busy() {
		t.Fatal("nil is busy")
	}
}
