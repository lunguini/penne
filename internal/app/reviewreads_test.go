package app

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/lunguini/penne/internal/agent"
)

// A review of many files is read with a handful of git runs, and read again
// after one of them changed without comparing the others.
func TestAReviewIsReadWithFewGitRuns(t *testing.T) {
	was, now := map[string]string{}, map[string]string{}
	sess := &agent.Session{ID: "a", State: agent.Working, Reported: true}
	for i := range 40 {
		name := fmt.Sprintf("f%02d.go", i)
		was[name], now[name] = "package a\n\nfunc F() {}\n", "package a\n\nfunc G() {}\n"
	}
	root := gitWorkspace(t, was, now)
	for name := range now {
		sess.Files = append(sess.Files, filepath.Join(root, name))
	}
	sess.Cwd = root
	d := launch(t, root)
	d.State().agents.sessions["a"] = sess
	trace := t.TempDir()
	t.Setenv("GIT_TRACE2_EVENT", trace)
	runs := func() int { es, _ := os.ReadDir(trace); return len(es) }
	cl := openReviewPage(t, d, root)
	if n := runs(); len(cl.reviews) != 40 || n > 12 { // it was three a file
		t.Fatalf("%d git runs for a review of %d files", n, len(cl.reviews))
	}
	before := maps.Clone(cl.reviews)
	first := runs()
	putFile(t, filepath.Join(root, "f00.go"), "package a\n\nfunc G() {}\n\nfunc H() {}\n")
	tick(d)
	waitFor(t, d, "f00.go read again", func(*State) bool { return cl.reviews["f00.go"].sum != before["f00.go"].sum && !cl.symbolsReading })
	if n := runs() - first; n > 12 {
		t.Errorf("%d git runs for one changed file", n)
	}
	for path, r := range cl.reviews {
		if path != "f00.go" && (len(r.keys) == 0 || &r.keys[0] != &before[path].keys[0]) {
			t.Fatalf("%s did not change, and was compared again", path)
		}
	}
}
