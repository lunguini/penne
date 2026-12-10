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
)

// Server is how a language's server is launched and configured: the
// program, its arguments, and the settings it is given when it asks for its
// configuration (a server's own options; gopls, for one, sends no semantic
// tokens unless its semanticTokens option is on). Add a language to Servers
// here once its file language and launch policy are known; a user's own
// table (config.Settings' LanguageServers) is consulted first.
type Server struct {
	Command  string
	Args     []string
	Settings map[string]any
	Install  string // a shell command that installs it ("": none known), offered when it is missing
	// NeedsProject: the server is of no use on a file opened on its own,
	// outside a project (it wants a Cargo, Gradle or Maven build to load),
	// so the light editor does not start it.
	NeedsProject bool
}

// Servers is the built-in language-to-server table, by Penne's canonical
// language names (syntax.ResolveLanguage).
// Each is a plain stdio command that works with the workspace root and its
// defaults. Python is pyright (npm, like the TypeScript, JSON, YAML and
// shell servers, so one Node install covers them) rather than basedpyright
// (pip or pipx).
var Servers = map[string]Server{
	"go":         {Command: "gopls", Args: []string{"serve"}, Settings: map[string]any{"semanticTokens": true}, Install: "go install golang.org/x/tools/gopls@latest"},
	"typescript": typescriptServer,
	"tsx":        typescriptServer,
	"javascript": typescriptServer,
	"python":     {Command: "pyright-langserver", Args: []string{"--stdio"}, Install: "npm i -g pyright"},
	"rust":       {Command: "rust-analyzer", Install: "rustup component add rust-analyzer", NeedsProject: true},
	"c":          clangdServer,
	"cpp":        clangdServer,
	"markdown":   {Command: "marksman", Args: []string{"server"}, Install: "brew install marksman"},
	"json":       {Command: "vscode-json-language-server", Args: []string{"--stdio"}, Install: "npm i -g vscode-langservers-extracted"},
	"yaml":       {Command: "yaml-language-server", Args: []string{"--stdio"}, Install: "npm i -g yaml-language-server"},
	"bash":       {Command: "bash-language-server", Args: []string{"start"}, Install: "npm i -g bash-language-server"},
	"lua":        {Command: "lua-language-server", Install: "brew install lua-language-server"},
	"zig":        {Command: "zls", Install: "brew install zls"},
	"java":       {Command: "jdtls", Args: []string{"-data", WorkspaceData}, Install: "brew install jdtls", NeedsProject: true},
	"kotlin":     {Command: "kotlin-lsp", Args: []string{"--stdio"}, Install: "brew install JetBrains/utils/kotlin-lsp", NeedsProject: true},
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
	typescriptServer = Server{Command: "typescript-language-server", Args: []string{"--stdio"}, Install: "npm i -g typescript-language-server typescript"}
	clangdServer     = Server{Command: "clangd", Install: "xcode-select --install"}
)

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

// FindExecutable looks for command on PATH, then in the directories
// installers put servers in, which an app started from the Dock may not
// have on its PATH: Go's ($GOBIN, each $GOPATH's bin, ~/go/bin), npm's
// global prefix (~/.npm-global/bin), Homebrew's, cargo's and pipx's. It
// only stats files (no subprocess). The result is a path exec can run.
func FindExecutable(command string) (string, bool) {
	if path, err := exec.LookPath(command); err == nil {
		return path, true
	}
	if filepath.Base(command) != command || command == "" {
		return "", false // a path, not a name: LookPath's verdict stands
	}
	var dirs []string
	if path := os.Getenv("GOBIN"); path != "" {
		dirs = append(dirs, path)
	}
	for _, root := range filepath.SplitList(os.Getenv("GOPATH")) {
		dirs = append(dirs, filepath.Join(root, "bin"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "go", "bin"), filepath.Join(home, ".npm-global", "bin"))
	}
	if runtime.GOOS != "windows" {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".cargo", "bin"), filepath.Join(home, ".local", "bin"))
	}
	for _, dir := range dirs {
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
