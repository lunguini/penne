package lsp

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
)

// What a server says of itself: the work it does (progress), messages and
// questions for the user, documents it wants shown, and its log. Progress
// and the log are read in the order they are sent, from the stream
// (saysStream): the protocol's handler runs messages beside each other, and
// an end before its beginning would leave work going on for ever.

// Progress is work a server does.
type Progress struct {
	Title, Message string
	Percent        int // -1: not known
	Since          time.Time
	token          string
}

// ServerMessage is what a server says or asks (EventMessage, EventQuestion).
type ServerMessage struct {
	Severity Severity
	Text     string
	Actions  []string
	Choose   func(action string) // the answer, once ("": none of them)
}

// Show is a document or an address a server wants shown (EventShow).
type Show struct {
	URI      string
	External bool   // in the browser, or the program for it
	Range    *Range // what to select
	Done     func(shown bool)
}

// LogLine is a line of a server's log.
type LogLine struct {
	At       time.Time
	Severity Severity // SeverityHint: a log message
	Text     string
}

const (
	maxProgress   = 64                     // the works kept of one server
	progressEvery = 100 * time.Millisecond // between two events about them
	maxLog        = 1000                   // the lines of a log kept
	maxLogText    = 8 << 10                // and the bytes of one
	showTimeout   = 10 * time.Second
)

func saysCapabilities(cs *protocol.ClientCapabilities) {
	yes := boolPointer(true)
	cs.Window = &protocol.WindowClientCapabilities{
		WorkDoneProgress: yes,
		ShowMessage:      &protocol.ShowMessageRequestClientCapabilities{},
		ShowDocument:     &protocol.ShowDocumentClientCapabilities{Support: true},
	}
	cs.Workspace.SemanticTokens = &protocol.SemanticTokensWorkspaceClientCapabilities{RefreshSupport: yes}
	cs.Workspace.Diagnostics = &protocol.DiagnosticWorkspaceClientCapabilities{RefreshSupport: yes}
}

// says is where what a session's server says goes.
type says struct {
	emit   func(Event)
	repull func() // its diagnostics changed: every open document's are asked for again
}

// saysStream takes the notifications of progress and the log out of a
// connection.
type saysStream struct {
	jsonrpc2.Stream
	progress, log func(params []byte)
}

func (r saysStream) Read(ctx context.Context) (jsonrpc2.Message, int64, error) {
	for {
		m, n, err := r.Stream.Read(ctx)
		if note, ok := m.(*jsonrpc2.Notification); ok && err == nil {
			switch note.Method() {
			case protocol.MethodProgress:
				r.progress(note.Params())
				continue
			case protocol.MethodWindowLogMessage:
				r.log(note.Params())
				continue
			}
		}
		return m, n, err
	}
}

// WorkDoneProgressCreate agrees to a server telling of its work.
func (c *client) WorkDoneProgressCreate(context.Context, *protocol.WorkDoneProgressCreateParams) error {
	return nil
}

// progressed takes one $/progress into what the server is doing.
func (s *Service) progressed(params []byte, emit func(Event)) {
	var p struct {
		Token json.RawMessage
		Value struct {
			Kind, Title string
			Message     *string
			Percentage  *float64
		}
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	token := string(p.Token)
	s.mu.Lock()
	i := slices.IndexFunc(s.works, func(w Progress) bool { return w.token == token })
	switch p.Value.Kind {
	case "begin":
		if s.restLocked(); i < 0 && len(s.works) < maxProgress {
			s.works = append(s.works, Progress{token: token, Percent: -1, Since: time.Now()})
			i = len(s.works) - 1
		}
	case "end":
		if i >= 0 {
			s.works, s.idleSince = slices.Delete(slices.Clone(s.works), i, i+1), time.Now()
		}
		s.mu.Unlock()
		s.news(emit)
		return
	case "report":
	default: // a partial result, or another's
		s.mu.Unlock()
		return
	}
	if i >= 0 {
		w := &s.works[i]
		w.Title = cmp.Or(p.Value.Title, w.Title)
		if p.Value.Message != nil {
			w.Message = *p.Value.Message
		}
		if p.Value.Percentage != nil {
			w.Percent = min(max(int(*p.Value.Percentage), 0), 100)
		}
	}
	s.mu.Unlock()
	s.news(emit)
}

// Progress is what the server is doing, the longest first.
func (s *Service) Progress() []Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.works)
}

// news emits an EventProgress, at most one each progressEvery: whoever hears
// it reads what is there then.
func (s *Service) news(emit func(Event)) {
	s.mu.Lock()
	wait := progressEvery - time.Since(s.newsAt)
	switch {
	case s.newsWaits:
		s.mu.Unlock()
		return
	case wait > 0:
		s.newsWaits = true
		s.mu.Unlock()
		time.AfterFunc(wait, func() {
			s.mu.Lock()
			s.newsWaits, s.newsAt = false, time.Now()
			s.mu.Unlock()
			emit(Event{Kind: EventProgress})
		})
		return
	}
	s.newsAt = time.Now()
	s.mu.Unlock()
	emit(Event{Kind: EventProgress})
}

// logged takes a window/logMessage.
func (s *Service) logged(params []byte, emit func(Event)) {
	var p struct {
		Type    uint32
		Message string
	}
	if json.Unmarshal(params, &p) == nil {
		s.note(severityOf(protocol.MessageType(p.Type)), p.Message, emit)
	}
}

// note writes text into the server's log.
func (s *Service) note(severity Severity, text string, emit func(Event)) {
	if len(text) > maxLogText {
		text = strings.ToValidUTF8(text[:maxLogText], "") + "…"
	}
	s.mu.Lock()
	if len(s.log) >= 2*maxLog {
		s.log = slices.Clone(s.log[len(s.log)-maxLog:])
	}
	s.log = append(s.log, LogLine{At: time.Now(), Severity: severity, Text: strings.TrimRight(text, "\n")})
	watched := s.logWatched
	s.mu.Unlock()
	if watched {
		s.news(emit)
	}
}

// Log is the end of what the server wrote in its log, the oldest first, and
// when it started and stopped.
func (s *Service) Log() []LogLine {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.log[max(len(s.log)-maxLog, 0):])
}

// WatchLog has the log's new lines told of (EventProgress) while on: it is
// shown.
func (s *Service) WatchLog(on bool) {
	s.mu.Lock()
	s.logWatched = on
	s.mu.Unlock()
}

// severityOf is a message's type as a severity: a log or debug message is a
// hint.
func severityOf(t protocol.MessageType) Severity {
	if t < protocol.MessageTypeError || t > protocol.MessageTypeLog {
		return SeverityHint
	}
	return Severity(t)
}

// ShowMessage passes on a server's error or warning; the rest is for its log.
func (s *Service) showMessage(params *protocol.ShowMessageParams, emit func(Event)) {
	severity, text := severityOf(params.Type), strings.Clone(params.Message)
	s.note(severity, text, emit)
	if severity <= SeverityWarning {
		emit(Event{Kind: EventMessage, Message: ServerMessage{Severity: severity, Text: text}})
	}
}

func (c *client) ShowMessage(_ context.Context, params *protocol.ShowMessageParams) error {
	if c.onMessage != nil {
		c.onMessage(params)
	}
	return nil
}

// ShowMessageRequest asks the user what a server asks, for as long as it
// takes: until the server gives up or goes.
func (c *client) ShowMessageRequest(ctx context.Context, params *protocol.ShowMessageRequestParams) (*protocol.MessageActionItem, error) {
	if c.emit == nil {
		return nil, nil //nolint:nilnil // the protocol's null: nothing chosen
	}
	m := ServerMessage{Severity: severityOf(params.Type), Text: strings.Clone(params.Message)}
	for _, a := range params.Actions {
		m.Actions = append(m.Actions, strings.Clone(a.Title))
	}
	if len(m.Actions) == 0 { // nothing to choose: a message
		if c.onMessage != nil {
			c.onMessage(&protocol.ShowMessageParams{Type: params.Type, Message: m.Text})
		}
		return nil, nil //nolint:nilnil // as above
	}
	chosen := make(chan string, 1)
	m.Choose = func(action string) {
		select {
		case chosen <- action:
		default: // answered already
		}
	}
	c.emit(Event{Kind: EventQuestion, Message: m})
	select {
	case action := <-chosen:
		if action != "" {
			return &protocol.MessageActionItem{Title: action}, nil
		}
	case <-ctx.Done():
	case <-c.conn.Done():
	}
	return nil, nil //nolint:nilnil // as above
}

// ShowDocument has the app show what a server asks for.
func (c *client) ShowDocument(ctx context.Context, params *protocol.ShowDocumentParams) (*protocol.ShowDocumentResult, error) {
	if c.emit == nil {
		return &protocol.ShowDocumentResult{}, nil
	}
	done := make(chan bool, 1)
	show := Show{URI: strings.Clone(string(params.URI)), External: params.External != nil && *params.External, Done: func(shown bool) {
		select {
		case done <- shown:
		default:
		}
	}}
	if params.Selection != nil {
		r := rangeFrom(*params.Selection)
		show.Range = &r
	}
	c.emit(Event{Kind: EventShow, Show: show})
	timer := time.NewTimer(showTimeout)
	defer timer.Stop()
	select {
	case shown := <-done:
		return &protocol.ShowDocumentResult{Success: shown}, nil
	case <-ctx.Done():
	case <-timer.C:
	}
	return &protocol.ShowDocumentResult{}, nil
}

// SemanticTokensRefresh is the server saying its tokens changed.
func (c *client) SemanticTokensRefresh(context.Context) error {
	if c.emit != nil {
		c.emit(Event{Kind: EventTokensRefresh})
	}
	return nil
}

// DiagnosticRefresh is the server saying the diagnostics it gives when asked
// changed: they are asked for again.
func (c *client) DiagnosticRefresh(context.Context) error {
	if c.repull != nil {
		c.repull()
	}
	if c.emit != nil {
		c.emit(Event{Kind: EventDiagnosticsRefresh})
	}
	return nil
}
