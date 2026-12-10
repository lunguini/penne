package shellenv

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeShell writes a shell script that checks it runs as a login,
// interactive shell and prints body.
func fakeShell(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	path := filepath.Join(t.TempDir(), "sh")
	script := "#!/bin/sh\n[ \"$1\" = -l ] && [ \"$2\" = -i ] && [ \"$3\" = -c ] || exit 3\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

const goodShell = `echo "Last login: today"
echo ` + marker + `
printf 'PATH=/opt/tools/bin:/usr/bin\0PWD=/nowhere\0SHLVL=2\0MULTI=a\nb\0EMPTY=\0'
printf 'unterminated=tail'
exit 1`

func TestReadSkipsStartupOutputAndKeepsValuesWhole(t *testing.T) {
	t.Parallel()
	env, err := Read(context.Background(), fakeShell(t, goodShell))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"PATH": "/opt/tools/bin:/usr/bin", "PWD": "/nowhere", "SHLVL": "2", "MULTI": "a\nb", "EMPTY": ""}
	if !reflect.DeepEqual(env, want) {
		t.Fatalf("Read = %q, want %q", env, want)
	}
}

func TestReadFailsWithoutTheEnvironment(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"no marker": `printf 'PATH=/x\0'`,
		"empty":     `echo ` + marker,
		"wrong use": `exit 0` + "\n", // the args check passes, nothing printed
	} {
		if _, err := Read(context.Background(), fakeShell(t, body)); err == nil {
			t.Errorf("%s: Read succeeded", name)
		}
	}
	if _, err := Read(context.Background(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a missing shell: Read succeeded")
	}
}

func TestReadGivesUpOnASlowShell(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Read(ctx, fakeShell(t, "sleep 10"))
	if err == nil {
		t.Fatal("Read succeeded")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("Read took %v after its deadline", d)
	}
}

func TestChangesSkipsTheShellsOwnAndUnchangedVariables(t *testing.T) {
	t.Parallel()
	current := map[string]string{"HOME": "/Users/me", "PATH": "/usr/bin"}
	lookup := func(name string) (string, bool) { v, ok := current[name]; return v, ok }
	got := Changes(map[string]string{
		"HOME": "/Users/me", "PATH": "/opt/bin:/usr/bin", "GOPATH": "/go",
		"PWD": "/", "OLDPWD": "/", "SHLVL": "1", "_": "/usr/bin/env", "TERM": "xterm", "TERM_PROGRAM": "iTerm",
	}, lookup)
	want := map[string]string{"PATH": "/opt/bin:/usr/bin", "GOPATH": "/go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Changes = %v, want %v", got, want)
	}
}

func TestFallbackPathAppendsMissingToolFolders(t *testing.T) {
	t.Parallel()
	sep := string(filepath.ListSeparator)
	env := func(name string) string { return map[string]string{"GOPATH": "/gp"}[name] }
	got := FallbackPath("/usr/bin"+sep+"/usr/local/bin", "/Users/me", env)
	home := func(dir string) string { return filepath.Join("/Users/me", dir, "bin") }
	want := []string{"/usr/bin", "/usr/local/bin", filepath.Join("/gp", "bin"), home("go"), home(".npm-global")}
	if runtime.GOOS != "windows" {
		want = append(want, "/opt/homebrew/bin")
	}
	want = append(want, home(".cargo"), home(".local"))
	if got != strings.Join(want, sep) {
		t.Fatalf("FallbackPath = %q, want %q", got, strings.Join(want, sep))
	}
	if again := FallbackPath(got, "/Users/me", env); again != got {
		t.Fatalf("FallbackPath twice = %q", again)
	}
}

func TestImportSetsTheShellsEnvironment(t *testing.T) {
	shell := fakeShell(t, goodShell)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("PWD", "/")
	t.Setenv("MULTI", "")
	// Generous: a loaded machine (the whole suite at once) can take seconds
	// to start a new script; Timeout is for a real login shell.
	if err := importWithin(shell, time.Minute); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("PATH"); got != "/opt/tools/bin:/usr/bin" {
		t.Errorf("PATH = %q", got)
	}
	if got := os.Getenv("PWD"); got != "/" {
		t.Errorf("PWD = %q, want it kept", got)
	}
	if got := os.Getenv("MULTI"); got != "a\nb" {
		t.Errorf("MULTI = %q", got)
	}
}

func TestImportFallsBackToTheUsualPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	if err := Import(fakeShell(t, "exit 1")); err == nil {
		t.Fatal("Import of a failing shell reported no error")
	}
	if got, want := os.Getenv("PATH"), FallbackPath("/usr/bin:/bin", home, os.Getenv); got != want {
		t.Fatalf("PATH = %q, want %q", got, want)
	}
}

func TestShellPrefersSHELL(t *testing.T) {
	t.Setenv("SHELL", "/opt/homebrew/bin/fish")
	if got := Shell(); got != "/opt/homebrew/bin/fish" {
		t.Fatalf("Shell = %q", got)
	}
	t.Setenv("SHELL", "")
	if got := Shell(); !filepath.IsAbs(got) {
		t.Fatalf("Shell without $SHELL = %q, want an absolute path", got)
	}
}
