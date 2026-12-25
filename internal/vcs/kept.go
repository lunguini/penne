package vcs

import (
	"context"
	"sync"
)

// maxKept is how much of commits' files' text is kept in memory.
const maxKept = 4 << 20

// keptBlobs are files as commits have them, the last ones read. A commit
// never changes, so what one has (or lacks) is asked of git once: a file's
// marks, blame, diff and review all begin with it, and a save asks again.
var keptBlobs = struct {
	sync.Mutex
	files map[blobKey]keptFile
	order []blobKey // oldest first
	size  int
}{files: map[blobKey]keptFile{}}

type blobKey struct{ gitDir, commit, name string }

type keptFile struct {
	data []byte
	ok   bool
}

func (f keptFile) size(k blobKey) int { return len(f.data) + len(k.name) + 200 }

// keptBlob is the file git calls name at rev in w, read by read (given rev
// as a commit's hash, where that is known) when it is not kept. Its bytes
// are shared: they are not to be written to.
func keptBlob(ctx context.Context, w workTree, name, rev string, read func(rev string) ([]byte, bool, error)) ([]byte, bool, error) {
	there := false // the commit is: a file it lacks is not one still to be fetched
	if rev == "HEAD" {
		if _, commit, ok := readHead(w.gitDir); ok && commit != "" {
			rev, there = commit, true
		}
	}
	if !fullHash(rev) {
		return read(rev) // it may name another commit the next time
	}
	k := blobKey{commonDir(w.gitDir), rev, name}
	keptBlobs.Lock()
	f, known := keptBlobs.files[k]
	keptBlobs.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if known {
		return f.data, f.ok, nil
	}
	data, ok, err := read(rev)
	if err != nil {
		return nil, false, err
	}
	if ok || there {
		keepBlob(k, keptFile{data, ok})
	}
	return data, ok, nil
}

func keepBlob(k blobKey, f keptFile) {
	c := &keptBlobs
	c.Lock()
	defer c.Unlock()
	if _, known := c.files[k]; known || f.size(k) > maxKept/4 {
		return
	}
	c.files[k], c.order, c.size = f, append(c.order, k), c.size+f.size(k)
	for c.size > maxKept {
		old := c.order[0]
		c.size -= c.files[old].size(old)
		delete(c.files, old)
		c.order = c.order[1:]
	}
}
