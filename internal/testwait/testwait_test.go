package testwait

import (
	"sync/atomic"
	"testing"
)

func TestRecvAndUntil(t *testing.T) {
	t.Parallel()
	ch := make(chan int, 1)
	go func() { ch <- 7 }()
	if got := Recv(t, ch, "a value"); got != 7 {
		t.Fatalf("Recv = %d", got)
	}
	done := make(chan struct{})
	close(done)
	if _, ok := RecvOK(done); !ok {
		t.Fatal("a closed channel did not count as received")
	}
	var n atomic.Int32
	go func() {
		for range 3 {
			n.Add(1)
		}
	}()
	Until(t, "three counts", func() bool { return n.Load() == 3 })
}
