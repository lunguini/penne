// Package lint runs a project's linters (golangci-lint, ESLint, Ruff) and
// reads their JSON reports into diagnostics in the language servers'
// shape (lines from 0, UTF-16 columns), so the two join in one list. A
// linter runs as a process in the project's root, off the caller's loop;
// what it reports is bounded by maxOutput and maxFindings.
package lint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/lunguini/penne/internal/lsp"
)

// Linter is a project linter: its program (also its name in the
// settings), the languages of the files it checks (as the editor names
// them), its arguments, and how its report reads.
type Linter struct {
	Name      string
	Languages []string
	Args      []string
	Server    string                              // the language server that says the same of an open file as it is typed ("": none)
	Install   string                              // the command that installs it, for a notice when missing
	Files     func(root string) ([]string, error) // explicit inputs for file-only tools
	parse     func(out []byte, root string) ([]finding, error)
}

// Linters is every linter Penne runs, when the settings turn it on.
var Linters = []Linter{
	{Name: "golangci-lint", Languages: []string{"go"}, Args: []string{"run", "--output.json.path=stdout", "--show-stats=false", "--issues-exit-code=0", "./..."},
		Install: "brew install golangci-lint", parse: parseGolangci},
	{Name: "eslint", Server: "vscode-eslint-language-server", Languages: []string{"javascript", "typescript", "tsx"}, Args: []string{"--format", "json", "."},
		Install: "npm i -D eslint", parse: parseESLint},
	{Name: "ruff", Languages: []string{"python"}, Args: []string{"check", "--output-format", "json", "--exit-zero", "."},
		Install: "pipx install ruff", parse: parseRuff},
	{Name: "shellcheck", Languages: []string{"bash"}, Args: []string{"--format=json", "--external-sources"},
		Install: "brew install shellcheck", Files: shellFiles, parse: parseShellCheck},
}

// shellFiles lists ShellCheck's common source extensions without walking
// generated dependency trees.
func shellFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root {
				switch entry.Name() {
				case ".git", ".hg", ".svn", "node_modules", "vendor", ".venv", "venv", "target", "dist", "build":
					return filepath.SkipDir
				}
			}
			return nil
		}
		if ext := strings.ToLower(filepath.Ext(entry.Name())); ext != ".sh" && ext != ".bash" && ext != ".bats" && ext != ".dash" && ext != ".ksh" {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		files = append(files, path)
		if len(files) > maxFindings {
			return fmt.Errorf("ShellCheck found more than %d candidate scripts", maxFindings)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// Checks reports whether l checks files of language lang.
func (l Linter) Checks(lang string) bool {
	for _, x := range l.Languages {
		if x == lang {
			return true
		}
	}
	return false
}

// Runner runs program with args in dir and returns what it wrote to its
// standard output. A linter that finds problems may exit non-zero, so a
// runner returns an error only when there is no report to read.
type Runner func(ctx context.Context, dir, program string, args ...string) ([]byte, error)

// ErrNotInstalled is a linter whose program is not on the PATH.
var ErrNotInstalled = errors.New("not installed")

// maxOutput bounds a report read (a linter gone wild over a vendored tree),
// and maxFindings the findings kept of it.
const (
	maxOutput   = 64 << 20
	maxFindings = 10000
)

// Exec is the Runner that starts the program as a process, its output
// bounded by maxOutput.
func Exec(ctx context.Context, dir, program string, args ...string) ([]byte, error) {
	path, err := exec.LookPath(program)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", program, ErrNotInstalled)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &limited{w: &stderr, n: 64 << 10}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	out, readErr := io.ReadAll(io.LimitReader(stdout, maxOutput))
	_, _ = io.Copy(io.Discard, stdout) // past the limit: let it finish
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if readErr != nil {
		return nil, readErr
	}
	if len(bytes.TrimSpace(out)) == 0 && waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		return nil, fmt.Errorf("%s: %s", program, firstLine(msg))
	}
	return out, nil
}

// limited writes at most n bytes to w and drops the rest.
type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		l.n -= k
		_, _ = l.w.Write(p[:k])
	}
	return len(p), nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// Run runs l over the project at root and returns what it found by file
// (absolute paths), as diagnostics with UTF-16 columns.
func Run(ctx context.Context, l Linter, root string, run Runner) (map[string][]lsp.Diagnostic, error) {
	args := slices.Clone(l.Args)
	if l.Files != nil {
		files, err := l.Files(root)
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return map[string][]lsp.Diagnostic{}, nil
		}
		args = append(args, files...)
	}
	out, err := run(ctx, root, l.Name, args...)
	if err != nil {
		return nil, err
	}
	found, err := l.parse(out, root)
	if err != nil {
		return nil, fmt.Errorf("%s: reading its report: %w", l.Name, err)
	}
	if len(found) > maxFindings {
		found = found[:maxFindings]
	}
	return diagnosticsOf(found, l.Name), nil
}

// units is what a linter counts a column in.
type units uint8

const (
	unitBytes units = iota // golangci-lint (go/token)
	unitRunes              // Ruff
	unitUTF16              // ESLint (JavaScript strings)
)

// finding is one problem as a linter reports it: lines and columns from 0,
// in its units (endLine -1: no end given).
type finding struct {
	path              string // absolute
	line, col         int
	endLine, endCol   int
	units             units
	severity          lsp.Severity
	message, rule, by string // by: the linter within the linter (golangci-lint's), else ""
}

// diagnosticsOf is found by file, in UTF-16 columns: a file's lines are
// read (once) when a finding's columns are in other units.
func diagnosticsOf(found []finding, linter string) map[string][]lsp.Diagnostic {
	out := map[string][]lsp.Diagnostic{}
	lines := map[string][]string{}
	column := func(f finding, line, col int) uint32 {
		if f.units == unitUTF16 || col <= 0 {
			return uint32(max(col, 0))
		}
		text, ok := lines[f.path]
		if !ok {
			text = readLines(f.path)
			lines[f.path] = text
		}
		if line < 0 || line >= len(text) {
			return uint32(col)
		}
		s := text[line]
		if f.units == unitRunes {
			n := 0
			for i := range s {
				if n == col {
					return lsp.UTF16Column(s, i)
				}
				n++
			}
			return lsp.UTF16Column(s, len(s))
		}
		return lsp.UTF16Column(s, min(col, len(s)))
	}
	for _, f := range found {
		start := lsp.Position{Line: uint32(max(f.line, 0)), Character: column(f, f.line, f.col)}
		end := start
		if f.endLine >= f.line && f.endLine >= 0 {
			end = lsp.Position{Line: uint32(f.endLine), Character: column(f, f.endLine, f.endCol)}
		}
		source := linter
		if f.by != "" {
			source = f.by
		}
		out[f.path] = append(out[f.path], lsp.Diagnostic{Range: lsp.Range{Start: start, End: end}, Severity: f.severity, Message: f.message, Source: source, Code: f.rule})
	}
	return out
}

// readLines is a file's lines (nil when it cannot be read, or is too big
// to be source worth reading).
func readLines(path string) []string {
	info, err := os.Stat(path)
	if err != nil || info.Size() > 8<<20 {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
}

// abs is a reported path made absolute against root.
func abs(root, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(root, filepath.FromSlash(path))
}
