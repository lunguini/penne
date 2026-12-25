package lsp

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

// Every built-in server has a program and an install hint, keyed by a
// canonical language name.
func TestServersTable(t *testing.T) {
	t.Parallel()
	for _, lang := range Languages() {
		server, _ := ConfigFor(lang)
		if canonical, ok := syntax.ResolveLanguage(lang); !ok || canonical != lang {
			t.Errorf("%q is not a canonical language name (%q, %v)", lang, canonical, ok)
		}
		if strings.TrimSpace(server.Command) == "" || filepath.Base(server.Command) != server.Command {
			t.Errorf("%s: command %q is not a program name", lang, server.Command)
		}
		if strings.TrimSpace(server.Install) == "" {
			t.Errorf("%s: no install command", lang)
		}
	}
	for _, lang := range []string{"typescript", "tsx", "javascript", "python", "rust", "c", "cpp", "markdown", "toml", "json", "yaml", "lua", "zig"} {
		if _, ok := ConfigFor(lang); !ok {
			t.Errorf("no server for %s", lang)
		}
	}
	if options := ServerOptions("bash"); len(options) != 2 || options[0].ID != "none" || options[0].Server.Command != "" || options[1].Server.Command != "bash-language-server" {
		t.Fatalf("Bash server options = %+v", options)
	}
}

func TestServerNodeRequirementsAndPythonDefault(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"javascript", "typescript", "tsx", "json", "yaml"} {
		server, ok := ConfigFor(lang)
		if !ok || !server.RequiresNode {
			t.Errorf("%s server = %+v, %v; want Node", lang, server, ok)
		}
	}
	for _, lang := range []string{"go", "rust", "python", "toml", "markdown"} {
		server, ok := ConfigFor(lang)
		if !ok || server.RequiresNode {
			t.Errorf("%s server = %+v, %v; want native", lang, server, ok)
		}
	}
	options := ServerOptions("python")
	if len(options) != 2 || options[0].ID != "ty" || options[0].Server.Command != "ty" || options[0].Server.RequiresNode || options[1].ID != "pyright-langserver" || !options[1].Server.RequiresNode || !options[1].Legacy {
		t.Fatalf("Python server options = %+v", options)
	}
	if !ServerRequiresNode("bash-language-server") || !ServerRequiresNode("pyright-langserver") || ServerRequiresNode("ty") || ServerRequiresNode("tombi") {
		t.Fatal("Node server inventory does not match the options")
	}
	tombi, ok := ConfigFor("toml")
	if !ok || tombi.Command != "tombi" || !slices.Equal(tombi.Args, []string{"lsp", "--quiet"}) {
		t.Fatalf("TOML server config = %+v, %v", tombi, ok)
	}
}

func TestLanguageID(t *testing.T) {
	t.Parallel()
	for lang, want := range map[string]string{"tsx": "typescriptreact", "bash": "shellscript", "go": "go", "typescript": "typescript"} {
		if got := LanguageID(lang); got != want {
			t.Errorf("LanguageID(%q) = %q, want %q", lang, got, want)
		}
	}
}

// Servers installed by npm, cargo or pipx are found in their home
// directories when PATH (an app started from the Dock) lacks them.
func TestFindExecutableUsesInstallerDirectories(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix install locations")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GOBIN", "")
	t.Setenv("GOPATH", t.TempDir())
	for _, dir := range []string{".npm-global/bin", ".cargo/bin", ".local/bin"} {
		name := "penne-test-" + strings.ReplaceAll(dir, "/", "-")
		path := filepath.Join(home, dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fake"), 0o700); err != nil {
			t.Fatal(err)
		}
		if got, ok := FindExecutable(name); !ok || got != path {
			t.Errorf("FindExecutable(%s) = %q, %v; want %q", name, got, ok, path)
		}
	}
}

// Each installed server starts through Service and publishes diagnostics
// for a file with an error; servers that are not installed are skipped.
func TestInstalledServersPublishDiagnostics(t *testing.T) {
	cases := []struct{ lang, file, text string }{
		{"typescript", "main.ts", "const n: number = \"text\";\n"},
		{"python", "main.py", "def f(x: int) -> int:\n    return x\n\nf(\"text\")\n"},
		{"json", "data.json", "{\"a\": 1,, }\n"},
		{"yaml", "data.yaml", "a: [1, 2\nb: : c\n"},
	}
	for _, c := range cases {
		t.Run(c.lang, func(t *testing.T) {
			config, path, ok := FindServer(c.lang)
			if !ok {
				t.Skip("not installed")
			}
			config.Command = path
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, c.file), []byte(c.text), 0o600); err != nil {
				t.Fatal(err)
			}
			service := NewService(config, root, StartProcess)
			events := make(chan Event, 64)
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			go service.Run(ctx, func(e Event) {
				select {
				case events <- e:
				case <-ctx.Done():
				}
			})
			fileURI := string(uri.File(filepath.Join(root, c.file)))
			service.Sync(fileURI, c.lang, buffer.FromString(c.text), 1)
			for {
				select {
				case e := <-events:
					if e.Kind == EventDiagnostics && e.Diagnostics.URI == fileURI && len(e.Diagnostics.Items) > 0 {
						cancel()
						<-service.Done()
						return
					}
				case <-ctx.Done():
					t.Fatalf("%s published no diagnostics", config.Command)
				}
			}
		})
	}
}
