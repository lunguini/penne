package vcs

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// A batch says of every file what git says of it alone, with a git process
// or two for all of them.
func TestBatchReadsAsOneFileAtATime(t *testing.T) {
	repo, run := gitRepo(t)
	var files []string
	for i := range 40 {
		files = append(files, "dir"+strconv.Itoa(i%4)+"/f"+strconv.Itoa(i)+".txt")
		write(t, filepath.Join(repo, files[i]), "text "+strconv.Itoa(i)+"\n")
	}
	files = append(files, "empty.txt", "two  spaces.txt", "é.txt", "Case.txt", "gone/deep/f.txt", "nofinal.txt")
	for _, f := range files[40:] {
		write(t, filepath.Join(repo, f), f)
	}
	write(t, filepath.Join(repo, "empty.txt"), "")
	run("add", ".")
	run("commit", "-qm", "base")
	if err := os.Rename(filepath.Join(repo, "gone"), filepath.Join(t.TempDir(), "gone")); err != nil {
		t.Fatal(err)
	}
	for i := range 30 { // not at HEAD
		files = append(files, "new/n"+strconv.Itoa(i)+".txt")
	}
	files = append(files, "case.txt", "dir1") // another file's name in other letters, a folder
	inner := filepath.Join(repo, "inner")
	run("init", "-q", inner)
	write(t, filepath.Join(inner, "in.txt"), "in\n")
	files = append(files, "inner/in.txt")

	trace := t.TempDir()
	ctx, done := Batch(context.Background())
	for _, rev := range []string{"HEAD", "nosuchrev"} {
		for _, f := range files {
			file := filepath.Join(repo, f)
			data, ok, err := Blob(ctx, file, rev)
			want, wantOK, wantErr := Blob(context.Background(), file, rev)
			if !slices.Equal(data, want) || ok != wantOK || (err == nil) != (wantErr == nil) {
				t.Errorf("%s at %s: %q %v %v, alone %q %v %v", f, rev, data, ok, err, want, wantOK, wantErr)
			}
		}
	}
	done()

	t.Setenv("GIT_TRACE2_EVENT", trace)
	ctx, done = Batch(context.Background())
	for _, f := range slices.Concat(files[:40], files[46:76]) {
		if _, _, err := Blob(ctx, filepath.Join(repo, f), "HEAD"); err != nil {
			t.Fatal(err)
		}
	}
	done()
	if es, _ := os.ReadDir(trace); len(es) > 3 {
		t.Errorf("%d git processes for 70 files", len(es))
	}
}

// A batch whose context ends answers nothing more, and leaves no process.
func TestBatchEndsWithItsContext(t *testing.T) {
	repo, run := gitRepo(t)
	write(t, filepath.Join(repo, "a.txt"), "a\n")
	run("add", ".")
	run("commit", "-qm", "base")
	ctx, cancel := context.WithCancel(context.Background())
	ctx, done := Batch(ctx)
	if data, ok, err := Blob(ctx, filepath.Join(repo, "a.txt"), "HEAD"); string(data) != "a\n" || !ok || err != nil {
		t.Fatalf("%q %v %v", data, ok, err)
	}
	cancel()
	if _, ok, err := Blob(ctx, filepath.Join(repo, "a.txt"), "HEAD"); ok || err == nil {
		t.Fatalf("read after the end: %v %v", ok, err)
	}
	done()
}
