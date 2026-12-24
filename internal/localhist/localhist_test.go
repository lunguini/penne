package localhist

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newStore(t *testing.T, limits Limits) (*Store, *clock, string) {
	t.Helper()
	dir := t.TempDir()
	c := &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	return Open(dir, limits, c.now), c, dir
}

func objects(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	_ = filepath.WalkDir(filepath.Join(dir, "objects"), func(_ string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestRecordKeepsVersionsNewestFirstAndDedupes(t *testing.T) {
	t.Parallel()
	s, c, dir := newStore(t, DefaultLimits)
	for i, v := range []string{"one\n", "one\n", "two\n", "one\n"} {
		c.t = c.t.Add(time.Minute)
		ok, err := s.Record("a.go", []byte(v), "Saved")
		if err != nil {
			t.Fatal(err)
		}
		if want := i != 1; ok != want {
			t.Fatalf("record %d (%q): kept %v, want %v", i, v, ok, want)
		}
	}
	h, err := s.History("a.go")
	if err != nil || len(h) != 3 {
		t.Fatalf("history = %v, %v; want 3 versions", h, err)
	}
	if !h[0].Time.After(h[1].Time) {
		t.Fatalf("not newest first: %v", h)
	}
	if got, _ := s.Content(h[1]); string(got) != "two\n" {
		t.Fatalf("content = %q", got)
	}
	if n := objects(t, dir); n != 2 {
		t.Fatalf("objects = %d, want 2 (identical content stored once)", n)
	}
	// Another store on the folder (a restart) reads the same history.
	again, err := Open(dir, DefaultLimits, c.now).History("a.go")
	if err != nil || len(again) != 3 || again[0].Hash != h[0].Hash {
		t.Fatalf("after reopening: %v, %v", again, err)
	}
}

func TestRecordSkipsBinaryAndLargeFiles(t *testing.T) {
	t.Parallel()
	s, _, dir := newStore(t, Limits{MaxAge: time.Hour, MaxBytes: 1 << 20, MaxFile: 16})
	for _, content := range [][]byte{[]byte("a\x00b"), {0xff, 0xfe}, bytes.Repeat([]byte("x"), 17)} {
		if ok, err := s.Record("f", content, "Saved"); ok || !errors.Is(err, ErrSkipped) {
			t.Fatalf("%q: kept %v, err %v; want skipped", content, ok, err)
		}
	}
	if h, _ := s.History("f"); len(h) != 0 || objects(t, dir) != 0 {
		t.Fatalf("history %v, %d objects; want none", h, objects(t, dir))
	}
}

func TestPruneDropsOldAndOversizedVersions(t *testing.T) {
	t.Parallel()
	s, c, dir := newStore(t, Limits{MaxAge: 48 * time.Hour, MaxBytes: 1 << 20, MaxFile: 1 << 20})
	if _, err := s.Record("old.txt", []byte("old\n"), "Saved"); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(72 * time.Hour)
	if _, err := s.Record("new.txt", []byte("new\n"), "Saved"); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.History("old.txt"); len(h) != 0 {
		t.Fatalf("old version kept: %v", h)
	}
	if objects(t, dir) != 1 {
		t.Fatalf("objects = %d, want only the new one", objects(t, dir))
	}

	// Over the size bound, the oldest go first.
	s.limits.MaxBytes = 1
	for i := range 3 {
		c.t = c.t.Add(time.Minute)
		if _, err := s.Record("b.txt", []byte(strings.Repeat("b", i+1)), "Saved"); err != nil {
			t.Fatal(err)
		}
	}
	h, _ := s.History("b.txt")
	s.limits.MaxBytes = h[0].Stored // room for the newest only
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.History("b.txt"); len(h) != 1 || h[0].Size != 3 {
		t.Fatalf("after the size prune: %v; want only the newest", h)
	}
	if objects(t, dir) != 1 {
		t.Fatalf("objects = %d, want 1", objects(t, dir))
	}
}

func TestLoadPrunesAndSkipsDamagedLines(t *testing.T) {
	t.Parallel()
	s, c, dir := newStore(t, Limits{MaxAge: time.Hour, MaxBytes: 1 << 20, MaxFile: 1 << 20})
	if _, err := s.Record("a", []byte("a"), "Saved"); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(filepath.Join(dir, "index.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(`{"t":"2026-12-01T09:00:00Z","p":"b","h":"ab`) // cut short by a crash
	f.Close()
	c.t = c.t.Add(30 * time.Minute)
	fresh := Open(dir, s.limits, c.now)
	if h, err := fresh.History("a"); err != nil || len(h) != 1 {
		t.Fatalf("history = %v, %v", h, err)
	}
	c.t = c.t.Add(time.Hour)
	if h, _ := Open(dir, s.limits, c.now).History("a"); len(h) != 0 {
		t.Fatalf("a store read past MaxAge keeps %v", h)
	}
}

func TestLatestListsEachFileOnce(t *testing.T) {
	t.Parallel()
	s, c, _ := newStore(t, DefaultLimits)
	for _, r := range []struct{ path, text string }{{"d/a", "1"}, {"d/b", "1"}, {"d/a", "2"}, {"e/c", "1"}} {
		c.t = c.t.Add(time.Minute)
		if _, err := s.Record(r.path, []byte(r.text), "Saved"); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Latest(func(p string) bool { return strings.HasPrefix(p, "d/") })
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, e := range got {
		paths = append(paths, e.Path)
	}
	if !slices.Equal(paths, []string{"d/a", "d/b"}) || got[0].Size != 1 {
		t.Fatalf("latest = %v", got)
	}
	if b, _ := s.Content(got[0]); string(b) != "2" {
		t.Fatalf("latest d/a = %q", b)
	}
}

func TestTouchingFollowsLinesBack(t *testing.T) {
	t.Parallel()
	v2 := []string{"a", "B", "c", "d"}      // newest version
	v1 := []string{"a", "b", "c", "d"}      // b changed in v2
	v0 := []string{"x", "a", "b", "c", "d"} // a line added above in v1
	cur := []string{"top", "a", "B", "c", "D"}
	// Line "c" (cur 3) never changed; "B" (cur 2) changed between v1 and v2.
	if got := Touching(cur, 3, 4, [][]string{v2, v1, v0}); slices.Contains(got, true) {
		t.Fatalf("c: %v, want no version", got)
	}
	// v1 is the version that had them otherwise: restoring it changes them.
	if got := Touching(cur, 2, 3, [][]string{v2, v1, v0}); !slices.Equal(got, []bool{false, true, false}) {
		t.Fatalf("B: %v, want v1 only", got)
	}
	// "D" differs from every version: the newest shows it.
	if got := Touching(cur, 4, 5, [][]string{v2, v1, v0}); !slices.Equal(got, []bool{true, false, false}) {
		t.Fatalf("D: %v", got)
	}
}

func TestMarkKeepsAnEventWithTheSameText(t *testing.T) {
	t.Parallel()
	s, _, dir := newStore(t, DefaultLimits)
	if _, err := s.Record("a", []byte("x\n"), "Saved"); err != nil {
		t.Fatal(err)
	}
	if err := s.Mark("a", []byte("x\n"), "Before Rename"); err != nil {
		t.Fatal(err)
	}
	h, _ := s.History("a")
	if len(h) != 2 || h[0].Label != "Before Rename" || objects(t, dir) != 1 {
		t.Fatalf("history %v, %d objects; want the mark over one object", h, objects(t, dir))
	}
}

func TestRecordAtGoesInItsPlace(t *testing.T) {
	t.Parallel()
	s, c, dir := newStore(t, DefaultLimits)
	start := c.t
	c.t = start.Add(time.Minute)
	if _, err := s.Record("a", []byte("after"), "Agent"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkAt(start, "a", []byte("before"), "Before Agent"); err != nil {
		t.Fatal(err)
	}
	for _, st := range []*Store{s, Open(dir, DefaultLimits, c.now)} { // and as read again
		h, _ := st.History("a")
		if len(h) != 2 || h[0].Label != "Agent" || h[1].Label != "Before Agent" {
			t.Fatalf("history %v", h)
		}
	}
	// The same text as the version before its time is not kept again.
	if ok, _ := s.RecordAt(start.Add(30*time.Second), "a", []byte("before"), "Agent"); ok {
		t.Fatal("kept the version before it again")
	}
}

// The stores of projects not written to for MaxAge go whole (a deleted
// project's would otherwise stay forever: pruning runs only on open);
// newer ones, the one in use and anything else in the folder stay.
func TestPruneStoresDropsStoresUnusedForMaxAge(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	limits := Limits{MaxAge: 14 * 24 * time.Hour, MaxBytes: 1 << 20, MaxFile: 1 << 20}
	store := func(root string, at time.Time) string {
		dir := Dir(state, root)
		if _, err := Open(dir, limits, func() time.Time { return at }).RecordAt(at, "a.txt", []byte("a"), ""); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, "index.jsonl"), at, at); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	old := store("/gone", now.Add(-15*24*time.Hour))
	inUse := store("/open", now.Add(-20*24*time.Hour))
	recent := store("/recent", now.Add(-time.Hour))
	shellHist := filepath.Join(state, "history", "penne_abc.zsh")
	if err := os.WriteFile(shellHist, []byte("ls\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := PruneStores(state, limits, now, inUse); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path string
		kept bool
	}{{old, false}, {inUse, true}, {recent, true}, {shellHist, true}} {
		if _, err := os.Stat(c.path); (err == nil) != c.kept {
			t.Errorf("%s: kept %v, want %v", c.path, err == nil, c.kept)
		}
	}
}

// The files of one change, kept together: marks stay, a version already
// newest does not repeat, and what the store does not keep is left out.
func TestKeepAllKeepsAChangesFiles(t *testing.T) {
	t.Parallel()
	s, c, dir := newStore(t, DefaultLimits)
	texts := []Text{{Path: "a", Content: []byte("a\n")}, {Path: "b", Content: []byte("b\n")}, {Path: "bin", Content: []byte("\x00")}}
	for _, step := range []struct {
		label string
		mark  bool
	}{{"Saved", false}, {"Before Rename", true}, {"Rename", false}} {
		c.t = c.t.Add(time.Minute)
		if err := s.KeepAll(texts, step.label, step.mark); err != nil {
			t.Fatal(err)
		}
	}
	s = Open(dir, DefaultLimits, c.now) // as the next start reads it
	for _, name := range []string{"a", "b"} {
		h, err := s.History(name)
		if err != nil || len(h) != 2 || h[0].Label != "Before Rename" || h[1].Label != "Saved" {
			t.Fatalf("%s: %+v, %v", name, h, err)
		}
		if text, err := s.Content(h[0]); err != nil || string(text) != name+"\n" {
			t.Fatalf("%s: %q, %v", name, text, err)
		}
	}
	if n := objects(t, dir); n != 2 {
		t.Fatalf("%d objects", n)
	}
}

// The texts of one change kept for a session go in their places in time,
// among others kept since.
func TestKeepBaselinesInTheirPlaces(t *testing.T) {
	t.Parallel()
	s, c, dir := newStore(t, DefaultLimits)
	first := c.t
	if err := s.KeepBaseline(first.Add(2*time.Minute), "a", "x", []byte("second\n"), false); err != nil {
		t.Fatal(err)
	}
	c.t = first.Add(time.Hour)
	if err := s.KeepBaselines([]Text{{Path: "x", Content: []byte("third\n"), At: first.Add(3 * time.Minute)}, {Path: "x", Content: []byte("first\n"), At: first.Add(time.Minute)}}, "me"); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*Store{s, Open(dir, DefaultLimits, c.now)} {
		var got string
		all, err := s.Baselines("x")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range all {
			text, _ := s.Content(e)
			got += e.Baseline + " " + string(text)
		}
		if got != "me first\na second\nme third\n" {
			t.Fatalf("kept %q", got)
		}
	}
}

// The versions of a file, or of a folder's files, go with a rename; what was
// kept for a session, and a name that only begins alike, stay.
func TestMovedVersions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := Open(dir, DefaultLimits, nil)
	for _, p := range []string{"a/x.txt", "a/y.txt", "ab.txt"} {
		if err := s.Mark(p, []byte(p), "Saved"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.KeepBaseline(time.Now(), "s", "a/x.txt", []byte("before"), false); err != nil {
		t.Fatal(err)
	}
	for _, m := range [][2]string{{"a", "b"}, {"b/x.txt", "b/z.txt"}, {"none", "some"}} {
		if err := s.Moved(m[0], m[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []*Store{s, Open(dir, DefaultLimits, nil)} { // and as it is read again
		for p, n := range map[string]int{"b/z.txt": 1, "b/y.txt": 1, "ab.txt": 1, "a/x.txt": 0, "b/x.txt": 0} {
			if got, err := s.History(p); err != nil || len(got) != n {
				t.Errorf("%s has %d versions, not %d (%v)", p, len(got), n, err)
			}
		}
		if _, ok, err := s.Baseline("s", "a/x.txt"); !ok || err != nil {
			t.Errorf("the session's baseline went away: %v", err)
		}
	}
}
