// Package lsp is Penne's Language Server Protocol client: it starts one
// server process per (workspace root, language), keeps the server's copy of
// the shown documents current (open, incremental change, save, close),
// relays its diagnostics, and fetches semantic tokens, completions,
// definitions and references. Everything here runs off the app loop:
// callers hand over immutable document snapshots and version numbers, and
// events come back through the callback Run is given.
package lsp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lang"
)

// Severity is an LSP diagnostic severity.
type Severity uint32

const (
	SeverityError       Severity = 1
	SeverityWarning     Severity = 2
	SeverityInformation Severity = 3
	SeverityHint        Severity = 4
)

// Diagnostic is one problem in a document, in LSP coordinates, with the
// optional source and code used in the editor's hover details.
type Diagnostic struct {
	Range    Range
	Severity Severity
	Message  string

	proto  *protocol.Diagnostic // as published (code, source, data), for code actions
	Source string
	Code   string
}

// Diagnostics is what one publish carried: the document's URI, the version
// they were computed for (nil when the server did not say) and the items.
type Diagnostics struct {
	URI     string
	Version *int32
	Items   []Diagnostic
	Pulled  bool // asked for (textDocument/diagnostic), not published
}

// EventKind is what a service reports.
type EventKind uint8

const (
	EventReady              EventKind = iota + 1 // the server is initialized
	EventRestarting                              // it crashed: a new one starts after a delay
	EventFailed                                  // it crashed once too often: given up
	EventUnavailable                             // there is no such program: never started
	EventDiagnostics                             // the server published diagnostics
	EventApplyEdit                               // the server asks for Edit to be applied: answer by Reply
	EventInlayHintsRefresh                       // the server's inlay hints changed: ask again
	EventTokensRefresh                           // its semantic tokens did
	EventDiagnosticsRefresh                      // the diagnostics it gives when asked did
	EventProgress                                // what it is doing (Progress), or its log while watched, changed
	EventMessage                                 // it says Message: an error or a warning
	EventQuestion                                // it asks Message, and waits for Choose
	EventShow                                    // it wants Show shown, and waits for Done
)

// Event is one report from a running service.
type Event struct {
	Kind        EventKind
	Diagnostics Diagnostics
	Err         error
	Attempt     int    // the restart that follows (1: the first)
	Offers      Offers // of the server that is ready
	Edit        WorkspaceEdit
	Reply       func(applied bool, reason string) // once; an unanswered request fails after a while
	Message     ServerMessage
	Show        Show
}

// ErrStopped is what requests get once the service gave up or was stopped;
// errExited is a server that ended without a word.
var (
	ErrStopped = errors.New("language server stopped")
	errExited  = errors.New("language server exited")
)

// maxRestarts bounds how often a crashed server is started again.
const maxRestarts = 3

const flushTimeout = 30 * time.Second

// document is the latest snapshot of a shown document the loop has handed
// over: copied out under the lock, as text is immutable and copying it is
// a pointer copy.
type document struct {
	uri      string
	language string
	text     buffer.Text
	version  int32
	reopen   uint64 // the close since the server last opened this document
	save     bool   // a save landed since the last sync
	lent     bool   // no editor has it open (lend)
	guest    bool   // another service's, which this one is beside
}

// syncedDocument is what the server has: the text it was last told.
type syncedDocument struct {
	language string
	text     buffer.Text
	version  int32
	reopen   uint64
}

// Service owns the lifecycle and serialized text sync for one workspace and
// language. Its methods take snapshots and return at once; Run (one
// goroutine) does the work: it starts the server, keeps the server's
// documents current with the latest snapshots and restarts a crashed server
// with a growing delay, at most maxRestarts times.
type Service struct {
	command    string
	args       []string
	settings   []byte         // the server's settings as JSON, for its configuration requests
	init       []byte         // its initialization options as JSON (nil: none)
	sections   bool           // it asks for its settings by section
	extensions []string       // the files a plugin of it answers for
	only       []lang.Feature // what it is asked for (nil: all it offers)
	fixAll     string         // the kind of action that fixes all it can in a document
	watching   []string       // files it is told of without asking
	absent     bool           // it has no server: only those beside it answer
	root       string
	factory    Factory
	flushLimit time.Duration // maximum time for one document sync flush
	// healthyRun is how long a session must have served for its crash to
	// start a fresh count of restarts.
	healthyRun time.Duration

	mu        sync.Mutex
	beside    []companion // the services that answer for the documents too (beside.go); replaced, never changed in place
	formatter *Service    // the one of them that formats (nil: this one)
	docs      map[string]document
	reopens   map[string]uint64 // close/reopen generations not yet sent to the server
	reopenSeq uint64
	synced    map[string]int32 // the version the server has, by URI
	client    *client
	watches   *Watches       // the files the running server wants to hear of (watch.go)
	changes   [][]FileChange // those that changed, not sent yet
	toldOf    uint64         // how many times FilesChanged was told of some
	told      uint64         // and how many of those the server has heard, or is past hearing
	changed   chan struct{}  // closed and replaced whenever synced or client changes
	wake      chan struct{}  // a snapshot changed: the loop looks again
	done      chan struct{}
	stopped   bool // Run returned

	operations []FileOperation // done by the user, not told yet (filemoves.go)
	repull     bool            // every open document's diagnostics are to be asked for
	works      []Progress      // what the server is doing (says.go)
	idleSince  time.Time       // it started, or the last of them ended
	rested     bool            // it did nothing for restsAfter since it started
	restsAfter time.Duration
	newsAt     time.Time // when that was last told of
	newsWaits  bool      // it will be again
	log        []LogLine
	logWatched bool
}

