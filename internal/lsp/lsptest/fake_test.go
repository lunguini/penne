package lsptest

import (
	"testing"
)

// WaitFor does not miss a message recorded as it starts to wait: the next
// message is recorded by another goroutine at the moment the wait begins,
// and nothing else would wake a wait that lost it.
func TestWaitForDoesNotMissAMessageRecordedAsItStartsToWait(t *testing.T) {
	t.Parallel()
	fake := New()
	const rounds = 5000
	release := make(chan struct{})
	go func() {
		for range release {
			fake.record("m", nil)
		}
	}()
	defer close(release)
	for i := 1; i <= rounds; i++ {
		release <- struct{}{}
		fake.WaitFor(t, "m", i)
	}
}
