package lsp

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/lang"
	"github.com/lunguini/penne/internal/shellenv"
)

// Server is how a language's server is launched and configured: the
// program, its arguments, and the settings it is given when it asks for its
// configuration (a server's own options; gopls, for one, sends no semantic
// tokens unless its semanticTokens option is on). A language's server is
// described in its folder (internal/lang); a user's own table
// (config.Settings' LanguageServers) is consulted first.
type Server struct {
	Command      string
	Args         []string
	Settings     map[string]any
	Install      string // a shell command that installs it ("": none known), offered when it is missing
	RequiresNode bool   // the server command runs on Node.js
	// NeedsProject: the server is of no use on a file opened on its own,
	// outside a project (it wants a Cargo, Gradle or Maven build to load),
	// so the light editor does not start it.
	NeedsProject bool
	// Init are the options the server is started with (LSP's
	// initializationOptions). Sections: it asks for its settings by section
	// ("vue.server"), so Settings holds them by those names and one not set
	// is answered as null, not with the whole table.
	Init     map[string]any
	Sections bool
	About    string // what Settings adds of it
	Label    string `json:",omitzero"` // what people call it ("": Command)
	// For is what the server is asked for, of what it offers (nil: all).
	For []lang.Feature `json:",omitzero"`
	// When is what the project must have for a server beside a language's own
	// to run.
	When lang.When `json:",omitzero"`
	// FixAll is the kind of code action that fixes all it can in a document
	// ("": it has none).
	FixAll string `json:",omitzero"`
	// Watch are the files the server is told of when they change, without
	// asking (globs).
	Watch []string `json:",omitzero"`
}

// ServerOption is a built-in server a language can use. ID is persisted in
// config.Settings.LanguageServerChoices; an empty Server means no LSP.
type ServerOption struct {
	ID     string
	Label  string
	Server Server
	Legacy bool // an old default kept for users who already installed it
}

// serverOf is d as it is launched.
func serverOf(d *lang.Server) Server {
	if d == nil {
		return Server{}
	}
	return Server{Command: d.Command, Args: slices.Clone(d.Args), Settings: d.Settings, Install: d.Install,
		RequiresNode: d.NeedsNode, NeedsProject: d.NeedsProject, Init: d.Init, Sections: d.Sections, About: d.About,
		Label: d.Label, For: d.For, When: d.When, FixAll: d.FixAll, Watch: d.Watch}
}

// Languages are the languages with a built-in server, sorted.
func Languages() []string {
	return described(func(l *lang.Language) bool { return l.Server != nil })
}

func described(has func(*lang.Language) bool) (ids []string) {
	langs := lang.Now()
	for _, id := range langs.Names() {
		if has(langs.For(id)) {
			ids = append(ids, id)
		}
	}
	return ids
}

// WorkspaceURI and WorkspaceName in a server's settings are the folder it
// serves.
const (
	WorkspaceURI  = "${workspaceUri}"
	WorkspaceName = "${workspaceName}"
)

// forRoot is settings with the folder at root filled in.
func forRoot(settings map[string]any, root string) map[string]any {
	return filled(settings, strings.NewReplacer(WorkspaceURI, string(uri.File(root)), WorkspaceName, filepath.Base(root)))
}

// TypeScriptFolder in a server's initialization options is the lib folder of
// a TypeScript it reads a project's types with (Astro's): ForTypeScript fills
// it in.
const TypeScriptFolder = "${typescriptLib}"

// UsesTypeScript reports whether s wants that folder.
func (s Server) UsesTypeScript() bool {
	raw, err := json.Marshal(s.Init)
	return err == nil && strings.Contains(string(raw), TypeScriptFolder)
}

// ForTypeScript is s with lib for TypeScriptFolder.
func (s Server) ForTypeScript(lib string) Server {
	s.Init = filled(s.Init, strings.NewReplacer(TypeScriptFolder, lib))
	return s
}

