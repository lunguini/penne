package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/app"
	"github.com/lunguini/penne/internal/remote"
	"github.com/lunguini/penne/internal/workspace"
)

const usage = `usage: penne [flags] [folder | file[:line[:col]] ...]

  penne                              this folder
  penne main.go:42 notes.md          files, at a line
  git show HEAD | penne -            what is piped in
  penne --wait notes.md              return once it is closed: EDITOR="penne --wait"
  penne --diff old.go new.go         compare two files
  penne --merge LOCAL REMOTE BASE MERGED
                                     resolve a merge; fails unless it was resolved
  penne review                       the agent session's changes here, else the branch's
  penne review topic                 a branch's, checked out or not: origin/topic
  penne review 123                   a pull request's, by its number or URL
  penne review 1a2b3c                a session's, by the start of its ID

  --tui       in this terminal instead of a window
  --new       start another Penne, though one is running
  --version

They open in the Penne that is running, or start it.
`

// awaitFlag starts a window that waits for the request of the command that
// started it. It is not for people.
const awaitFlag = "await-request"

// startFor is how long a Penne started for a request may take to listen.
const startFor = 20 * time.Second

// asked is a command line, read.
type asked struct {
	args                       []string
	wait, diff, merge, another bool
	tui                        bool // -tui was given: in this terminal, whatever runs
}

func (a asked) plain() bool { return !a.wait && !a.diff && !a.merge }

// lone is the path of a command line that names nothing else, one that is
// there: Penne started for it opens it as its first window does.
func (a asked) lone(c *remote.Call) (string, bool) {
	if !a.plain() || c.Op != remote.Open || len(c.Files) != 1 || c.Files[0].Line > 0 {
		return "", false
	}
	_, err := os.Stat(c.Files[0].Path)
	return c.Files[0].Path, err == nil
}

// parseArgs parses args, flags also after the paths ("penne x --wait"),
// and returns the rest; what follows "--" is all paths.
func parseArgs(fs *flag.FlagSet, args []string) []string {
	var out []string
	for {
		_ = fs.Parse(args) // ExitOnError: exits on a bad flag
		rest := fs.Args()
		if n := len(args) - len(rest); len(rest) == 0 || n > 0 && args[n-1] == "--" {
			return append(out, rest...)
		}
		out, args = append(out, rest[0]), rest[1:]
	}
}

