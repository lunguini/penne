package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
)

// tokensDelay is how long after the last edit or scroll the visible range's
// semantic tokens are asked for (the server needs the synced text first).
const tokensDelay = 250 * time.Millisecond

// languageService is one running language server: a service per language
// for the workspace, started when a file of that language is first shown.
type languageService struct {
	lang     string
	server   lsp.Server
	service  *lsp.Service
	cancel   context.CancelFunc
	noTokens bool // it does not serve tokens for ranges: stop asking
}

// languageState is the session's language servers, the languages given up
// on (said once), and the pending semantic-token request.
type languageState struct {
	services map[string]*languageService
	missing  map[string]bool        // no server installed: one notice, no retries
	failed   map[string]bool        // crashed too often: one notice, no retries
	docs     map[string]languageDoc // the documents the servers have open, by path
	tokens   *flatte.Scope          // the debounce before the next token request
	wanted   string                 // what that request is for: the debounce restarts only when this changes
	events   chan languageReport    // set while a snapshot drains events itself
	frozen   bool                   // a snapshot has what it waited for: nothing syncs again
}

// languageDoc is a document a server has open: the file shown, as the
// language it was opened as.
type languageDoc struct {
	file *openFile
	lang string
}

// languageServerFor is the server for a language: the user's table first,
// then the built-in one, found on PATH or the usual Go bin directories.
func (s *State) languageServerFor(lang string) (lsp.Server, bool) {
	if c, ok := s.settings.cfg.LanguageServers[lang]; ok && strings.TrimSpace(c.Command) != "" {
		return lsp.Server{Command: strings.TrimSpace(c.Command), Args: c.Args, Settings: c.Settings}, true
	}
	return s.deps.lspServer(lang)
}

// languageServiceFor is the running service for a language, starting it the
// first time; nil when there is none to run.
func (s *State) languageServiceFor(lang string, fx flatte.Effects[State]) *languageService {
	if s.servers.services == nil {
		s.servers.services = map[string]*languageService{}
	}
	if svc := s.servers.services[lang]; svc != nil {
		return svc
	}
	if s.servers.missing[lang] || s.servers.failed[lang] {
		return nil
	}
	server, ok := s.languageServerFor(lang)
	if !ok {
		return nil // nothing to run for the language, nothing to say
	}
	if path, found := s.deps.lspFind(server.Command); found {
		server.Command = path
	} else {
		if s.servers.missing == nil {
			s.servers.missing = map[string]bool{}
		}
		s.servers.missing[lang] = true
		s.notice = fmt.Sprintf("%s language server (%s) not found: diagnostics and semantic colors are off", syntax.DisplayName(lang), server.Command)
		return nil
	}
	ctx, cancel := context.WithCancel(fx.Ctx())
	svc := &languageService{lang: lang, server: server, cancel: cancel}
	svc.service = lsp.NewService(server, s.rootAbs(), s.deps.lspFactory)
	s.servers.services[lang] = svc
	go svc.service.Run(ctx, s.languageEmit(lang, fx))
	return svc
}

// languageEmit is how a service reports back: a named update on the loop
// (the loop's own Stream would do, but its source runs to shutdown, which
// the test harness's Settle would wait on), or, while a snapshot drains
// events itself, the channel it reads.
func (s *State) languageEmit(lang string, fx flatte.Effects[State]) func(lsp.Event) {
	if s.servers.events != nil {
		ch := s.servers.events
		return func(e lsp.Event) {
			select {
			case ch <- languageReport{lang: lang, event: e}:
			default: // the snapshot stopped reading
			}
		}
	}
	return func(e lsp.Event) {
		fx.Send(flatte.Named("lsp."+lang, func(s *State) {
			if e.Kind == lsp.EventApplyEdit {
				s.applyEditRequest(e, fx) // a command's edit (quickfix.go)
				return
			}
			s.languageEvent(lang, e)
			s.languageTokensLater(fx)
		}))
	}
}

// stopLanguageServers ends every service and waits, bounded, for their
// protocol shutdown; it is the app's OnExit.
func (s *State) stopLanguageServers() {
	services := s.cancelLanguageServers()
	deadline := time.NewTimer(stopWait)
	defer deadline.Stop()
	for _, svc := range services {
		select {
		case <-svc.service.Done():
		case <-deadline.C:
			return // a server that will not go is not worth holding the quit for
		}
	}
}

