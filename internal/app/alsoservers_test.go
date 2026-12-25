package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lint"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
)

const serverESLint = "vscode-eslint-language-server"

// linted is a project that uses ESLint, and the servers of its files.
type linted struct {
	d                *flatest.Driver[State]
	root             string
	ts, vue, eslint  *lsptest.Server
	noESLint, noType atomic.Bool // their programs end as they start
}

// finds is what a server says of every document: one problem.
func finds(message string) func(string, int32) []protocol.Diagnostic {
	return func(string, int32) []protocol.Diagnostic {
		return []protocol.Diagnostic{{Range: appRange(0, 0, 0, 6), Severity: protocol.DiagnosticSeverityError, Message: protocol.String(message)}}
	}
}

// lintedProject opens path in a project with the packages given beside
// Vue's; tools are the programs found on PATH beside Node.
func lintedProject(t *testing.T, path string, packages map[string]string, tools ...string) *linted {
	t.Helper()
	all := map[string]string{"vue": "3.5.0", "@vue/language-server": "3.4.4"}
	for name, version := range packages {
		all[name] = version
	}
	l := &linted{root: vueFixture(t, all), ts: lsptest.New(), vue: lsptest.New(), eslint: lsptest.New()}
	if err := os.WriteFile(filepath.Join(l.root, "eslint.config.mjs"), []byte("export default []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l.ts.Diagnostics, l.vue.Diagnostics, l.eslint.Diagnostics = finds("a type"), finds("a tag"), finds("a rule")
	l.d = launch(t, l.root, withVueServers(l.vue, l.ts, append(tools, "node")...), func(d *deps) {
		others := d.lspFactory
		d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
			if filepath.Base(command) == serverESLint {
				if l.noESLint.Load() {
					return nil, errors.New("it ended")
				}
				return l.eslint.Start(command, args, root)
			}
			if l.noType.Load() {
				return nil, errors.New("it ended")
			}
			return others(command, args, root)
		}
	})
	openAll(t, l.d, path)
	return l
}

func (l *linted) said() []string {
	var out []string
	for _, d := range l.d.State().currentFile().diagnostics.items {
		out = append(out, d.message)
	}
	slices.Sort(out)
	return out
}

func (l *linted) waitSaid(t *testing.T, want ...string) {
	t.Helper()
	waitFor(t, l.d, strings.Join(want, ", "), func(*State) bool { return slices.Equal(l.said(), want) })
}

var withESLint = map[string]string{"eslint": "10.0.0"}

// ESLint runs beside the TypeScript server and Vue's in a project that uses
// it, once for all its files, and each server keeps what it said. When it
// dies, what the others said stays, and they go on.
func TestESLintBesideOtherServers(t *testing.T) {
	t.Parallel()
	l := lintedProject(t, "src/main.ts", withESLint, serverTS, serverESLint)
	l.waitSaid(t, "a rule", "a type")
	openAll(t, l.d, "src/App.vue")
	l.waitSaid(t, "a rule", "a tag", "a type")
	if l.eslint.Starts() != 1 || l.ts.Starts() != 1 {
		t.Fatalf("ESLint's server started %d times, TypeScript's %d", l.eslint.Starts(), l.ts.Starts())
	}
	if got := runningServers(l.d.State()); got != "_eslint typescript vue" {
		t.Fatalf("running: %s", got)
	}
	if settings := l.eslint.Settings(); len(settings) == 0 || !strings.Contains(string(settings[0]), `"uri":"`+string(uri.File(l.root))) {
		t.Fatalf("ESLint is not told its folder: %s", settings)
	}
	l.noESLint.Store(true)
	l.eslint.Crash()
	l.waitSaid(t, "a tag", "a type")
	if s := l.d.State(); !strings.HasPrefix(s.notice, "ESLint stopped") || s.servingService(s.currentFile().openFile) == nil {
		t.Fatalf("notice %q", s.notice)
	}
	openAll(t, l.d, "src/main.ts")
	l.waitSaid(t, "a type")
}

// A project without ESLint among its packages runs none of its
// configuration, which is code.
func TestESLintRunsOnlyWhereItIsInstalled(t *testing.T) {
	t.Parallel()
	l := lintedProject(t, "src/main.ts", nil, serverTS, serverESLint)
	l.waitSaid(t, "a type")
	openAll(t, l.d, "src/App.vue")
	l.waitSaid(t, "a tag", "a type")
	if l.eslint.Starts() != 0 {
		t.Fatal("ESLint's server runs")
	}
	// Installed since, it runs for the next file opened.
	at := filepath.Join(l.root, "node_modules/eslint")
	if err := errors.Join(os.MkdirAll(at, 0o750), os.WriteFile(filepath.Join(at, "package.json"), []byte(`{"version":"10.0.0"}`), 0o600)); err != nil {
		t.Fatal(err)
	}
	openAll(t, l.d, "src/old.js")
	l.waitSaid(t, "a rule", "a type")
}

// Where the language's own server is missing, or gives up, ESLint still
// says what it finds; the own one takes over when it is there.
func TestESLintWithoutTheOtherServer(t *testing.T) {
	t.Parallel()
	l := lintedProject(t, "src/main.ts", withESLint, serverESLint)
	l.waitSaid(t, "a rule")
	s := l.d.State()
	if l.ts.Starts() != 0 || !s.servers.missing[langTypeScript] {
		t.Fatal("TypeScript's server is not missing")
	}
	s.goToDefinition(flatte.Effects[State]{})
	if !strings.Contains(s.notice, "language server") {
		t.Errorf("without a server for definitions: %q", s.notice)
	}
	s.deps.lspFind = func(name string) (string, bool) { return "/bin/" + name, true }
	s.restartServers(serverTS)
	s.syncLanguage(flatte.Effects[State]{})
	l.waitSaid(t, "a rule", "a type")
	if l.eslint.Starts() != 1 {
		t.Errorf("ESLint's server started %d times", l.eslint.Starts())
	}
}

// Turned off in Settings it stops, with what it said; turned on it is back.
func TestESLintTurnedOff(t *testing.T) {
	t.Parallel()
	l := lintedProject(t, "src/main.ts", withESLint, serverTS, serverESLint)
	l.waitSaid(t, "a rule", "a type")
	s := l.d.State()
	s.turnServer(serverESLint, false, flatte.Effects[State]{})
	l.d.Send(key(flatte.KeyEscape))
	l.waitSaid(t, "a type")
	s.turnServer(serverESLint, true, flatte.Effects[State]{})
	l.d.Send(key(flatte.KeyEscape))
	l.waitSaid(t, "a rule", "a type")
}

// The fixes of every server are listed together, one two have once, and a
// command runs on the server it came from.
func TestFixesOfSeveralServers(t *testing.T) {
	t.Parallel()
	fix := func(titles ...string) func(context.Context, *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		return func(context.Context, *protocol.CodeActionParams) (out []protocol.CommandOrCodeAction, _ error) {
			for _, title := range titles {
				out = append(out, &protocol.CodeAction{Title: title, Kind: protoKind(protocol.CodeActionKindQuickFix), Command: protocol.Command{Title: title, Command: "lsptest.fix"}})
			}
			return out, nil
		}
	}
	l := lintedProject(t, "package.json", withESLint, serverTS, serverESLint)
	ran := make(chan string, 1)
	l.ts.CodeActions, l.eslint.CodeActions = fix("Import it", "Remove it"), fix("Remove it", "Fix the rule")
	l.eslint.ExecuteCommand = func(context.Context, *protocol.ExecuteCommandParams, protocol.Client) (protocol.LSPAny, error) {
		ran <- "ESLint"
		return nil, nil
	}
	openAll(t, l.d, "src/main.ts")
	l.waitSaid(t, "a rule", "a type")
	l.d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModAlt})
	var titles []string
	waitFor(t, l.d, "the fixes", func(s *State) bool {
		titles = nil
		for _, a := range s.quickFix.actions {
			titles = append(titles, a.title)
		}
		return len(titles) >= 3
	})
	if want := []string{"Import it", "Remove it", "Fix the rule"}; !slices.Equal(titles[:3], want) {
		t.Fatalf("listed %q, want %q first", titles, want)
	}
	l.d.State().quickFix.cursor = 2
	l.d.Send(key(flatte.KeyEnter))
	l.d.Settle()
	testwait.Recv(t, ran, "ESLint's fix to run")
}

