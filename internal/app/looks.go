package app

import (
	"slices"
	"time"

	"github.com/lunguini/flatte"
)

// Penne looks again, every few seconds, at what others may have changed:
// the open files, the tree, git, the agents. A window in front does so as
// often as each look asks; one that is not (another app has the keyboard, or
// another window tab) every behindEvery, and all of it at once when it comes
// back. Looks with the same interval share one ticker, so they make one
// update, and one frame.

// behindEvery is how often a window that is not in front looks.
const behindEvery = 10 * time.Second

// looks are the window's periodic looks and the tickers that run them.
type looks struct {
	all     []look
	tickers map[time.Duration]*flatte.Scope // by interval
	behind  bool
}

type look struct {
	every time.Duration
	run   func(*State, flatte.Effects[State])
}

// lookEvery has run called every interval from now on (less often behind).
func (s *State) lookEvery(interval time.Duration, run func(*State, flatte.Effects[State]), fx flatte.Effects[State]) {
	s.looks.all = append(s.looks.all, look{interval, run})
	s.tickLooks(fx)
}

// tickLooks starts the tickers the looks need and have not got.
func (s *State) tickLooks(fx flatte.Effects[State]) {
	l := &s.looks
	if l.tickers == nil {
		l.tickers = map[time.Duration]*flatte.Scope{}
	}
	for _, k := range l.all {
		every := k.every
		if l.behind {
			every = behindEvery
		}
		if l.tickers[every] != nil {
			continue
		}
		scope := flatte.NewScope(fx, "looks")
		l.tickers[every] = scope
		behind := l.behind
		_ = flatte.ScopeEvery(scope, fx, every, func(s *State, _ time.Time) {
			for _, k := range slices.Clone(s.looks.all) {
				if behind || k.every == every {
					k.run(s, fx)
				}
			}
		})
	}
}

// setBehind follows the window going behind, or coming to the front, where
// it catches up at once.
func (s *State) setBehind(behind bool, fx flatte.Effects[State]) {
	l := &s.looks
	if l.behind == behind {
		return
	}
	l.behind = behind
	for _, scope := range l.tickers {
		scope.Cancel()
	}
	l.tickers = nil
	s.tickLooks(fx)
	if behind {
		return
	}
	s.treeWatch.whole, s.treeWatch.wait = true, 0
	for _, k := range slices.Clone(l.all) {
		k.run(s, fx)
	}
}
