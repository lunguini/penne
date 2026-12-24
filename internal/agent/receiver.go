package agent

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// HeaderTerminal names the Penne terminal a report came from.
const HeaderTerminal = "X-Penne-Terminal"

// Receiver takes hook reports over HTTP on the loopback interface, at a
// path holding a random token: only processes Penne gave the URL to (its
// terminals) can report.
type Receiver struct {
	ln     net.Listener
	srv    *http.Server
	url    string
	events chan Event
	now    func() time.Time
	lost   atomic.Bool // a report did not get through since the last that did

	key    string // proves to a waiting hook that an answer is Penne's
	mu     sync.Mutex
	held   map[string]*Hold // the hooks waiting for an answer, by ticket
	closed bool
	done   chan struct{} // closed with the receiver
}

// Listen starts a receiver on a free loopback port.
func Listen() (*Receiver, error) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	tok, key := randomHex(), randomHex()
	if tok == "" || key == "" {
		ln.Close()
		return nil, errors.New("no random numbers for its address")
	}
	path := "/hook/" + tok
	r := &Receiver{ln: ln, url: "http://" + ln.Addr().String() + path, events: make(chan Event, 256), now: time.Now,
		key: key, held: map[string]*Hold{}, done: make(chan struct{})}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+path, r.handle)
	mux.HandleFunc("GET "+path+"/{ticket}", r.wait)
	r.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = r.srv.Serve(ln) }() // returns when Close stops it
	return r, nil
}

// URL is where hooks report (for PENNE_HOOK_URL).
func (r *Receiver) URL() string { return r.url }

// Key is what a waiting hook knows Penne's answers by (for EnvHookKey).
func (r *Receiver) Key() string { return r.key }

// Events delivers the reports as they arrive.
func (r *Receiver) Events() <-chan Event { return r.events }

// Close stops the receiver. Hooks still waiting end with no decision.
func (r *Receiver) Close() error {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.done)
	}
	for _, h := range r.held {
		h.Release()
	}
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return r.srv.Shutdown(ctx)
}

// handle answers at once with no decision ({}), so the agent never waits on
// Penne longer than it takes to read the files a tool is about to change
// (Event.Prior); a report that would overflow the queue is dropped rather than
// blocking the agent. A permission's hook that may wait for the user is told
// where (hold).
func (r *Receiver) handle(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(io.LimitReader(req.Body, 1<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	e, err := ParseEvent(body, req.Header.Get(HeaderTerminal), r.now())
	if err != nil {
		r.lost.Store(true)
		http.Error(w, "bad JSON", http.StatusBadRequest)
		return
	}
	e.Agent = kindOf(req.Header.Get(HeaderAgent))
	e = e.Normalized()
	e.Prior, e.Absent = readPrior(e, priorBudget(len(r.events))) // before answering: the tool waits for the hook
	e.Lost = r.lost.Swap(false)
	answer := "{}"
	if e.Name == "PermissionRequest" {
		e.Ask = newRequest(e)
		if ticket := r.hold(&e, req.Header.Get(HeaderEntrypoint)); ticket != "" {
			answer = r.key + ":" + ticket
		}
	}
	select {
	case r.events <- e:
	default:
		r.lost.Store(true)
		if e.Ask != nil { // nobody will see it
			e.Ask.hold.Release()
			answer = "{}"
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, answer) // only a hook that may wait reads it
}
