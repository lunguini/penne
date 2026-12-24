package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/term"

	"github.com/lunguini/penne/internal/app"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/shellenv"
)

// withoutPSN drops the -psn_… process serial number older Launch
// Services passes an app (the flag package would reject it), and reports
// whether there was one.
func withoutPSN(args []string) ([]string, bool) {
	out := make([]string, 0, len(args))
	psn := false
	for _, a := range args {
		if strings.HasPrefix(a, "-psn_") {
			psn = true
			continue
		}
		out = append(out, a)
	}
	return out, psn
}

// inAppBundle reports whether exe (symlinks resolved) is an app bundle's
// executable: …/Name.app/Contents/MacOS/exe.
func inAppBundle(exe string) bool {
	macOS := filepath.Dir(exe)
	contents := filepath.Dir(macOS)
	return filepath.Base(macOS) == "MacOS" && filepath.Base(contents) == "Contents" &&
		strings.HasSuffix(filepath.Base(filepath.Dir(contents)), ".app")
}

// launch is how penne was started, as appLaunch reads it.
type launch struct {
	exe      string // the executable, symlinks resolved
	args     int    // project arguments
	psn      bool   // Launch Services passed a -psn_ argument
	stdinTTY bool
	term     string // $TERM
}

// appLaunch reports whether Finder, the Dock, Spotlight or `open` started
// Penne.app, rather than a terminal (through the Homebrew cask's `penne`
// link to the same binary, say). It is: the executable is in an app
// bundle, there is no project argument, and either Launch Services passed
// a -psn_ argument or there is no terminal at all (stdin is not one and
// TERM is unset, as launchd starts apps). A terminal launch behaves as
// it always has, even with stdin redirected (TERM is still set).
func appLaunch(l launch) bool {
	if !inAppBundle(l.exe) || l.args > 0 {
		return false
	}
	return l.psn || (!l.stdinTTY && l.term == "")
}

// currentLaunch reads this process's launch.
func currentLaunch(args int, psn bool) launch {
	exe, err := os.Executable()
	if err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
	}
	return launch{exe: exe, args: args, psn: psn, stdinTTY: term.IsTerminal(os.Stdin.Fd()), term: os.Getenv("TERM")}
}

// appRoot is the folder a launch from the app opens: the workspace saved
// last, if it is still a folder other than "/" (the cwd an app starts
// in); ok is false otherwise.
func appRoot(last string) (root string, ok bool) {
	if filepath.IsAbs(last) && filepath.Clean(last) != "/" {
		if fi, err := os.Stat(last); err == nil && fi.IsDir() {
			return last, true
		}
	}
	return "", false
}

// prepareAppLaunch imports the login shell's environment, before anything
// starts a process (language servers, terminals, agents), and picks the
// workspace to open: the one saved last. With none (noFolder), Penne asks
// for a folder and scans nothing meanwhile (no home folder walk, no
// privacy prompts); root is then only where the dialog and terminals
// start. Files Finder launched Penne to open are not arguments: they
// arrive with the window's first events (flatte.OpenFilesEvent) and win
// over this workspace.
func prepareAppLaunch() (root string, last restore.Info, noFolder bool) {
	_ = shellenv.Import(shellenv.Shell()) // on failure PATH has the usual folders added
	if dir, err := app.StateDir(); err == nil {
		last, _ = restore.Last(dir)
	}
	if root, ok := appRoot(last.Root); ok {
		return root, last, false
	}
	return homeOrTemp(), restore.Info{}, true
}

func homeOrTemp() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return os.TempDir()
	}
	return home
}
