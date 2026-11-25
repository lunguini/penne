package app

import (
	"sync"
	"sync/atomic"
)

// ordered keeps writes of one file in the order they were asked for: each
// takes a ticket on the loop, and one that gets to write after a newer
// one's landed does nothing. (Two writes run on goroutines of their own,
// and one at quit on the loop.)
type ordered struct {
	last atomic.Uint64 // tickets given
	mu   sync.Mutex
	done map[string]uint64 // per file, the newest written
}

func (o *ordered) ticket() uint64 {
	return o.last.Add(1)
}

func (o *ordered) write(file string, ticket uint64, save func() error) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if ticket < o.done[file] {
		return nil
	}
	if err := save(); err != nil {
		return err
	}
	if o.done == nil {
		o.done = map[string]uint64{}
	}
	o.done[file] = ticket
	return nil
}

// writes orders the settings' and the workspace state's.
var writes ordered
