package app

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/lsp"
)

// Language services are the app's, not a window's: one service per folder
// and language, whichever windows show its files. Every window's
// languageState holds the hub's maps of services and of languages given up
// on (joinLanguages), so a window starting a service starts it for all. A
// service runs in the hub's context and reports through the hub
// (reportLanguage) to every window it serves; a window closing, or leaving
// its folder, stops only the services no other window uses
// (leaveLanguageServers). A document open in two windows is open once, on
// the service the first window opened it with (docServiceKey).

// sharedLanguages are the service maps every window of the hub holds.
type sharedLanguages struct {
	services map[serviceKey]*languageService
	missing  map[string]bool
	failed   map[serviceKey]bool
}

// joinLanguages makes s use the hub's language services.
func (s *State) joinLanguages() {
	h := s.shared()
	if h.langs == nil {
		h.langs = &sharedLanguages{services: map[serviceKey]*languageService{}, missing: map[string]bool{}, failed: map[serviceKey]bool{}}
	}
	s.servers.services, s.servers.missing, s.servers.failed = h.langs.services, h.langs.missing, h.langs.failed
}

// windowsNow are the hub's open windows, or s alone before it runs.
func (s *State) windowsNow() []hubWindow {
	if ws := s.shared().each(); len(ws) > 0 {
		return ws
	}
	return []hubWindow{{s: s}}
}

// serviceContext is what a service runs in: the app's, so a window
// closing does not end a service another uses.
func (s *State) serviceContext(fx flatte.Effects[State]) context.Context {
	if h := s.shared(); h.ctx != nil {
		return h.ctx
	}
	return fx.Ctx()
}

// docServiceKey is the service f's document is served by: the one another
// window has it open with, or this window took from one (it stays while it
// runs), else the one for f's folder and language here.
func (s *State) docServiceKey(f *openFile) serviceKey {
	if doc, ok := s.servers.docs[f.path]; ok && doc.file == f && doc.key.lang == s.serverLang(f.lang) && !s.ownsFolder(doc.key.root) && s.servers.services[doc.key] != nil {
		return doc.key
	}
	for _, w := range s.shared().each() {
		if w.s == s {
			continue
		}
		for _, doc := range w.s.servers.docs {
			if doc.file.fileDoc == f.fileDoc && doc.key.lang == s.serverLang(f.lang) {
				return doc.key
			}
		}
	}
	return s.serviceKeyOf(f)
}

// docOpenElsewhere reports whether another window has d open on key.
func (s *State) docOpenElsewhere(d *fileDoc, key serviceKey) bool {
	for _, w := range s.shared().each() {
		if w.s == s {
			continue
		}
		for _, doc := range w.s.servers.docs {
			if doc.file.fileDoc == d && doc.key == key {
				return true
			}
		}
	}
	return false
}

// closeLanguageDoc tells the server path is closed in this window, unless
// another window has the document open on the same service.
func (s *State) closeLanguageDoc(path string, doc languageDoc) {
	if !s.docOpenElsewhere(doc.file.fileDoc, doc.key) {
		if svc := s.servers.services[doc.key]; svc != nil {
			svc.service.Close(s.fileURI(path))
		}
		forgetLanguage(doc.file)
	}
	delete(s.servers.docs, path)
}

// wantsService reports whether this window uses the service for key: it
// has a document open on it, or the service is for its folder (an added
// one, or a light editor file's).
func (s *State) wantsService(key serviceKey) bool {
	for _, doc := range s.servers.docs {
		if doc.key.uses(key) {
			return true
		}
	}
	if s.light {
		for path := range s.files {
			if s.diskPath(path) != "" && filepath.Dir(s.diskPath(path)) == key.root {
				return true
			}
		}
		return false
	}
	return s.ownsFolder(key.root)
}

// enclosingService reports whether key's service, rooted at a folder
// holding this workspace, has documents of this window open: one another
// window started for its project, which goes on serving them once that
// window closes.
func (s *State) enclosingService(key serviceKey) bool {
	if _, in := within(key.root, s.rootAbs()); !in || s.noFolder {
		return false
	}
	for _, doc := range s.servers.docs {
		if doc.key.uses(key) {
			return true
		}
	}
	return false
}

