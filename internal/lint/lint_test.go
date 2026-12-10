package lint

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/lsp"
)

// project writes files under a new root and returns it.
func project(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// fixture is a recorded report, its ROOT the root.
func fixture(t *testing.T, name, root string) Runner {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	out := []byte(strings.ReplaceAll(string(b), "ROOT", filepath.ToSlash(root)))
	return func(_ context.Context, dir, program string, args ...string) ([]byte, error) {
		if dir != root {
			t.Errorf("ran in %q, want the root", dir)
		}
		return out, nil
	}
}

func linter(t *testing.T, name string) Linter {
	t.Helper()
	for _, l := range Linters {
		if l.Name == name {
			return l
		}
	}
	t.Fatalf("no linter %q", name)
	return Linter{}
}

func at(line, from, toLine, to uint32) lsp.Range {
	return lsp.Range{Start: lsp.Position{Line: line, Character: from}, End: lsp.Position{Line: toLine, Character: to}}
}

func TestGolangciLintReport(t *testing.T) {
	t.Parallel()
	root := project(t, map[string]string{
		"x.go":     "package x\n\nimport \"os\"\n\nfunc F() {\n\ts := \"é\"; os.Remove(s)\n\tvar unused int\n}\n",
		"sub/y.go": "package sub\n\nfunc G() {\n\t_ = fmt.Sprintf(\"%d\", s)\n}\n",
	})
	got, err := Run(context.Background(), linter(t, "golangci-lint"), root, fixture(t, "golangci.json", root))
	if err != nil {
		t.Fatal(err)
	}
	x := got[filepath.Join(root, "x.go")]
	if len(x) != 2 {
		t.Fatalf("x.go: %+v", x)
	}
	// Byte column 22 (after the two bytes of é) is UTF-16 column 20.
	if d := x[0]; d.Range != at(5, 20, 5, 20) || d.Severity != lsp.SeverityWarning || d.Source != "errcheck" || !strings.Contains(d.Message, "os.Remove") {
		t.Errorf("errcheck = %+v", d)
	}
	// A typecheck issue is the compiler's line it quotes, an error.
	if d := x[1]; d.Range != at(6, 5, 6, 5) || d.Severity != lsp.SeverityError || d.Source != "typecheck" || d.Message != "declared and not used: unused" {
		t.Errorf("typecheck = %+v", d)
	}
	if y := got[filepath.Join(root, "sub", "y.go")]; len(y) != 1 || y[0].Severity != lsp.SeverityError || y[0].Source != "govet" || y[0].Range.Start != (lsp.Position{Line: 2, Character: 5}) {
		t.Errorf("sub/y.go = %+v", y)
	}
}

func TestESLintReport(t *testing.T) {
	t.Parallel()
	root := project(t, map[string]string{"a.js": "const s = \"😀\"; let handler = 1;\n", "b.js": "x(\n  ;)\n"})
	got, err := Run(context.Background(), linter(t, "eslint"), root, fixture(t, "eslint.json", root))
	if err != nil {
		t.Fatal(err)
	}
	a := got[filepath.Join(root, "a.js")]
	if len(a) != 2 {
		t.Fatalf("a.js = %+v", a)
	}
	// ESLint counts UTF-16 already: kept as it says.
	if d := a[0]; d.Range != at(0, 20, 0, 27) || d.Severity != lsp.SeverityError || d.Source != "eslint" || d.Code != "no-unused-vars" {
		t.Errorf("no-unused-vars = %+v", d)
	}
	if d := a[1]; d.Severity != lsp.SeverityWarning || d.Code != "prefer-const" {
		t.Errorf("prefer-const = %+v", d)
	}
	if b := got[filepath.Join(root, "b.js")]; len(b) != 1 || b[0].Code != "" || b[0].Severity != lsp.SeverityError || b[0].Range.Start != (lsp.Position{Line: 1, Character: 4}) {
		t.Errorf("a parse error = %+v", b)
	}
}

func TestRuffReport(t *testing.T) {
	t.Parallel()
	root := project(t, map[string]string{"a.py": "import os\nx = \"😀\" + greeting\nif\n"})
	got, err := Run(context.Background(), linter(t, "ruff"), root, fixture(t, "ruff.json", root))
	if err != nil {
		t.Fatal(err)
	}
	a := got[filepath.Join(root, "a.py")]
	if len(a) != 3 {
		t.Fatalf("a.py = %+v", a)
	}
	if d := a[0]; d.Range != at(0, 7, 0, 9) || d.Code != "F401" || d.Severity != lsp.SeverityWarning || d.Source != "ruff" {
		t.Errorf("F401 = %+v", d)
	}
	// Character 10 (after the emoji, one character) is UTF-16 column 11.
	if d := a[1]; d.Range != at(1, 11, 1, 19) || d.Code != "F821" {
		t.Errorf("F821 = %+v", d)
	}
	if d := a[2]; d.Severity != lsp.SeverityError || d.Code != "" {
		t.Errorf("a syntax error = %+v", d)
	}
}

func TestShellCheckReportAndFileInputs(t *testing.T) {
	t.Parallel()
	root := project(t, map[string]string{
		"scripts/main.sh":            "echo 😀 $name\n",
		"node_modules/deps.sh":       "echo $dep\n",
		"docs/readme.md":             "not a shell script\n",
		"vendor/generated/script.sh": "echo $generated\n",
	})
	var gotArgs []string
	got, err := Run(context.Background(), linter(t, "shellcheck"), root, func(_ context.Context, dir, program string, args ...string) ([]byte, error) {
		if dir != root || program != "shellcheck" {
			t.Errorf("ran %s in %q", program, dir)
		}
		gotArgs = append([]string(nil), args...)
		return []byte(strings.ReplaceAll(`[{"file":"ROOT/scripts/main.sh","line":1,"column":8,"endLine":1,"endColumn":13,"level":"warning","code":2086,"message":"Double quote to prevent word splitting."}]`, "ROOT", filepath.ToSlash(root))), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wantFile := filepath.Join(root, "scripts", "main.sh")
	if len(gotArgs) != 3 || gotArgs[0] != "--format=json" || gotArgs[1] != "--external-sources" || gotArgs[2] != wantFile {
		t.Fatalf("ShellCheck args = %v", gotArgs)
	}
	items := got[wantFile]
	if len(items) != 1 || items[0].Range != at(0, 8, 0, 13) || items[0].Severity != lsp.SeverityWarning || items[0].Code != "SC2086" || items[0].Source != "shellcheck" {
		t.Fatalf("ShellCheck diagnostics = %+v", items)
	}
}

func TestRunFailures(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	failed := errors.New("boom")
	if _, err := Run(context.Background(), linter(t, "ruff"), root, func(context.Context, string, string, ...string) ([]byte, error) { return nil, failed }); !errors.Is(err, failed) {
		t.Errorf("a runner's error = %v", err)
	}
	if _, err := Run(context.Background(), linter(t, "ruff"), root, func(context.Context, string, string, ...string) ([]byte, error) { return []byte("not json"), nil }); err == nil {
		t.Error("a report that does not parse is no error")
	}
	if _, err := Exec(context.Background(), root, "penne-no-such-linter"); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("a missing program = %v", err)
	}
	if !linter(t, "eslint").Checks("tsx") || linter(t, "eslint").Checks("go") {
		t.Error("eslint's languages")
	}
}

// Exec reads a report a linter writes before exiting non-zero, and says
// why one that wrote none failed.
func TestExec(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	out, err := Exec(context.Background(), root, "sh", "-c", `echo '[]'; exit 1`)
	if err != nil || strings.TrimSpace(string(out)) != "[]" {
		t.Fatalf("a report with exit 1 = %q, %v", out, err)
	}
	if _, err := Exec(context.Background(), root, "sh", "-c", `echo 'no config found' >&2; exit 2`); err == nil || !strings.Contains(err.Error(), "no config found") {
		t.Fatalf("a failure = %v", err)
	}
}