// NewService returns a service for root that runs server (its settings are
// what the server is configured with when it asks).
func NewService(server Server, root string, factory Factory) *Service {
	if factory == nil {
		factory = StartProcess
	}
	var settings []byte
	if len(server.Settings) > 0 {
		settings, _ = protocol.Marshal(forRoot(server.Settings, root)) // a map of JSON values: it marshals
	}
	var options []byte
	if len(server.Init) > 0 {
		options, _ = protocol.Marshal(server.Init)
	}
	return &Service{
		init: options, sections: server.Sections, extensions: server.Extensions,
		only: server.For, fixAll: server.FixAll, watching: server.Watch,
		command: normalizeCommand(server.Command), args: append([]string(nil), server.Args...), settings: settings, root: root, factory: factory,
		docs: map[string]document{}, reopens: map[string]uint64{}, synced: map[string]int32{}, changed: make(chan struct{}), wake: make(chan struct{}, 1), done: make(chan struct{}),
		restsAfter: restsAfter, healthyRun: healthyRun, flushLimit: flushTimeout,
	}
}

// Sync hands over the document's text at version. The first Sync opens it;
// a close/reopen or a lower version reopens it; increasing versions coalesce
// to the latest snapshot and one change. Repeating the same snapshot is a no-op.
func (s *Service) Sync(uri, language string, text buffer.Text, version int32) {
	s.sync(uri, language, text, version, false)
	for _, c := range s.companions() {
		c.sync(uri, language, text, version, true)
	}
}

func (s *Service) sync(uri, language string, text buffer.Text, version int32, guest bool) {
	s.mu.Lock()
	d := s.docs[uri]
	if d.lent { // an editor's own now, whatever the text lent
		d.lent = false
		s.reopenSeq++
		s.reopens[uri] = s.reopenSeq
	}
	d.uri, d.language, d.text, d.version, d.reopen = uri, language, text, version, s.reopens[uri]
	d.guest = guest
	s.docs[uri] = d
	s.mu.Unlock()
	s.wakeWorker()
}

// Saved notes that the document's latest text was written to disk; the
// server is told once it has that text.
func (s *Service) Saved(uri string) {
	s.saved(uri)
	for _, c := range s.companions() {
		c.saved(uri)
	}
}

func (s *Service) saved(uri string) {
	s.mu.Lock()
	if d, ok := s.docs[uri]; ok {
		d.save = true
		s.docs[uri] = d
	}
	s.mu.Unlock()
	s.wakeWorker()
}

// Close ends the sync of a document no editor shows; the server is told
// unless it is stopped. A later Sync opens it again.
func (s *Service) Close(uri string) {
	s.close(uri)
	for _, c := range s.companions() {
		c.close(uri)
	}
}

func (s *Service) close(uri string) {
	s.mu.Lock()
	s.reopenSeq++
	s.reopens[uri] = s.reopenSeq
	delete(s.docs, uri)
	s.mu.Unlock()
	s.wakeWorker()
}

// Done is closed once Run has returned.
func (s *Service) Done() <-chan struct{} { return s.done }

