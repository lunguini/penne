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
	"sync"
	"time"
)

// Server takes the requests to one Penne.
type Server struct {
	ln     net.Listener
	events chan Event
	slots  chan struct{} // one per caller connected
	done   chan struct{}
	once   sync.Once
}

// Event is a request, or its caller gone before the last answer.
type Event struct {
	Call *Call
	Gone bool
}

// Call is a request being answered. Reply never blocks.
type Call struct {
	Request
	out chan Reply
}

// Local is a call made by this very process (a Penne started for its own
// command line); answers come on Replies.
func Local(r Request) *Call { return &Call{Request: r, out: make(chan Reply, 4)} }

// Replies are the answers given.
func (c *Call) Replies() <-chan Reply { return c.out }

// Reply answers. After one with Done the call is over.
func (c *Call) Reply(r Reply) {
	r.V = Version
	select {
	case c.out <- r:
	default: // two answers are the most a request gets: nobody reads this one
	}
}

// Listen starts taking requests on a socket of this process's in dir,
// which is made, or closed to others, when it has to be.
func Listen(dir string) (*Server, error) {
	if err := ownDir(dir, true); err != nil {
		return nil, err
	}
	sockets(dir, true) // the dead ones go
	path := filepath.Join(dir, fmt.Sprintf("%d-%x.sock", os.Getpid(), time.Now().UnixNano()&0xffffff))
	if len(path) > maxSocket {
		return nil, errors.New("its folder's path is too long for a socket: " + dir)
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil { // the folder already keeps others out
		ln.Close()
		return nil, err
	}
	s := &Server{ln: ln, events: make(chan Event), slots: make(chan struct{}, maxCalls), done: make(chan struct{})}
	go s.accept()
	return s, nil
}

// Events delivers the requests.
func (s *Server) Events() <-chan Event { return s.events }

// Close stops the server: callers still waiting see the connection end.
func (s *Server) Close() error {
	s.once.Do(func() { close(s.done) })
	return s.ln.Close() // removes the socket
}

func (s *Server) accept() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.done:
				return
			case <-time.After(100 * time.Millisecond): // out of files, say
				if errors.Is(err, net.ErrClosed) {
					return
				}
				continue
			}
		}
		select {
		case s.slots <- struct{}{}:
			go func() {
				defer func() { conn.Close(); <-s.slots }()
				s.serve(conn)
			}()
		default:
			_ = write(conn, Reply{V: Version, Done: true, Error: "too many commands are waiting for Penne"})
			conn.Close()
		}
	}
}

func (s *Server) serve(conn net.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(readFor))
	req, err := readRequest(conn)
	if err != nil {
		_ = write(conn, Reply{V: Version, Done: true, Error: err.Error()})
		return
	}
	c := Local(req)
	select {
	case s.events <- Event{Call: c}:
	case <-s.done:
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	left := make(chan struct{})
	go func() {
		defer close(left)
		_, _ = conn.Read(make([]byte, 1)) // nothing more is said: this is its end
	}()
	for {
		select {
		case r := <-c.out:
			if write(conn, r) != nil || r.Done {
				if !r.Done {
					s.gone(c)
				}
				return
			}
		case <-left:
			s.gone(c)
			return
		case <-s.done:
			return
		}
	}
}

func (s *Server) gone(c *Call) {
	select {
	case s.events <- Event{Call: c, Gone: true}:
	case <-s.done:
	}
}

// readRequest reads a request's line, its version first.
func readRequest(r io.Reader) (Request, error) {
	var req Request
	line, err := bufio.NewReader(io.LimitReader(r, maxRequest)).ReadBytes('\n')
	if err != nil {
		return req, errors.New("Penne does not know this request")
	}
	var v struct{ V int }
	if json.Unmarshal(line, &v) != nil {
		return req, errors.New("Penne does not know this request")
	}
	if v.V != Version {
		return req, versionError(v.V, Version)
	}
	if json.Unmarshal(line, &req) != nil {
		return req, errors.New("Penne does not know this request")
	}
	return req, req.check()
}

// versionError says which side is behind.
func versionError(command, app int) error {
	if command > app {
		return errors.New("the Penne that is running is older than this command: quit and reopen it")
	}
	return errors.New("this penne command is older than the Penne that is running: update it")
}

func write(conn net.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(writeFor))
	_, err = conn.Write(append(b, '\n'))
	return err
}
