package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lang"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lspinstall"
	"github.com/lunguini/penne/internal/syntax"
)

// tokensDelay is how long after the last edit or scroll the visible range's
// semantic tokens are asked for (the server needs the synced text first).
const tokensDelay = 250 * time.Millisecond

// languageService is one running language server: a service per workspace
// folder and language, started when a file of that language in that folder
// is first shown.
type languageService struct {
	key        serviceKey
	server     string // built-in program name, before PATH/managed resolution
	service    *lsp.Service
	cancel     context.CancelFunc
	offered    lsp.Offers          // what its server says it answers, once ready (offers)
	answered   bool                // it has said where a name leads: the project is read
	noTokens   bool                // it does not serve tokens for ranges: stop asking
	managed    *lspinstall.Install // Penne's own install it runs (nil: the user's or one on PATH)
	pending    bool                // that install is an update trying its first start
	beside     *languageService    // Vue's: the TypeScript server that answers with it (vueserver.go)
	plugin     string              // TypeScript's: where the Vue plugin it runs with is ("" none)
	dir        string              // the folder of the program it runs
	serverSays                     // its work, messages and questions (serversays.go)
	ready      bool                // its server runs
	also       []*languageService  // those that add to what it says (alsoservers.go); replaced, never changed in place
	absent     bool                // it has no server of its own: only those beside it answer

	formatter *languageService // the one of also that formats (nil: its own server)
}

// serviceKey names a language service: the folder it is rooted at (the
// workspace's root or an added folder, as languageRoot gives it) and its
// language. A server rooted elsewhere than a file's folder does not see the
// file's module: gopls loads it ad hoc, its imports "not in GOROOT".
type serviceKey struct{ root, lang string }

// languageState is the session's language servers, the languages given up
// on (said once), and the pending semantic-token request.
type languageState struct {
	services  map[serviceKey]*languageService
	missing   map[string]bool            // no server installed (by language): one notice, no retries
	failed    map[serviceKey]bool        // crashed too often: one notice, no retries
	docs      map[string]languageDoc     // the documents the servers have open, by path
	tokens    pause                      // the debounce before the next token request, keyed by what it is for
	unheard   pause                      // the wait for a server's word on the text (awaitLanguage)
	vue       map[string]vueChoice       // the Vue server found for a folder's files, by root (vueserver.go)
	also      map[serviceKey]*alsoServer // what is known of the servers beside others (alsoservers.go)
	lookedFor map[string]*openFile       // the files they were looked for, by path
	events    chan languageReport        // set while a snapshot drains events itself
	quiet     string                     // the file Penne led to by itself: opening it says nothing of a missing server
	frozen    bool                       // a snapshot has what it waited for: nothing syncs again
}

// languageDoc is a document a server has open: the file shown, and the
// service it was opened with (its folder and language then).
type languageDoc struct {
	file *openFile
	key  serviceKey
}

// languageRoot is the folder whose server serves path: the added folder
// holding it, else the workspace's root (a file in no folder included); in
// the light editor, the file's own folder.
func (s *State) languageRoot(path string) string {
	if s.light {
		return filepath.Dir(onDisk(s.root, path))
	}
	if f := s.folderOf(path); f != nil {
		return f.path
	}
	return s.rootAbs()
}

// serviceKeyOf is the service that serves f as it is now.
func (s *State) serviceKeyOf(f *openFile) serviceKey {
	return serviceKey{root: s.languageRoot(f.path), lang: s.serverLang(f.lang)}
}

// languageServerFor is the server for a language: the user's table first,
// then the built-in one, found on PATH or the usual Go bin directories.
// The light editor runs none that needs a project (lsp.Server.NeedsProject).
func (s *State) languageServerFor(lang string) (lsp.Server, bool) {
	server, ok := s.serverNamedFor(lang)
	if ok && s.serverOff(server.Command) {
		return lsp.Server{}, false // turned off
	}
	return server, ok
}

