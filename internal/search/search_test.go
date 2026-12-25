package search

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/testwait"
	"github.com/lunguini/penne/internal/workspace"
)

// tree writes files under a new folder and lists them as Run takes them.
func tree(t *testing.T, root string, files map[string]string) []File {
	t.Helper()
	dir := t.TempDir()
	var out []File
	for rel, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		out = append(out, File{Root: root, Rel: rel, Path: p})
	}
	slices.SortFunc(out, func(a, b File) int { return strings.Compare(a.Rel, b.Rel) })
	return out
}

// collect runs the search to its end and gathers what it streamed.
func collect(t *testing.T, files []File, q Query, limit int) (results []Result, last Batch) {
	t.Helper()
	Run(context.Background(), files, q, limit, func(b Batch) {
		results = append(results, b.Results...)
		last = b
	})
	if !last.Done {
		t.Fatal("the search never said it was done")
	}
	return results, last
}

func TestRunFindsMatchesWithPreviews(t *testing.T) {
	t.Parallel()
	files := tree(t, "a", map[string]string{
		"main.go":       "package main\n\n\tfunc handler() {}\nvar Handler = handler\n",
		"notes.txt":     "nothing here\n",
		"bin/blob":      "handler\x00\x01",
		"deep/x/y.go":   strings.Repeat("x", 300) + " handler tail\n",
		"vendor/lib.go": "handler\n",
	})
	results, last := collect(t, files, Query{Text: "handler"}, 100)
	var got []string
	for _, r := range results {
		for _, h := range r.Hits {
			text, from, to := h.Preview(8)
			got = append(got, r.File.Rel+":"+string(rune('0'+h.Match.From.Line))+":"+text[from:to])
		}
	}
	want := []string{"deep/x/y.go:0:handler", "main.go:2:handler", "main.go:3:Handler", "main.go:3:handler", "vendor/lib.go:0:handler"}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("hits %v, want %v", got, want)
	}
	if last.Skipped != 1 || last.Truncated {
		t.Fatalf("skipped %d (the binary one), truncated %v", last.Skipped, last.Truncated)
	}
	for _, r := range results {
		for _, h := range r.Hits {
			if text, _, _ := h.Preview(200); strings.HasPrefix(text, " ") || strings.HasPrefix(text, "\t") || len(text) > maxPreview+200+2*len("…") {
				t.Errorf("%s: preview %q not trimmed", r.File.Rel, text)
			}
		}
		if r.File.Rel == "main.go" && (r.Hits[0].Match.From.Col != 6 || r.Hits[0].Match.To.Col != 13) {
			t.Errorf("main.go's first hit at %v..%v", r.Hits[0].Match.From, r.Hits[0].Match.To)
		}
	}
}

func TestRunOptionsAndGlobs(t *testing.T) {
	t.Parallel()
	files := tree(t, "a", map[string]string{
		"a.go":            "Handler handlers handler\n",
		"b_test.go":       "handler\n",
		"vendor/v.go":     "handler\n",
		"docs/readme.md":  "handler\n",
		"cmd/tool/x.go":   "handler\n",
		"cmd/tool/x.json": "handler\n",
	})
	count := func(q Query) (n int) {
		rs, _ := collect(t, files, q, 100)
		for _, r := range rs {
			n += len(r.Hits)
		}
		return n
	}
	for _, tc := range []struct {
		name string
		q    Query
		want int
	}{
		{"plain ignores case", Query{Text: "handler"}, 8},
		{"case", Query{Text: "Handler", Options: editor.SearchOptions{Case: true}}, 1},
		{"word", Query{Text: "handler", Options: editor.SearchOptions{Word: true}}, 7},
		{"regex", Query{Text: `handlers?\b`, Options: editor.SearchOptions{Regex: true}}, 8},
		{"include by name", Query{Text: "handler", Include: []string{"*.go"}}, 6},
		{"exclude a folder and a name", Query{Text: "handler", Exclude: []string{"vendor", "*_test.go"}}, 6},
		{"include a folder", Query{Text: "handler", Include: []string{"cmd"}}, 2},
		{"both", Query{Text: "handler", Include: []string{"*.go"}, Exclude: []string{"cmd/tool"}}, 5},
	} {
		if got := count(tc.q); got != tc.want {
			t.Errorf("%s: %d hits, want %d", tc.name, got, tc.want)
		}
	}
	if _, last := collect(t, files, Query{Text: "(", Options: editor.SearchOptions{Regex: true}}, 100); last.Err == nil {
		t.Error("an invalid pattern is no error")
	}
}