// Fix on save is off until it is turned on; then a save has ESLint's fixes
// in it, and with ESLint chosen to format, Reformat makes them too.
func TestESLintFixesOnSave(t *testing.T) {
	t.Parallel()
	l := lintedFixes(t)
	s := l.d.State()
	save := func(want string) {
		t.Helper()
		l.d.Send(cmdKey('s'))
		waitFor(t, l.d, "the save", func(s *State) bool { return !s.currentFile().doc.Dirty() && !s.currentFile().formatting })
		if got := onDiskText(t, l.root, "src/main.ts"); got != want {
			t.Fatalf("saved %q, want %q (%s)", got, want, l.d.State().notice)
		}
	}
	s.currentFile().doc.SetCursor(buffer.Pos{}, false)
	typeText(l.d, "a")
	const text = "import App from './App.vue'\n"
	save("a" + text)
	s.settings.cfg.Editor.FixOnSave = true
	typeText(l.d, "b")
	save("fixed ab" + text)

	s.settings.cfg.Editor.FixOnSave = false
	l.d.Send(cmdKey('z'))
	l.d.Settle()
	s.setFormatter(langTypeScript, "_eslint")
	before := s.currentFile().doc.Text().String()
	l.d.Send(flatte.MenuEvent{ID: mReformat})
	waitFor(t, l.d, "ESLint's format", func(s *State) bool { return s.currentFile().doc.Text().String() == "fixed "+before })
}

