package app

import (
	"time"

	"github.com/lunguini/flatte"
)

// pause is a wait before work that a newer wait replaces: an edit's
// structure parse, the shown lines' semantic tokens and inlay hints, an
// auto-save, a terminal reflow. key is what the wait is for: starting one
// for the key under way lets that one go on.
type pause struct {
	scope *flatte.Scope
	key   string
}

// start (re)starts the wait: run is called once, delay from now, unless
// another start or stop comes first. A wait for the same non-empty key
// under way goes on instead. p must live in the State (run gets it back
// through s, not p).
func (p *pause) start(fx flatte.Effects[State], name string, delay time.Duration, key string, run func(*State)) {
	if p.scope != nil && key != "" && p.key == key {
		return
	}
	p.stop()
	scope := flatte.NewScope(fx, name)
	p.scope, p.key = scope, key
	_ = flatte.ScopeEvery(scope, fx, delay, func(s *State, _ time.Time) {
		if p.scope != scope {
			return
		}
		p.stop()
		run(s)
	})
}

// waiting reports a wait under way.
func (p *pause) waiting() bool { return p.scope != nil }

// stop drops the wait, if any.
func (p *pause) stop() {
	if p.scope != nil {
		p.scope.Cancel()
	}
	*p = pause{}
}
