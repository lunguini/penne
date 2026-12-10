package term

import (
	"bytes"
	"embed"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

//go:embed shell
var shellFiles embed.FS

// EnvIntegration is set in a shell Penne started with its integration.
const EnvIntegration = "PENNE_SHELL_INTEGRATION"

// Integrate is argv and env (what Penne adds to the environment) changed
// to start argv's shell with Penne's prompt marks (OSC 133), the scripts
// written under dir first. The user's own startup files still run, as the
// shell would run them: zsh reads Penne's .zshenv first (ZDOTDIR) and
// that puts ZDOTDIR back; bash runs Penne's file instead of its own
// (--init-file) and it reads the profile or ~/.bashrc; fish sources it
// after its configuration (--init-command). lookup reads the environment
// the shell inherits. ok is false (argv and env unchanged) for a shell
// Penne has no integration for, or a command line it does not know.
func Integrate(dir string, argv, env []string, lookup func(string) (string, bool)) (outArgv, outEnv []string, ok bool, err error) {
	if len(argv) == 0 {
		return argv, env, false, nil
	}
	name := strings.TrimPrefix(filepath.Base(argv[0]), "-")
	login := false
	for _, a := range argv[1:] {
		if a != "-l" && a != "--login" {
			return argv, env, false, nil // flags of the user's own
		}
		login = true
	}
	switch name {
	case "zsh", "bash", "fish":
	default:
		return argv, env, false, nil
	}
	if err := writeShellFiles(dir); err != nil {
		return argv, env, false, err
	}
	env = append(slices.Clip(env), EnvIntegration+"=1")
	switch name {
	case "zsh":
		if old, set := lookup("ZDOTDIR"); set {
			env = append(env, "PENNE_ZDOTDIR="+old)
		}
		return argv, append(env, "ZDOTDIR="+filepath.Join(dir, "zsh")), true, nil
	case "bash":
		if login {
			env = append(env, "PENNE_BASH_LOGIN=1")
		}
		return []string{argv[0], "--init-file", filepath.Join(dir, "penne.bash")}, env, true, nil
	default: // fish
		return append(slices.Clip(argv), "--init-command", "source "+fishQuote(filepath.Join(dir, "penne.fish"))), env, true, nil
	}
}

// shellFileNames are the embedded scripts and where under the folder
// each goes.
var shellFileNames = map[string]string{
	"shell/penne.zsh":  "zsh/penne.zsh",
	"shell/zshenv":     "zsh/.zshenv",
	"shell/penne.bash": "penne.bash",
	"shell/penne.fish": "penne.fish",
}

// shellFilesWritten are the folders this process has written the scripts
// in: a terminal started later only checks they are still there, instead
// of reading each to compare.
var shellFilesWritten = struct {
	sync.Mutex
	dirs map[string]bool
}{dirs: map[string]bool{}}

// writeShellFiles writes the scripts under dir, each only when it differs
// (a running shell may be reading one), through a temporary file of its
// own (another Penne may write them at the same time).
func writeShellFiles(dir string) error {
	shellFilesWritten.Lock()
	defer shellFilesWritten.Unlock()
	if shellFilesWritten.dirs[dir] && shellFilesThere(dir) {
		return nil
	}
	for from, to := range shellFileNames {
		data, err := shellFiles.ReadFile(from)
		if err != nil {
			return err
		}
		path := filepath.Join(dir, to)
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := replaceFile(path, data); err != nil {
			return err
		}
	}
	shellFilesWritten.dirs[dir] = true
	return nil
}

// shellFilesThere reports every script still under dir.
func shellFilesThere(dir string) bool {
	for _, to := range shellFileNames {
		if _, err := os.Stat(filepath.Join(dir, to)); err != nil {
			return false
		}
	}
	return true
}

// replaceFile makes path hold data through a temporary file beside it.
func replaceFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o600)
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// fishQuote is s as one fish word.
func fishQuote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}
