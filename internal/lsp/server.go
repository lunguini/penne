package lsp

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/shellenv"
)

// Server is how a language's server is launched and configured: the
// program, its arguments, and the settings it is given when it asks for its
// configuration (a server's own options; gopls, for one, sends no semantic
// tokens unless its semanticTokens option is on). Add a language to Servers
// here once its file language and launch policy are known; a user's own
// table (config.Settings' LanguageServers) is consulted first.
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
	// Extensions are the files (".vue") a plugin makes it answer for beyond
	// those it says itself that it follows when they move.
	Extensions []string
}

// ServerOption is a built-in server a language can use. ID is persisted in
// config.Settings.LanguageServerChoices; an empty Server means no LSP.
type ServerOption struct {
	ID     string
	Label  string
	Server Server
	Legacy bool // an old default kept for users who already installed it
}

// Servers is the built-in language-to-server table, by Penne's canonical
// language names (syntax.ResolveLanguage).
// Each is a plain stdio command that works with the workspace root and its
// defaults. JavaScript and TypeScript use Node; native servers are preferred
// for the other languages where one is maintained.
var Servers = map[string]Server{
	"go":         {Command: "gopls", Args: []string{"serve"}, Settings: map[string]any{"semanticTokens": true}, Install: "go install golang.org/x/tools/gopls@latest"},
	"typescript": typescriptServer,
	"tsx":        typescriptServer,
	"javascript": typescriptServer,
	"python":     tyServer,
	"rust":       {Command: "rust-analyzer", Install: "rustup component add rust-analyzer", NeedsProject: true},
	"c":          clangdServer,
	"cpp":        clangdServer,
	"markdown":   {Command: "marksman", Args: []string{"server"}, Install: "brew install marksman"},
	"toml":       tombiServer,
	"json":       {Command: "vscode-json-language-server", Args: []string{"--stdio"}, Install: "npm i -g vscode-langservers-extracted", RequiresNode: true},
	"vue":        vueServer,
	"yaml":       {Command: "yaml-language-server", Args: []string{"--stdio"}, Install: "npm i -g yaml-language-server", RequiresNode: true},
	"lua":        {Command: "lua-language-server", Install: "brew install lua-language-server"},
	"zig":        {Command: "zls", Install: "brew install zls"},
	"java":       {Command: "jdtls", Args: []string{"-data", WorkspaceData}, Install: "brew install jdtls", NeedsProject: true},
	"kotlin":     {Command: "kotlin-lsp", Args: []string{"--stdio"}, Install: "brew install JetBrains/utils/kotlin-lsp", NeedsProject: true},
}

// serverChoices are selectable built-ins whose default is not the previous
// default. Old installs are marked so the app can preserve them on upgrade.
var serverChoices = map[string][]ServerOption{
	"python": {
		{ID: "pyright-langserver", Label: "Pyright (Node)", Server: pyrightServer, Legacy: true},
	},
	"bash": {
		{ID: "none", Label: "ShellCheck (no language server)"},
		{ID: "bash-language-server", Label: "Bash Language Server (Node)", Server: bashServer, Legacy: true},
	},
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

var (
	typescriptServer = Server{Command: "typescript-language-server", Args: []string{"--stdio"}, Install: "npm i -g typescript-language-server typescript", RequiresNode: true,
		// One tsserver, not a second one for syntax beside it: that one answers
		// while the project loads, and takes a name to its import, not to its
		// definition.
		Init: map[string]any{"tsserver": map[string]any{"useSyntaxServer": "never"}}}
	vueServer     = Server{Command: VueServer, Args: []string{"--stdio"}, Install: "npm i -D @vue/language-server", RequiresNode: true, Sections: true}
	pyrightServer = Server{Command: "pyright-langserver", Args: []string{"--stdio"}, Install: "npm i -g pyright", RequiresNode: true}
	bashServer    = Server{Command: "bash-language-server", Args: []string{"start"}, Install: "npm i -g bash-language-server", RequiresNode: true}
	tyServer      = Server{Command: "ty", Args: []string{"server"}, Install: "curl --proto '=https' --tlsv1.2 -LsSf https://releases.astral.sh/github/ty/releases/download/1.3.0/ty-installer.sh | sh"}
	tombiServer   = Server{Command: "tombi", Args: []string{"lsp", "--quiet"}, Install: "brew install tombi"}
	clangdServer  = Server{Command: "clangd", Install: "xcode-select --install"}
)

// ServerOptions lists the built-in choices for language. A language with a
// single built-in has one option whose ID is its command.
func ServerOptions(language string) []ServerOption {
	options, selectable := serverChoices[language]
	if selectable {
		var out []ServerOption
		if server, ok := Servers[language]; ok {
			label := server.Command
			if language == "python" {
				label = "ty (Rust)"
			}
			out = append(out, ServerOption{ID: server.Command, Label: label, Server: server})
		}
		return append(out, slices.Clone(options)...)
	}
	server, ok := Servers[language]
	if !ok {
		return nil
	}
	return []ServerOption{{ID: server.Command, Label: server.Command, Server: server}}
}

// ServerOptionFor finds language's selected option. Server is copied so
// callers can safely add workspace-specific arguments.
func ServerOptionFor(language, id string) (ServerOption, bool) {
	for _, option := range ServerOptions(language) {
		if option.ID == id {
			option.Server.Args = slices.Clone(option.Server.Args)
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
	langs := make([]string, 0, len(serverChoices))
	for lang := range serverChoices {
		langs = append(langs, lang)
	}
	slices.Sort(langs)
	return langs
}

// ServerNames lists every known built-in program once, sorted.
func ServerNames() []string {
	seen := map[string]bool{}
	for lang := range Servers {
		for _, option := range ServerOptions(lang) {
			if option.Server.Command != "" {
				seen[option.Server.Command] = true
			}
		}
	}
	for _, lang := range ServerChoiceLanguages() {
		for _, option := range ServerOptions(lang) {
			if option.Server.Command != "" {
				seen[option.Server.Command] = true
			}
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// ServerLanguages lists the languages that know server name, sorted.
func ServerLanguages(name string) []string {
	var langs []string
	for lang := range Servers {
		for _, option := range ServerOptions(lang) {
			if option.Server.Command == name {
				langs = append(langs, lang)
				break
			}
		}
	}
	for _, lang := range ServerChoiceLanguages() {
		if slices.Contains(langs, lang) {
			continue
		}
		for _, option := range ServerOptions(lang) {
			if option.Server.Command == name {
				langs = append(langs, lang)
				break
			}
		}
	}
	slices.Sort(langs)
	return langs
}

// ServerRequiresNode reports whether a known server program runs on Node.
func ServerRequiresNode(name string) bool {
	for lang := range Servers {
		for _, option := range ServerOptions(lang) {
			if option.Server.Command == name && option.Server.RequiresNode {
				return true
			}
		}
	}
	for lang := range serverChoices {
		for _, option := range ServerOptions(lang) {
			if option.Server.Command == name && option.Server.RequiresNode {
				return true
			}
		}
	}
	return false
}

// languageIDs are the LSP language identifiers that differ from Penne's
// canonical names (a server picks how to parse a document by it).
var languageIDs = map[string]string{
	"tsx": "typescriptreact", "bash": "shellscript",
}

// LanguageID is the LSP language identifier for a canonical language name.
func LanguageID(language string) string {
	if id, ok := languageIDs[language]; ok {
		return id
	}
	return language
}

// ConfigFor is the built-in server for language; its arguments are a copy.
func ConfigFor(language string) (Server, bool) {
	config, ok := Servers[language]
	config.Args = append([]string(nil), config.Args...)
	return config, ok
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