// Run serves until ctx is done, shutting the server down by the protocol,
// and reports what happens through emit (from this goroutine and the
// connection's; emit must be safe for that).
func (s *Service) Run(ctx context.Context, emit func(Event)) {
	defer close(s.done)
	if s.absent {
		<-ctx.Done()
		return
	}
	defer func() {
		s.mu.Lock()
		s.stopped, s.client = true, nil
		s.signalLocked()
		s.mu.Unlock()
	}()
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return
		}
		proc, err := s.factory(s.command, append([]string(nil), s.args...), s.root)
		if err != nil {
			if isMissingExecutable(err) {
				emit(Event{Kind: EventUnavailable, Err: err})
				return
			}
			if attempt >= maxRestarts {
				emit(Event{Kind: EventFailed, Err: err, Attempt: attempt})
				return
			}
			emit(Event{Kind: EventRestarting, Err: err, Attempt: attempt + 1})
			if !waitBackoff(ctx, attempt) {
				return
			}
			continue
		}
		started := time.Now()
		ready, err := s.session(ctx, proc, emit)
		if ctx.Err() != nil {
			return
		}
		s.note(SeverityError, fmt.Sprintf("Stopped: %v", err), emit)
		if ready && time.Since(started) >= s.healthyRun {
			attempt = 0 // it served well: a crash after a good while is a fresh start
		}
		if attempt >= maxRestarts {
			emit(Event{Kind: EventFailed, Err: err, Attempt: attempt})
			return
		}
		emit(Event{Kind: EventRestarting, Err: err, Attempt: attempt + 1})
		if !waitBackoff(ctx, attempt) {
			return
		}
	}
}

// session runs one server until it exits or ctx is done, keeping its
// documents current. It returns whether the server got ready, and the
// error that ended it (nil on shutdown).
func (s *Service) session(ctx context.Context, proc Process, emit func(Event)) (ready bool, err error) {
	wait := make(chan error, 1)
	go func() { wait <- proc.Wait() }()
	stream := ownStream{Stream: saysStream{Stream: jsonrpc2.NewStream(proc),
		progress: func(params []byte) { s.progressed(params, emit) }, log: func(params []byte) { s.logged(params, emit) }}}
	var c *client
	connected := make(chan struct{})
	if s.partner() != nil {
		relaying, cancel := context.WithCancel(context.WithoutCancel(ctx))
		defer cancel()
		stream.ask = func(params []byte) {
			go func() {
				<-connected // c, made below, reads the stream before it is assigned
				s.relay(relaying, c, params)
			}()
		}
	}
	c = newClient(stream, s.root, s.settings, func(d Diagnostics) { emit(Event{Kind: EventDiagnostics, Diagnostics: d}) })
	c.options, c.sections, c.extensions, c.only = s.init, s.sections, s.extensions, s.only
	c.movesFiles = strings.TrimSuffix(filepath.Base(s.command), ".exe") == goplsName
	c.onMessage = func(params *protocol.ShowMessageParams) { s.showMessage(params, emit) }
	c.emit, c.repull = emit, s.askDiagnosticsAgain
	close(connected)
	c.onApplyEdit = applyEditHandler(emit)
	c.onInlayRefresh = func() { emit(Event{Kind: EventInlayHintsRefresh}) }
	s.startWatches(c)
	// stop ends the session's connection and process, however it ended.
	stop := func() {
		c.close()
		_ = proc.Kill()
		_ = proc.Close()
		waitProcess(wait)
		s.clearClient(c)
	}
	if err := c.initialize(ctx); err != nil {
		stop()
		return false, err
	}
	s.mu.Lock()
	s.client, s.idleSince, s.rested = c, time.Now(), false
	clear(s.synced)
	s.signalLocked()
	s.mu.Unlock()
	s.note(SeverityInformation, "Started "+s.command, emit)
	emit(Event{Kind: EventReady, Offers: c.offers})
	// Syncing is not cut short by ctx (a write cancelled midway would end
	// the session without the shutdown handshake): the loop below sees ctx
	// end between flushes, and a write that hangs past quitGrace after it
	// ends with the process.
	work := context.WithoutCancel(ctx)
	quit := make(chan struct{})
	defer close(quit)
	go func() {
		select {
		case <-quit:
			return
		case <-ctx.Done():
		}
		timer := time.NewTimer(quitGrace)
		defer timer.Stop()
		select {
		case <-quit:
		case <-timer.C:
			_ = proc.Kill()
		}
	}()
	opened := map[string]*syncedDocument{}
	if err := s.flush(work, proc, c, opened); err != nil { // what the last session had, if it had anything
		stop()
		return true, err
	}
	for {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			c.shutdown(shutdownCtx)
			cancel()
			_ = proc.Close()
			if !waitProcess(wait) {
				_ = proc.Kill()
				waitProcess(wait)
			}
			s.clearClient(c)
			return true, nil
		case err := <-wait:
			if err == nil {
				err = errExited
			}
			// The process is gone, but what it wrote last may still be on
			// its way through the pipe: let the reader take it to EOF.
			drain(c, drainGrace)
			wait <- err // stop waits for the process again
			stop()
			return true, err
		case <-c.conn.Done():
			err := c.conn.Err()
			if err == nil {
				err = io.EOF
			}
			stop()
			return true, err
		case <-s.wake:
			if err := s.flush(work, proc, c, opened); err != nil {
				stop()
				return true, err
			}
		}
	}
}

