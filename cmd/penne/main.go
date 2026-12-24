// Command penne is a review-first IDE. It opens a native window on macOS;
// -tui runs it in the terminal instead (the default on other platforms).
package main

import (
	"context"
	"flag"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/window"

	"github.com/lunguini/penne/internal/app"
	"github.com/lunguini/penne/internal/remote"
	"github.com/lunguini/penne/internal/restore"
)

// version is the release, set when one is built (-X main.version).
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	tui := flag.Bool("tui", !window.Supported(), "run in the terminal instead of a window")
	snapshot := flag.String("snapshot", "", "render the first window frame to this PNG and exit")
	open := flag.String("open", "", "with -snapshot: file to show, relative to the project")
	launcherQuery := flag.String("launcher-query", "", "with -snapshot: open the project launcher with this query")
	tabDrag := flag.String("tab-drag", "", "with -snapshot: pose a tab drag (ghost, strip, left, right, top, bottom, into)")
	outline := flag.Bool("outline", false, "with -snapshot: open the Outline pane")
	folds := flag.String("fold", "", "with -snapshot and -open: fold the ranges that start on these lines (comma-separated, from 1)")
	dark := flag.Bool("dark", true, "with -snapshot: dark theme (false: light)")
	source := flag.Bool("source", false, "with -snapshot and -open: show the Markdown file as plain source")
	caretLine := flag.Int("line", 0, "with -snapshot and -open: put the caret on this line (from 1)")
	softWrap := flag.Bool("wrap", false, "with -snapshot: soft wrap the editor")
	width := flag.Int("width", 0, "with -snapshot: window width (default 140, minimum 80)")
	lsp := flag.Bool("lsp", false, "with -snapshot and -open: wait for the language server's diagnostics and semantic tokens first")
	quickFixes := flag.Bool("quick-fixes", false, "with -snapshot, -open and -lsp: show the quick fixes at the caret")
	problems := flag.Bool("problems", false, "with -snapshot, -open and -lsp: show the caret line's problems")
	var asked asked
	flag.BoolVar(&asked.wait, "wait", false, "return once the files are closed")
	flag.BoolVar(&asked.diff, "diff", false, "compare two files")
	flag.BoolVar(&asked.merge, "merge", false, "resolve a merge: local remote base merged")
	flag.BoolVar(&asked.another, "new", false, "start another Penne, though one is running")
	await := flag.Bool(awaitFlag, false, "start with an empty window, for a request about to come")
	flag.Usage = func() { fmt.Fprint(flag.CommandLine.Output(), usage) }
	args, psn := withoutPSN(os.Args[1:])
	for _, a := range args { // asked for, it is no error: on stdout
		if a == "-h" || a == "-help" || a == "--help" {
			fmt.Print(usage)
			return
		} else if a == "--" {
			break
		}
	}
	asked.args = parseArgs(flag.CommandLine, args)
	flag.Visit(func(f *flag.Flag) { asked.tui = asked.tui || f.Name == "tui" && *tui })
	if *showVersion {
		fmt.Println("penne", version)
		return
	}
	if err := app.ConfigureCrashOutput(); err != nil {
		fmt.Fprintln(os.Stderr, "penne: crash logging unavailable:", err)
	}
	root, noFolder := ".", false
	var last restore.Info  // the workspace a launch from the app reopens
	var first *remote.Call // what a Penne started for the command line opens
	switch {
	case *await:
		root = homeOrTemp()
	case *snapshot != "":
		if len(asked.args) > 0 {
			root = asked.args[0]
		}
	case asked.plain() && len(asked.args) == 0 && appLaunch(currentLaunch(0, psn)):
		root, last, noFolder = prepareAppLaunch()
	default:
		call, code := command(asked, *tui)
		if call == nil {
			os.Exit(code)
		}
		first = call
		if p, ok := asked.lone(first); ok { // one path, there: as ever
			root, first = p, nil
		}
	}
	if *await || first != nil {
		if err := runAsked(root, first, *tui); err != nil {
			fmt.Fprintln(os.Stderr, "penne:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(root, last, noFolder, *tui, *snapshot, *open, *dark, *source, *softWrap, *caretLine, *lsp, *quickFixes, *problems, *outline, *width, *launcherQuery, *tabDrag, *folds); err != nil {
		fmt.Fprintln(os.Stderr, "penne:", err)
		os.Exit(1)
	}
}

func run(root string, last restore.Info, noFolder, tui bool, snapshot, open string, dark, source, softWrap bool, caretLine int, lsp, quickFixes, problems, outline bool, width int, launcherQuery, tabDrag, folds string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	opts := app.WindowOptions()
	if snapshot != "" && width > 0 {
		opts.Width = max(width, opts.MinWidth)
	}
	if snapshot != "" {
		th := window.Dark()
		if !dark {
			th = window.Light()
		}
		opts.Theme = &th
		var s *app.State
		if fi, err := os.Stat(abs); err == nil && !fi.IsDir() && open == "" {
			s = app.NewLightLoaded(abs) // a file on its own: the light editor
		} else {
			s = app.NewScanned(abs, open)
		}
		s.SetVersion(version)
		s.AppearanceForSnapshot(dark)
		if launcherQuery != "" {
			s.ShowLauncherForSnapshot(launcherQuery)
		}
		if tabDrag != "" {
			s.ShowTabDragForSnapshot(tabDrag)
		}
		if softWrap {
			s.SoftWrapForSnapshot()
		}
		if caretLine > 0 {
			s.CaretForSnapshot(caretLine - 1)
		}
		s.ShowLive(!source)
		if quickFixes {
			s.QuickFixesForSnapshot()
		}
		if problems {
			s.ProblemsForSnapshot()
		}
		if lsp {
			ctx, cancel := context.WithTimeout(context.Background(), lspSnapshotWait)
			err := s.LanguageSnapshot(ctx)
			cancel()
			if err != nil {
				return fmt.Errorf("waiting for the language server: %w", err)
			}
		}
		if outline {
			s.ShowOutlineForSnapshot()
		}
		if folds != "" {
			lines, err := foldLines(folds)
			if err != nil {
				return err
			}
			s.FoldForSnapshot(lines...)
		}
		return writeSnapshot(snapshot, app.App(s), opts)
	}
	runOpts := runOptions(tui)
	s := app.NewAt(abs)
	switch {
	case noFolder:
		s = app.NewWithoutFolder(abs)
	case last.ID != "":
		s = app.NewIn(last)
	}
	s.SetVersion(version)
	if tui { // one screen: a folder opened replaces the workspace
		return flatte.Run(context.Background(), app.App(s), runOpts...)
	}
	sh := app.NewShell(s) // a window tab per workspace
	if last.ID != "" {
		sh.RestoreOpen() // a launch from the app reopens every workspace left open
	}
	return flatte.Run(context.Background(), app.ShellApp(sh), runOpts...)
}

func runOptions(tui bool) []flatte.Option {
	opts := []flatte.Option{flatte.WithoutDefaultQuit(), flatte.WithQuitRequests(), flatte.WithMouse(flatte.MouseModeAllMotion), flatte.WithPreciseScrolling(), flatte.WithReportFocus()}
	if !tui {
		// A native window on macOS (a canvas in a browser); other platforms
		// fall back to the terminal.
		opts = append(opts, app.WindowOptions())
	}
	return opts
}

// lspSnapshotWait bounds how long -lsp waits for the language server (a
// first gopls load of a large module takes a while).
const lspSnapshotWait = time.Minute

func writeSnapshot(path string, a flatte.App[app.State], opts window.Options) error {
	// A posed drag places its preview from the panes' rects, which the first
	// frame only reports: render once to lay out, then capture.
	if _, err := window.Snapshot(a, opts, 2); err != nil {
		return err
	}
	img, err := window.Snapshot(a, opts, 2)
	if err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// foldLines reads -fold's comma-separated line numbers (from 1) as 0-based
// lines.
func foldLines(list string) ([]int, error) {
	var lines []int
	for _, f := range strings.Split(list, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil || n < 1 {
			return nil, fmt.Errorf("-fold: %q is not a line number", f)
		}
		lines = append(lines, n-1)
	}
	return lines, nil
}