func TestRunCapsAndSkipsHugeFiles(t *testing.T) {
	t.Parallel()
	files := tree(t, "a", map[string]string{
		"many.txt": strings.Repeat("hit\n", 50),
		"more.txt": "hit\n",
	})
	results, last := collect(t, files, Query{Text: "hit"}, 20)
	n := 0
	for _, r := range results {
		n += len(r.Hits)
	}
	if n != 20 || !last.Truncated {
		t.Fatalf("%d hits, truncated %v", n, last.Truncated)
	}
	big := tree(t, "b", map[string]string{"big.txt": "hit\n" + strings.Repeat("x", MaxFileBytes)})
	if rs, last := collect(t, big, Query{Text: "hit"}, 20); len(rs) != 0 || last.Skipped != 1 {
		t.Fatalf("a huge file: %d results, %d skipped", len(rs), last.Skipped)
	}
}

// An open file's unsaved text is what is searched, not the disk's.
func TestRunSearchesUnsavedText(t *testing.T) {
	t.Parallel()
	files := tree(t, "a", map[string]string{"a.go": "old\n"})
	text := buffer.New([]string{"new handler"})
	files[0].Text = &text
	rs, _ := collect(t, files, Query{Text: "handler"}, 10)
	if len(rs) != 1 || rs[0].Hits[0].Match.From.Line != 0 || rs[0].Stamp != (workspace.FileStamp{}) {
		t.Fatalf("results %+v", rs)
	}
}

// Cancelling stops the search: it streams nothing more and returns.
func TestRunStopsWhenCancelled(t *testing.T) {
	t.Parallel()
	m := map[string]string{}
	for i := range 400 {
		m[filepath.Join("d", strings.Repeat("f", 1+i%7)+string(rune('a'+i%26))+string(rune('a'+i/26))+".txt")] = strings.Repeat("hit\n", 200)
	}
	files := tree(t, "a", m)
	ctx, cancel := context.WithCancel(context.Background())
	batches := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, files, Query{Text: "hit"}, 1_000_000, func(b Batch) {
			batches++
			if batches == 1 {
				cancel()
			}
		})
	}()
	testwait.Recv(t, done, "Run to return once its context was cancelled")
	if batches > 2 {
		t.Fatalf("%d batches after cancelling at the first", batches)
	}
}

func TestPreviewKeepsTheMatchInView(t *testing.T) {
	t.Parallel()
	line := "\t\t" + strings.Repeat("a", 200) + "needle" + strings.Repeat("b", 300)
	from := strings.Index(line, "needle")
	p, a, b := preview(line, from, from+6, 8)
	if p[a:b] != "needle" || !strings.HasPrefix(p, "…") || !strings.HasSuffix(p, "…") || len(p) > maxPreview+2*len("…") {
		t.Fatalf("preview %q [%d:%d]", p, a, b)
	}
	if p, a, b := preview("  x := needle()", 7, 13, 8); p != "x := needle()" || p[a:b] != "needle" {
		t.Fatalf("short preview %q [%d:%d]", p, a, b)
	}
	// A match far into a short line still shows near the start.
	short := "// tabStrip lays out a pane's tabs."
	from = strings.LastIndex(short, "tabs")
	p, a, b = preview(short, from, from+4, 8)
	if p[a:b] != "tabs" || a > 8+len("…") || !strings.HasPrefix(p, "…") {
		t.Fatalf("late match preview %q [%d:%d]", p, a, b)
	}
	if p != "…pane's tabs." {
		t.Fatalf("cut inside a word or before a space: %q", p)
	}
	// A cut that would fall in a short word takes the whole word.
	code := "\treturn kit.Tabs{Items: s.tabItems(p)}.Layout()"
	from = strings.Index(code, "Tabs")
	if p, a, b := preview(code, from, from+4, 8); p != "return kit.Tabs{Items: s.tabItems(p)}.Layout()" || p[a:b] != "Tabs" {
		t.Fatalf("short word preview %q [%d:%d]", p, a, b)
	}
	code = "x := aVeryMuchLongerIdentifierName.Tabs()"
	from = strings.Index(code, "Tabs")
	if p, a, b := preview(code, from, from+4, 8); p != "…Tabs()" || p[a:b] != "Tabs" {
		t.Fatalf("long word preview %q [%d:%d]", p, a, b)
	}
}

