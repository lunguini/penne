// Package testwait is how tests wait for work on other goroutines,
// processes or sockets: with one generous deadline. The deadline only
// bounds a hang, so it costs a passing test nothing, while a short one
// fails on a loaded machine (two such flakes were seen). Tests use it
// instead of their own time.After or sleep loops (ast-grep rule
// test-deadlines).
package testwait

import (
	"testing"
	"time"
)

// Deadline is how long a test waits for something before it fails.
const Deadline = 10 * time.Second

// poll is how often Until looks again.
const poll = 2 * time.Millisecond

// Recv returns the next value from ch, failing t if none comes within
// Deadline; what names it in the failure.
func Recv[T any](t testing.TB, ch <-chan T, what string) T {
	t.Helper()
	v, ok := RecvOK(ch)
	if !ok {
		t.Fatalf("timed out after %v waiting for %s", Deadline, what)
	}
	return v
}

// RecvOK is Recv that reports a timeout instead of failing: for a test
// that recovers (stops a stuck worker, say) before it fails.
func RecvOK[T any](ch <-chan T) (T, bool) {
	timer := time.NewTimer(Deadline)
	defer timer.Stop()
	select {
	case v := <-ch:
		return v, true
	case <-timer.C:
		var zero T
		return zero, false
	}
}

// Until calls cond until it holds, failing t if it still does not after
// Deadline; what names the wait in the failure.
func Until(t testing.TB, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(Deadline)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", Deadline, what)
		}
		time.Sleep(poll)
	}
}