// drain waits, at most grace, for c's connection to read to its end.
func drain(c *client, grace time.Duration) {
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-c.conn.Done():
	case <-timer.C:
	}
}

// flush brings the server's documents in line with the latest snapshots,
// killing the server if one flush cannot finish before its deadline.
func (s *Service) flush(ctx context.Context, proc Process, c *client, opened map[string]*syncedDocument) error {
	limit := s.flushLimit
	if limit <= 0 {
		limit = flushTimeout
	}
	flushCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	killed := make(chan struct{})
	stopKill := context.AfterFunc(flushCtx, func() {
		_ = proc.Kill()
		close(killed)
	})
	asks, err := s.flushDocuments(flushCtx, c, opened)
	if err == nil {
		var told bool
		if told, err = s.flushFiles(flushCtx, c); told || s.takeRepull() { // what it says of the open ones may differ now
			asks = asks[:0]
			for uri, d := range opened {
				asks = append(asks, pullAsk{uri: uri, version: d.version})
			}
		}
	}
	if err == nil {
		err = s.flushOperations(flushCtx, c)
	}
	if !stopKill() {
		<-killed // don't return while the deadline kill can still race with teardown
	}
	if err := flushCtx.Err(); err != nil {
		return err
	}
	if err == nil && c.documentPull {
		for _, ask := range asks { // what each changed document's text has now
			if stop := c.pulling[ask.uri]; stop != nil {
				stop() // of a text that is gone
			}
			asking, stop := context.WithCancel(ctx)
			c.pulling[ask.uri] = stop
			go func() {
				defer stop()
				c.pullDocument(asking, ask)
			}()
		}
	}
	return err
}

// flushDocuments brings the server's documents in line with the latest snapshots:
// opens new ones, sends each changed one the change from what the server
// had (the whole text for a server without incremental sync), tells it of
// saves, and closes the documents no longer shown. It returns at the first
// failure, which ends the session.
func (s *Service) flushDocuments(ctx context.Context, c *client, opened map[string]*syncedDocument) ([]pullAsk, error) {
	var asks []pullAsk
	s.mu.Lock()
	docs := make([]document, 0, len(s.docs))
	for _, d := range s.docs {
		docs = append(docs, d)
	}
	reopens := make(map[string]uint64, len(s.reopens))
	for uri, generation := range s.reopens {
		reopens[uri] = generation
	}
	s.mu.Unlock()
	sort.Slice(docs, func(i, j int) bool { return docs[i].uri < docs[j].uri })
	shown := make(map[string]bool, len(docs))
	for _, d := range docs {
		shown[d.uri] = true
		old := opened[d.uri]
		if old == nil {
			if err := c.didOpen(ctx, d.uri, d.language, d.text.String(), d.version); err != nil {
				return asks, err
			}
			opened[d.uri] = &syncedDocument{language: d.language, text: d.text, version: d.version}
			s.clearReopen(d.uri, d.reopen)
			s.markSynced(d.uri, d.version)
			asks = append(asks, pullAsk{uri: d.uri, version: d.version})
		} else if d.reopen != old.reopen || d.version < old.version {
			if err := c.didClose(ctx, d.uri); err != nil {
				return asks, err
			}
			if err := c.didOpen(ctx, d.uri, d.language, d.text.String(), d.version); err != nil {
				return asks, err
			}
			old.language, old.text, old.version, old.reopen = d.language, d.text, d.version, 0
			s.clearReopen(d.uri, d.reopen)
			s.markSynced(d.uri, d.version)
			asks = append(asks, pullAsk{uri: d.uri, version: d.version})
		} else if old.version != d.version {
			if c.incremental {
				change, _ := ChangeBetween(old.text, d.text)
				if err := c.didChange(ctx, d.uri, d.version, change, d.text.String()); err != nil {
					return asks, err
				}
			} else if err := c.didChange(ctx, d.uri, d.version, Change{}, d.text.String()); err != nil {
				return asks, err
			}
			old.text, old.version = d.text, d.version
			s.markSynced(d.uri, d.version)
			asks = append(asks, pullAsk{uri: d.uri, version: d.version})
		}
		if d.save {
			if err := c.didSave(ctx, d.uri); err != nil {
				return asks, err
			}
			s.mu.Lock()
			if cur, ok := s.docs[d.uri]; ok {
				cur.save = false
				s.docs[d.uri] = cur
			}
			s.mu.Unlock()
		}
	}
	closed := make([]string, 0)
	for uri := range opened {
		if !shown[uri] {
			closed = append(closed, uri)
		}
	}
	sort.Strings(closed)
	for _, uri := range closed {
		if err := c.didClose(ctx, uri); err != nil {
			return asks, err
		}
		delete(opened, uri)
		s.clearReopen(uri, reopens[uri])
		s.mu.Lock()
		delete(s.synced, uri)
		s.signalLocked()
		s.mu.Unlock()
	}
	for uri, generation := range reopens {
		if !shown[uri] {
			s.clearReopen(uri, generation)
		}
	}
	return asks, nil
}

