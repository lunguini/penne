//go:build unix

package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/penne/internal/testwait"
)

// runDir is a folder short enough for a socket's path.
func runDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "run")
}

func listen(t *testing.T, dir string) *Server {
	t.Helper()
	s, err := Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// answering has s answer Find with r, and hands on the rest.
func answering(s *Server, r Reply) <-chan Event {
	out := make(chan Event, 16)
	go func() {
		for {
			select {
			case e := <-s.Events():
				if e.Call.Op == Find {
					if !e.Gone {
						r := r
						r.Done = true
						e.Call.Reply(r)
					}
					continue
				}
				out <- e
			case <-s.done:
				return
			}
		}
	}()
	return out
}

var openA = Request{Op: Open, Files: []File{{Path: "/w/a.go", Line: 3}}}

func TestAskAndWait(t *testing.T) {
	t.Parallel()
	dir := runDir(t)
	events := answering(listen(t, dir), Reply{Rank: RankAny})
	p, err := FindPenne(t.Context(), dir, openA)
	if err != nil {
		t.Fatal(err)
	}
	req := openA
	req.Wait = true
	opened, ended := make(chan Reply, 1), make(chan error, 1)
	go func() {
		_, err := Ask(t.Context(), p, req, func(r Reply) { opened <- r })
		ended <- err
	}()
	c := testwait.Recv(t, events, "the request").Call
	if !c.Wait || c.Files[0] != openA.Files[0] {
		t.Fatalf("request %+v", c.Request)
	}
	c.Reply(Reply{})
	testwait.Recv(t, opened, "the first answer")
	select {
	case err := <-ended:
		t.Fatalf("the wait ended by itself: %v", err)
	default:
	}
	c.Reply(Reply{Done: true})
	if err := testwait.Recv(t, ended, "the end"); err != nil {
		t.Fatal(err)
	}
}

func TestAWaitEnds(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		end  func(s *Server, c *Call, cancel func())
		want error
	}{
		"Penne quits":       {func(s *Server, _ *Call, _ func()) { s.Close() }, ErrQuit},
		"^C":                {func(_ *Server, _ *Call, cancel func()) { cancel() }, context.Canceled},
		"it could not open": {func(_ *Server, c *Call, _ func()) { c.Reply(Reply{Done: true, Error: "no"}) }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := runDir(t)
			s := listen(t, dir)
			events := answering(s, Reply{Rank: RankAny})
			p, err := FindPenne(t.Context(), dir, openA)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			opened, ended := make(chan bool, 1), make(chan error, 1)
			go func() {
				req := openA
				req.Wait = true
				_, err := Ask(ctx, p, req, func(Reply) { opened <- true })
				ended <- err
			}()
			call := testwait.Recv(t, events, "the request").Call
			call.Reply(Reply{})
			testwait.Recv(t, opened, "the first answer")
			c.end(s, call, cancel)
			err = testwait.Recv(t, ended, "the end")
			if c.want != nil && !errors.Is(err, c.want) || c.want == nil && (err == nil || err.Error() != "no") {
				t.Fatalf("ended with %v", err)
			}
			if name == "^C" {
				if e := testwait.Recv(t, events, "the caller gone"); !e.Gone || e.Call != call {
					t.Fatalf("event %+v", e)
				}
			}
		})
	}
}

func TestFindPenneChooses(t *testing.T) {
	t.Parallel()
	dir := runDir(t)
	if _, err := FindPenne(t.Context(), dir, openA); !errors.Is(err, ErrNone) {
		t.Fatalf("with none running: %v", err)
	}
	add := func(r Reply) { answering(listen(t, dir), r) }
	exe := func() string {
		p, err := FindPenne(t.Context(), dir, openA)
		if err != nil {
			return err.Error()
		}
		return p.Exe
	}
	add(Reply{Exe: "a terminal's"})
	if got := exe(); got != ErrNone.Error() {
		t.Fatalf("one that takes nothing: %q", got)
	}
	add(Reply{Rank: RankAny, Focused: 1, Exe: "old"})
	add(Reply{Rank: RankAny, Focused: 2, Exe: "used last"})
	if got := exe(); got != "used last" {
		t.Fatalf("chose %q", got)
	}
	add(Reply{Rank: RankHolds, Exe: "holds it"})
	if got := exe(); got != "holds it" {
		t.Fatalf("chose %q", got)
	}
	add(Reply{Rank: RankWindow, Exe: "asked from"})
	if got := exe(); got != "asked from" {
		t.Fatalf("chose %q", got)
	}
}