// filled is settings with names replaced in its texts.
func filled(settings map[string]any, names *strings.Replacer) map[string]any {
	var fill func(any) any
	fill = func(v any) any {
		switch v := v.(type) {
		case string:
			return names.Replace(v)
		case map[string]any:
			out := make(map[string]any, len(v))
			for k, x := range v {
				out[k] = fill(x)
			}
			return out
		}
		return v
	}
	return fill(settings).(map[string]any)
}

// WorkspaceData in a server's arguments is a folder of its own for the
// workspace it serves (jdtls keeps its index there): ForWorkspace fills it in.
const WorkspaceData = "${workspaceData}"

// ForWorkspace is s with WorkspaceData in its arguments replaced by data.
func (s Server) ForWorkspace(data string) Server {
	args := make([]string, len(s.Args))
	for i, a := range s.Args {
		args[i] = strings.ReplaceAll(a, WorkspaceData, data)
	}
	s.Args = args
	return s
}

// UsesWorkspaceData reports whether s wants a folder per workspace.
func (s Server) UsesWorkspaceData() bool {
	return slices.ContainsFunc(s.Args, func(a string) bool { return strings.Contains(a, WorkspaceData) })
}

// ServerOptions lists the built-in choices for language. A language with a
// single built-in has one option whose ID is its command.
func ServerOptions(language string) (options []ServerOption) {
	l := lang.For(language)
	if d := l.Server; d != nil {
		options = append(options, ServerOption{ID: d.Command, Label: cmp.Or(d.Label, d.Command), Server: serverOf(d)})
	}
	for _, c := range l.ServerChoices.Others {
		options = append(options, ServerOption{ID: c.ID, Label: c.Label, Legacy: c.Legacy, Server: serverOf(c.Server)})
	}
	return options
}

// ServerOptionFor finds language's selected option.
func ServerOptionFor(language, id string) (ServerOption, bool) {
	for _, option := range ServerOptions(language) {
		if option.ID == id {
			return option, true
		}
	}
	return ServerOption{}, false
}

// DefaultServerOption is the fresh-setup choice for language ("": none).
func DefaultServerOption(language string) string {
	options := ServerOptions(language)
	if len(options) == 0 {
		return ""
	}
	return options[0].ID
}

// ServerChoiceLanguages lists languages with a selectable built-in.
func ServerChoiceLanguages() []string {
	return described(func(l *lang.Language) bool { return len(l.ServerChoices.Others) > 0 })
}