// cancelLanguageServers tells every service to end, without waiting: each
// shuts its server down by the protocol on its own goroutine. Their
// documents are forgotten (what they said stays on the files), so a later
// sync starts services for the workspace as it is then. It returns the
// services told.
func (s *State) cancelLanguageServers() []*languageService {
	s.stopLanguageTokens()
	services := make([]*languageService, 0, len(s.servers.services))
	for lang, svc := range s.servers.services {
		svc.cancel()
		services = append(services, svc)
		delete(s.servers.services, lang)
	}
	clear(s.servers.failed)
	clear(s.servers.docs)
	return services
}

// stopWait bounds how long quitting waits for the servers' shutdown.
const stopWait = 5 * time.Second

// syncLanguage keeps the servers' documents current with the tabs: a file
// a tab shows is opened or changed at its latest text, one no tab shows (or
// whose file is gone, or whose language changed) is closed; a changed text
// is handed over as a snapshot and the server is told the change off the
// loop. Nothing here waits on a server.
func (s *State) syncLanguage(fx flatte.Effects[State]) {
	if s.servers.frozen {
		return
	}
	shown := map[string]*openFile{}
	for i := range s.panes {
		for _, t := range s.panes[i].tabs {
			if t.terminal == nil && t.path != "" && !isPage(t.path) {
				if f := s.files[t.path]; f.ready() {
					shown[t.path] = f
				}
			}
		}
	}
	for path, doc := range s.servers.docs {
		if f := shown[path]; f == doc.file && f.lang == doc.lang {
			continue
		}
		if svc := s.servers.services[doc.lang]; svc != nil {
			svc.service.Close(s.fileURI(path))
		}
		forgetLanguage(doc.file)
		delete(s.servers.docs, path)
	}
	for path, f := range shown {
		svc := s.languageServiceFor(f.lang, fx)
		if svc == nil {
			continue
		}
		if s.servers.docs == nil {
			s.servers.docs = map[string]languageDoc{}
		}
		if _, open := s.servers.docs[path]; !open {
			forgetLanguage(f) // opened again: nothing from before applies
			s.servers.docs[path] = languageDoc{file: f, lang: f.lang}
		}
		s.syncLanguageText(svc, f)
	}
	s.languageTokensLater(fx)
}

// syncLanguageText hands the server f's text when it changed since the
// last version it was given.
func (s *State) syncLanguageText(svc *languageService, f *openFile) {
	if f.lspVersion == 0 || f.lspDocVersion != f.doc.Version() {
		f.lspVersion++
		f.lspDocVersion = f.doc.Version()
		svc.service.Sync(s.fileURI(f.path), f.lang, f.doc.Text(), f.lspVersion)
	}
}

// forgetLanguage drops what a server said about a file it no longer has.
func forgetLanguage(f *openFile) {
	f.lspVersion, f.lspDocVersion = 0, 0
	f.diagnostics, f.tokens = diagnostics{}, semanticTokens{}
}

// fileURI is the document URI the servers know a file by.
func (s *State) fileURI(path string) string { return uri.File(onDisk(s.root, path)).String() }

// languageSaved tells the server the file's latest text was written.
func (s *State) languageSaved(f *openFile) {
	if svc := s.servers.services[f.lang]; s.servers.docs[f.path].file == f && svc != nil {
		svc.service.Saved(s.fileURI(f.path))
	}
}

// languageFile is the open file a server's URI names.
func (s *State) languageFile(u string) *openFile {
	for path, doc := range s.servers.docs {
		if s.fileURI(path) == u {
			return doc.file
		}
	}
	return nil
}

// languageEvent applies what a service reported. A missing server or one
// that gave up is said once, quietly; a restart is not worth a word until
// it fails.
func (s *State) languageEvent(lang string, e lsp.Event) {
	switch e.Kind {
	case lsp.EventUnavailable:
		s.languageDropped(lang)
		if s.servers.missing == nil {
			s.servers.missing = map[string]bool{}
		}
		if !s.servers.missing[lang] {
			s.servers.missing[lang] = true
			s.notice = fmt.Sprintf("%s language server not found (%v): diagnostics and semantic colors are off", syntax.DisplayName(lang), e.Err)
		}
	case lsp.EventFailed:
		s.languageDropped(lang)
		if s.servers.failed == nil {
			s.servers.failed = map[string]bool{}
		}
		if !s.servers.failed[lang] {
			s.servers.failed[lang] = true
			s.notice = fmt.Sprintf("%s language server stopped: %v", syntax.DisplayName(lang), e.Err)
		}
	case lsp.EventDiagnostics:
		s.languageDiagnostics(e.Diagnostics)
	}
}

