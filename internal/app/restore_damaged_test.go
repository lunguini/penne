package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A session file that reads as JSON but holds indexes and places that do
// not exist (panes, tabs, terminals, layout leaves, views, bookmarks out
// of range; paths outside the folder or gone) opens without a panic.
func TestRestoreSurvivesInconsistentSessions(t *testing.T) {
	t.Parallel()
	for i, ws := range []string{
		`{"pane": -1, "panes": [{"tabs": [{"path": "a.txt"}]}]}`,
		`{"pane": 99, "panes": [{"tabs": [{"path": "a.txt"}], "shown": 99}]}`,
		`{"panes": [{"tabs": [{"path": "a.txt"}], "shown": -3}]}`,
		`{"panes": [{"tabs": []}, {"tabs": [{"path": "a.txt"}]}], "pane": 0}`,
		`{"panes": [{"tabs": [{"path": "a.txt", "view": {"Line": 99999, "Col": -5, "AnchorLine": -9, "Scroll": -100}}]}]}`,
		`{"panes": [{"tabs": [{"path": "a.txt"}]}, {"tabs": [{"path": "b.txt"}]}], "layout": {"kids": [{"pane": 7}, {"pane": -2}, {"kids": []}]}}`,
		`{"panes": [{"tabs": [{"path": "a.txt"}]}, {"tabs": [{"path": "b.txt"}]}], "layout": {"kids": [{"pane": 0}, {"pane": 0}, {"pane": 1}]}}`,
		`{"panes": [{"tabs": [{"path": "a.txt"}, {"terminal": 5}, {"terminal": -1}]}]}`,
		`{"terms": [{"dir": "/nonexistent/x"}], "termOpen": true, "term": 9, "termShown": [4, -1], "termSplits": {"kids": [{"pane": 3}]}}`,
		`{"panes": [{"tabs": [{"path": "../../etc/passwd"}, {"path": "/abs/missing.txt"}, {"path": ""}]}]}`,
		`{"bookmarks": [{"path": "a.txt", "line": 99999}, {"path": "a.txt", "line": -4}], "panes": [{"tabs": [{"path": "a.txt"}]}]}`,
		`{"views": {"a.txt": {"Line": -1, "Col": 1000000}}, "path": "a.txt", "tabs": [{"path": "a.txt"}]}`,
		`{"unsaved": {"a.txt": "x\r\ny", "gone/c.txt": "z"}, "bases": {"a.txt": "nothex"}, "panes": [{"tabs": [{"path": "a.txt"}, {"path": "gone/c.txt"}]}]}`,
		`{"rails": {"left": ["nope", "", "files", "files"]}, "sides": {"x": "y"}}`,
		`{"folders": ["/nonexistent", "", "relative"], "collapsedProjects": ["?", "."]}`,
		`{"languages": {"a.txt": "klingon"}, "panes": [{"tabs": [{"path": "a.txt"}]}]}`,
		`{"sessions": [{"id": ""}, {}], "launched": ["x"], "recent": ["", "../x"]}`,
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			dir := withState(t)
			root := restoreRoot(t, map[string]string{"a.txt": "a\nb\n", "b.txt": "b\n"})
			abs, _ := filepath.Abs(root)
			for _, editor := range []string{`{}`, `{"pane": -1, "panes": [{"tabs": [{"path": "` + abs + `/a.txt"}]}]}`, `{"pane": 5, "panes": [{"tabs": [{"path": "` + abs + `/a.txt"}], "shown": -2}], "layout": {"kids": [{"pane": 3}]}}`} {
				session := fmt.Sprintf(`{"version": 2, "editor": %s, "projects": {}, "workspaces": {%q: %s}}`, editor, abs, ws)
				if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(session), 0o600); err != nil {
					t.Fatal(err)
				}
				d := launch(t, root, stateAt(dir))
				d.Frame()
				logs, _ := os.ReadDir(filepath.Join(dir, "logs"))
				for _, l := range logs {
					b, _ := os.ReadFile(filepath.Join(dir, "logs", l.Name()))
					t.Errorf("editor %s: panic logged in %s:\n%s", editor, l.Name(), firstLines(string(b), 25))
				}
				os.RemoveAll(filepath.Join(dir, "logs"))
			}
		})
	}
}

func firstLines(s string, n int) string {
	ls := strings.SplitN(s, "\n", n+1)
	return strings.Join(ls[:min(n, len(ls))], "\n")
}
