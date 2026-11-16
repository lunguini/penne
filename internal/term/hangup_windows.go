//go:build windows

package term

import "os"

func hangup(p *os.Process, _ <-chan struct{}) {
	if p != nil {
		_ = p.Kill()
	}
}
