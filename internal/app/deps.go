package app

import (
	"context"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/window"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/extension"
	"github.com/lunguini/penne/internal/lint"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lspinstall"
	"github.com/lunguini/penne/internal/needles"
	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
	"github.com/lunguini/penne/internal/zmx"
)

// savePathFunc saves a file's text whole, unless it is no longer the version
// and target it was (workspace.SavePath).
type savePathFunc = func(path, text string, was workspace.Version, target workspace.FileTarget) (workspace.Saved, error)

// deps are the external services and paths this app instance uses.
type deps struct {
	stateDir           func() (string, error)
	configPath         func() (string, error)
	settingsPath       func() (string, error)
	agentHooksPath     func(agent.Kind) (string, error) // where an agent other than Claude Code keeps its hooks
	panicLogDir        func() (string, error)
	panicked           func(flatte.Panic) // told of every caught panic (tests fail on one)
	startTerm          func([]string, string, []string, int, int, *term.Queue) (term.Process, error)
	zmxPath            func() string // zmx on PATH ("": not installed)
	listSessions       func(context.Context, string) (map[string]zmx.Session, error)
	killSession        func(zmxPath, name string) (bool, error) // ends a session nobody else is attached to
	listBranches       func(context.Context, string) (vcs.BranchState, error)
	openPulls          func(ctx context.Context, dir string) ([]vcs.PullInfo, error)       // the same: when the user opens the list
	pullRequest        func(ctx context.Context, dir, branch string) (vcs.PullInfo, error) // asks GitHub: only when the user presses for it
	listenAgents       func() (receiver, error)
	listenCommands     func() (commandServer, error) // where the penne command reaches this Penne (nil: nowhere, as in tests)
	listAgents         func(context.Context, string) ([]agent.Listed, error)
	processParents     func(context.Context) map[int]int
	placeOf            func(context.Context, string) (string, string, error)
	homeDir            func() (string, error)
	newWorktree        func(context.Context, string) (string, string, error)
	installedFonts     func() []window.FontFamily
	fetchMarkdownImage func(context.Context, string) (image.Image, error)
	openURL            func(context.Context, string) error
	revealPath         func(context.Context, string) error
	reportOSInfo       func() string
	semCompare         func(context.Context, string, []string, []string, []diff.Op) semdiff.Result
	findNeedles        func(context.Context, *needles.Memory, []needles.InputFile, needles.Budget) needles.Report // what a review has to look at
	givesOpinions      func(agent.Kind) bool                                                                      // an agent to offer for that
	askOpinion         func(context.Context, agent.OpinionAsk) (agent.Opinion, error)                             // runs an agent on the user's account: only when they press for it
	readStatuses       func(context.Context, string) (string, map[string]vcs.FileState, error)
	statFile           func(string) workspace.FileStamp                       // the tree watch's look at a file
	readHead           func(context.Context, string) (vcs.BranchState, error) // a folder's repository's checked-out branch
	savePath           savePathFunc
	placePrepared      func(*workspace.Pending) (workspace.Saved, error) // savePath for each file of a change across files
	moveToTrash        func(string, string) error
	hasTrash           bool                                     // moveToTrash can be undone (elsewhere it deletes)
	searchLimit        int                                      // the most hits Find in Files lists
	undoLimit          int                                      // the most bytes of text the changes across files kept for Undo hold
	scanBudget         int                                      // the entries a scan lists before it leaves folders unread (0: workspace.DefaultBudget)
	indexLimit         int                                      // the most files the file index lists
	asyncFindLines     int                                      // the largest file searched synchronously
	lspServer          func(language string) (lsp.Server, bool) // the server table: the user's, then the built-in one
	lspFind            func(command string) (string, bool)      // the server's program, on PATH or in the Go bin directories
	lspFactory         lsp.Factory                              // starts a server process (tests: a fake over pipes)
	lspInstalls        *lspinstall.Manager                      // Penne's own server installs (nil: none, as in tests)
	extensionsDir      func() (string, error)                   // where extension packs are installed
	openVSX            *extension.OpenVSX                       // the extension registry (nil: none, as in tests)
	lint               lint.Runner                              // runs a project linter (tests: a recorded report)
	now                func() time.Time                         // the time a modifier was tapped (tests: a fake clock)
	findProgram        func(string) bool                        // a program is on PATH (the welcome's agents)
	welcome            bool                                     // a first launch shows the welcome (tests: off)
	trueColor          func() bool                              // the terminal shows any color (a window always does)
	formatBudget       time.Duration                            // how long a save waits for Format on save
	importsBudget      time.Duration                            // how long a file that moves waits for the edits of its imports
}

