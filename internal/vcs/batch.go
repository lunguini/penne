package vcs

import (
	"bufio"
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/lunguini/penne/internal/workspace"
)

// Batch is ctx for reading many files' contents (Blob, Show, and what
// is built on them): one git process a repository answers them, where each
// file alone takes three. done ends it.
func Batch(ctx context.Context) (batch context.Context, done func()) {
	b := &blobReader{ctx: ctx, repos: map[string]*catFile{}}
	return context.WithValue(ctx, batchKey{}, b), b.close
}

type batchKey struct{}

type blobReader struct {
	ctx   context.Context
	mu    sync.Mutex
	repos map[string]*catFile // by working tree; nil: not one to read from here
}

// catFile is a git cat-file --batch at work.
type catFile struct {
	top    string
	cmd    *command
	in     io.WriteCloser
	out    *bufio.Reader
	broken bool
	// names are, by revision, the lower-cased paths it has: one that it is
	// said to lack may only be written differently, or be a submodule.
	names map[string]map[string]bool
}

// blob is Blob through the batch. answered is false when it is not certain
// here: git is asked about the file alone.
func (b *blobReader) blob(file, rev string) (data []byte, ok, answered bool) {
	if strings.ContainsFunc(file+rev, func(r rune) bool { return r < ' ' || r >= utf8.RuneSelf }) {
		return nil, false, false // git may spell it another way
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	c, name := b.repo(file)
	return b.read(c, name, rev)
}

// blobAt is blob of the file git calls name in the repository at top (its
// resolved path), whatever the working tree has there.
func (b *blobReader) blobAt(top, name, rev string) (data []byte, ok, answered bool) {
	if strings.ContainsFunc(name+rev, func(r rune) bool { return r < ' ' }) {
		return nil, false, false // a request is a line
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.read(b.tree(top), name, rev)
}

func (b *blobReader) read(c *catFile, name, rev string) (data []byte, ok, answered bool) {
	if c == nil || c.broken || b.ctx.Err() != nil {
		return nil, false, false
	}
	if _, err := io.WriteString(c.in, rev+":"+name+"\n"); err != nil {
		c.broken = true
		return nil, false, false
	}
	head, err := c.out.ReadString('\n')
	if err != nil {
		c.broken = true
		return nil, false, false
	}
	about := strings.Fields(head)
	size, err := strconv.Atoi(about[len(about)-1])
	if err != nil || len(about) != 3 { // "… missing"
		return nil, false, c.lacks(b.ctx, rev, name)
	}
	data = make([]byte, size+1) // and a line break
	if _, err := io.ReadFull(c.out, data); err != nil {
		c.broken = true
		return nil, false, false
	}
	if about[1] != "blob" {
		return nil, false, false
	}
	return data[:size], true, true
}

// repo is the reader of the repository that holds file, and file's path in
// it. The file and its folder may be gone.
func (b *blobReader) repo(file string) (*catFile, string) {
	dir, name := filepath.Split(file)
	dir = filepath.Clean(dir)
	for {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			dir = real
			break
		} else if !os.IsNotExist(err) || dir == filepath.Dir(dir) {
			return nil, ""
		}
		name, dir = path.Join(filepath.Base(dir), name), filepath.Dir(dir)
	}
	at, info := gitAbove(dir)
	if info == nil {
		return nil, ""
	}
	rel, ok := workspace.Within(at, filepath.Join(dir, filepath.FromSlash(name)))
	if !ok {
		return nil, ""
	}
	return b.tree(at), filepath.ToSlash(rel)
}

// tree is the reader of the working tree at top (nil: git has another for
// it).
func (b *blobReader) tree(at string) *catFile {
	c, known := b.repos[at]
	if !known {
		if top, err := Top(b.ctx, at); err == nil && top == at {
			c = startCatFile(b.ctx, top)
		}
		b.repos[at] = c
	}
	return c
}

func startCatFile(ctx context.Context, top string) *catFile {
	cmd := gitCommand(ctx, top, nil, "cat-file", "--batch")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	if cmd.Start() != nil {
		return nil
	}
	cmd.free() // it mostly waits, and others are asked while it does: they need the turn
	return &catFile{top: top, cmd: cmd, in: in, out: bufio.NewReader(out), names: map[string]map[string]bool{}}
}

// lacks reports that rev is there and has nothing like name.
func (c *catFile) lacks(ctx context.Context, rev, name string) bool {
	names, ok := c.names[rev]
	if !ok {
		if out, err := gitRaw(ctx, c.top, "ls-tree", "-r", "-z", "--full-tree", "--name-only", rev); err == nil {
			names = map[string]bool{}
			for _, p := range fields(out) {
				names[strings.ToLower(p)] = true
			}
		}
		c.names[rev] = names
	}
	return names != nil && !names[strings.ToLower(name)]
}

func (b *blobReader) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.repos {
		if c != nil {
			c.in.Close()
			_ = c.cmd.Wait()
			c.broken = true
		}
	}
}