// SemanticTokens returns the server's tokens for r in the document, after it
// has synced version of it (so the answer is about that text). It waits for
// the sync, and for a server that is starting, until ctx is done.
func (s *Service) SemanticTokens(ctx context.Context, uri string, r Range, version int32) ([]Token, error) {
	return joined(ctx, s, lang.SemanticTokens, func(t Token) Range { return t.Range }, func(ctx context.Context, s *Service) ([]Token, error) {
		c, err := s.whenSynced(ctx, uri, version)
		if err != nil {
			return nil, err
		}
		return c.semanticTokens(ctx, uri, r)
	})
}

// whenSynced is the running server's client once it has synced version of
// the document and has heard of the files changed before the request
// (FilesChanged), so its answer is about those texts; it waits for that,
// and for a server that is starting, until ctx is done.
func (s *Service) whenSynced(ctx context.Context, uri string, version int32) (*client, error) {
	s.mu.Lock()
	files := s.toldOf
	s.mu.Unlock()
	for {
		s.mu.Lock()
		c, synced, stopped, changed := s.client, s.synced[uri], s.stopped, s.changed
		heard := s.told >= files
		s.mu.Unlock()
		if s.absent {
			return nil, ErrAbsent
		}
		if stopped {
			return nil, ErrStopped
		}
		if c != nil && synced >= version && heard {
			return c, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

// markSynced records the version the server has, so requests for it go
// through.
func (s *Service) markSynced(uri string, version int32) {
	s.mu.Lock()
	s.synced[uri] = version
	s.signalLocked()
	s.mu.Unlock()
}

func (s *Service) clearClient(c *client) {
	s.mu.Lock()
	if s.client == c {
		s.client, s.watches, s.changes, s.told = nil, nil, nil, s.toldOf
		s.operations, s.works = nil, nil
		clear(s.synced)
		s.signalLocked()
	}
	s.mu.Unlock()
}

// signalLocked wakes what waits for the server's state.
func (s *Service) signalLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *Service) wakeWorker() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// clearReopen forgets a close once the server's state covers it. If a newer
// close raced with the flush, it stays pending for the next one.
func (s *Service) clearReopen(uri string, generation uint64) {
	if generation == 0 {
		return
	}
	s.mu.Lock()
	if s.reopens[uri] == generation {
		delete(s.reopens, uri)
		if d, ok := s.docs[uri]; ok && d.reopen == generation {
			d.reopen = 0
			s.docs[uri] = d
		}
	}
	s.mu.Unlock()
}

// waitBackoff waits before restart attempt+1, growing with each; false when
// ctx ended first.
func waitBackoff(ctx context.Context, attempt int) bool {
	timer := time.NewTimer(restartDelay << min(attempt, 4))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// quitGrace is how long a session may take to end once its context is
// done: the shutdown handshake and the process's exit, with room to spare.
const quitGrace = shutdownTimeout + 3*time.Second

// drainGrace bounds how long an exited server's last messages are read.
const drainGrace = time.Second

// healthyRun is how long a session must serve before a crash of it starts
// a fresh count of restarts.
const healthyRun = time.Minute

// restartDelay is the first wait before a crashed server is started again.
const restartDelay = 250 * time.Millisecond

func waitProcess(wait <-chan error) bool { return waitProcessWithin(wait, 2*time.Second) }

func waitProcessWithin(wait <-chan error, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-wait:
		_ = err // how a server being stopped exited says nothing more
		return true
	case <-timer.C:
		return false
	}
}
