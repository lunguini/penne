// Package remote is how the penne command reaches a Penne that is already
// running: one JSON line asked over a socket, a few answered.
//
// Who can ask, and what for:
//
//   - The socket is a Unix socket of mode 0600 in a folder of the user's of
//     mode 0700, and both sides check it: the folder is a real folder (no
//     link), the user's, closed to everyone else, before a socket is made or
//     looked for in it. Another user can neither ask, nor put a socket
//     there that answers in Penne's place. There is no TCP port, which any
//     user and any web page can knock on, and so no secret to hand around:
//     none is on a command line or in an answer. A terminal of Penne's names
//     its window by a hash (agent.WindowID), never by its hooks' URL.
//   - A program of the user's can ask, an agent's included. So a request can
//     only show something: open files, a diff, a merge, a review. There is
//     no request to run, type, save, resolve, accept or answer anything, and
//     no text of the caller's is shown but the paths. What a wait ends with
//     is the user's doing in Penne. A pull request's review fetches it, from
//     a remote the repository has already, into refs of Penne's own; nothing
//     is sent. Opening a folder does what opening it
//     from Finder does (its language servers start), no more. Above all no
//     request has an agent asked for a second opinion (agent.AskOpinion), nor
//     opens the dialog that does: that spends the user's quota, and a program
//     running as the user must not spend it through Penne.
//   - What comes in is a stranger's: a request has a size, a deadline and a
//     number of files; a path is absolute, valid text of a bounded length,
//     with no character that hides or reorders it (Request.check). Whether it
//     is a file at all, not a pipe or a device, the app looks at off its
//     loop.
//   - A Penne that hangs or dies holds nobody: the first answer has a
//     deadline, and a connection that ends before the last one is a failure
//     (ErrQuit). A socket nobody listens on is removed by whoever meets it.
//
// The version is the first thing either side reads: V and Error keep their
// names and meaning for good, everything else may change with Version.
package remote

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"
	"unicode"
	"unicode/utf8"
)

// Version is the protocol's: both sides must have the same.
const Version = 1

const (
	maxRequest = 256 << 10 // a request's size
	maxPath    = 4096      // a path's
	// MaxFiles is how many files one request opens.
	MaxFiles  = 50
	maxCalls  = 64 // callers connected at a time
	readFor   = 5 * time.Second
	writeFor  = 5 * time.Second
	answerFor = 15 * time.Second // the first answer: the app looks at the paths
	findFor   = 2 * time.Second
)

// Op is what a request asks for.
type Op string

// The requests. There is none that changes anything.
const (
	Find   Op = "find"   // how well this Penne suits the request (Reply.Rank)
	Open   Op = "open"   // Files, each in a tab
	Diff   Op = "diff"   // Files[0] compared with Files[1]
	Merge  Op = "merge"  // Files: local, remote, base, merged
	Review Op = "review" // the changes made in Files[0], a folder
)

// File is a path to show, at a line and column counted from 1 (0: none).
type File struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
	Col  int    `json:"col,omitempty"`
}

// Request is one line from the command.
type Request struct {
	V       int    `json:"v"`
	Op      Op     `json:"op"`
	Files   []File `json:"files,omitempty"`
	Wait    bool   `json:"wait,omitempty"`    // answer again once what was opened is closed
	Window  string `json:"window,omitempty"`  // the Penne window whose terminal asks (agent.WindowID)
	Session string `json:"session,omitempty"` // Review: a branch by its name, a pull request by its number or URL, or a session by the start of its ID
}

// Reply is one line from Penne.
type Reply struct {
	V     int    `json:"v"`
	Error string `json:"error,omitempty"` // it could not, and why
	Done  bool   `json:"done,omitempty"`  // the last one

	// To Find.
	Rank    int    `json:"rank,omitempty"`    // Rank…; 0: not this one
	Focused int64  `json:"focused,omitempty"` // when it was last used, in Unix nanoseconds
	Exe     string `json:"exe,omitempty"`     // its program

	// To Review.
	What     string    `json:"what,omitempty"` // what it shows
	Sessions []Session `json:"sessions,omitempty"`
}

// Session is an agent session that worked in the folder asked about.
type Session struct {
	ID    string    `json:"id"`
	Title string    `json:"title,omitempty"`
	Agent string    `json:"agent,omitempty"`
	Last  time.Time `json:"last"`
}

// How well a Penne suits a request.
const (
	RankAny    = 1 // it can open it
	RankHolds  = 2 // a workspace of its holds it
	RankWindow = 3 // the asking terminal is its own
)

var (
	// ErrNone: no Penne that can take the request is running.
	ErrNone = errors.New("Penne is not running")
	// ErrQuit: the connection ended before the last answer.
	ErrQuit = errors.New("Penne quit before this was finished")
	// ErrUnsupported: this system has no such socket.
	ErrUnsupported = errors.New("a running Penne cannot be reached on this system")
)

// CheckPath is an error for a path Penne does not take from outside.
func CheckPath(p string) error {
	switch {
	case p == "":
		return errors.New("an empty path")
	case !utf8.ValidString(p):
		return errors.New("the path is not valid UTF-8")
	case len(p) > maxPath:
		return errors.New("the path is too long")
	}
	for _, r := range p {
		if hidden(r) {
			return fmt.Errorf("the path has a hidden character (U+%04X)", r)
		}
	}
	return nil
}

// hidden is a character that would change how the path reads, or not show.
// The joiners stay: scripts and emoji in file names need them.
func hidden(r rune) bool {
	return r != '\u200c' && r != '\u200d' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp))
}

// check is an error for a request that is not one.
func (r *Request) check() error {
	least, most := 1, 1
	switch r.Op {
	case Find:
		least, most = 0, MaxFiles
	case Open:
		most = MaxFiles
	case Diff:
		least, most = 2, 2
	case Merge:
		least, most = 4, 4
	case Review:
	default:
		return errors.New("Penne does not know this request")
	}
	if len(r.Files) > most {
		return fmt.Errorf("too many files: %d at a time", most)
	}
	if len(r.Files) < least {
		return errors.New("a file is missing")
	}
	if len(r.Window) > 128 || len(r.Session) > 256 {
		return errors.New("Penne does not know this request")
	}
	for _, f := range r.Files {
		if err := CheckPath(f.Path); err != nil {
			return err
		}
		if !filepath.IsAbs(f.Path) || f.Line < 0 || f.Col < 0 {
			return errors.New("Penne does not know this request")
		}
	}
	return nil
}
