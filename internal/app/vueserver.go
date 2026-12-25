package app

import (
	"path/filepath"
	"slices"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lspinstall"
)

// Vue files have two servers: Vue's own, started when the first .vue file
// opens, and the folder's one TypeScript server, which serves its .ts, .tsx
// and .js files too and knows .vue files by the plugin that comes with
// Vue's server (lsp.Service.Beside asks both and joins what they say). A
// file's service is Vue's; the TypeScript server's word on it arrives from
// the service beside.

const (
	langVue        = "vue"
	langTypeScript = "typescript"
	serverTS       = "typescript-language-server"
)

// vueChoice is the Vue server a folder's files get: the project's own, else
// the one on PATH, else Penne's (managed); pkg.Dir "" when there is none.
type vueChoice struct {
	pkg     lsp.NodePackage
	node    string // what runs it
	managed *lspinstall.Install
	pending bool
	old     string // the version the project has, too old to run
	noNode  bool   // there is one, and no Node to run it
	vue2    bool   // the project is Vue 2, which servers after 3.0 half know
}

// serverLang is the language whose server serves lang's files: TypeScript's
// serves JavaScript's and TSX's as well, unless the user gave one of them a
// server of its own.
func (s *State) serverLang(lang string) string {
	if lang != "javascript" && lang != "tsx" || s.userLanguageServer(lang) || s.userLanguageServer(langTypeScript) {
		return lang
	}
	own, ok := s.deps.lspServer(lang)
	if ts, served := s.deps.lspServer(langTypeScript); !ok || !served || ts.Command != own.Command {
		return lang
	}
	return langTypeScript
}

// vueChoiceFor finds the Vue server for the files of a service's root, the
// first asked about in dir (a repository's web folder has packages of its
// own). It is looked for once, until one is installed or removed.
func (s *State) vueChoiceFor(root, dir string) vueChoice {
	if c, ok := s.servers.vue[root]; ok {
		return c
	}
	c := s.findVue(root, dir)
	if s.servers.vue == nil {
		s.servers.vue = map[string]vueChoice{}
	}
	s.servers.vue[root] = c
	return c
}

func (s *State) findVue(root, dir string) vueChoice {
	var c vueChoice
	if vue, ok := lsp.ProjectPackage(dir, root, langVue); ok {
		c.vue2 = vue.Major() == 2
	}
	node, hasNode := s.deps.lspFind("node")
	take := func(p lsp.NodePackage, ok bool) bool {
		switch {
		case !ok:
		case !p.VueUsable():
			c.old = p.Version
		case !hasNode:
			c.noNode = true
		default:
			c.pkg, c.node = p, node
			return true
		}
		return false
	}
	if take(lsp.ProjectVue(dir, root)) {
		return c
	}
	if path, ok := s.deps.lspFind(lsp.VueServer); ok && take(lsp.InstalledVue(path)) {
		return c
	}
	if in, next, ok := s.managedServer(lsp.VueServer, true); ok {
		if p, ok := lsp.ProjectVue(in.Dir, in.Dir); ok {
			c.pkg, c.node, c.managed, c.pending = p, in.Command, &in, next
		}
	}
	return c
}

// withVue is the TypeScript server for root's files with Vue's plugin, when
// the project uses Vue and there is a server the plugin comes with; plugin
// is where that is ("" none).
func (s *State) withVue(server lsp.Server, root, dir string) (_ lsp.Server, plugin string) {
	c, known := s.servers.vue[root]
	if !known {
		if _, uses := lsp.ProjectPackage(dir, root, langVue); !uses {
			return server, "" // asked again with the first .vue file
		}
		c = s.vueChoiceFor(root, dir)
	}
	if c.pkg.Dir == "" {
		return server, ""
	}
	return server.WithVue(c.pkg), c.pkg.Dir
}

