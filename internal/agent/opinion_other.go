//go:build !unix

package agent

import "os/exec"

// endWithChildren: here only cmd itself ends with its context.
func endWithChildren(*exec.Cmd) {}