// lintedFixes is lintedProject with an ESLint that fixes a file by putting a
// word before it.
func lintedFixes(t *testing.T) *linted {
	t.Helper()
	l := lintedProject(t, "package.json", withESLint, serverTS, serverESLint)
	l.eslint.CodeActions = func(_ context.Context, p *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		if !slices.Contains(p.Context.Only, "source.fixAll.eslint") {
			return nil, nil
		}
		return []protocol.CommandOrCodeAction{&protocol.CodeAction{Title: "Fix all", Kind: protoKind("source.fixAll.eslint"),
			Edit: &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{p.TextDocument.URI: {protoEdit(0, 0, 0, 0, "fixed ")}}}}}, nil
	}
	openAll(t, l.d, "src/main.ts")
	l.waitSaid(t, "a rule", "a type")
	return l
}

// What the ESLint of Run Linters found in an open file goes once its server
// says it, and does not come back with the next run.
func TestESLintIsNotSaidTwice(t *testing.T) {
	t.Parallel()
	l := lintedProject(t, "package.json", withESLint, serverTS, serverESLint)
	s := l.d.State()
	i := slices.IndexFunc(lint.Linters, func(x lint.Linter) bool { return x.Name == "eslint" })
	found := map[string][]lsp.Diagnostic{filepath.Join(l.root, "src/main.ts"): {{Severity: lsp.SeverityError, Message: "a rule, by the linter"}}}
	s.lintFound(lint.Linters[i], l.root, found)
	openAll(t, l.d, "src/main.ts")
	l.waitSaid(t, "a rule", "a type")
	s.lintFound(lint.Linters[i], l.root, found)
	if got := l.said(); !slices.Equal(got, []string{"a rule", "a type"}) {
		t.Fatalf("said %q", got)
	}
}

