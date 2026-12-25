package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lspinstall"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/workspace"
)

// serverInstalls are Penne's own installs of language servers (Zed's way:
// a missing server is downloaded into Penne's folder, nothing global),
// done by deps.lspInstalls off the loop. Keyed by the server's program
// name (lsp.Server.Command, lspinstall.Recipes).
type serverInstalls struct {
	running       map[string]*serverJob // installs under way ("jdk": the Java runtime)
	failed        map[string]error      // the last install's error: said, not retried unasked
	list          map[string]serverInfo // what Settings ▸ Languages shows, read off the loop
	checked       bool                  // this session compared every eligible install with its pin
	checkedNative bool                  // native updates were checked before Node became eligible
}

// serverJob is one install's progress.
type serverJob struct{ done, total int64 }

// percent is how much of the download came (-1: unknown).
func (j *serverJob) percent() int {
	if j.total <= 0 {
		return -1
	}
	return int(j.done * 100 / j.total)
}

// serverInfo is what a server's row in Settings says, read off the loop.
type serverInfo struct {
	managed  string // the version Penne installed ("": none)
	pending  string // an update waiting for its first start
	outdated bool   // the pin moved past the version installed
	path     string // the program on PATH or in the usual folders
	node     string // Node on PATH or in Penne's managed installs
}

// The status bar's install controls.
const (
	idServerRetry   = "server.retry:" // + name
	idServerJava    = "server.java"
	idServerVue     = "server.vue"              // install what the current .vue file needs
	idServerNoVue   = "server.noVue"            // do not offer it again
	keyServer       = "server"                  // a server row's buttons: key:name:action
	keyServerChoice = "languages.serverChoice." // + language
	keyDownloads    = "languages.serverDownloads"
)

func serverChoiceKey(lang string) string { return keyServerChoice + lang }

// waiting reports an install of name under way or failed: no server
// starts for it until it lands or is retried.
func (in *serverInstalls) waiting(name string) bool {
	return in.running[name] != nil || in.failed[name] != nil
}

// downloads reports whether Penne installs missing servers itself.
func (s *State) downloads() bool {
	return s.deps.lspInstalls != nil && !s.settings.cfg.NoServerDownloads
}

// userLanguageServer reports a language whose server the user set.
func (s *State) userLanguageServer(lang string) bool {
	c, ok := s.settings.cfg.LanguageServers[lang]
	return ok && strings.TrimSpace(c.Command) != ""
}

// managedServer is Penne's install of name to run (an update first, then
// next is true), unless the user set the language's server.
func (s *State) managedServer(name string, own bool) (in lspinstall.Install, next, ok bool) {
	m := s.deps.lspInstalls
	if !own || m == nil || s.serverRemoved(name) {
		return lspinstall.Install{}, false, false
	}
	in, ok = m.Installed(name)
	if !ok {
		return in, false, false
	}
	cur, _ := m.Current(name)
	return in, cur.Version != in.Version, true
}

// autoInstall reports whether a missing server is downloaded without
// asking: downloads are on, Penne has a recipe that runs here, and it was
// not removed by hand.
func (s *State) autoInstall(name string) bool {
	if !s.downloads() || s.serverRemoved(name) || s.servers.events != nil { // a snapshot installs nothing
		return false
	}
	_, ok := s.serverRecipe(name)
	return ok
}

// serverRecipe is how Penne installs name here (none without a manager).
func (s *State) serverRecipe(name string) (lspinstall.Recipe, bool) {
	if s.deps.lspInstalls == nil {
		return lspinstall.Recipe{}, false
	}
	return s.deps.lspInstalls.Recipe(name)
}

// serverChoice is the built-in option shown in Settings. It reads only
// state populated by refreshServerList, so View does no filesystem work.
func (s *State) serverChoice(lang string) string {
	if choice := s.settings.cfg.LanguageServerChoices[lang]; choice != "" {
		return choice
	}
	if option, ok := s.cachedLegacyServerOption(lang); ok {
		return option.ID
	}
	return lsp.DefaultServerOption(lang)
}

// cachedLegacyServerOption preserves an old default after its installed
// server appears in the background server list.
func (s *State) cachedLegacyServerOption(lang string) (lsp.ServerOption, bool) {
	if s.settings.cfg.LanguageServerChoices[lang] != "" {
		return lsp.ServerOption{}, false
	}
	for _, option := range lsp.ServerOptions(lang) {
		if !option.Legacy {
			continue
		}
		info := s.installs.list[option.Server.Command]
		if info.path != "" || info.managed != "" {
			return option, true
		}
	}
	return lsp.ServerOption{}, false
}

// installedLegacyServerOption checks PATH and Penne's manifest while a file
// is being served, before Settings has necessarily loaded its status list.
func (s *State) installedLegacyServerOption(lang string) (lsp.ServerOption, bool) {
	if option, ok := s.cachedLegacyServerOption(lang); ok {
		return option, true
	}
	if s.settings.cfg.LanguageServerChoices[lang] != "" || s.userLanguageServer(lang) {
		return lsp.ServerOption{}, false
	}
	for _, option := range lsp.ServerOptions(lang) {
		if !option.Legacy {
			continue
		}
		if _, ok := s.deps.lspFind(option.Server.Command); ok {
			return option, true
		}
		if _, _, ok := s.managedServer(option.Server.Command, true); ok {
			return option, true
		}
	}
	return lsp.ServerOption{}, false
}

// projectUsesNode means this project has package.json or an open
// JavaScript/TypeScript-family file. It uses the already scanned tree.
func (s *State) projectUsesNode(root string) bool {
	var entries []workspace.Entry
	if root == s.rootAbs() {
		entries = s.entries.Children
	} else {
		for _, folder := range s.folders {
			if folder.path == root && folder.scanned {
				entries = folder.entries.Children
				break
			}
		}
	}
	var hasPackageJSON func([]workspace.Entry) bool
	hasPackageJSON = func(entries []workspace.Entry) bool {
		for _, entry := range entries {
			if entry.Name == "package.json" && !entry.Dir {
				return true
			}
			if hasPackageJSON(entry.Children) {
				return true
			}
		}
		return false
	}
	if root != s.rootAbs() && hasPackageJSON(s.entries.Children) {
		return true
	}
	if hasPackageJSON(entries) {
		return true
	}
	for i := range s.panes {
		for _, tab := range s.panes[i].tabs {
			f := s.files[tab.path]
			if f != nil && f.ready() && s.languageRoot(f.path) == root && nodeLanguage(f.lang) {
				return true
			}
		}
	}
	return false
}

func nodeLanguage(lang string) bool {
	switch lang {
	case "javascript", "typescript", "tsx", "vue", "svelte":
		return true
	default:
		return false
	}
}

// restartLanguage drops the current service so the next sync picks up a
// changed built-in server choice.
func (s *State) restartLanguage(lang string) {
	for key, svc := range s.servers.services {
		if key.lang != lang {
			continue
		}
		svc.cancel()
		s.languageDropped(svc)
	}
	delete(s.servers.missing, lang)
	for key := range s.servers.failed {
		if key.lang == lang {
			delete(s.servers.failed, key)
		}
	}
}

// installServer downloads name's pinned version off the loop; the status
// bar shows it, and the sync after it lands starts the server.
func (s *State) installServer(name string, fx flatte.Effects[State]) {
	m := s.deps.lspInstalls
	if m == nil || s.installs.running[name] != nil {
		return
	}
	job := s.startJob(name)
	flatte.Go(fx, "lsp.install."+name,
		func(ctx context.Context) (lspinstall.Install, error) {
			return m.Install(ctx, name, jobProgress(job, fx))
		},
		func(s *State, in lspinstall.Install, err error) { s.serverInstalled(name, in, err, fx) })
}

func (s *State) startJob(name string) *serverJob {
	if s.installs.running == nil {
		s.installs.running = map[string]*serverJob{}
	}
	job := &serverJob{}
	s.installs.running[name] = job
	delete(s.installs.failed, name)
	return job
}

// jobProgress tells the loop how a download goes, at most once a percent.
func jobProgress(job *serverJob, fx flatte.Effects[State]) func(done, total int64) {
	last := -1
	return func(done, total int64) {
		if total <= 0 {
			return
		}
		p := int(done * 100 / total)
		if p == last {
			return
		}
		last = p
		fx.Send(flatte.Named("lsp.install.progress", func(*State) { job.done, job.total = done, total }))
	}
}

// serverInstalled is an install's end: the server starts (a running one
// on an older version restarts on the new one), or the failure is said.
func (s *State) serverInstalled(name string, in lspinstall.Install, err error, fx flatte.Effects[State]) {
	delete(s.installs.running, name)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		if s.installs.failed == nil {
			s.installs.failed = map[string]error{}
		}
		s.installs.failed[name] = err
	} else {
		s.notice = name + " " + in.Version + " installed"
		s.restartServers(name)
	}
	s.refreshServerList(fx)
	s.syncLanguage(fx)
}

// restartServers ends the services that run name (and forgets that it was
// missing), so the next sync starts them on what is installed now.
func (s *State) restartServers(name string) {
	if name == lsp.VueServer {
		for _, w := range s.windowsNow() {
			clear(w.s.servers.vue) // look again
		}
	}
	for _, lang := range lsp.ServerLanguages(name) {
		delete(s.servers.missing, lang)
	}
	for key, svc := range s.servers.services {
		if svc.server == name || svc.managed != nil && svc.managed.Name == name {
			svc.cancel()
			s.languageDropped(svc)
		}
		delete(s.servers.failed, key)
	}
}

// managedEvent follows an update's first start: started, it replaces the
// version before it; failed, it is dropped and that version starts again.
// It reports whether the event is used up.
func (s *State) managedEvent(svc *languageService, e lsp.Event, fx flatte.Effects[State]) bool {
	m := s.deps.lspInstalls
	if m == nil || svc.managed == nil || !svc.pending || s.servers.services[svc.key] != svc {
		return false
	}
	name, version := svc.managed.Name, svc.managed.Version
	switch e.Kind {
	case lsp.EventReady:
		svc.pending = false
		flatte.Go(fx, "lsp.install.promote."+name,
			func(context.Context) (struct{}, error) { return struct{}{}, m.Promote(name, version) },
			func(s *State, _ struct{}, _ error) { s.refreshServerList(fx) })
		return false
	case lsp.EventUnavailable, lsp.EventFailed:
		svc.cancel()
		s.languageDropped(svc)
		flatte.Go(fx, "lsp.install.reject."+name,
			func(context.Context) (struct{}, error) { return struct{}{}, m.Reject(name, version) },
			func(s *State, _ struct{}, _ error) {
				s.notice = name + " " + version + " did not start: the version before it runs instead"
				delete(s.servers.failed, svc.key)
				s.refreshServerList(fx)
				s.syncLanguage(fx)
			})
		return true
	}
	return false
}

// checkServerUpdates, once a session and at most daily, installs the
// pinned versions of servers installed at older ones, beside them: each
// starts the next time its server does, and replaces the old one once it
// has started cleanly.
func (s *State) checkServerUpdates(fx flatte.Effects[State], nodeAllowed bool) {
	m := s.deps.lspInstalls
	if m == nil || !s.downloads() || s.installs.checked || s.servers.events != nil {
		return
	}
	if !nodeAllowed && s.installs.checkedNative {
		return
	}
	if nodeAllowed {
		s.installs.checked = true
	} else {
		s.installs.checkedNative = true
	}
	flatte.Go(fx, "lsp.install.updates",
		func(ctx context.Context) ([]string, error) {
			if !m.UpdateDue() {
				return nil, nil
			}
			var updated []string
			for _, name := range m.Installable() {
				r, ok := m.Recipe(name)
				if !ok || len(r.NPM) > 0 && !nodeAllowed {
					continue
				}
				if !m.Outdated(name) {
					continue
				}
				if _, err := m.Install(ctx, name, nil); err == nil {
					updated = append(updated, name)
				}
			}
			if nodeAllowed {
				return updated, m.MarkChecked()
			}
			return updated, nil
		},
		func(s *State, updated []string, _ error) {
			if len(updated) > 0 {
				s.refreshServerList(fx)
			}
		})
}

// installJava downloads a JDK for jdtls, then installs jdtls on it.
func (s *State) installJava(fx flatte.Effects[State]) {
	m := s.deps.lspInstalls
	if m == nil || s.installs.running["jdk"] != nil {
		return
	}
	job := s.startJob("jdk")
	flatte.Go(fx, "lsp.install.jdk",
		func(ctx context.Context) (struct{}, error) {
			return struct{}{}, m.InstallJava(ctx, jobProgress(job, fx))
		},
		func(s *State, _ struct{}, err error) {
			delete(s.installs.running, "jdk")
			if err != nil {
				if s.installs.failed == nil {
					s.installs.failed = map[string]error{}
				}
				s.installs.failed["jdtls"] = fmt.Errorf("Java: %w", err)
				return
			}
			delete(s.installs.failed, "jdtls")
			s.installServer("jdtls", fx)
		})
}

// removeServer deletes Penne's install of name; its servers stop, and it
// is not downloaded again this session unless asked.
func (s *State) removeServer(name string, fx flatte.Effects[State]) {
	m := s.deps.lspInstalls
	if m == nil {
		return
	}
	s.setServerRemoved(name, true, fx)
	s.restartServers(name)
	flatte.Go(fx, "lsp.install.remove."+name,
		func(context.Context) (struct{}, error) { return struct{}{}, m.Remove(name) },
		func(s *State, _ struct{}, err error) {
			if err != nil {
				s.notice = "Could not remove " + name + ": " + err.Error()
			}
			s.refreshServerList(fx)
			s.syncLanguage(fx)
		})
}

// serverRemoved reports a server the user removed (settings: removedServers).
func (s *State) serverRemoved(name string) bool {
	return slices.Contains(s.settings.cfg.RemovedServers, name)
}

// setServerRemoved records, in the settings file, whether name was removed.
func (s *State) setServerRemoved(name string, removed bool, fx flatte.Effects[State]) {
	c := &s.settings.cfg
	if s.serverRemoved(name) == removed {
		return
	}
	if removed {
		c.RemovedServers = append(slices.Clone(c.RemovedServers), name)
		sort.Strings(c.RemovedServers)
	} else {
		c.RemovedServers = slices.DeleteFunc(slices.Clone(c.RemovedServers), func(n string) bool { return n == name })
		if len(c.RemovedServers) == 0 {
			c.RemovedServers = nil
		}
	}
	s.saveSettings(fx)
}

// retryServer forgets name's failed install and tries again.
func (s *State) retryServer(name string, fx flatte.Effects[State]) {
	delete(s.installs.failed, name)
	s.setServerRemoved(name, false, fx)
	s.installServer(name, fx)
}

// refreshServerList reads, off the loop, what each server's row says.
func (s *State) refreshServerList(fx flatte.Effects[State]) {
	m, find := s.deps.lspInstalls, s.deps.lspFind
	names := builtinServerNames()
	flatte.Latest(fx, "lsp.install.list",
		func(context.Context) (map[string]serverInfo, error) {
			node, _ := find("node")
			if node == "" && m != nil {
				if in, ok := m.Current("node"); ok {
					node = in.Command
				}
			}
			out := make(map[string]serverInfo, len(names))
			for _, n := range names {
				info := serverInfo{node: node}
				if path, ok := find(n); ok {
					info.path = path
				}
				if m != nil {
					if cur, ok := m.Current(n); ok {
						info.managed = cur.Version
					}
					if in, ok := m.Installed(n); ok && in.Version != info.managed {
						info.pending = in.Version
					}
					info.outdated = m.Outdated(n)
				}
				out[n] = info
			}
			return out, nil
		},
		func(s *State, list map[string]serverInfo, _ error) { s.installs.list = list })
}

// builtinServerNames are the built-in servers' programs, sorted, each once.
func builtinServerNames() []string {
	return lsp.ServerNames()
}

// serverLanguages names the languages name serves, as Settings lists them.
func serverLanguages(name string) string {
	var langs []string
	for _, lang := range lsp.ServerLanguages(name) {
		langs = append(langs, syntax.DisplayName(lang))
	}
	sort.Strings(langs)
	return strings.Join(langs, ", ")
}

// serverDataDir is a folder of the server's own for one workspace (jdtls
// keeps its index there), under Penne's state folder.
func (s *State) serverDataDir(key serviceKey) string {
	dir, err := s.deps.stateDir()
	if err != nil {
		dir = filepath.Join(key.root, ".penne")
	}
	h := sha256.Sum256([]byte(key.root))
	return filepath.Join(dir, "servers", key.lang, filepath.Base(key.root)+"-"+hex.EncodeToString(h[:6]))
}

// failureText says why name's install failed, plainly.
func failureText(name string, err error) string {
	switch {
	case errors.Is(err, lspinstall.ErrNeedsJava):
		return name + " needs Java " + strconv.Itoa(lspinstall.JavaFeature) + " or newer, which this computer does not have"
	case errors.Is(err, lspinstall.ErrNeedsGo):
		return name + " is built with Go, which is not installed (go.dev/dl)"
	}
	return name + " was not installed: " + err.Error()
}

// installNews is what the status bar says of installs: those under way,
// and the current file's server's failure.
func (s *State) installNews() (runs [][]layout.Run, failed string) {
	names := make([]string, 0, len(s.installs.running))
	for n := range s.installs.running {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		text := "Installing " + n + "…"
		if n == "jdk" {
			text = "Downloading Java…"
		}
		if p := s.installs.running[n].percent(); p >= 0 {
			text += " " + strconv.Itoa(p) + "%"
		}
		runs = append(runs, []layout.Run{{Text: text, Style: subtle}})
	}
	if f := s.currentFile(); f.ready() && !s.userLanguageServer(f.lang) {
		name := ""
		if svc := s.servers.services[s.serviceKeyOf(f.openFile)]; svc != nil {
			name = svc.server
		} else if server, ok := s.languageServerFor(f.lang); ok {
			name = server.Command
		}
		if err := s.installs.failed[name]; err != nil && s.installs.running[name] == nil {
			runs = append(runs, []layout.Run{{Text: failureText(name, err), Style: strong}})
			failed = name
		}
	}
	if s.vueOffered() {
		runs = append(runs, []layout.Run{{Text: "Vue code navigation needs its language server", Style: strong}})
	}
	return runs, failed
}

// installActions are the status bar's buttons for a failed install.
func (s *State) installActions(name string) []layout.Node {
	if s.vueOffered() {
		return []layout.Node{
			layout.Button{NodeBase: layout.NodeBase{ID: idServerVue, Tooltip: "Into Penne's folder, nothing global"}, Label: "Install", Plain: true},
			layout.Button{NodeBase: layout.NodeBase{ID: idServerNoVue, Tooltip: "Settings ▸ Languages installs it later"}, Label: "Not Now", Plain: true},
		}
	}
	if name == "" {
		return nil
	}
	if errors.Is(s.installs.failed[name], lspinstall.ErrNeedsJava) {
		return []layout.Node{layout.Button{NodeBase: layout.NodeBase{ID: idServerJava, Tooltip: "Download a Temurin JDK " + strconv.Itoa(lspinstall.JavaFeature) + " into Penne's folder"}, Label: "Download Java", Plain: true}}
	}
	return []layout.Node{layout.Button{NodeBase: layout.NodeBase{ID: idServerRetry + name}, Label: "Retry", Plain: true}}
}

// serverStatusClick is a press on the status bar's Retry or Download Java.
func (s *State) serverStatusClick(target string, fx flatte.Effects[State]) bool {
	if s.serverSaysClick(target, fx) {
		return true
	}
	if name, ok := strings.CutPrefix(target, idServerRetry); ok {
		s.retryServer(name, fx)
		return true
	}
	switch target {
	case idServerVue:
		s.installVue(fx)
		return true
	case idServerNoVue:
		s.setServerRemoved(lsp.VueServer, true, fx)
		return true
	}
	if target == idServerJava {
		s.installJava(fx)
		return true
	}
	return false
}

// serverSettings are Settings ▸ Languages' servers: the switch for
// downloads, then a row per server with where it comes from and what can
// be done with it.
func (s *State) serverSettings() []settingDef {
	c := &s.settings.cfg
	defs := []settingDef{{key: keyDownloads, group: "languages", section: "Language servers", name: "Download language servers",
		about:   "A missing server is downloaded into Penne's own folder, nothing global, and kept up to date. Off: servers come from your PATH.",
		control: func() layout.Node { return switchOf(keyDownloads, !c.NoServerDownloads) }, changed: c.NoServerDownloads, reset: func() { c.NoServerDownloads = false }}}
	choiceLangs := lsp.ServerChoiceLanguages()
	customLangs := make([]string, 0, len(c.LanguageServers))
	for lang := range c.LanguageServers {
		if !slices.Contains(choiceLangs, lang) && s.userLanguageServer(lang) {
			customLangs = append(customLangs, lang)
		}
	}
	sort.Strings(customLangs)
	for _, lang := range customLangs {
		command := strings.TrimSpace(c.LanguageServers[lang].Command)
		defs = append(defs, settingDef{key: "languages.serverCustom." + lang, group: "languages", section: "Language servers",
			name: syntax.DisplayName(lang) + " server", about: "Your custom setting runs " + command + ". Node use depends on that command.",
			also: "lsp language server " + lang})
	}
	for _, lang := range choiceLangs {
		if s.userLanguageServer(lang) {
			command := strings.TrimSpace(c.LanguageServers[lang].Command)
			defs = append(defs, settingDef{key: serverChoiceKey(lang) + ":custom", group: "languages", section: "Language servers",
				name: syntax.DisplayName(lang) + " server", about: "Your custom setting runs " + command + ". Node use depends on that command.",
				also: "lsp language server " + lang})
			continue
		}
		description := "Select the server Penne uses for " + syntax.DisplayName(lang) + "."
		switch lang {
		case "python":
			description = "ty is a native Rust type checker with a full language server. Pyright is the previous Node-based server."
		case "bash":
			description = "ShellCheck supplies shell diagnostics without Node. The optional Bash Language Server needs Node.js."
		}
		defs = append(defs, settingDef{key: serverChoiceKey(lang), group: "languages", section: "Language servers",
			name: syntax.DisplayName(lang) + " server", about: description,
			control: func() layout.Node { return s.choiceOf(serverChoiceKey(lang)) }, changed: c.LanguageServerChoices[lang] != "",
			reset: func() {
				c.LanguageServerChoices = cloneStringMap(c.LanguageServerChoices)
				delete(c.LanguageServerChoices, lang)
			},
			also: "lsp language server node native " + lang})
	}
	for _, name := range builtinServerNames() {
		about, actions := s.serverRow(name)
		if svc := s.runningServer(name); svc != nil {
			about, actions = about+svc.doing(), append(actions, "Log")
		}
		var buttons []layout.Node
		for _, a := range actions {
			buttons = append(buttons, layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + keyServer + ":" + name + ":" + strings.ToLower(a)}, Label: a})
		}
		control := func() layout.Node {
			return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: buttons}
		}
		defs = append(defs, settingDef{key: keyServer + ":" + name, group: "languages", section: "Language servers",
			name: name, about: serverLanguages(name) + ". " + about, control: control, also: "lsp language server install update remove"})
	}
	return defs
}

