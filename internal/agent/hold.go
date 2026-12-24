package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// How a permission is answered from Penne, and why it is safe.
//
// Claude Code runs a PermissionRequest hook beside its own dialog, and the
// first to decide wins (checked live with 2.1.358). So the hook may wait
// for the user, with these limits:
//
//   - Only where the dialog shows meanwhile: a session's own calls in an
//     interactive Claude Code. For a subagent's, in a -p run and in Codex
//     the dialog, or the refusal, waits for the hook, so a held hook would
//     freeze the agent: those get their "no decision" at once (holds).
//   - The hook asks twice. The first call, the report itself, is answered
//     off the UI loop and bounded at two seconds, as every hook is. Only a
//     Penne that then promised to answer is waited for, so one that hangs,
//     is hidden or has crashed delays no agent.
//   - Anything but an explicit answer is no decision: a timeout, a lost
//     connection, Penne quitting. The agent's own dialog stands.
//
// Who could forge an answer? There is no request that gives one: only
// Request's Decide, called by the app, does. A program in a Penne terminal
// (the agent itself, say) knows the receiver's URL and can post a request
// of its own making, but the answer goes to the connection that posted it,
// for the call it showed, never to another. A program that takes over the
// port after Penne quit gets the reports that shells left behind still
// send; it must not get to answer them, so Penne proves itself with a key
// the hook compares and never sends (EnvHookKey). Whoever can change the
// hook's environment, its file or the agent's settings can already run
// commands as the user.

const (
	// HeaderEntrypoint says how the agent was started
	// (CLAUDE_CODE_ENTRYPOINT: "cli" is the interactive one). A hook that
	// can wait sends it; an older Penne's does not, and is never held.
	HeaderEntrypoint = "X-Penne-Entrypoint"
	interactive      = "cli"

	holdFor  = 55 * time.Minute // how long a hook is kept waiting
	claimFor = 5 * time.Second  // how long it has to come back for its answer
	maxHolds = 32               // hooks kept waiting at a time
)

// Decision is the user's answer to a request.
type Decision struct {
	Allow  bool
	Reason string // told to the agent with a refusal
}

// body is the decision as Claude Code's PermissionRequest hooks give it.
// It allows this one call: no rule, no change of mode, no changed input.
func (d Decision) body() string {
	dec := map[string]any{"behavior": "allow"}
	if !d.Allow {
		dec["behavior"] = "deny"
		if reason := strings.TrimSpace(d.Reason); reason != "" {
			dec["message"] = "The user refused this: " + reason
		} else {
			dec["message"] = "The user refused this."
		}
	}
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": dec}})
	return string(b)
}

// Hold is one hook waiting for the user's answer. It ends once: answered,
// released or gone.
type Hold struct {
	mu      sync.Mutex
	over    bool
	left    bool // the agent ended it: its dialog is over too
	yielded bool // the user is answering in the terminal
	claimed bool
	reply   Decision
	given   bool
	done    chan struct{} // closed when it is over
}

func newHold() *Hold { return &Hold{done: make(chan struct{})} }

// Waiting reports a hook that can still be answered.
func (h *Hold) Waiting() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.over && !h.yielded
}

// yield takes no answer from here on. The hook stays, so that its end
// still tells when the dialog is left.
func (h *Hold) yield() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.yielded = true
}

// Release ends the wait with no decision.
func (h *Hold) Release() { h.end(func() bool { return true }) }

// answer ends the wait with d; false: it was over, or is the terminal's.
func (h *Hold) answer(d Decision) bool {
	return h.end(func() bool {
		if h.yielded {
			return false
		}
		h.reply, h.given = d, true
		return true
	})
}

// leave ends the wait from the agent's side.
func (h *Hold) leave() { h.end(func() bool { h.left = true; return true }) }

func (h *Hold) wasLeft() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.left
}

// end ends the wait, how noting the way, unless it is over already or how
// refuses.
func (h *Hold) end(how func() bool) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.over || !how() {
		return false
	}
	h.over = true
	close(h.done)
	return true
}

// claim lets the hook take its answer, once.
func (h *Hold) claim() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	was := h.claimed
	h.claimed = true
	return !was
}

func (h *Hold) isClaimed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.claimed
}

func (h *Hold) decision() (Decision, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reply, h.given
}

// holds reports a request whose hook may wait for the user: one with a
// dialog of its own on screen meanwhile (see above), from a terminal of
// Penne's. A question and a plan are answered with more than yes or no, so
// they are left to their dialogs.
func holds(e Event, entrypoint string) bool {
	if e.Name != "PermissionRequest" || e.Agent != Claude || entrypoint != interactive || e.Terminal == "" ||
		e.str("session_id") == "" {
		return false
	}
	if sub, ok := e.Payload["agent_id"]; ok && sub != "" { // of any type: one Penne cannot read is not the session's own
		return false
	}
	if _, ok := e.Payload["tool_input"].(map[string]any); !ok {
		return false
	}
	tool := e.str("tool_name")
	return tool != "" && dialogTools[tool] == NoDialog // a question and a plan are answered in their own dialog
}

// hold keeps a place for e's hook to wait in and returns the ticket it
// comes back with ("" when it may not wait). Its end reaches the app as an
// event of its own.
func (r *Receiver) hold(e *Event, entrypoint string) string {
	if !holds(*e, entrypoint) {
		return ""
	}
	h, ticket := newHold(), randomHex()
	r.mu.Lock()
	full := r.closed || len(r.held) >= maxHolds || ticket == ""
	if !full {
		r.held[ticket] = h
	}
	r.mu.Unlock()
	if full {
		return ""
	}
	e.Ask.hold = h
	id := e.str("session_id")
	go func() {
		claim, limit := time.NewTimer(claimFor), time.NewTimer(holdFor)
		defer claim.Stop()
		defer limit.Stop()
		for waiting := true; waiting; {
			select {
			case <-h.done:
				waiting = false
			case <-limit.C:
				h.Release() // the dialog stands
			case <-claim.C:
				if !h.isClaimed() {
					h.Release() // the hook died in between
				}
			}
		}
		if h.isClaimed() {
			r.mu.Lock()
			delete(r.held, ticket)
			r.mu.Unlock()
		} else { // answered before the hook came back: it has until then
			time.AfterFunc(claimFor, func() {
				r.mu.Lock()
				defer r.mu.Unlock()
				delete(r.held, ticket)
			})
		}
		if _, given := h.decision(); !given {
			select {
			case r.events <- Event{Payload: map[string]any{"session_id": id}, At: r.now(), over: h}:
			case <-r.done:
			}
		}
	}()
	return ticket
}

// wait gives a hook that comes back with its ticket the user's answer,
// when there is one, after the key that proves it is Penne's.
func (r *Receiver) wait(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	h := r.held[req.PathValue("ticket")]
	r.mu.Unlock()
	if h == nil || !h.claim() {
		http.NotFound(w, req)
		return
	}
	select {
	case <-h.done:
	case <-req.Context().Done(): // the agent stopped its hook, or died
		h.leave()
		return
	}
	if d, ok := h.decision(); ok {
		_, _ = io.WriteString(w, r.key+":"+d.body())
	}
}

func randomHex() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}
