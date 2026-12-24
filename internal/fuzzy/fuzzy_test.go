package fuzzy

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

func TestMatchRequiresSubsequence(t *testing.T) {
	for _, c := range []struct {
		q, target string
		ok        bool
	}{
		{"", "anything", true},
		{"abc", "a/b/c.go", true},
		{"ABC", "a/b/c.go", true}, // case-insensitive
		{"abc", "cba", false},
		{"main", "cmd/demo/main.go", true},
		{"mian", "cmd/demo/main.go", true}, // checked against isSubsequence below
		{"zz", "z.go", false},
		{"é", "café.go", true},
		{"É", "café.go", true},
	} {
		_, pos, ok := Match(c.q, c.target)
		want := c.ok
		if c.q == "mian" {
			want = isSubsequence("mian", "cmd/demo/main.go")
		}
		if ok != want {
			t.Errorf("Match(%q, %q) ok = %v, want %v", c.q, c.target, ok, want)
			continue
		}
		if ok && len(pos) != len([]rune(c.q)) {
			t.Errorf("Match(%q, %q) positions %v", c.q, c.target, pos)
		}
	}
}

// Positions are rune indexes into target, strictly increasing, and each
// names a rune equal (folded) to the query rune.
func TestMatchPositionsAreValid(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	alpha := []rune("abcAB/_.-xé")
	for range 5000 {
		target := randString(r, alpha, r.Intn(24))
		q := randString(r, alpha, r.Intn(5))
		_, pos, ok := Match(q, target)
		if ok != isSubsequence(q, target) {
			t.Fatalf("Match(%q, %q) ok = %v", q, target, ok)
		}
		if !ok {
			continue
		}
		tr, qr := []rune(target), []rune(q)
		if len(pos) != len(qr) {
			t.Fatalf("Match(%q, %q) = %v", q, target, pos)
		}
		for i, p := range pos {
			if p < 0 || p >= len(tr) || (i > 0 && p <= pos[i-1]) || fold(tr[p]) != fold(qr[i]) {
				t.Fatalf("Match(%q, %q) bad positions %v", q, target, pos)
			}
		}
	}
}

func TestRankingPrefersWhatAPersonMeans(t *testing.T) {
	for _, c := range []struct {
		q             string
		better, worse string
	}{
		{"main", "cmd/demo/main.go", "internal/domain/x.go"},           // contiguous beats scattered
		{"doc", "internal/editor/doc.go", "docs/notes/readme.md"},      // basename beats a folder
		{"ed", "internal/editor/doc.go", "internal/app/view.go"},       // word start
		{"fb", "internal/app/findBar.go", "internal/app/fooxxb.go"},    // camelCase boundary
		{"app.go", "internal/app/app.go", "internal/app/apply_go.txt"}, // exact basename
		{"iad", "internal/app/doc.go", "internal/xyzadoc.go"},          // initials across folders
	} {
		bs, _, bok := Match(c.q, c.better)
		ws, _, wok := Match(c.q, c.worse)
		if !bok {
			t.Errorf("%q does not match %q", c.q, c.better)
			continue
		}
		if wok && bs <= ws {
			t.Errorf("%q: %q (%d) should outrank %q (%d)", c.q, c.better, bs, c.worse, ws)
		}
	}
}

func TestRankSortsAndLimits(t *testing.T) {
	paths := []string{"b/zz.go", "a/main.go", "main.go", "x/m/a/i/n.go", "none.txt"}
	got := Rank("main", paths, 3)
	var names []string
	for _, h := range got {
		names = append(names, paths[h.Index])
	}
	want := []string{"main.go", "a/main.go", "x/m/a/i/n.go"}
	if !slices.Equal(names, want) {
		t.Fatalf("Rank = %v, want %v", names, want)
	}
	if n := len(Rank("", paths, 0)); n != len(paths) {
		t.Fatalf("empty query, no limit: %d hits", n)
	}
	if got := Rank("", paths, 2); len(got) != 2 || got[0].Index != 0 || got[1].Index != 1 {
		t.Fatalf("empty query keeps input order: %+v", got)
	}
}

func isSubsequence(q, target string) bool {
	tr := []rune(target)
	i := 0
	for _, r := range q {
		for i < len(tr) && fold(tr[i]) != fold(r) {
			i++
		}
		if i == len(tr) {
			return false
		}
		i++
	}
	return true
}

func randString(r *rand.Rand, alpha []rune, n int) string {
	var b strings.Builder
	for range n {
		b.WriteRune(alpha[r.Intn(len(alpha))])
	}
	return b.String()
}

func BenchmarkRank50k(b *testing.B) {
	paths := make([]string, 50_000)
	for i := range paths {
		paths[i] = fmt.Sprintf("src/module%03d/sub%02d/file_%05d_handler.go", i%400, i%37, i)
	}
	for b.Loop() {
		Rank("modhandl", paths, 200)
	}
}

func TestWords(t *testing.T) {
	for _, c := range []struct {
		query, target string
		want          bool
	}{
		{"gtf", "Go to File", true},
		{"gotofile", "Go to File", true},
		{"GO FI", "Go to File", true},
		{"erminal", "New Terminal", true}, // one run, within a word
		{"newterm", "New Terminal", true},
		{"sofwr", "Soft Wrap", true},
		{"sowa", "Soft Wrap", false},
		{"sowr", "so sofa so wrap", true}, // the first "so" is no way on; the last is
		{"handler", "Preview rename changes", false},
		{"hand", "Hide files and folders", false},
		{"hand", "Shell server", false},
		{"dead", "Density Appearance", false},
		{"codex", "Code text size", false},
		{"", "anything", true},
		{"tabw", "tabWidth", true},
	} {
		if got := Words(c.query, c.target); got != c.want {
			t.Errorf("Words(%q, %q) = %v", c.query, c.target, got)
		}
	}
}