// serverRow is what a server's row says and the buttons it has.
func (s *State) serverRow(name string) (about string, actions []string) {
	defer func() {
		if lsp.ServerRequiresNode(name) {
			if s.installs.list[name].node != "" {
				about += " Requires Node.js (available)."
			} else {
				about += " Requires Node.js (missing)."
				if name == "yaml-language-server" {
					about += " YAML has no schema completion without this server."
				}
			}
		} else {
			about += " No Node.js required."
		}
	}()
	for _, lang := range lsp.ServerLanguages(name) {
		if s.userLanguageServer(lang) && strings.TrimSpace(s.settings.cfg.LanguageServers[lang].Command) == name {
			return "Your setting runs " + strings.TrimSpace(s.settings.cfg.LanguageServers[lang].Command) + ".", nil
		}
	}
	if job := s.installs.running[name]; job != nil {
		if p := job.percent(); p >= 0 {
			return "Installing… " + strconv.Itoa(p) + "%", nil
		}
		return "Installing…", nil
	}
	if err := s.installs.failed[name]; err != nil {
		if errors.Is(err, lspinstall.ErrNeedsJava) {
			return failureText(name, err) + ".", []string{"Java", "Retry"}
		}
		return failureText(name, err) + ".", []string{"Retry"}
	}
	info := s.installs.list[name]
	r, recipe := s.serverRecipe(name)
	switch {
	case info.path != "":
		about = "On your PATH: " + s.tildePath(info.path) + "."
		if lsp.ServerRequiresNode(name) && info.node == "" && recipe {
			about += " Node.js is missing; install a managed copy to run it."
			actions = []string{"Install"}
		}
		return about, actions
	case info.managed != "":
		about = "Installed by Penne: " + info.managed
		if info.pending != "" {
			about += "; " + info.pending + " starts next"
		}
		actions = []string{"Remove"}
		if recipe && info.outdated {
			about += "; " + r.Version + " is out"
			actions = []string{"Update", "Remove"}
		}
		return about + ".", actions
	case s.deps.lspInstalls == nil:
		return "Not installed. " + installHint(name), nil
	case !recipe:
		return "Not installed; Penne has no download of it for this computer. " + installHint(name), nil
	case s.serverRemoved(name):
		return "Removed; Penne will not download it again until you install it.", []string{"Install"}
	case name == lsp.VueServer:
		return "Not installed; Penne offers it when a .vue file is opened (" + r.Version + ", " + r.Kind() + ").", []string{"Install"}
	case s.downloads():
		if lsp.ServerRequiresNode(name) && !s.projectUsesNode(s.rootAbs()) {
			if s.serverExplicitlySelected(name) {
				return "Not installed; needs Node.js. Penne downloads it when this selected server first runs.", []string{"Install"}
			}
			return "Not installed; Node.js servers run after a JavaScript/TypeScript file is opened or package.json is present.", []string{"Install"}
		}
		return "Not installed; Penne downloads " + r.Version + " (" + r.Kind() + ") when a file needs it.", []string{"Install"}
	}
	return "Not installed (" + r.Version + ", " + r.Kind() + ").", []string{"Install"}
}

func (s *State) serverExplicitlySelected(name string) bool {
	for _, lang := range lsp.ServerLanguages(name) {
		if s.settings.cfg.LanguageServerChoices[lang] == name {
			return true
		}
	}
	return false
}

// installHint is the built-in table's install command for name.
func installHint(name string) string {
	for _, lang := range lsp.ServerLanguages(name) {
		for _, option := range lsp.ServerOptions(lang) {
			if option.Server.Command == name && option.Server.Install != "" {
				return "Install it with: " + option.Server.Install
			}
		}
	}
	return ""
}

// serverAction is a press on a server row's button (option: name:action).
func (s *State) serverAction(option string, fx flatte.Effects[State]) {
	name, action, _ := strings.Cut(option, ":")
	switch action {
	case "install", "update", "retry":
		if name == lsp.VueServer {
			s.installVue(fx)
			return
		}
		s.retryServer(name, fx)
	case "remove":
		s.removeServer(name, fx)
	case "java":
		s.installJava(fx)
	case "log":
		if svc := s.runningServer(name); svc != nil {
			s.openServerLog(svc, fx)
		}
	}
}