// languageDropped forgets a language's server and what it said; nothing
// restarts it this session.
func (s *State) languageDropped(lang string) {
	delete(s.servers.services, lang)
	for path, doc := range s.servers.docs {
		if doc.lang == lang {
			forgetLanguage(doc.file)
			delete(s.servers.docs, path)
		}
	}
}

// languageDiagnostics shows what the server published, only for the text it
// was computed for: diagnostics of an older version are dropped, as the
// next publish covers the newer text.
func (s *State) languageDiagnostics(d lsp.Diagnostics) {
	f := s.languageFile(d.URI)
	if f == nil {
		return
	}
	if d.Version != nil && *d.Version != f.lspVersion {
		return
	}
	if s.diagnosticHover.file == f {
		s.stopDiagnosticHover()
	}
	f.diagnostics.set(d.Items, f.doc.Text(), f.lspVersion)
}

// languageTokensLater (re)starts the wait for the visible ranges' semantic
// tokens, when a shown file has lines in view the server has not answered
// for. Only a change in what is wanted (an edit, a scroll, another file)
// starts the wait again: the pointer moving or a frame laid out does not,
// or a steady stream of them would hold the tokens off.
func (s *State) languageTokensLater(fx flatte.Effects[State]) {
	var wanted strings.Builder
	for i := range s.panes {
		v := s.paneView(i)
		if v.pane.terminal() != nil || !v.file.ready() {
			continue
		}
		if r, ok := s.tokensWanted(v); ok {
			fmt.Fprintf(&wanted, "%s@%d:%v;", v.file.path, v.file.lspVersion, r)
		}
	}
	if wanted.Len() == 0 {
		return
	}
	if s.servers.tokens != nil && s.servers.wanted == wanted.String() {
		return // the wait under way is for this already
	}
	s.stopLanguageTokens()
	s.servers.wanted = wanted.String()
	scope := flatte.NewScope(fx, "lsp.tokens")
	s.servers.tokens = scope
	_ = flatte.ScopeEvery(scope, fx, tokensDelay, func(s *State, _ time.Time) {
		if s.servers.tokens != scope {
			return
		}
		s.stopLanguageTokens()
		s.languageTokens(fx)
	})
}

func (s *State) stopLanguageTokens() {
	if s.servers.tokens != nil {
		s.servers.tokens.Cancel()
		s.servers.tokens = nil
	}
	s.servers.wanted = ""
}

// tokensWanted is the range the pane shows that has no tokens for the file's
// text, as the server is asked for it (ok is false when all of it is
// covered, a request is out, or the server gives none).
func (s *State) tokensWanted(v paneView) (lsp.Range, bool) {
	f := v.file.openFile
	svc := s.servers.services[f.lang]
	if f.lspVersion == 0 || svc == nil || svc.noTokens || f.tokens.pending {
		return lsp.Range{}, false
	}
	first, end := s.tokenLines(v)
	if _, ok := f.tokens.uncovered(first, end); !ok {
		return lsp.Range{}, false
	}
	return lsp.Range{
		Start: lsp.Position{Line: uint32(first)},
		End:   lsp.PositionIn(linesOf(f.doc.Text(), first, end), end-1-first, len(f.doc.Line(end-1))),
	}, true
}

// linesOf is the text's lines [first, end) as a slice, for LSP positions.
func linesOf(text buffer.Text, first, end int) []string {
	out := make([]string, 0, end-first)
	for i := first; i < end; i++ {
		out = append(out, text.Line(i))
	}
	return out
}

// unlaidRows is how many lines a pane is taken to show before its first
// frame (the offscreen snapshot asks for tokens before it lays out).
const unlaidRows = 120

