// Package perf is what the performance budget tests share: the gate that
// keeps the heavy cases off a plain `go test ./...`, a generator for large
// projects, and the median-of-N measurement with its budget check. Only
// tests import it.
package perf

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Rounds is how many times a case is measured; its median is the number
// kept (and held to the budget). PENNE_PERF_ROUNDS overrides it.
func Rounds() int {
	if n, err := strconv.Atoi(os.Getenv("PENNE_PERF_ROUNDS")); err == nil && n > 0 {
		return n
	}
	return 5
}

// Require skips the calling test unless the budgets were asked for
// (PENNE_PERF=1) and the run is not -short: they time real work, so they
// stay off `go test ./...` and never run under the race detector's
// slowdown (the scripts and CI job set neither).
func Require(t testing.TB) {
	t.Helper()
	if os.Getenv("PENNE_PERF") == "" {
		t.Skip("set PENNE_PERF=1 to run the performance budgets (make perf)")
	}
	if testing.Short() {
		t.Skip("performance budgets are skipped with -short")
	}
}

// Median is the middle of the durations (the upper middle of an even
// count).
func Median(ds []time.Duration) time.Duration {
	s := slices.Sorted(slices.Values(ds))
	return s[len(s)/2]
}

// MedianOf runs measure Rounds times and returns the median of what it
// reports and every sample.
func MedianOf(t testing.TB, measure func() time.Duration) (time.Duration, []time.Duration) {
	t.Helper()
	var all []time.Duration
	for range Rounds() {
		all = append(all, measure())
	}
	return Median(all), all
}

// MedianBytes is Median for sizes.
func MedianBytes(bs []uint64) uint64 {
	s := slices.Sorted(slices.Values(bs))
	return s[len(s)/2]
}

// Scale is what budgets are multiplied by (PENNE_PERF_SCALE, 1 when unset):
// the number measured on the reference Mac, stretched for a machine that is
// slower across the board.
func Scale() float64 {
	if f, err := strconv.ParseFloat(os.Getenv("PENNE_PERF_SCALE"), 64); err == nil && f > 0 {
		return f
	}
	return 1
}

// Within fails the test when got is over budget (scaled), and logs both
// with the samples so a run's output is the table to copy into the status
// tracker.
func Within(t testing.TB, name string, got, budget time.Duration, samples []time.Duration) {
	t.Helper()
	budget = time.Duration(float64(budget) * Scale())
	t.Logf("PERF %-34s median %-10v budget %-8v samples %v", name, got.Round(10*time.Microsecond), budget, round(samples))
	if got > budget {
		t.Errorf("%s: median %v is over its budget %v", name, got, budget)
	}
}

// WithinBytes is Within for memory.
func WithinBytes(t testing.TB, name string, got, budget uint64, samples []uint64) {
	t.Helper()
	budget = uint64(float64(budget) * Scale())
	t.Logf("PERF %-34s median %-10s budget %-8s samples %v", name, mib(got), mib(budget), mibs(samples))
	if got > budget {
		t.Errorf("%s: median %s is over its budget %s", name, mib(got), mib(budget))
	}
}

func round(ds []time.Duration) []time.Duration {
	out := make([]time.Duration, len(ds))
	for i, d := range ds {
		out[i] = d.Round(10 * time.Microsecond)
	}
	return out
}

func mib(b uint64) string { return fmt.Sprintf("%.1f MiB", float64(b)/(1<<20)) }

func mibs(bs []uint64) string {
	parts := make([]string, len(bs))
	for i, b := range bs {
		parts[i] = mib(b)
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// Project makes (once, then reuses) a generated project of about files
// source files in a cache folder under the system's temp folder, and
// returns its path. A large project takes long to write, so it is kept
// between runs: PENNE_PERF_DIR names the folder it lives in. The files are
// small Go sources across nested folders, a .gitignore, and in every
// hundredth file the word perfneedle, so a search finds hits spread
// through the tree.
func Project(t testing.TB, files int) string {
	t.Helper()
	base := os.Getenv("PENNE_PERF_DIR")
	if base == "" {
		base = filepath.Join(os.TempDir(), "penne-perf")
	}
	root := filepath.Join(base, fmt.Sprintf("project-%d-v1", files))
	if _, err := os.Stat(filepath.Join(root, ".complete")); err == nil {
		return root
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	const perDir = 100
	for i := range files {
		dir := filepath.Join(root, fmt.Sprintf("pkg%03d", i/perDir/10), fmt.Sprintf("sub%d", i/perDir%10))
		if i%perDir == 0 {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file%05d.go", i)), []byte(source(i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{".gitignore": "*.log\nbuild/\n", "README.md": "# generated project\n", "go.mod": "module example.test/perf\n\ngo 1.24\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".complete"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// source is generated file i: a package, an import, a few functions.
func source(i int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package pkg%d\n\nimport \"fmt\"\n\n", i%100)
	for f := range 6 {
		fmt.Fprintf(&b, "// Handler%d_%d reports its number.\nfunc Handler%d_%d(n int) string {\n\treturn fmt.Sprintf(\"handler %%d of file %d\", n+%d)\n}\n\n", i, f, i, f, i, f)
	}
	if i%100 == 0 {
		b.WriteString("// perfneedle marks this file for the search budget.\nvar perfneedle = 1\n")
	}
	return b.String()
}