// ownsFolder reports whether dir is this workspace's root or an added
// folder.
func (s *State) ownsFolder(dir string) bool {
	return !s.noFolder && (dir == s.rootAbs() || slices.ContainsFunc(s.folders, func(f *folder) bool { return f.path == dir }))
}

// serviceUsers are the windows other than except that use key's service.
func (s *State) serviceUsers(key serviceKey, except *State) []hubWindow {
	var out []hubWindow
	for _, w := range s.windowsNow() {
		if w.s != except && w.s.wantsService(key) {
			out = append(out, w)
		}
	}
	return out
}

// languageDropped forgets a service in every window: it is out of the
// services, and each window forgets what it said about its documents. One
// that ran beside it stops: it asks svc.
func (s *State) languageDropped(svc *languageService) {
	for _, other := range s.besides(svc) {
		other.cancel()
		s.languageDropped(other)
	}
	s.leaves(svc)
	for _, one := range svc.others() {
		svc.service.Without(one.service) // the documents are another service's to give it from now on
	}
	if s.servers.services[svc.key] == svc {
		delete(s.servers.services, svc.key)
	}
	for _, w := range s.windowsNow() {
		w.s.forgetService(svc)
	}
}

// leaveLanguageServers lets go of this window's documents and stops the
// services no other window uses (the window closes, or leaves its folder).
// Alone, every service stops, as cancelLanguageServers.
func (s *State) leaveLanguageServers() {
	others := slices.DeleteFunc(s.windowsNow(), func(w hubWindow) bool { return w.s == s })
	if len(others) == 0 {
		s.cancelLanguageServers()
		return
	}
	s.stopLanguageTokens()
	for path, doc := range s.servers.docs {
		s.closeLanguageDoc(path, doc)
	}
	for key, svc := range s.servers.services {
		if len(s.serviceUsers(key, s)) == 0 {
			svc.cancel()
			delete(s.servers.services, key)
			delete(s.servers.failed, key)
		}
	}
}

// reportLanguage is a service's event on the loop, for every window it
// serves: an edit it asks for and an update's start are done once (by the
// first of them); the rest each window takes (diagnostics land on the
// shared document, each window's Problems takes them).
func (s *State) reportLanguage(svc *languageService, e lsp.Event) {
	if s.servers.services[svc.key] != svc {
		return // stopped since: what it says is about documents it no longer has
	}
	users := s.serviceUsers(svc.key, nil)
	if len(users) == 0 {
		return
	}
	first := users[0]
	if e.Kind == lsp.EventApplyEdit {
		first.s.applyEditRequest(e, first.fx) // a command's edit (quickfix.go)
		return
	}
	if s.serverSaid(svc, e, users) {
		return
	}
	if first.s.managedEvent(svc, e, first.fx) {
		return // an update that did not start: the version before it starts instead
	}
	for i, w := range users {
		if i > 0 && s.servers.services[svc.key] != svc {
			break // the first window dropped it: languageDropped told the others
		}
		w.s.languageEvent(svc, e)
		if (e.Kind == lsp.EventReady || e.Kind == lsp.EventDiagnosticsRefresh) && w.s.toolOn(toolProblems) {
			w.s.pullWorkspaceProblems(w.fx) // the window shows: what it has found
		}
		w.s.languageTokensLater(w.fx)
		w.s.inlayHintsLater(w.fx)
		w.s.nameMarksLater(w.fx)
		w.s.extrasLater(w.fx)
	}
}

// syncedDoc is a document a server has open: its service, and the version it
// was last given.
type syncedDoc struct {
	svc     *languageService
	version int32
}

// syncedDocs are the documents the servers have open, by URI.
func (s *State) syncedDocs() map[string]syncedDoc {
	out := map[string]syncedDoc{}
	for path, doc := range s.servers.docs {
		if svc := s.servers.services[doc.key]; svc != nil && doc.file.lspVersion > 0 {
			out[s.fileURI(path)] = syncedDoc{svc, doc.file.lspVersion}
		}
	}
	return out
}