func TestDeadSocketsGo(t *testing.T) {
	t.Parallel()
	dir := runDir(t)
	if err := ownDir(dir, true); err != nil {
		t.Fatal(err)
	}
	dead := func(name string, age time.Duration) string {
		path := filepath.Join(dir, name)
		ln, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		ln.(*net.UnixListener).SetUnlinkOnClose(false)
		ln.Close()
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		return path
	}
	old, young := dead("1-a.sock", time.Minute), dead("2-b.sock", 0)
	note := filepath.Join(dir, "3-c.sock") // not a socket: not ours to touch
	if err := os.WriteFile(note, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := FindPenne(t.Context(), dir, openA); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
	exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	if exists(old) || !exists(young) || !exists(note) {
		t.Fatalf("old %v young %v file %v", exists(old), exists(young), exists(note))
	}
	s := listen(t, dir)
	path := s.ln.Addr().String()
	if fi, err := os.Lstat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket %v %v", fi, err)
	}
	s.Close()
	if exists(path) {
		t.Fatal("a closed server left its socket")
	}
}

func TestOnlyAFolderOfTheUsersOwn(t *testing.T) {
	t.Parallel()
	dir := runDir(t)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := FindPenne(t.Context(), dir, openA); err == nil || errors.Is(err, ErrNone) {
		t.Fatalf("a folder others can enter: %v", err)
	}
	listen(t, dir)
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("Listen left it %v", fi.Mode())
	}
	link := dir + "-link"
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(link); err == nil {
		t.Fatal("listened in a linked folder")
	}
	if _, err := FindPenne(t.Context(), link, openA); err == nil || errors.Is(err, ErrNone) {
		t.Fatalf("a linked folder: %v", err)
	}
	if _, err := Listen(filepath.Join(dir, strings.Repeat("x", 120))); err == nil {
		t.Fatal("a path too long for a socket")
	}
}

// raw sends line as it is and returns the answer.
func raw(t *testing.T, s *Server, line string) Reply {
	t.Helper()
	conn, err := dial(t.Context(), s.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, line+"\n") // it may hang up part way through
	b, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		t.Fatalf("no answer: %v", err)
	}
	var r Reply
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestStrangersRequests(t *testing.T) {
	t.Parallel()
	s := listen(t, runDir(t))
	events := answering(s, Reply{Rank: RankAny})
	req := func(change func(*Request)) string {
		r := openA
		r.V, r.Files = Version, []File{{Path: "/a"}}
		change(&r)
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	path := func(p string) string { return req(func(r *Request) { r.Files[0].Path = p }) }
	for name, line := range map[string]string{
		"nonsense":        "GET / HTTP/1.1",
		"a verb unknown":  req(func(r *Request) { r.Op = "run" }),
		"a check":         req(func(r *Request) { r.Op = "opinion" }), // it would spend the user's quota
		"no file":         req(func(r *Request) { r.Files = nil }),
		"too many":        req(func(r *Request) { r.Files = make([]File, MaxFiles+1) }),
		"half a merge":    req(func(r *Request) { r.Op = Merge }),
		"relative":        path("a.go"),
		"a control":       path("/a\x1b[2Jb"),
		"a line break":    path("/a\nb"),
		"a reorder":       path("/a\u202egpj.exe"),
		"nothing's width": path("/a\u200bb"),
		"long":            path("/" + strings.Repeat("a", maxPath)),
		"a negative line": req(func(r *Request) { r.Files[0].Line = -1 }),
		"a long window":   req(func(r *Request) { r.Window = strings.Repeat("a", 200) }),
	} {
		if r := raw(t, s, line); r.Error == "" || !r.Done || r.V != Version {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if r := raw(t, s, fmt.Sprintf(`{"v":%d,"later":[1]}`, Version+1)); !strings.Contains(r.Error, "older than this command") {
		t.Errorf("a newer command: %+v", r)
	}
	if r := raw(t, s, `{"v":0}`); !strings.Contains(r.Error, "update it") {
		t.Errorf("an older command: %+v", r)
	}
	select {
	case e := <-events:
		t.Fatalf("one got through: %+v", e.Call.Request)
	default:
	}
}

// An app of another version answers in its own words: the command says
// which side to update.
func TestAnotherVersionsPenne(t *testing.T) {
	t.Parallel()
	dir := runDir(t)
	if err := ownDir(dir, true); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", filepath.Join(dir, "1-a.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = bufio.NewReader(conn).ReadBytes('\n')
			_, _ = io.WriteString(conn, `{"v":0,"error":"what?"}`+"\n")
			conn.Close()
		}
	}()
	if _, err := FindPenne(t.Context(), dir, openA); err == nil || !strings.Contains(err.Error(), "quit and reopen it") {
		t.Fatalf("an older app: %v", err)
	}
}

func TestTooManyCallers(t *testing.T) {
	t.Parallel()
	s := listen(t, runDir(t))
	for range maxCalls {
		conn, err := dial(t.Context(), s.ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
	}
	testwait.Until(t, "the callers to connect", func() bool { return len(s.slots) == maxCalls })
	if r := raw(t, s, "{}"); !strings.Contains(r.Error, "too many") {
		t.Fatalf("%+v", r)
	}
}

func TestStarted(t *testing.T) {
	t.Parallel()
	dir := runDir(t)
	listen(t, dir)
	if _, err := Started(t.Context(), dir, os.Getpid()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Started(ctx, dir, 1); err == nil {
		t.Fatal("found a Penne that is not there")
	}
}
