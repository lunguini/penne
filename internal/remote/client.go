package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Penne is a running one that answered Find.
type Penne struct {
	socket string
	Exe    string // its program
	Rank   int
}

// staleAfter is how old a socket nobody answers on must be to be removed:
// a new one is made a moment before it is listened on.
const staleAfter = 5 * time.Second

// sockets are the sockets in dir, the dead ones removed when clean.
func sockets(dir string, clean bool) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		fi, err := e.Info() // of the entry itself, not what a link leads to
		if err != nil || fi.Mode().Type() != fs.ModeSocket || filepath.Ext(path) != ".sock" {
			continue
		}
		if clean {
			conn, err := dial(context.Background(), path)
			if err == nil {
				conn.Close()
			} else if errors.Is(err, syscall.ECONNREFUSED) && time.Since(fi.ModTime()) > staleAfter {
				_ = os.Remove(path)
				continue
			}
		}
		out = append(out, path)
	}
	return out
}

func dial(ctx context.Context, path string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, findFor)
	defer cancel()
	return (&net.Dialer{}).DialContext(ctx, "unix", path)
}

// FindPenne is the running Penne that suits req best: the one whose
// terminal asks, then one whose workspace holds the first file, then the
// one used last. ErrNone when none can take it; another error when one is
// there but cannot be asked.
func FindPenne(ctx context.Context, dir string, req Request) (Penne, error) {
	if err := ownDir(dir, false); err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrUnsupported) {
			return Penne{}, ErrNone
		}
		return Penne{}, err
	}
	req.Op, req.Wait = Find, false
	type answer struct {
		Penne
		focused int64
		err     error
	}
	paths := sockets(dir, false)
	answers := make(chan answer, len(paths))
	for _, path := range paths {
		go func() {
			ctx, cancel := context.WithTimeout(ctx, findFor)
			defer cancel()
			r, err := Ask(ctx, Penne{socket: path}, req, nil)
			answers <- answer{Penne{path, r.Exe, r.Rank}, r.Focused, err}
		}()
	}
	var best answer
	why := ErrNone
	for range paths {
		a := <-answers
		switch {
		case errors.Is(a.err, syscall.ECONNREFUSED):
			sockets(dir, true)
		case errors.Is(a.err, fs.ErrNotExist): // it quit meanwhile
		case errors.Is(a.err, fs.ErrPermission):
			why = errors.New("Penne is running, but this shell may not reach it (a sandbox?)")
		case a.err != nil:
			why = a.err
		case a.Rank > best.Rank || a.Rank == best.Rank && a.focused > best.focused:
			best = a
		}
	}
	if best.Rank == 0 {
		return Penne{}, why
	}
	return best.Penne, nil
}

// Started is the Penne with process ID pid, just started, once it listens.
func Started(ctx context.Context, dir string, pid int) (Penne, error) {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if ownDir(dir, false) == nil {
			for _, path := range sockets(dir, false) {
				if strings.HasPrefix(filepath.Base(path), strconv.Itoa(pid)+"-") {
					if conn, err := dial(ctx, path); err == nil {
						conn.Close()
						return Penne{socket: path, Rank: RankAny}, nil
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return Penne{}, errors.New("Penne did not start")
		case <-tick.C:
		}
	}
}

// Ask sends req to p and returns its last answer; opened, if any, gets the
// one before it (what was asked for shows, the wait begins). The context
// ends a wait from this side: Penne stops showing it.
func Ask(ctx context.Context, p Penne, req Request, opened func(Reply)) (Reply, error) {
	req.V = Version
	if err := req.check(); err != nil {
		return Reply{}, err
	}
	conn, err := dial(ctx, p.socket)
	if err != nil {
		return Reply{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := write(conn, req); err != nil {
		return Reply{}, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(answerFor))
	in := bufio.NewReader(conn)
	for {
		line, err := in.ReadBytes('\n')
		var r Reply
		switch {
		case ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded):
			return Reply{}, ctx.Err()
		case errors.Is(err, os.ErrDeadlineExceeded), ctx.Err() != nil:
			return Reply{}, errors.New("Penne is running but does not answer")
		case errors.Is(err, io.EOF), errors.Is(err, syscall.ECONNRESET):
			return Reply{}, ErrQuit
		case err != nil:
			return Reply{}, err
		case json.Unmarshal(line, &r) != nil:
			return Reply{}, errors.New("Penne's answer makes no sense")
		case r.V != Version:
			return Reply{}, versionError(Version, r.V)
		case r.Error != "":
			return r, errors.New(r.Error)
		case r.Done:
			return r, nil
		}
		_ = conn.SetReadDeadline(time.Time{})
		if opened != nil {
			opened(r)
		}
	}
}
