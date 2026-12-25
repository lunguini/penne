package app

import (
	"context"
	"runtime"
)

// readers is how many files background work reads at once: enough that a
// project is not read on one core, few enough to leave the others to the
// window, the language server and the user's own work.
func readers() int { return min(max(runtime.GOMAXPROCS(0)/2, 1), 4) }

// readAhead reads each path, n at a time, and gives take what was read in
// the paths' order, until take reports false or ctx ends. take runs on the
// calling goroutine; a slow path holds up only it, as the reads go on up to
// 8n paths ahead.
func readAhead[T any](ctx context.Context, paths []string, n int, read func(string) T, take func(string, T) bool) {
	ctx, cancel := context.WithCancel(ctx) // what is read ahead when take has enough
	defer cancel()
	places := make(chan struct{}, n)
	reads := make([]chan T, 0, len(paths))
	start := func() {
		if i := len(reads); i < len(paths) {
			c := make(chan T, 1)
			reads = append(reads, c)
			go func() {
				places <- struct{}{}
				defer func() { <-places }()
				if ctx.Err() == nil {
					c <- read(paths[i])
				}
				close(c)
			}()
		}
	}
	for range 8 * n {
		start()
	}
	for i, path := range paths {
		r, ok := <-reads[i]
		if !ok || ctx.Err() != nil || !take(path, r) {
			return
		}
		start()
	}
}