func (s *State) serverNamedFor(lang string) (lsp.Server, bool) {
	if c, ok := s.settings.cfg.LanguageServers[lang]; ok && strings.TrimSpace(c.Command) != "" {
		return lsp.Server{Command: strings.TrimSpace(c.Command), Args: c.Args, Settings: c.Settings}, true
	}
	if choice := s.settings.cfg.LanguageServerChoices[lang]; choice != "" {
		option, ok := lsp.ServerOptionFor(lang, choice)
		return option.Server, ok && option.Server.Command != ""
	}
	if option, ok := s.cachedLegacyServerOption(lang); ok {
		return option.Server, true
	}
	server, ok := s.deps.lspServer(lang)
	if s.light && server.NeedsProject {
		return lsp.Server{}, false
	}
	return server, ok
}

// languageServiceFor is the running service for a folder and language,
// starting it the first time (for a file in dir); nil when there is none to
// run.
func (s *State) languageServiceFor(key serviceKey, dir string, fx flatte.Effects[State]) *languageService {
	lang := key.lang
	if s.servers.services == nil {
		s.servers.services = map[serviceKey]*languageService{}
	}
	if svc := s.servers.services[key]; svc != nil {
		return svc
	}
	if s.servers.missing[lang] || s.servers.failed[key] {
		return nil
	}
	if lang == langVue && !s.userLanguageServer(lang) {
		return s.vueService(key, dir, fx)
	}
	server, ok := s.languageServerFor(lang)
	if !s.userLanguageServer(lang) && s.settings.cfg.LanguageServerChoices[lang] == "" {
		builtin, hasBuiltin := lsp.ConfigFor(lang)
		if !ok && !hasBuiltin || ok && hasBuiltin && server.Command == builtin.Command {
			if legacy, exists := s.installedLegacyServerOption(lang); exists {
				server, ok = legacy.Server, true
			}
		}
	}
	if !ok {
		return nil // nothing to run for the language, nothing to say
	}
	name, own := server.Command, !s.userLanguageServer(lang)
	path, found := s.deps.lspFind(server.Command)
	if a := s.servers.also[key]; a != nil && a.program != "" && own {
		path, found = a.program, true // the project's own goes first, as Vue's does
	}
	var managed lspinstall.Install
	var pending, installed bool
	if in, next, ok := s.managedServer(name, own); ok {
		managed, pending, installed = in, next, true
	}
	choiceIsExplicit := s.settings.cfg.LanguageServerChoices[lang] != ""
	nodeProject := s.projectUsesNode(key.root)
	nodeAllowed := nodeProject || choiceIsExplicit || s.userLanguageServer(lang) || found || installed
	if server.RequiresNode && !nodeAllowed {
		return nil // a fresh Node server does not wake for a non-Node project
	}
	if own && s.installs.waiting(name) {
		return nil // being installed, or its install failed: the status bar says which
	}
	if found {
		server.Command = path
	} else if installed {
		server.Command, server.Args = managed.Command, append(slices.Clone(managed.Args), server.Args...)
	} else if own && s.autoInstall(name) {
		s.installServer(name, fx)
		return nil
	} else {
		if s.servers.missing == nil {
			s.servers.missing = map[string]bool{}
		}
		s.servers.missing[lang] = true
		if !adds(lang) { // Settings ▸ Languages says it of one that only adds
			s.sayMissing(fmt.Sprintf("%s language server (%s) not found: diagnostics and semantic colors are off", syntax.DisplayName(lang), server.Command))
		}
		return nil
	}
	if server.UsesTypeScript() {
		bin := server.Command
		if real, err := filepath.EvalSymlinks(bin); err == nil {
			bin = real
		}
		server = server.ForTypeScript(lsp.TypeScriptLib(dir, managed.Dir, filepath.Dir(bin)))
	}
	if server.UsesWorkspaceData() {
		server = server.ForWorkspace(s.serverDataDir(key))
	}
	s.checkServerUpdates(fx, nodeProject || server.RequiresNode && (choiceIsExplicit || s.userLanguageServer(lang)))
	svc := &languageService{key: key, server: name, pending: pending, dir: filepath.Dir(server.Command)}
	if installed {
		svc.managed, svc.dir = &managed, managed.Dir
	} else if real, err := filepath.EvalSymlinks(server.Command); err == nil {
		svc.dir = filepath.Dir(real)
	}
	if lang == langTypeScript {
		server, svc.plugin = s.withVue(server, key.root, dir)
	}
	s.startService(svc, server, fx)
	return svc
}