// splitPlace is a path with the line and column after it ("main.go:42:7",
// or "main.go:42:" as compilers print it), both from 1 and 0 without one.
// A file whose name has the colons wins over reading them as numbers.
func splitPlace(arg string, exists func(string) bool) (path string, line, col int) {
	if exists(arg) {
		return arg, 0, 0
	}
	path = strings.TrimSuffix(arg, ":")
	var nums []int
	for len(nums) < 2 {
		i := strings.LastIndexByte(path, ':')
		if i <= 0 || i == 1 && isLetter(path[0]) && filepath.VolumeName(`C:\`) != "" { // C:12 is a file of drive C
			break
		}
		n, err := strconv.Atoi(path[i+1:])
		if err != nil || n < 0 || path[i+1] == '+' {
			break
		}
		path, nums = path[:i], append([]int{n}, nums...)
		if exists(path) {
			break
		}
	}
	if len(nums) == 0 {
		return arg, 0, 0
	}
	if len(nums) == 2 {
		col = nums[1]
	}
	return path, nums[0], col
}

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// places reads the paths of a command line, "+42" (or "+42:7") before one
// giving its line, relative to dir. stdin is "-"'s file.
func places(args []string, dir string, stdin func() (string, error)) ([]remote.File, error) {
	in := func(p string) string {
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(dir, p)
	}
	exists := func(p string) bool { _, err := os.Lstat(in(p)); return err == nil }
	var out []remote.File
	line, col := 0, 0
	for i, a := range args {
		if n, ok := strings.CutPrefix(a, "+"); ok && i+1 < len(args) && !exists(a) {
			l, c, _ := strings.Cut(n, ":")
			at, err := strconv.Atoi(l)
			if err == nil && at >= 0 {
				line = at
				col, _ = strconv.Atoi(c)
				col = max(col, 0)
				continue
			}
		}
		f := remote.File{Line: line, Col: col}
		if a == "-" {
			p, err := stdin()
			if err != nil {
				return nil, err
			}
			f.Path = p
		} else {
			p, l, c := splitPlace(a, exists)
			if p == "" {
				return nil, errors.New("an empty path")
			}
			if f.Path = in(p); l > 0 {
				f.Line, f.Col = l, c
			}
		}
		if err := remote.CheckPath(f.Path); err != nil {
			return nil, fmt.Errorf("%q: %w", a, err)
		}
		out, line, col = append(out, f), 0, 0
	}
	return out, nil
}

// readStdin keeps what is piped in, in a file of its own only the user can
// read, and returns its path. It stays: the tab may be saved, or come back.
func readStdin(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, workspace.MaxViewBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > workspace.MaxViewBytes {
		return "", errors.New("too much is piped in to show")
	}
	dir, err := os.MkdirTemp("", "penne-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "stdin.txt")
	return path, workspace.WriteNew(path, data, 0o600, 0o700)
}

// request is what a command line asks for, run in dir.
func (a asked) request(dir string, stdin func() (string, error)) (remote.Request, error) {
	req := remote.Request{Op: remote.Open, Wait: a.wait}
	switch {
	case a.diff && a.merge:
		return req, errors.New("--diff or --merge, not both")
	case a.diff || a.merge:
		req.Op, req.Wait = remote.Diff, a.wait || a.merge // a merge's answer is how it went
		names := 2
		if a.merge {
			req.Op, names = remote.Merge, 4
		}
		if len(a.args) != names {
			if a.merge {
				return req, errors.New("--merge takes four files: local remote base merged")
			}
			return req, errors.New("--diff takes two files")
		}
		for _, p := range a.args { // as they are: git's names have no line
			if p == "" { // no base
				p = os.DevNull
			}
			if !filepath.IsAbs(p) && p != os.DevNull {
				p = filepath.Join(dir, p)
			}
			if err := remote.CheckPath(p); err != nil {
				return req, fmt.Errorf("%q: %w", p, err)
			}
			req.Files = append(req.Files, remote.File{Path: filepath.Clean(p)})
		}
		return req, nil
	case len(a.args) > 0 && a.args[0] == "review":
		if a.wait || len(a.args) > 2 {
			return req, errors.New("penne review takes a branch, a pull request, a session's ID, or nothing (a file named review: ./review)")
		}
		if len(a.args) == 2 {
			req.Session = a.args[1]
		}
		req.Op, req.Files = remote.Review, []remote.File{{Path: dir}}
		return req, nil
	case len(a.args) == 0 && a.wait:
		return req, errors.New("--wait needs a file")
	case len(a.args) == 0:
		req.Files = []remote.File{{Path: dir}}
		return req, nil
	}
	var err error
	if req.Files, err = places(a.args, dir, stdin); err == nil && len(req.Files) > remote.MaxFiles {
		err = fmt.Errorf("too many files: %d at a time", remote.MaxFiles)
	}
	return req, err
}

// command does what a asks through the Penne that is running, or one it
// starts, and returns the exit code; or the call that this process is to
// open itself: none is running, or it is to be in this terminal.
func command(a asked, tui bool) (*remote.Call, int) {
	fail := func(code int, err error) (*remote.Call, int) {
		fmt.Fprintln(os.Stderr, "penne:", agent.PlainText(err.Error(), 0))
		return nil, code
	}
	dir, err := os.Getwd()
	if err != nil {
		return fail(1, err)
	}
	req, err := a.request(dir, func() (string, error) { return readStdin(os.Stdin) })
	if err != nil {
		return fail(2, err)
	}
	run, err := app.CommandDir()
	if err != nil {
		return remote.Local(req), 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if !a.tui && !a.another {
		req.Window = agent.WindowOf(os.Getenv)
		p, err := remote.FindPenne(ctx, run, req)
		if err == nil {
			return ask(ctx, p, req, p.Rank != remote.RankWindow)
		}
		if !errors.Is(err, remote.ErrNone) {
			return fail(1, fmt.Errorf("%w (--new starts another)", err))
		}
	}
	if tui || a.plain() && req.Op == remote.Open {
		return remote.Local(req), 0 // until its window closes
	}
	// The command ends before Penne does.
	p, err := start(ctx, run)
	if err != nil {
		return fail(1, fmt.Errorf("%w (--tui opens it in this terminal)", err))
	}
	return ask(ctx, p, req, false)
}

// ask has p do req, and returns the command's exit code.
func ask(ctx context.Context, p remote.Penne, req remote.Request, front bool) (*remote.Call, int) {
	shown := func(remote.Reply) {
		if front {
			toFront(p.Exe)
		}
	}
	r, err := remote.Ask(ctx, p, req, shown)
	if ctx.Err() != nil {
		return nil, 130
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "penne:", agent.PlainText(err.Error(), 0))
		return nil, 1
	}
	if !req.Wait {
		shown(r)
	}
	fmt.Print(reviewText(r, req.Session, time.Now()))
	return nil, 0
}

// reviewText is what a review shows, and the other sessions it could.
func reviewText(r remote.Reply, chosen string, now time.Time) string {
	if r.What == "" {
		return ""
	}
	line := func(s string) string { return strings.ReplaceAll(agent.PlainText(s, 200), "\n", " ") }
	out := line(r.What) + "\n"
	if len(r.Sessions) < 2 || chosen != "" {
		return out
	}
	out += "The latest of " + strconv.Itoa(len(r.Sessions)) + " sessions here. The others:\n"
	for _, s := range r.Sessions[1:] {
		out += fmt.Sprintf("  penne review %-8s  %s (%s, %s ago)\n", line(s.ID[:min(len(s.ID), 8)]), line(s.Title), line(s.Agent), ago(now.Sub(s.Last)))
	}
	return out
}

func ago(d time.Duration) string {
	switch {
	case d < time.Hour:
		return strconv.Itoa(max(int(d.Minutes()), 1)) + "m"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	}
	return strconv.Itoa(int(d.Hours()/24)) + "d"
}

// toFront brings the Penne that runs exe to the front, when that is this
// command's own app: `open` of an app that runs only does that. Nothing
// else is ever opened, whatever the answer says.
func toFront(exe string) {
	own := currentLaunch(0, false).exe
	if real, err := filepath.EvalSymlinks(exe); err != nil || real != own || !inAppBundle(own) {
		return
	}
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(own)))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "/usr/bin/open", bundle).Run()
}

// start starts Penne in a process of its own, which outlives this one and
// its terminal, and waits until it takes requests.
func start(ctx context.Context, run string) (remote.Penne, error) {
	ctx, cancel := context.WithTimeout(ctx, startFor)
	defer cancel()
	cmd := exec.Command(currentLaunch(0, false).exe, "--"+awaitFlag) //nolint:noctx // it outlives the command
	cmd.Dir = homeOrTemp()
	cmd.Env = withoutTerminal(os.Environ())
	cmd.SysProcAttr = ownSession()
	if err := cmd.Start(); err != nil {
		return remote.Penne{}, err
	}
	go func() { // it ended: no use waiting
		_ = cmd.Wait()
		cancel()
	}()
	return remote.Started(ctx, run, cmd.Process.Pid)
}

// withoutTerminal is env without what names the Penne terminal it is of.
func withoutTerminal(env []string) []string {
	var out []string
	for _, e := range env {
		switch name, _, _ := strings.Cut(e, "="); name {
		case agent.EnvHookURL, agent.EnvHookFile, agent.EnvHookKey, agent.EnvTerminal:
		default:
			out = append(out, e)
		}
	}
	return out
}

// runAsked runs Penne with nothing open but what first asks for (nil: what
// the command that started it is about to). In a terminal a wait ends with
// Penne, and its error is the command's.
func runAsked(dir string, first *remote.Call, tui bool) error {
	s := app.NewAwaiting(dir)
	s.SetVersion(version)
	if !tui {
		sh := app.NewShell(s)
		if first != nil {
			sh.First(first)
		}
		return flatte.Run(context.Background(), app.ShellApp(sh), runOptions(tui)...)
	}
	if first == nil {
		return errors.New("--" + awaitFlag + " needs a window")
	}
	s.First(first)
	if err := flatte.Run(context.Background(), app.App(s), runOptions(tui)...); err != nil || !first.Wait {
		return err
	}
	for {
		select {
		case r := <-first.Replies():
			switch {
			case r.Error != "":
				return errors.New(agent.PlainText(r.Error, 0))
			case r.Done:
				return nil
			}
		default:
			return remote.ErrQuit
		}
	}
}
