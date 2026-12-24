//go:build unix

package main

import "syscall"

// ownSession keeps a Penne started for a command from ending with its
// terminal (^C, a closed window).
func ownSession() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }
