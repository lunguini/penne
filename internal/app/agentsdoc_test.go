package app

import (
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	quotedCode = regexp.MustCompile("`[^`\n]+`")
	codeWord   = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	camelCase  = regexp.MustCompile(`[a-z][A-Z]`)
)

// goWords are the words of the module's Go code, its strings among them but
// not its comments.
func goWords(t *testing.T, root string) map[string]bool {
	t.Helper()
	words := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() && path != root && strings.HasPrefix(e.Name(), ".") {
			return filepath.SkipDir
		}
		if filepath.Ext(path) != ".go" || e.Name() == "agentsdoc_test.go" {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files := token.NewFileSet()
		var sc scanner.Scanner
		sc.Init(files.AddFile(path, -1, len(src)), src, nil, 0)
		for {
			_, tok, lit := sc.Scan()
			if tok == token.EOF {
				return nil
			}
			if tok == token.IDENT || tok == token.STRING {
				for _, w := range codeWord.FindAllString(lit, -1) {
					words[w] = true
				}
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return words
}

// notGo are names the guide has that are no Go of ours: a file name's pattern
// and a method of the language server protocol.
var notGo = []string{"dNN", "applyEdit"}

// The names AGENTS.md gives in code quotes are in the code: one that was
// renamed or taken out sends the next reader looking for nothing.
func TestAgentsGuideNamesWhatExists(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	guide, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	words := goWords(t, root)
	var gone []string
	checked := 0
	for _, quoted := range quotedCode.FindAllString(string(guide), -1) {
		for _, w := range codeWord.FindAllString(quoted, -1) {
			if !camelCase.MatchString(w) {
				continue
			}
			checked++
			if !words[w] && !slices.Contains(notGo, w) && !slices.Contains(gone, w) {
				gone = append(gone, w)
			}
		}
	}
	if checked < 500 {
		t.Errorf("only %d names were looked up", checked)
	}
	if len(gone) > 0 {
		t.Errorf("AGENTS.md names what the code does not have: %s", strings.Join(gone, ", "))
	}
}