// ESLint's own server beside the real TypeScript and Vue servers, run by
// hand: PENNE_ESLINT_TRY is a Vue project with its packages installed, which
// is only read, PENNE_ESLINT_FILE a .vue file of it, and PENNE_ESLINT_SERVERS
// a folder with the npm packages of servers to take before those installed.
func TestESLintRealServers(t *testing.T) {
	root, path := os.Getenv("PENNE_ESLINT_TRY"), os.Getenv("PENNE_ESLINT_FILE")
	if root == "" {
		t.Skip("PENNE_ESLINT_TRY is not set")
	}
	d := launch(t, root, func(d *deps) {
		d.lspServer, d.lspFactory = builtinLanguageServer, lsp.StartProcess
		d.lspFind = func(name string) (string, bool) {
			own := filepath.Join(os.Getenv("PENNE_ESLINT_SERVERS"), "node_modules", ".bin", name)
			if _, err := os.Stat(own); err == nil {
				return own, true
			}
			return lsp.FindExecutable(name)
		}
	})
	start := time.Now()
	openAll(t, d, path)
	s := d.State()
	f := s.currentFile()
	has := func(ok func(diagnostic) bool) bool { return slices.ContainsFunc(f.diagnostics.items, ok) }
	said := func(what string, ok func(*State) bool) {
		t.Helper()
		waitUntil(t, d, what, time.Minute, ok)
		t.Logf("%6d ms  %s", time.Since(start).Milliseconds(), what)
	}
	said("the servers", func(s *State) bool { return runningServers(s) == "_eslint typescript vue" })
	last := f.doc.Lines() - 1
	f.doc.SetCursor(buffer.Pos{Line: last, Col: len(f.doc.Line(last))}, false)
	start = time.Now()
	typeText(d, "\n<script lang=\"ts\">\nvar n: number = 'a'\nexport { n }\n") // the tag closes itself
	said("ESLint's word and TypeScript's", func(*State) bool {
		return has(func(d diagnostic) bool { return d.code == "no-var" }) && has(func(d diagnostic) bool { return strings.Contains(d.message, "not assignable") })
	})
	for _, item := range f.diagnostics.items {
		t.Logf("  %d: %s %s %s", item.line+1, item.source, item.code, item.message)
	}
	i := slices.IndexFunc(f.diagnostics.items, func(item diagnostic) bool { return item.code == "no-var" })
	if i < 0 {
		t.Fatal("ESLint does not mind var")
	}
	f.doc.SetCursor(buffer.Pos{Line: f.diagnostics.items[i].line, Col: f.diagnostics.items[i].from + 1}, false)
	start = time.Now()
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModAlt})
	said("the fixes", func(s *State) bool { return len(s.quickFix.actions) > 0 })
	at := -1
	for i, a := range s.quickFix.actions {
		t.Logf("  %s", a.title)
		if strings.Contains(a.title, "Fix this no-var problem") {
			at = i
		}
	}
	if at < 0 {
		t.Fatal("ESLint's fix is not listed")
	}
	s.quickFix.cursor = at
	d.Send(key(flatte.KeyEnter))
	said("the fix", func(s *State) bool { return strings.Contains(f.doc.Text().String(), "let n: number") })
	start = time.Now()
	f.doc.SetCursor(buffer.Pos{Line: f.doc.Lines() - 3}, false)
	typeText(d, "consol")
	d.Send(ctrlSpace)
	said("suggestions", func(s *State) bool { return s.completion.open && len(s.completion.hits) > 0 })
	d.Send(key(flatte.KeyEscape))
	if dir := os.Getenv("PENNE_ESLINT_OUT"); dir != "" {
		s.openSettings(flatte.Effects[State]{})
		d.Settle()
		clickText(t, d, "Languages", 0, 0, flatte.MouseLeft, 1)
		waitFor(t, d, "the servers' list", func(s *State) bool { return s.installs.list != nil })
		if err := os.WriteFile(filepath.Join(dir, "settings.txt"), []byte(frameText(d.Frame())), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func waitUntil(t *testing.T, d *flatest.Driver[State], what string, limit time.Duration, ok func(*State) bool) {
	t.Helper()
	for until := time.Now().Add(limit); !ok(d.State()); {
		if time.Now().After(until) {
			t.Fatalf("%s: not in %v\n%s", what, limit, frameText(d.Frame()))
		}
		time.Sleep(5 * time.Millisecond)
		d.Settle()
	}
}

// Settings ▸ Languages has the servers of the open files first, with what
// they do; one is turned off and on there, and another server is chosen to
// format. Those neither installed nor needed are one row until asked for.
func TestServersInSettings(t *testing.T) {
	t.Parallel()
	l := lintedProject(t, "src/App.vue", withESLint, serverTS, serverESLint)
	l.waitSaid(t, "a rule", "a tag", "a type")
	d, s := l.d, l.d.State()
	s.openSettings(flatte.Effects[State]{})
	d.Settle()
	clickText(t, d, "Languages", 0, 0, flatte.MouseLeft, 1)
	waitFor(t, d, "the servers' list", func(s *State) bool { return s.installs.list != nil })
	sections := func() (used, listed []string) {
		for _, def := range s.serverSettings() {
			if name, ok := strings.CutPrefix(def.key, keyServer+":"); ok && def.section == "Servers in use" {
				used = append(used, name)
			} else {
				listed = append(listed, def.key)
			}
		}
		return used, listed
	}
	used, listed := sections()
	if want := []string{serverTS, serverESLint, lsp.VueServer}; !slices.Equal(used, want) {
		t.Fatalf("in use %q, want %q", used, want)
	}
	if !slices.Contains(listed, keyServer+"s") || slices.Contains(listed, keyServer+":zls") {
		t.Fatalf("listed: %q", listed)
	}
	s.moreSettingClick(keyServer+"s", "show", flatte.Effects[State]{})
	if _, listed = sections(); slices.Contains(listed, keyServer+"s") || !slices.Contains(listed, keyServer+":zls") {
		t.Fatalf("listed once asked for: %q", listed)
	}

	clickText(t, d, "Search settings", 0, 0, flatte.MouseLeft, 1)
	typeText(d, "eslint")
	d.Settle()
	button := setPrefix + keyServer + ":" + serverESLint + ":"
	clickTarget(t, d, button+"turn off")
	waitFor(t, d, "ESLint to stop", func(s *State) bool { return runningServers(s) == "typescript vue" })
	if about, actions := s.serverRow(serverESLint); !strings.HasPrefix(about, "Off.") || !slices.Contains(actions, actionTurnOn) || !slices.Equal(s.settings.cfg.ServersOff, []string{serverESLint}) {
		t.Fatalf("off: %q, %q, %q", about, actions, s.settings.cfg.ServersOff)
	}
	clickTarget(t, d, button+"turn on")
	waitFor(t, d, "ESLint to run", func(s *State) bool { return s.serverState(serverESLint) == "Running." })

	search := func(old, query string) {
		t.Helper()
		clickText(t, d, old, 0, 0, flatte.MouseLeft, 1)
		for range old {
			d.Send(key(flatte.KeyBackspace))
		}
		typeText(d, query)
		d.Settle()
	}
	search("eslint", "vue formatter")
	clickTarget(t, d, setPrefix+keyFormatter+langVue+":1")
	if s.settings.cfg.Formatters[langVue] != "_eslint" || s.servers.services[serviceKey{root: s.rootAbs(), lang: langVue}].formatter == nil {
		t.Fatalf("chosen to format: %v", s.settings.cfg.Formatters)
	}
	search("vue formatter", "fix on save")
	clickTarget(t, d, setPrefix+keyFixOnSave)
	if !s.settings.cfg.Editor.FixOnSave {
		t.Fatal("Fix on save stayed off")
	}
}