// StateDir is where Penne keeps its session (restore) and shell
// histories: beside the settings.
func StateDir() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "state"), nil
}

func defaultDeps() deps {
	return deps{
		stateDir:       StateDir,
		configPath:     config.Path,
		settingsPath:   agent.SettingsPath,
		agentHooksPath: func(k agent.Kind) (string, error) { return agent.AdapterOf(k).SettingsPath() },
		panicLogDir: func() (string, error) {
			dir, err := config.Dir()
			if err != nil {
				return "", err
			}
			return filepath.Join(dir, "logs"), nil
		},
		startTerm: func(argv []string, dir string, env []string, cols, rows int, in *term.Queue) (term.Process, error) {
			return term.Start(term.Spec{Argv: argv, Dir: dir, Env: env, Cols: cols, Rows: rows}, in)
		},
		zmxPath:            zmx.Path,
		listSessions:       zmx.List,
		killSession:        zmx.KillUnshared,
		listBranches:       vcs.ListBranches,
		openPulls:          vcs.OpenPulls,
		pullRequest:        vcs.PullRequest,
		listenAgents:       func() (receiver, error) { return agent.Listen() },
		listenCommands:     listenCommands,
		listAgents:         agent.List,
		processParents:     agent.Parents,
		placeOf:            vcs.Place,
		homeDir:            os.UserHomeDir,
		newWorktree:        vcs.NewWorktree,
		installedFonts:     window.FontFamilies,
		fetchMarkdownImage: readRemoteMarkdownImage,
		openURL:            defaultURLOpener(),
		trueColor:          terminalTrueColor,
		lint:               lint.Exec,
		revealPath:         defaultRevealer(),
		reportOSInfo:       operatingSystemInfo,
		semCompare:         semdiff.Compare,
		findNeedles:        analyzeNeedles,
		givesOpinions:      func(k agent.Kind) bool { return agent.AdapterOf(k).GivesOpinions() },
		askOpinion:         agent.AskOpinion,
		readStatuses:       vcs.Statuses,
		statFile:           workspace.StatFile,
		readHead:           vcs.Head,
		savePath:           workspace.SavePath,
		placePrepared:      (*workspace.Pending).Place,
		moveToTrash:        workspace.MoveToTrash,
		hasTrash:           runtime.GOOS == "darwin",
		searchLimit:        searchLimit,
		undoLimit:          undoLimit,
		indexLimit:         maxIndexedFiles,
		asyncFindLines:     20_000,
		lspServer:          builtinLanguageServer,
		lspFind:            lsp.FindExecutable,
		lspFactory:         lsp.StartProcess,
		lspInstalls:        serverManager(),
		extensionsDir:      extensionsDir,
		openVSX:            &extension.OpenVSX{},
		now:                time.Now,
		findProgram:        func(name string) bool { _, err := exec.LookPath(name); return err == nil },
		welcome:            true,
		formatBudget:       formatSaveBudget,
		importsBudget:      importsBudget,
	}
}

// serverManager installs servers into Penne's folder (nil when it has none).
func serverManager() *lspinstall.Manager {
	dir, err := lspinstall.DefaultDir()
	if err != nil {
		return nil
	}
	return lspinstall.NewManager(dir, lsp.FindExecutable)
}

// builtinLanguageServer is the built-in server for a language.
func builtinLanguageServer(language string) (lsp.Server, bool) { return lsp.ConfigFor(language) }

func defaultURLOpener() func(context.Context, string) error {
	name := map[string]string{"darwin": "/usr/bin/open", "linux": "xdg-open"}[runtime.GOOS]
	if name == "" {
		return nil
	}
	return func(ctx context.Context, url string) error {
		return exec.CommandContext(ctx, name, url).Run()
	}
}

func defaultRevealer() func(context.Context, string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return func(ctx context.Context, path string) error {
		return exec.CommandContext(ctx, "/usr/bin/open", "-R", path).Run()
	}
}