// tokenLines is the range of file lines [first, end) a pane shows, the
// lines its folds hide included (paneView.visibleLines counts the pane's
// rows in visible lines).
func (s *State) tokenLines(v paneView) (first, end int) {
	first = v.pane.scroll
	if v.softWrap() {
		first = v.top().line
	}
	rows := v.rows
	if rows <= 0 {
		rows = unlaidRows
	}
	lines := v.visibleLines(first, rows)
	if len(lines) == 0 {
		return first, first
	}
	return lines[0], lines[len(lines)-1] + 1
}

// languageTokens asks the server for each shown file's uncovered range, as
// Latest work per file: a newer request supersedes an older one.
func (s *State) languageTokens(fx flatte.Effects[State]) {
	for i := range s.panes {
		v := s.paneView(i)
		if v.pane.terminal() != nil || !v.file.ready() {
			continue
		}
		f := v.file.openFile
		r, ok := s.tokensWanted(v)
		if !ok {
			continue
		}
		svc := s.servers.services[f.lang]
		first, end := s.tokenLines(v)
		f.tokens.pending = true
		u, version := s.fileURI(f.path), f.lspVersion
		flatte.Latest(fx, "lsp.tokens."+f.path,
			func(ctx context.Context) ([]lsp.Token, error) { return svc.service.SemanticTokens(ctx, u, r, version) },
			func(s *State, tokens []lsp.Token, err error) {
				s.languageTokensFor(svc, f, version, first, end, tokens, err)
			})
	}
}

// languageTokensFor shows what came back for lines [first, end) of the
// version it was asked for.
func (s *State) languageTokensFor(svc *languageService, f *openFile, version int32, first, end int, tokens []lsp.Token, err error) {
	if s.files[f.path] != f {
		return // closed since
	}
	f.tokens.pending = false
	switch {
	case errors.Is(err, lsp.ErrSemanticTokensUnsupported):
		svc.noTokens = true
		return
	case err != nil:
		return // the server went away or the request was cancelled; the range stays wanted
	case f.lspVersion != version:
		return // typed since; a newer request follows
	}
	f.tokens.merge(tokens, f.doc.Text(), first, end, version)
}

// languageTokensNow is languageTokens without the loop's async: a snapshot
// asks and applies directly.
func (s *State) languageTokensNow(ctx context.Context) {
	for i := range s.panes {
		v := s.paneView(i)
		if v.pane.terminal() != nil || !v.file.ready() {
			continue
		}
		f := v.file.openFile
		r, ok := s.tokensWanted(v)
		if !ok {
			continue
		}
		svc := s.servers.services[f.lang]
		first, end := s.tokenLines(v)
		tokens, err := svc.service.SemanticTokens(ctx, s.fileURI(f.path), r, f.lspVersion)
		if err != nil {
			if errors.Is(err, lsp.ErrSemanticTokensUnsupported) {
				svc.noTokens = true
			}
			continue
		}
		f.tokens.merge(tokens, f.doc.Text(), first, end, f.lspVersion)
	}
}

// LanguageSnapshot runs the language servers of the files the panes show
// until their diagnostics and the visible semantic tokens have landed, or
// ctx is done; the servers stop when it returns. It is for the offscreen
// snapshot, which renders one frame without a loop: what the servers said
// stays, and nothing syncs with a server after it.
func (s *State) LanguageSnapshot(ctx context.Context) error {
	s.servers.events = make(chan languageReport, 256)
	defer func() {
		s.stopLanguageServers()
		s.servers.events = nil
		s.servers.frozen = true
	}()
	s.syncLanguage(flatte.Effects[State]{})
	published := map[string]bool{}
	for {
		waiting := false
		for path := range s.servers.docs {
			waiting = waiting || !published[s.fileURI(path)]
		}
		if !waiting {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case r := <-s.servers.events:
			s.languageEvent(r.lang, r.event) // a server that is missing or failed drops its documents
			if r.event.Kind == lsp.EventDiagnostics {
				published[r.event.Diagnostics.URI] = true
			}
		}
	}
	s.languageTokensNow(ctx)
	s.quickFixesNow(ctx) // when the snapshot shows them
	s.problemsNow()
	return nil
}

// languageReport is a service's event, as a snapshot reads it.
type languageReport struct {
	lang  string
	event lsp.Event
}
