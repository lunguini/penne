package app

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/lang"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
)

// Servers beside a language's own (lang.Language.AlsoServers: ESLint,
// Tailwind). Each is a service like any other, one for a folder, keyed by
// the folder of the languages that describes it ("_eslint"), and answers for
// the files of every language that names it, through their own services
// (lsp.Service.Also). It runs where the project uses it (lang.When), which
// is looked for off the loop; until it does, when it is gone, and where it
// never runs, the files are served as if it was not named. A language whose
// own server does not run has a service without one for those beside it
// (lsp.NewAbsent).

// alsoServer is what is known of a server beside others in a folder.
type alsoServer struct {
	uses    bool            // the project has what it asks for
	program string          // the project's own ("": the one installed)
	looked  map[string]bool // the folders looked from without finding it
	looking bool
}

// serveAlso puts the servers that answer beside svc's own for key's files
// beside it, those that run now, and looks for the others with a file in
// dir. svc nil is a language without a server that runs: it is given one of
// none when there is any beside it.
func (s *State) serveAlso(svc *languageService, key serviceKey, dir string, fx flatte.Effects[State]) *languageService {
	var also []*languageService
	for _, id := range described(key.lang).AlsoServers {
		if one := s.whereUsed(serviceKey{root: key.root, lang: id}, dir, fx); one != nil && one != svc {
			also = append(also, one)
		}
	}
	if svc == nil {
		if len(also) == 0 {
			return nil
		}
		svc = s.absentService(key, fx)
	}
	for _, one := range also {
		if !slices.Contains(svc.also, one) {
			svc.also = append(svc.also, one)
			svc.service.Also(one.service)
		}
	}
	s.chooseFormatter(svc)
	return svc
}

// ownService is the service of key's language's own server, for a file in
// dir. Most run for any file; one that is of no use in a project without
// some file (GraphQL's schema) says so as those beside others do, and for one
// the project may have itself (Svelte's) that is looked for the same way.
func (s *State) ownService(key serviceKey, dir string, fx flatte.Effects[State]) *languageService {
	if d := described(key.lang).Server; d != nil && (d.When.Any() || d.ProjectFirst) && !s.userLanguageServer(key.lang) {
		return s.whereUsed(key, dir, fx)
	}
	return s.languageServiceFor(key, dir, fx)
}

// whereUsed is the service of a server that says where it runs
// (lang.When), started the first time a file in dir shows that the project
// uses it.
func (s *State) whereUsed(key serviceKey, dir string, fx flatte.Effects[State]) *languageService {
	if svc := s.servers.services[key]; svc != nil {
		return svc
	}
	if a := s.servers.also[key]; a != nil && !a.uses && (a.looking || a.looked[dir]) {
		return nil
	}
	server, ok := s.languageServerFor(key.lang)
	if !ok {
		return nil
	}
	if s.servers.also == nil {
		s.servers.also = map[serviceKey]*alsoServer{}
	}
	a := s.servers.also[key]
	if a == nil {
		a = &alsoServer{looked: map[string]bool{}}
		s.servers.also[key] = a
	}
	if !a.uses {
		a.looking = true
		when, command := lang.For(key.lang).Server.When, server.Command
		look := func() alsoServer {
			if !lsp.Uses(when, dir, key.root) {
				return alsoServer{}
			}
			found := alsoServer{uses: true}
			if server.RequiresNode {
				found.program = lsp.ProjectProgram(dir, key.root, command)
			}
			return found
		}
		found := func(got alsoServer) {
			a.looking, a.uses, a.program = false, got.uses, got.program
			a.looked[dir] = true
		}
		if s.servers.events != nil { // a snapshot has no loop to come back to
			found(look())
		} else {
			flatte.Go(fx, "lsp.also:"+key.lang, func(context.Context) (alsoServer, error) { return look(), nil },
				func(s *State, got alsoServer, _ error) {
					found(got)
					s.syncLanguage(fx)
				})
		}
	}
	if !a.uses {
		return nil
	}
	return s.languageServiceFor(key, dir, fx)
}

// absentService is the service of key's files while their language's own
// server does not run.
func (s *State) absentService(key serviceKey, fx flatte.Effects[State]) *languageService {
	svc := &languageService{key: key, absent: true, noTokens: true}
	if server, ok := s.languageServerFor(key.lang); ok {
		svc.server = server.Command // which starts in its place once it is there
	}
	if s.inlay.unsupported == nil {
		s.inlay.unsupported = map[*languageService]bool{}
	}
	s.inlay.unsupported[svc] = true
	s.startService(svc, lsp.Server{}, fx)
	return svc
}

// chooseFormatter has the server the user chose for svc's language format
// its files, while it runs.
func (s *State) chooseFormatter(svc *languageService) {
	var chosen *languageService
	if id := s.settings.cfg.Formatters[svc.key.lang]; id != "" {
		if i := slices.IndexFunc(svc.also, func(one *languageService) bool { return one.key.lang == id }); i >= 0 {
			chosen = svc.also[i]
		}
	}
	if chosen == svc.formatter {
		return
	}
	svc.formatter = chosen
	if chosen == nil {
		svc.service.FormatWith(nil)
		return
	}
	svc.service.FormatWith(chosen.service)
}

// adds reports whether id is no language, only a server beside others'.
func adds(id string) bool { return strings.HasPrefix(id, "_") }

// serverTitle is what people call the server of a language, or one beside
// others.
func serverTitle(id string) string {
	if !adds(id) {
		return syntax.DisplayName(id) + " language server"
	}
	if d := described(id).Server; d != nil {
		return cmp.Or(d.Label, d.Command)
	}
	return id
}

// others are the services that answer beside svc.
func (svc *languageService) others() []*languageService {
	if svc.beside == nil {
		return svc.also
	}
	return append([]*languageService{svc.beside}, svc.also...)
}

// askAlso asks again for what a server beside others gives when asked, now
// that it is ready: the files were asked about without it.
func (s *State) askAlso(svc *languageService) {
	if !svc.offered.Colors && !svc.offered.Links {
		return
	}
	for _, doc := range s.servers.docs {
		if main := s.servers.services[doc.key]; main != nil && slices.Contains(main.also, svc) {
			doc.file.extras.asked = 0
		}
	}
}

// leaves takes svc from beside every service it answers with.
func (s *State) leaves(svc *languageService) {
	for _, other := range s.servers.services {
		if i := slices.Index(other.also, svc); i >= 0 {
			other.also = slices.Delete(slices.Clone(other.also), i, i+1)
			if other.formatter == svc {
				other.formatter = nil
			}
			other.service.Without(svc.service)
		}
	}
}

// uses reports whether a document opened on key keeps other running: its
// own, the TypeScript server beside Vue's, one that adds to it.
func (key serviceKey) uses(other serviceKey) bool {
	return key == other || key.root == other.root &&
		(key.lang == langVue && other.lang == langTypeScript || slices.Contains(described(key.lang).AlsoServers, other.lang))
}

// lookAgain forgets, once for f as it is opened, that its folder was found not
// to use a server beside others: it may have been added since.
func (s *State) lookAgain(key serviceKey, path string, f *openFile) {
	if s.servers.lookedFor[path] == f {
		return
	}
	if s.servers.lookedFor == nil {
		s.servers.lookedFor = map[string]*openFile{}
	}
	s.servers.lookedFor[path] = f
	dir := filepath.Dir(onDisk(s.root, path))
	for _, id := range append([]string{key.lang}, described(key.lang).AlsoServers...) {
		if a := s.servers.also[serviceKey{root: key.root, lang: id}]; a != nil {
			delete(a.looked, dir)
		}
	}
}
