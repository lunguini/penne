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
)

// serverInstalls are Penne's own installs of language servers (Zed's way:
// a missing server is downloaded into Penne's folder, nothing global),
// done by deps.lspInstalls off the loop. Keyed by the server's program
// name (lsp.Server.Command, lspinstall.Recipes).
type serverInstalls struct {
	running map[string]*serverJob // installs under way ("jdk": the Java runtime)
	failed  map[string]error      // the last install's error: said, not retried unasked
	list    map[string]serverInfo // what Settings ▸ Languages shows, read off the loop
	checked bool                  // this session compared the installs with their pins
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
}

// The status bar's install controls.
const (
	idServerRetry = "server.retry:" // + name
	idServerJava  = "server.java"
	keyServer     = "server" // a server row's buttons: key:name:action
	keyDownloads  = "languages.serverDownloads"
)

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
	for lang, server := range lsp.Servers {
		if server.Command == name {
			delete(s.servers.missing, lang)
		}
	}
	for key, svc := range s.servers.services {
		if svc.managed != nil && svc.managed.Name == name || !s.userLanguageServer(key.lang) && builtinCommand(key.lang) == name {
			svc.cancel()
			s.languageDropped(svc)
		}
		delete(s.servers.failed, key)
	}
}

func builtinCommand(lang string) string { return lsp.Servers[lang].Command }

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
func (s *State) checkServerUpdates(fx flatte.Effects[State]) {
	m := s.deps.lspInstalls
	if m == nil || !s.downloads() || s.installs.checked || s.servers.events != nil {
		return
	}
	s.installs.checked = true
	flatte.Go(fx, "lsp.install.updates",
		func(ctx context.Context) ([]string, error) {
			if !m.UpdateDue() {
				return nil, nil
			}
			var updated []string
			for _, name := range m.Installable() {
				if !m.Outdated(name) {
					continue
				}
				if _, err := m.Install(ctx, name, nil); err == nil {
					updated = append(updated, name)
				}
			}
			return updated, m.MarkChecked()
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
			out := make(map[string]serverInfo, len(names))
			for _, n := range names {
				var info serverInfo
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
	var names []string
	for _, server := range lsp.Servers {
		if !slices.Contains(names, server.Command) {
			names = append(names, server.Command)
		}
	}
	sort.Strings(names)
	return names
}

// serverLanguages names the languages name serves, as Settings lists them.
func serverLanguages(name string) string {
	var langs []string
	for lang, server := range lsp.Servers {
		if server.Command == name && !slices.Contains(langs, syntax.DisplayName(lang)) {
			langs = append(langs, syntax.DisplayName(lang))
		}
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
		name := builtinCommand(f.lang)
		if err := s.installs.failed[name]; err != nil && s.installs.running[name] == nil {
			runs = append(runs, []layout.Run{{Text: failureText(name, err), Style: strong}})
			failed = name
		}
	}
	return runs, failed
}

// installActions are the status bar's buttons for a failed install.
func (s *State) installActions(name string) []layout.Node {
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
	if name, ok := strings.CutPrefix(target, idServerRetry); ok {
		s.retryServer(name, fx)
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
	for _, name := range builtinServerNames() {
		about, actions := s.serverRow(name)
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
	for lang, server := range lsp.Servers {
		if server.Command == name && s.userLanguageServer(lang) {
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
		return "On your PATH: " + tildePath(info.path) + ".", nil
	case info.managed != "":
		about = "Installed by Penne: " + info.managed
		if info.pending != "" {
			about += "; " + info.pending + " starts next"
		}
		actions = []string{"Remove"}
		if r, ok := s.serverRecipe(name); ok && info.outdated {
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
	case s.downloads():
		return "Not installed; Penne downloads " + r.Version + " (" + r.Kind() + ") when a file needs it.", []string{"Install"}
	}
	return "Not installed (" + r.Version + ", " + r.Kind() + ").", []string{"Install"}
}

// installHint is the built-in table's install command for name.
func installHint(name string) string {
	for _, server := range lsp.Servers {
		if server.Command == name && server.Install != "" {
			return "Install it with: " + server.Install
		}
	}
	return ""
}

// serverAction is a press on a server row's button (option: name:action).
func (s *State) serverAction(option string, fx flatte.Effects[State]) {
	name, action, _ := strings.Cut(option, ":")
	switch action {
	case "install", "update", "retry":
		s.retryServer(name, fx)
	case "remove":
		s.removeServer(name, fx)
	case "java":
		s.installJava(fx)
	}
}
