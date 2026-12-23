package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net"
	"net/http"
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
}

// Listen starts a receiver on a free loopback port.
func Listen() (*Receiver, error) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	tok := make([]byte, 16)
	if _, err := rand.Read(tok); err != nil {
		ln.Close()
		return nil, err
	}
	path := "/hook/" + hex.EncodeToString(tok)
	r := &Receiver{ln: ln, url: "http://" + ln.Addr().String() + path, events: make(chan Event, 256), now: time.Now}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+path, r.handle)
	r.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = r.srv.Serve(ln) }() // returns when Close stops it
	return r, nil
}

// URL is where hooks report (for PENNE_HOOK_URL).
func (r *Receiver) URL() string { return r.url }

// Events delivers the reports as they arrive.
func (r *Receiver) Events() <-chan Event { return r.events }

// Close stops the receiver.
func (r *Receiver) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return r.srv.Shutdown(ctx)
}

// handle answers at once with no decision ({}), so the agent never waits on
// Penne longer than it takes to read the files a tool is about to change
// (Event.Prior); a report that would overflow the queue is dropped rather than
// blocking the agent.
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
	select {
	case r.events <- e:
	default:
		r.lost.Store(true)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, "{}") // the hook ignores the body
}
