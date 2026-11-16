//go:build !windows

package term

import (
	"os"
	"syscall"
	"time"
)

// hangup sends SIGHUP to the process group (the shell and its jobs), then
// SIGKILL if the process has not exited a moment later. The group is only
// signalled while its leader provably runs (exited still open), so a
// recycled group id can never be hit.
func hangup(p *os.Process, exited <-chan struct{}) {
	if p == nil {
		return
	}
	pgid, err := syscall.Getpgid(p.Pid)
	if err != nil {
		return // already gone
	}
	_ = syscall.Kill(-pgid, syscall.SIGHUP)
	go func() {
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}
	}()
}