// ServerNames lists every known built-in program once, sorted.
func ServerNames() []string {
	var names []string
	for _, language := range lang.Now().Servers() {
		for _, option := range ServerOptions(language) {
			if option.Server.Command != "" {
				names = append(names, option.Server.Command)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// ServerLanguages lists the folders that know server name, sorted: languages,
// and what describes one beside theirs ("_eslint").
func ServerLanguages(name string) (languages []string) {
	for _, language := range lang.Now().Servers() {
		if slices.ContainsFunc(ServerOptions(language), func(o ServerOption) bool { return o.Server.Command == name }) {
			languages = append(languages, language)
		}
	}
	return languages
}

// ServedLanguages lists the languages server name answers for, sorted: as
// their own, or beside it.
func ServedLanguages(name string) (languages []string) {
	folders := ServerLanguages(name)
	langs := lang.Now()
	for _, language := range langs.Names() {
		if slices.Contains(folders, language) || slices.ContainsFunc(langs.For(language).AlsoServers, func(id string) bool { return slices.Contains(folders, id) }) {
			languages = append(languages, language)
		}
	}
	return languages
}

// ServerNamed is the built-in server whose program is name, of the first
// language that has it.
func ServerNamed(name string) Server {
	for _, language := range ServerLanguages(name) {
		for _, option := range ServerOptions(language) {
			if option.Server.Command == name {
				return option.Server
			}
		}
	}
	return Server{}
}

// ServerRequiresNode reports whether a known server program runs on Node.
func ServerRequiresNode(name string) bool { return ServerNamed(name).RequiresNode }

// LanguageID is the LSP language identifier for a canonical language name (a
// server picks how to parse a document by it).
func LanguageID(language string) string { return cmp.Or(lang.For(language).LanguageID, language) }

// ConfigFor is the built-in server for language; its arguments are a copy.
func ConfigFor(language string) (Server, bool) {
	d := lang.For(language).Server
	return serverOf(d), d != nil
}

// FindExecutable looks for command on PATH, then in shellenv.ToolDirs,
// which an app started from the Dock may not have on its PATH. It only
// stats files (no subprocess). The result is a path exec can run.
func FindExecutable(command string) (string, bool) {
	if path, err := exec.LookPath(command); err == nil {
		return path, true
	}
	if filepath.Base(command) != command || command == "" {
		return "", false // a path, not a name: LookPath's verdict stands
	}
	home, _ := os.UserHomeDir()
	for _, dir := range shellenv.ToolDirs(home, os.Getenv) {
		path := filepath.Join(dir, command)
		if runtime.GOOS == "windows" && filepath.Ext(path) == "" {
			path += ".exe"
		}
		if isExecutable(path) {
			return path, true
		}
	}
	return "", false
}

// FindServer is ConfigFor with the server's program found (FindExecutable).
func FindServer(language string) (Server, string, bool) {
	config, ok := ConfigFor(language)
	if !ok {
		return Server{}, "", false
	}
	path, ok := FindExecutable(config.Command)
	if !ok {
		return Server{}, "", false
	}
	return config, path, true
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode()&0o111 != 0
}

// Process is a started stdio server process.
type Process interface {
	io.ReadWriteCloser
	Wait() error
	Kill() error
}

// Factory starts one server process. It is called off the app loop; tests
// replace it with an in-memory server (lsptest).
type Factory func(command string, args []string, root string) (Process, error)

// StartProcess runs the server with its working directory at root and
// JSON-RPC over its stdin and stdout (its stderr is dropped: servers log
// there). The pipes are Penne's own, not os/exec's StdoutPipe: Wait closes
// those once the process exits, under a reader still taking the server's
// last messages; these stay open until Close.
func StartProcess(command string, args []string, root string) (Process, error) {
	cmd := exec.Command(command, args...) //nolint:noctx // the service ends it by the protocol, then Kill: a context would kill it before its shutdown
	cmd.Dir = root
	cmd.Stderr = io.Discard
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_, _ = inR.Close(), inW.Close()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout = inR, outW
	err = cmd.Start()
	_, _ = inR.Close(), outW.Close() // the child's ends: it has its own copies now
	if err != nil {
		_, _ = inW.Close(), outR.Close()
		return nil, err
	}
	return &execProcess{reader: outR, writer: inW, cmd: cmd}, nil
}

type execProcess struct {
	reader io.ReadCloser
	writer io.WriteCloser
	cmd    *exec.Cmd
}

func (p *execProcess) Read(b []byte) (int, error)  { return p.reader.Read(b) }
func (p *execProcess) Write(b []byte) (int, error) { return p.writer.Write(b) }
func (p *execProcess) Wait() error                 { return p.cmd.Wait() }

// Close closes the pipes, which ends a server that reads stdin to EOF.
func (p *execProcess) Close() error {
	writeErr := p.writer.Close()
	readErr := p.reader.Close()
	if writeErr != nil {
		return writeErr
	}
	return readErr
}

func (p *execProcess) Kill() error {
	if p.cmd.Process == nil {
		return errors.New("language server process did not start")
	}
	return p.cmd.Process.Kill()
}

var _ Process = (*execProcess)(nil)

// isMissingExecutable reports a command that is not there at all, which no
// retry fixes.
func isMissingExecutable(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, exec.ErrDot) || errors.Is(err, os.ErrNotExist)
}

func normalizeCommand(command string) string { return strings.TrimSpace(command) }
