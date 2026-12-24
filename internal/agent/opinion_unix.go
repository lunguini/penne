//go:build unix

package agent

import (
	"os/exec"
	"syscall"
)

// endWithChildren has cmd's end, by its context, be that of all it started.
func endWithChildren(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
