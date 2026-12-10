//go:build !windows

package term

import "golang.org/x/sys/unix"

// Busy reports whether the shell is running a command: the terminal's
// foreground process group is another than the shell's own.
func (p *Proc) Busy() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.wait:
		return false
	default:
	}
	pid := p.Pid()
	if pid == 0 {
		return false
	}
	fg, err := unix.IoctlGetInt(int(p.pty.Fd()), unix.TIOCGPGRP)
	if err != nil || fg <= 0 {
		return false
	}
	shell, err := unix.Getpgid(pid)
	return err == nil && fg != shell
}