// vueService starts the servers of key's .vue files: TypeScript's (again,
// if it runs without the plugin) and Vue's beside it. nil while one of them
// is missing; what is missing is said once.
func (s *State) vueService(key serviceKey, dir string, fx flatte.Effects[State]) *languageService {
	server, ok := s.languageServerFor(langVue)
	if !ok || s.installs.waiting(lsp.VueServer) {
		return nil
	}
	c := s.vueChoiceFor(key.root, dir)
	if c.pkg.Dir == "" {
		s.vueMissing(c)
		return nil
	}
	tsKey := serviceKey{root: key.root, lang: langTypeScript}
	ts := s.languageServiceFor(tsKey, dir, fx)
	if ts != nil && ts.plugin != c.pkg.Dir {
		ts.cancel()
		s.languageDropped(ts)
		ts = s.languageServiceFor(tsKey, dir, fx)
	}
	if ts == nil {
		return nil
	}
	server.Command, server.Args = c.node, append([]string{c.pkg.VueScript()}, server.Args...)
	if lib := lsp.TypeScriptLib(c.pkg.Dir, ts.dir); lib != "" {
		server.Args = append(server.Args, "--tsdk="+lib)
	}
	if c.vue2 && (c.pkg.Major() > 3 || c.pkg.Minor() > 0) {
		s.notice = "Vue 2 is only half known to language server " + c.pkg.Version + ". For this project: npm i -D @vue/language-server@~3.0"
	}
	svc := &languageService{key: key, server: lsp.VueServer, managed: c.managed, pending: c.pending, beside: ts}
	s.startService(svc, server, fx)
	return svc
}

// findVueAgain looks for the current .vue file's server while it is missing:
// it may have been added to the project since, as the notice says to do.
func (s *State) findVueAgain(fx flatte.Effects[State]) {
	f := s.currentFile()
	if !s.servers.missing[langVue] || !f.ready() || f.lang != langVue || s.userLanguageServer(langVue) {
		return
	}
	root := s.docServiceKey(f.openFile).root
	c := s.findVue(root, filepath.Dir(onDisk(s.root, f.path)))
	if c.pkg.Dir == "" {
		return
	}
	s.restartServers(lsp.VueServer)
	s.syncLanguage(fx)
}

// vueMissing notes that .vue files have no server: the status bar offers to
// install it (vueOffered), or a notice says what to do where Penne cannot.
func (s *State) vueMissing(c vueChoice) {
	if s.servers.missing == nil {
		s.servers.missing = map[string]bool{}
	}
	s.servers.missing[langVue] = true
	if _, ok := s.serverRecipe(lsp.VueServer); ok || s.serverRemoved(lsp.VueServer) {
		return
	}
	switch _, node := s.deps.lspFind("node"); {
	case c.noNode || !node:
		s.sayMissing("Vue code navigation needs Node.js: install it from nodejs.org")
	case c.old != "":
		s.sayMissing("Vue language server " + c.old + " is too old. In the project: npm i -D @vue/language-server@3")
	default:
		s.sayMissing("Vue language server not found. In the project: npm i -D @vue/language-server")
	}
}

// vueOffered reports whether the status bar offers the current .vue file's
// server: it is missing, and Penne can install it but was not told to.
func (s *State) vueOffered() bool {
	f := s.currentFile()
	if !f.ready() || f.lang != langVue || !s.servers.missing[langVue] || s.userLanguageServer(langVue) ||
		s.serverRemoved(lsp.VueServer) || s.installs.waiting(lsp.VueServer) {
		return false
	}
	_, ok := s.serverRecipe(lsp.VueServer)
	return ok
}

// installVue installs the Vue server, and the TypeScript server it needs
// when there is none.
func (s *State) installVue(fx flatte.Effects[State]) {
	s.retryServer(lsp.VueServer, fx)
	if _, found := s.deps.lspFind(serverTS); found || s.userLanguageServer(langTypeScript) {
		return
	}
	if _, _, ok := s.managedServer(serverTS, true); !ok {
		s.retryServer(serverTS, fx)
	}
}

// startVueServers starts the servers of the .vue files among shown before
// any other file is synced: they may start the TypeScript server again.
func (s *State) startVueServers(shown map[string]*openFile, fx flatte.Effects[State]) {
	for path, f := range shown {
		if f.lang == langVue {
			s.languageServiceFor(s.docServiceKey(f), filepath.Dir(onDisk(s.root, path)), fx)
		}
	}
}

// serves reports whether svc answers for the documents opened on key: its
// own, and a .vue file's for the TypeScript server beside Vue's.
func (s *State) serves(svc *languageService, key serviceKey) bool {
	doc := s.servers.services[key]
	return doc != nil && (doc == svc || doc.beside == svc)
}

// uses reports whether a document opened on key keeps other running.
func (key serviceKey) uses(other serviceKey) bool {
	return key == other || key.root == other.root && key.lang == langVue && other.lang == langTypeScript
}

// besides are the services svc answers beside.
func (s *State) besides(svc *languageService) []*languageService {
	var out []*languageService
	for _, other := range s.servers.services {
		if other.beside == svc && !slices.Contains(out, other) {
			out = append(out, other)
		}
	}
	return out
}
