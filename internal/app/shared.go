package app

import (
	"context"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/localhist"
)

// hub is what every window of one Penne shares (the Shell's windows, or a
// State run alone): one document per file on disk (shareddocs.go), one
// language service per folder and language, one settings load and one
// local history store per project. Its state changes only on the loop;
// work for it runs off the loop and folds back through post, which applies
// once for the whole app however many windows there are (a window's own
// work goes through its flatte.Sub instead).
type hub struct {
	// The host the hub runs in: ctx ends with the app; post runs f on the
	// loop; windows are the open windows with their Effects. Unset (a State
	// never run), post and windows fall back to nothing.
	ctx     context.Context
	post    func(name string, f func())
	windows func() []hubWindow

	stores map[string]*localhist.Store // local history, by its folder
	langs  *sharedLanguages            // the language services (sharedlsp.go)

	changes     []*changeSet              // the last changes across files, oldest first (changeset.go)
	readOnlyOK  map[string]bool           // the read-only files the user said to write anyway, by absolute path
	writes      uint64                    // how many times Penne wrote a file of the user's
	wroteAt     map[string]uint64         // which of them was a file's last, by absolute path (wrote, writtenSince)
	denyReasons map[*agent.Request]string // reasons typed in the waiting panel for requests not answered yet (stepAway)
	settling    int                       // those that landed and whose unsaved files the kept state does not have yet (settleChange)
	writing     string                    // the change across files being written now ("": none), whichever window's: one at a time, and none is left behind
}

// hubWindow is one open window and its Effects.
type hubWindow struct {
	s  *State
	fx flatte.Effects[State]
}

// shared is s's hub, made for s alone the first time.
func (s *State) shared() *hub {
	if s.hub == nil {
		s.hub = &hub{}
	}
	return s.hub
}

// hostAlone makes s's hub a State run by itself (App): s is its only
// window. A hub a Shell runs is left as the Shell set it.
func (s *State) hostAlone(fx flatte.Effects[State]) {
	h := s.shared()
	if h.post != nil {
		return
	}
	h.ctx = fx.Ctx()
	h.post = func(name string, f func()) { fx.Send(flatte.Named(name, func(*State) { f() })) }
	h.windows = func() []hubWindow { return []hubWindow{{s: s, fx: fx}} }
}

// hostShell makes h the Shell's: every window it has open.
func (sh *Shell) hostShell(h *hub, fx flatte.Effects[Shell]) {
	h.ctx = fx.Ctx()
	h.post = func(name string, f func()) { fx.Send(flatte.Named(name, func(*Shell) { f() })) }
	h.windows = func() []hubWindow {
		out := make([]hubWindow, 0, len(sh.order))
		for _, id := range sh.order {
			if w := sh.windows[id]; w != nil && w.started {
				out = append(out, hubWindow{s: w.s, fx: w.fx})
			}
		}
		return out
	}
}

// wrote notes that Penne wrote the file at disk: an edit computed for a text
// it had before is not made in it (editBase.writes).
func (h *hub) wrote(disk string) {
	if h.wroteAt == nil {
		h.wroteAt = map[string]uint64{}
	}
	h.writes++
	h.wroteAt[disk] = h.writes
}

// each is the hub's open windows (none before it runs).
func (h *hub) each() []hubWindow {
	if h.windows == nil {
		return nil
	}
	return h.windows()
}

// historyStore is the local history kept in dir, one store for every
// window of the project.
func (h *hub) historyStore(dir string) *localhist.Store {
	if st := h.stores[dir]; st != nil {
		return st
	}
	if h.stores == nil {
		h.stores = map[string]*localhist.Store{}
	}
	st := localhist.Open(dir, localhist.DefaultLimits, nil)
	h.stores[dir] = st
	return st
}