// sayMissing says what a missing server is missed for, unless the file shown
// is one Penne has just found without it.
func (s *State) sayMissing(notice string) {
	if s.servers.quiet == "" || s.currentFile().path != s.servers.quiet {
		s.notice = notice
	}
}

// startService runs svc's server.
func (s *State) startService(svc *languageService, server lsp.Server, fx flatte.Effects[State]) {
	ctx, cancel := context.WithCancel(s.serviceContext(fx))
	svc.cancel = cancel
	svc.service = lsp.NewAbsent()
	if !svc.absent {
		svc.service = lsp.NewService(server, svc.key.root, s.deps.lspFactory)
	}
	if svc.beside != nil {
		svc.service.Beside(svc.beside.service)
	}
	s.servers.services[svc.key] = svc
	go svc.service.Run(ctx, s.languageEmit(svc, fx))
}

// languageEmit is how a service reports back: a named update on the loop
// (the loop's own Stream would do, but its source runs to shutdown, which
// the test harness's Settle would wait on), or, while a snapshot drains
// events itself, the channel it reads.
func (s *State) languageEmit(svc *languageService, fx flatte.Effects[State]) func(lsp.Event) {
	if s.servers.events != nil {
		ch := s.servers.events
		return func(e lsp.Event) {
			select {
			case ch <- languageReport{svc: svc, event: e}:
			default: // the snapshot stopped reading
			}
		}
	}
	post := s.shared().post // read here, on the loop: the service calls it from its own goroutine
	return func(e lsp.Event) {
		if post == nil { // a State never run by a loop of its own
			fx.Send(flatte.Named("lsp."+svc.key.lang, func(*State) { s.reportLanguage(svc, e) }))
			return
		}
		post("lsp."+svc.key.lang, func() { s.reportLanguage(svc, e) }) // sharedlsp.go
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
	for key, svc := range s.servers.services {
		svc.cancel()
		services = append(services, svc)
		delete(s.servers.services, key)
	}
	clear(s.servers.failed)
	clear(s.servers.docs)
	return services
}

// stopWait bounds how long quitting waits for the servers' shutdown.
const stopWait = 5 * time.Second

// syncLanguage keeps the servers' documents current with the tabs: a file
// a tab shows is opened or changed at its latest text, one no tab shows (or
// whose file is gone, or whose language or folder changed) is closed; a
// changed text is handed over as a snapshot and the server is told the
// change off the loop. A folder's servers stop once it is no longer in
// Files. Nothing here waits on a server.
func (s *State) syncLanguage(fx flatte.Effects[State]) {
	if s.servers.frozen {
		return
	}
	shown := map[string]*openFile{}
	for i := range s.panes {
		for _, t := range s.panes[i].tabs {
			if t.terminal == nil && t.path != "" && !isPage(t.path) {
				if f := s.files[t.path]; f.ready() && !f.light() && (!f.stale() || f.disk.text != nil) { // no text of the disk's to give: the server reads it
					shown[t.path] = f
				}
			}
		}
	}
	s.stopGoneFolderServers()
	s.startVueServers(shown, fx)
	for path, doc := range s.servers.docs {
		if f := shown[path]; f == doc.file && s.docServiceKey(f) == doc.key {
			continue
		}
		s.closeLanguageDoc(path, doc)
	}
	for path, f := range shown {
		key, dir := s.docServiceKey(f), filepath.Dir(onDisk(s.root, path))
		s.lookAgain(key, path, f)
		svc := s.serveAlso(s.ownService(key, dir, fx), key, dir, fx)
		if svc == nil {
			continue
		}
		if s.servers.docs == nil {
			s.servers.docs = map[string]languageDoc{}
		}
		if _, open := s.servers.docs[path]; !open {
			if !s.docOpenElsewhere(f.fileDoc, key) {
				forgetLanguage(f) // opened again: nothing from before applies
			}
			s.servers.docs[path] = languageDoc{file: f, key: key}
		}
		s.syncLanguageText(svc, f)
	}
	s.tellMadeFile(shown)
	s.languageTokensLater(fx)
	s.awaitLanguage(fx)
	s.inlayHintsLater(fx)
	s.nameMarksLater(fx)
	s.extrasLater(fx)
}

// tellMadeFile tells the servers of the file just made in Files once they
// have its text: one may write its first lines (gopls the package clause).
func (s *State) tellMadeFile(shown map[string]*openFile) {
	if s.madeFile == "" {
		return
	}
	for path := range shown {
		if s.diskPath(path) == s.madeFile {
			s.shared().did(lsp.FileOperation{Kind: lsp.FileCreated, FileMove: lsp.FileMove{To: s.madeFile}})
			s.madeFile = ""
			return
		}
	}
}

// stopGoneFolderServers ends the services of folders no longer in Files
// (removed, or taken in by a folder added around them); the documents they
// had open are forgotten, so the sync after opens them where they belong.
func (s *State) stopGoneFolderServers() {
	if s.light {
		return // served from the files' own folders, which stay
	}
	for key, svc := range s.servers.services {
		if s.ownsFolder(key.root) || s.enclosingService(key) || len(s.serviceUsers(key, s)) > 0 {
			continue // its folder is this window's, or another window uses it (sharedlsp.go)
		}
		svc.cancel()
		s.languageDropped(svc)
		delete(s.servers.failed, key)
	}
}

// syncLanguageText hands the server f's text (serverText) when it changed
// since the last version it was given.
func (s *State) syncLanguageText(svc *languageService, f *openFile) {
	text, disk := f.serverText()
	if f.lspVersion == 0 || f.lspDisk != disk || disk == nil && f.lspDocVersion != f.doc.Version() {
		f.lspVersion++
		f.lspDocVersion, f.lspDisk = f.doc.Version(), disk
		svc.service.Sync(s.fileURI(f.path), f.lang, text, f.lspVersion)
	}
}

// forgetLanguage drops what a server said about a file it no longer has
// (what the linters found stays).
func forgetLanguage(f *openFile) {
	f.lspVersion, f.lspDocVersion, f.lspDisk = 0, 0, nil
	linted := slices.DeleteFunc(f.diagnostics.items, func(d diagnostic) bool { return !strings.HasPrefix(d.origin, lintOrigin("")) })
	f.extras = codeExtras{}
	f.diagnostics, f.tokens, f.inlays = diagnostics{items: linted, changes: f.diagnostics.changes + 1}, semanticTokens{}, inlayHints{}
}

// fileURI is the document URI the servers know a file by.
func (s *State) fileURI(path string) string { return uri.File(onDisk(s.root, path)).String() }

// languageSaved tells the server the file's latest text was written.
func (s *State) languageSaved(f *openFile) {
	if svc := s.servingService(f); svc != nil {
		svc.service.Saved(s.fileURI(f.path))
	}
}

// languageFile is the open file a server's URI names, when that server
// (svc; nil: any) has it open.
func (s *State) languageFile(svc *languageService, u string) *openFile {
	for path, doc := range s.servers.docs {
		if s.fileURI(path) == u && (svc == nil || s.serves(svc, doc.key)) {
			return doc.file
		}
	}
	return nil
}

// languageEvent applies what a service reported. A missing server or one
// that gave up is said once, quietly; a restart is not worth a word until
// it fails.
func (s *State) languageEvent(svc *languageService, e lsp.Event) {
	if s.servers.services[svc.key] != svc {
		return // stopped since: what it says is about documents it no longer has
	}
	lang := svc.key.lang
	switch e.Kind {
	case lsp.EventUnavailable:
		s.languageDropped(svc)
		if s.servers.missing == nil {
			s.servers.missing = map[string]bool{}
		}
		if !s.servers.missing[lang] {
			s.servers.missing[lang] = true
			s.notice = fmt.Sprintf("%s not found (%v): diagnostics and semantic colors are off", serverTitle(lang), e.Err)
			if adds(lang) {
				s.notice = fmt.Sprintf("%s not found: %v", serverTitle(lang), e.Err)
			}
		}
	case lsp.EventFailed:
		s.languageDropped(svc)
		if s.servers.failed == nil {
			s.servers.failed = map[serviceKey]bool{}
		}
		if !s.servers.failed[svc.key] {
			s.servers.failed[svc.key] = true
			s.notice = fmt.Sprintf("%s stopped: %v", serverTitle(lang), e.Err)
		}
	case lsp.EventRestarting:
		svc.ready = false
	case lsp.EventReady:
		svc.offered, svc.ready = e.Offers, true
		s.askAlso(svc)
	case lsp.EventDiagnostics:
		s.languageDiagnostics(svc, e.Diagnostics)
	case lsp.EventInlayHintsRefresh:
		s.refreshInlayHints(svc)
	case lsp.EventTokensRefresh:
		s.refreshTokens(svc)
	}
}

// forgetService forgets what a server said about this window's documents
// (languageDropped tells every window).
func (s *State) forgetService(svc *languageService) {
	s.problems.forget(svc.origin())
	for path, doc := range s.servers.docs {
		if doc.key == svc.key {
			forgetLanguage(doc.file)
			delete(s.servers.docs, path)
			continue
		}
		doc.file.diagnostics.leave(besideOrigin(svc))
	}
}

// besideOrigin is what a file's problems of a server beside its own are kept
// under: each server has its own, in place of what it said before.
func besideOrigin(svc *languageService) string { return "/beside:" + svc.key.lang }

// languageDiagnostics shows what the server published, only for the text it
// was computed for: diagnostics of an older version are dropped, as the
// next publish covers the newer text.
func (s *State) languageDiagnostics(svc *languageService, d lsp.Diagnostics) {
	origin := ""
	if d.Pulled {
		origin = "/pull"
	}
	if path, ok := s.problemPath(d.URI, svc.key.root); ok {
		s.problems.found(path, svc.origin()+origin, d.Items) // the Problems window's, open or not
	}
	f := s.languageFile(svc, d.URI)
	if f == nil {
		return
	}
	main := s.servers.services[s.servers.docs[f.path].key]
	more := main != nil && !main.absent && slices.Contains(main.also, svc) // its silence says nothing of the file's own server's
	if d.Version != nil && !more {
		f.diagnostics.hears(min(*d.Version, f.lspVersion))
	}
	if d.Version != nil && *d.Version != f.lspVersion || f.stale() {
		return // of another text than the one shown
	}
	if main != svc {
		origin = besideOrigin(svc) + origin
	}
	if more {
		s.lintedLive(f, svc)
		f.diagnostics.replace(origin, d.Items, f.doc.Text())
	} else {
		f.diagnostics.setFrom(origin, d.Items, f.doc.Text(), f.lspVersion)
		f.diagnostics.hears(f.lspVersion)
	}
	s.recheckDiagnosticHover(f)
}

// languageTokensLater (re)starts the wait for the visible ranges' semantic
// tokens, when a shown file has lines in view the server has not answered
// for. Only a change in what is wanted (an edit, a scroll, another file)
// starts the wait again: the pointer moving or a frame laid out does not,
// or a steady stream of them would hold the tokens off.
func (s *State) languageTokensLater(fx flatte.Effects[State]) {
	wanted := s.tokensWanted()
	if len(wanted) == 0 {
		return
	}
	s.servers.tokens.start(fx, "lsp.tokens", tokensDelay, fmt.Sprint(wanted), func(s *State) {
		for _, w := range s.tokensWanted() {
			s.askTokens(w, fx)
		}
	})
}

// unheardAfter is how long after the last edit a server may say nothing of
// the text before the file's check for no problems gives way to an ellipsis:
// long enough that it does not blink while one types.
const unheardAfter = time.Second

// awaitLanguage waits for the server's word on the current file's text. The
// tokens asked for after each edit are what it answers first, and what a
// server that has nothing new to publish still answers: one that gives none
// is not waited for.
func (s *State) awaitLanguage(fx flatte.Effects[State]) {
	f := s.currentFile().openFile
	svc := s.servingService(f)
	if svc == nil || svc.noTokens || f.diagnostics.heard >= f.lspVersion {
		return
	}
	version := f.lspVersion
	s.servers.unheard.start(fx, "lsp.unheard", unheardAfter, f.path+"\x00"+strconv.Itoa(int(version)), func(*State) {
		if f.diagnostics.heard < version && f.lspVersion >= version { // else it was opened anew
			f.diagnostics.awaited = version
		}
	})
}

func (s *State) stopLanguageTokens() { s.servers.tokens.stop() }

// tokensWanted are the shown files' ranges with no tokens for the file's
// text: none where all of it is covered, a request is out, or the server
// gives none.
func (s *State) tokensWanted() []rangeWant {
	return s.rangesWanted(func(_ paneView, w rangeWant) bool {
		if w.svc.noTokens || w.f.tokens.pending {
			return false
		}
		_, ok := w.f.tokens.uncovered(w.first, w.end)
		return ok
	})
}

// rangeWant is a request a shown file needs from its server: its lines
// [first, end) at its synced version.
type rangeWant struct {
	f          *openFile
	svc        *languageService
	first, end int
	key        string
	r          lsp.Range
}

func (w rangeWant) String() string { return w.key }

// rangesWanted are the lines in view of the panes' files whose server has
// their text, each as the server is asked for them; want says which a
// feature still needs.
func (s *State) rangesWanted(want func(paneView, rangeWant) bool) []rangeWant {
	var out []rangeWant
	for i := range s.panes {
		v := s.paneView(i)
		if v.pane.terminal() != nil || !v.file.ready() {
			continue
		}
		f := v.file.openFile
		svc := s.servingService(f)
		if svc == nil || f.lspVersion == 0 {
			continue
		}
		first, end := s.tokenLines(v)
		if first >= end {
			continue
		}
		w := rangeWant{f: f, svc: svc, first: first, end: end, key: fmt.Sprintf("%s@%d:%d-%d", f.path, f.lspVersion, first, end)}
		if !want(v, w) {
			continue
		}
		w.r = lsp.Range{Start: lsp.Position{Line: uint32(first)}, End: lsp.PositionIn(linesOf(f.doc.Text(), first, end), end-1-first, len(f.doc.Line(end-1)))}
		out = append(out, w)
	}
	return out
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

// askTokens asks for w off the loop, as Latest work per file: a newer
// request supersedes an older one.
func (s *State) askTokens(w rangeWant, fx flatte.Effects[State]) {
	f, svc := w.f, w.svc
	if f.tokens.pending {
		return // another pane's range of the file was asked first
	}
	f.tokens.pending = true
	u, version, r := s.fileURI(f.path), f.lspVersion, w.r
	flatte.Latest(fx, "lsp.tokens."+f.path,
		func(ctx context.Context) ([]lsp.Token, error) { return svc.service.SemanticTokens(ctx, u, r, version) },
		func(s *State, tokens []lsp.Token, err error) {
			s.languageTokensFor(svc, f, version, w.first, w.end, tokens, err)
		})
}

// languageTokensFor shows what came back for lines [first, end) of the
// version it was asked for.
func (s *State) languageTokensFor(svc *languageService, f *openFile, version int32, first, end int, tokens []lsp.Token, err error) {
	if s.files[f.path] != f {
		return // closed since
	}
	f.tokens.pending = false
	if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		f.diagnostics.hears(version)
	}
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

// languageTokensNow is the token requests without the loop's async: a
// snapshot asks and applies directly.
func (s *State) languageTokensNow(ctx context.Context) {
	for _, w := range s.tokensWanted() {
		if w.f.tokens.pending {
			continue
		}
		tokens, err := w.svc.service.SemanticTokens(ctx, s.fileURI(w.f.path), w.r, w.f.lspVersion)
		s.languageTokensFor(w.svc, w.f, w.f.lspVersion, w.first, w.end, tokens, err)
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
	type word struct{ server, uri string }
	published := map[word]bool{}
	for {
		waiting := false
		for path, doc := range s.servers.docs {
			svc := s.servers.services[doc.key]
			if svc == nil {
				continue
			}
			for _, one := range append(svc.others(), svc) {
				server := lang.For(one.key.lang).Server
				if one.absent || adds(one.key.lang) && (server == nil || !slices.Contains(server.For, lang.Diagnostics)) {
					continue // it has nothing to say by itself
				}
				waiting = waiting || !published[word{one.server, s.fileURI(path)}]
			}
		}
		if !waiting {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case r := <-s.servers.events:
			s.languageEvent(r.svc, r.event) // a server that is missing or failed drops its documents
			if r.event.Kind == lsp.EventDiagnostics {
				published[word{r.svc.server, r.event.Diagnostics.URI}] = true
			}
		}
	}
	s.languageTokensNow(ctx)
	s.inlayHintsNow(ctx)
	s.quickFixesNow(ctx) // when the snapshot shows them
	s.problemsNow()
	return nil
}

// languageReport is a service's event, as a snapshot reads it.
type languageReport struct {
	svc   *languageService
	event lsp.Event
}