// A hit keeps its match and its line, so a replacement expands its regex
// groups later; a result read from disk carries the file's stamp as read.
func TestRunKeepsMatchesForReplacing(t *testing.T) {
	t.Parallel()
	files := tree(t, "a", map[string]string{"a.go": "x := oldName(1)\n"})
	q := Query{Text: `old(\w+)`, Options: editor.SearchOptions{Regex: true}}
	rs, _ := collect(t, files, q, 10)
	if len(rs) != 1 || len(rs[0].Hits) != 1 {
		t.Fatalf("results %+v", rs)
	}
	h := rs[0].Hits[0]
	searcher, err := editor.NewSearcher(q.Text, q.Options)
	if err != nil {
		t.Fatal(err)
	}
	if h.Text != "x := oldName(1)" || h.Match.From.Col != 5 {
		t.Fatalf("hit %+v", h)
	}
	if got := searcher.ReplacementIn(h.Text, h.Match, "new$1"); got != "newName" {
		t.Fatalf("replacement %q", got)
	}
	if rs[0].Stamp != workspace.StatFile(files[0].Path) || !rs[0].Stamp.File() {
		t.Fatalf("stamp %+v, now %+v", rs[0].Stamp, workspace.StatFile(files[0].Path))
	}
}

// Locate finds hits where they still are in a text and expands their
// replacements; a hit whose line changed since is left out. Replace puts
// the replacements in, the line's later hits staying where Locate found
// them.
func TestLocateAndReplace(t *testing.T) {
	t.Parallel()
	files := tree(t, "a", map[string]string{"a.go": "oldA oldB\nkeep oldC\n"})
	q := Query{Text: `old(\w)`, Options: editor.SearchOptions{Regex: true}}
	rs, _ := collect(t, files, q, 10)
	searcher, _ := editor.NewSearcher(q.Text, q.Options)
	hits := rs[0].Hits
	text := buffer.New([]string{"oldA oldB", "kept oldC"}) // line 2 changed: oldC moved
	ms, reps := Locate(searcher, text, hits, "new$1")
	if len(ms) != 2 || !slices.Equal(reps, []string{"newA", "newB"}) {
		t.Fatalf("located %v, %v", ms, reps)
	}
	if got := Replace(text, ms, reps).String(); got != "newA newB\nkept oldC" {
		t.Fatalf("replaced %q", got)
	}
}

// With Context set, a hit keeps the lines around it for a preview.
func TestRunKeepsContextLines(t *testing.T) {
	t.Parallel()
	files := tree(t, "a", map[string]string{"a.go": "one\ntwo\nthree hit\nfour\n"})
	rs, _ := collect(t, files, Query{Text: "hit", Context: 2}, 10)
	h := rs[0].Hits[0]
	if !slices.Equal(h.Before, []string{"one", "two"}) || !slices.Equal(h.After, []string{"four"}) {
		t.Fatalf("before %q, after %q", h.Before, h.After)
	}
	if rs, _ := collect(t, files, Query{Text: "hit"}, 10); rs[0].Hits[0].Before != nil {
		t.Fatal("context kept unasked")
	}
}

// A folder's glob takes the files under it and in no other of its name,
// whatever is in the name, in the project or a folder beside it.
func TestFolderGlob(t *testing.T) {
	t.Parallel()
	files := slices.Concat(
		tree(t, "", map[string]string{"api/a.go": "hit\n", "pkg/api/b.go": "hit\n", "blog/[slug], all/c.go": "hit\n"}),
		tree(t, "lib", map[string]string{"api/d.go": "hit\n", "e.go": "hit\n"}))
	lib := ""
	for _, f := range files {
		if f.Rel == "e.go" {
			lib = filepath.Dir(f.Path)
		}
	}
	for folder, want := range map[string]string{
		"pkg/api":                      "pkg/api/b.go",
		"blog/[slug], all":             "blog/[slug], all/c.go",
		filepath.ToSlash(lib) + "/api": "api/d.go",
	} {
		rs, _ := collect(t, files, Query{Text: "hit", Include: []string{FolderGlob(folder)}}, 10)
		if len(rs) != 1 || rs[0].File.Rel != want {
			t.Errorf("under %q (%s): %+v", folder, FolderGlob(folder), rs)
		}
	}
}
