package term

import (
	"bytes"
	"embed"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// writeShellFiles writes the scripts under dir, each only when it differs
// (a running shell may be reading one).
func writeShellFiles(dir string) error {
	files := map[string]string{
		"shell/penne.zsh":  "zsh/penne.zsh",
		"shell/zshenv":     "zsh/.zshenv",
		"shell/penne.bash": "penne.bash",
		"shell/penne.fish": "penne.fish",
	}
	for from, to := range files {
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
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
	}
	return nil
}

// fishQuote is s as one fish word.
func fishQuote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}
