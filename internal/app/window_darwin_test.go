package app

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/window"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// TestWindowSnapshotRenders draws the first native frame offscreen in both
// themes: the semantic tree must lay out in points and paint without error,
// and the window must not be blank.
// Kept serial: the snapshot host shares the terminal cell palette.
func TestWindowSnapshotRenders(t *testing.T) {
	for name, th := range map[string]window.Theme{"dark": window.Dark(), "light": window.Light()} {
		t.Run(name, func(t *testing.T) {
			opts := WindowOptions()
			opts.Width, opts.Height, opts.Theme = 120, 30, &th
			a := App(testScannedState(t, copyFixture(t), "cmd/demo/main.go"))
			a.Init = func(*State, flatte.Effects[State]) {}
			img, err := window.Snapshot(a, opts, 1)
			if err != nil {
				t.Fatal(err)
			}
			b := img.Bounds()
			if b.Dx() < 400 || b.Dy() < 200 {
				t.Fatalf("snapshot size %v, want a real window", b)
			}
			if distinctColors(img, 64) < 3 {
				t.Fatal("snapshot is (nearly) blank")
			}
		})
	}
}

// TestWindowSnapshotRenderedMarkdownWidths covers the rendered pane in a
// normal window and at the minimum width. It stays serial because the
// snapshot host shares the terminal cell palette.
func TestWindowSnapshotRenderedMarkdownWidths(t *testing.T) {
	for _, width := range []int{140, 80} {
		for name, th := range map[string]window.Theme{"dark": window.Dark(), "light": window.Light()} {
			t.Run(fmt.Sprintf("%d-%s", width, name), func(t *testing.T) {
				s := testScannedState(t, copyFixture(t), "README.md")
				s.ShowRendered()
				a := App(s)
				a.Init = func(*State, flatte.Effects[State]) {}
				opts := WindowOptions()
				opts.Width, opts.Theme = width, &th
				img, err := window.Snapshot(a, opts, 2)
				if err != nil {
					t.Fatal(err)
				}
				if s.rects[idMarkdownView].W <= 0 || distinctColors(img, 64) < 3 {
					t.Fatalf("rendered view at width %d did not lay out: %+v", width, s.rects[idMarkdownView])
				}
			})
		}
	}
}

func distinctColors(img image.Image, step int) int {
	seen := map[[4]uint32]bool{}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += step / 4 {
		for x := b.Min.X; x < b.Max.X; x += step / 4 {
			r, g, bl, a := img.At(x, y).RGBA()
			seen[[4]uint32{r >> 8, g >> 8, bl >> 8, a >> 8}] = true
		}
	}
	return len(seen)
}

// TestDesignReviewSnapshots writes Penne's surfaces as PNGs, in both
// themes, to compare with Flatte's design system by eye: run with
// PENNE_DESIGN_SNAPSHOTS=<dir> (it skips otherwise), then open the files
// beside the showcase (Flatte: go run ./cmd/flat-design -gui).
//
// Kept serial: the snapshot host shares the terminal cell palette.
func TestDesignReviewSnapshots(t *testing.T) {
	dir := os.Getenv("PENNE_DESIGN_SNAPSHOTS")
	if dir == "" {
		t.Skip("set PENNE_DESIGN_SNAPSHOTS to a directory to write them")
	}
	t.Setenv("SHELL", "/bin/sh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	surfaces := []struct {
		name string
		show func(t *testing.T) *State
	}{
		{"main", func(t *testing.T) *State { return testScannedState(t, copyFixture(t), "cmd/demo/main.go") }},
		{"markdown-rendered", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.ShowRendered()
			return s
		}},
		{"markdown-rendered-narrow", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.ShowRendered()
			return s
		}},
		{"settings-shortcuts", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.showGroup("keyboard", flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"settings-keymap-recording", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.settings.cfg.Keymap.Preset = "vscode"
			s.resolveKeys()
			s.syncKeymapChoice()
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.showGroup("keyboard", flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			// ⌘K M was just recorded for Language (Clear has ⌘K), and Save
			// All waits for a second key after ⌘E.
			s.settings.conflict = &shortcutConflict{id: mLanguage, other: mClearTerm,
				mine: keyBinding{first: cmdKey('k'), then: char('m')}, theirs: keyBinding{first: cmdKey('k')}}
			s.settings.recording = keyShortcutPrefix + mSaveAll
			s.settings.recordWait = recordWait{chordWait: chordWait{on: true, first: cmdKey('e')}, key: keyShortcutPrefix + mSaveAll}
			return s
		}},
		{"main-chord-wait", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.chordWait = chordWait{on: true, first: cmdKey('k')}
			return s
		}},
		{"settings-appearance", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"main-gruvbox", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.settings.cfg.Appearance.Theme = "gruvbox"
			return s
		}},
		{"main-solarized", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.settings.cfg.Appearance.Theme = "solarized"
			return s
		}},
		{"settings-theme-catppuccin", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.settings.cfg.Appearance.Theme = "catppuccin"
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			s.syncThemeChoice()
			s.settings.themeChoice.Open()
			return s
		}},
		{"settings-editor", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.settings.group = "editor"
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"settings-editor-changed", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.settings.group = "editor"
			s.settings.cfg.Editor.SoftWrap = true
			s.settings.cfg.Appearance.CodeFontSize = 15
			s.settings.field = keyCodeFont
			s.hideSessions = true // room for the controls beside their text
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"agents", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			root := s.rootAbs()
			s.agents.checked, s.agents.installed, s.agents.sessions = true, true, agent.Sessions{}
			s.agents.sessions["a"] = &agent.Session{ID: "a", Root: root, Cwd: root, Goal: "port the terminal tabs", Doing: "Running the app tests", State: agent.Working, Reported: true,
				Places: []agent.Place{{Top: root, Branch: "main", Files: 3, Outside: true}}}
			s.agents.sessions["b"] = &agent.Session{ID: "b", Root: root, Cwd: root, Goal: "fix the split bug", Activity: "Editing splitdrag.go", State: agent.Done, Reported: true,
				Places: []agent.Place{{Top: root, Branch: "fix/split", Files: 1, Outside: true}}}
			return s
		}},
		{"files-agent", filesAgentSurface},
		{"files-agent-narrow", func(t *testing.T) *State {
			s := filesAgentSurface(t)
			s.setNarrow(true)
			return s
		}},
		{"agents-kinds", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			root := s.rootAbs()
			s.agents.checked, s.agents.installed, s.agents.sessions = true, true, agent.Sessions{}
			s.agents.setHookStatus(agent.Codex, hookStatus{installed: true, checked: true})
			s.agents.setHookStatus(agent.Gemini, hookStatus{installed: true, checked: true})
			place := func(branch string, files int) []agent.Place {
				return []agent.Place{{Top: root, Branch: branch, Files: files, Outside: true}}
			}
			s.agents.sessions["c"] = &agent.Session{ID: "c", Root: root, Cwd: root, Goal: "port the terminal tabs", Doing: "Running the app tests", State: agent.Working, Reported: true, Places: place("main", 3)}
			s.agents.sessions["x"] = &agent.Session{ID: "x", Agent: agent.Codex, Root: root, Cwd: root, Goal: "speed up the lexer", Activity: "Running go test ./...", Tool: "Bash", State: agent.NeedsPermission, Reported: true, Places: place("codex/lexer", 2)}
			s.agents.sessions["g"] = &agent.Session{ID: "g", Agent: agent.Gemini, Root: root, Cwd: root, Goal: "explain the build", Activity: "Reading Makefile", State: agent.Idle, Reported: true, Places: place("main", 0)}
			s.agents.sessions["e"] = &agent.Session{ID: "e", Agent: agent.Codex, Root: root, Cwd: root, Goal: "fix the split bug", State: agent.Done, Reported: true, Places: place("fix/split", 1)}
			return s
		}},
		{"agents-connect", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.agents.checked, s.agents.sessions = true, agent.Sessions{}
			return s
		}},
		{"main-islands", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.settings.cfg.Appearance.Theme = "islands"
			return s
		}},
		{"settings-theme-search", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.settings.cfg.Appearance.Theme = "islands"
			s.syncThemeChoice()
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			s.settings.themeChoice.Open()
			s.settings.themeChoice.Edit(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'a'})
			return s
		}},
		{"terminal-tabs", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			p := s.ensureTerminalLeaf()
			for range 2 {
				q := term.NewQueue()
				tm := &terminal{screen: term.NewScreen(80, 10, q)}
				t.Cleanup(tm.screen.Close)
				s.terms.list = append(s.terms.list, tm)
				s.panes[p].tabs = append(s.panes[p].tabs, paneTab{terminal: tm})
			}
			s.panes[p].shown = 0
			s.showTerminal(s.terms.list[0])
			s.terms.open = true
			return s
		}},
		{"file-types", func(t *testing.T) *State {
			root := copyFixture(t)
			if err := os.Mkdir(filepath.Join(root, "kinds"), 0o755); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"README.md", "CHANGES.md", "LICENSE", "Dockerfile", "Makefile", ".gitignore", "go.mod", "go.sum",
				"main.go", "app.js", "index.ts", "tool.py", "lib.rs", "data.json", "config.yaml", "logo.png", "build.sh", "notes.txt", "archive.zip"} {
				if err := os.WriteFile(filepath.Join(root, "kinds", name), []byte("// "+name+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			s := testScannedState(t, root, "kinds/main.go")
			for _, tab := range []string{"kinds/README.md", "kinds/config.yaml", "kinds/lib.rs", "kinds/main.go"} {
				s.openTab(tab, true, flatte.Effects[State]{})
			}
			return s
		}},
		{"find", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.openFind(false, flatte.Effects[State]{})
			s.find.query.InsertText("func")
			return s
		}},
		{"quick-open", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openQuick()
			s.quick.query.InsertText("main")
			return s
		}},
		{"diff", func(t *testing.T) *State {
			root := gitWorkspace(t, map[string]string{"a.txt": numbered(300, nil)},
				map[string]string{"a.txt": numbered(300, map[int]string{5: "c1", 50: "c2", 100: "c3"})})
			d := openWorkspace(t, root, 140)
			openForDiff(t, d, "a.txt")
			return d.State()
		}},
	}
	for _, surface := range surfaces {
		for theme, th := range map[string]window.Theme{"dark": window.Dark(), "light": window.Light()} {
			t.Run(surface.name+"-"+theme, func(t *testing.T) {
				s := surface.show(t)
				a := App(s)
				a.Init = func(*State, flatte.Effects[State]) {}
				width := 120
				if surface.name == "markdown-rendered-narrow" {
					width = 80
				}
				opts := WindowOptions()
				opts.Width, opts.Theme = width, &th
				if s.settings.cfg.Appearance.Theme != "" { // the frame's theme, as the app runs: no window theme over it
					opts.Theme, opts.Appearance = nil, flatte.AppearanceLight
					if theme == "dark" {
						opts.Appearance = flatte.AppearanceDark
					}
				}
				img, err := window.Snapshot(a, opts, 2)
				if err != nil {
					t.Fatal(err)
				}
				f, err := os.Create(filepath.Join(dir, surface.name+"-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := png.Encode(f, img); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// filesAgentSurface is Files with a second project added and an agent
// selected that changed files in both, one of them with another agent too.
func filesAgentSurface(t *testing.T) *State {
	t.Helper()
	base := realPath(t.TempDir())
	write := func(dir string, files ...string) {
		for _, f := range files {
			p := filepath.Join(dir, filepath.FromSlash(f))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	root, lib := filepath.Join(base, "penne"), filepath.Join(base, "flatte")
	write(root, "go.mod", "internal/app/tabs.go", "internal/app/view.go", "internal/agent/session.go", "README.md")
	write(lib, "go.mod", "flatui/kit/tabs.go", "flatui/layout/fit.go", "window/draw.go")
	s := testScannedState(t, root, "internal/app/tabs.go")
	tree, err := workspace.ScanContext(t.Context(), lib, 0)
	if err != nil {
		t.Fatal(err)
	}
	prefixPaths(tree.Root.Children, lib)
	s.folders = append(s.folders, &folder{path: lib, name: "flatte", entries: tree.Root, scanned: true})
	s.nameFolders()
	s.rebuildTree()
	for _, id := range []string{rootID, "internal", "internal/app", lib, lib + "/flatui", lib + "/flatui/kit"} {
		s.expand(id)
	}
	s.sections = map[string]sectionInfo{rootID: {branch: "main", changed: 2}, lib: {branch: "tabs-fill", changed: 1}}
	s.gitStates = map[string]vcs.FileState{"internal/app/tabs.go": vcs.FileModified, "internal/app": vcs.FileModified, "internal": vcs.FileModified,
		"internal/app/view.go": vcs.FileModified, rootID: vcs.FileModified,
		lib + "/flatui/kit/tabs.go": vcs.FileModified, lib + "/flatui/kit": vcs.FileModified, lib + "/flatui": vcs.FileModified, lib: vcs.FileModified}
	s.agents.checked, s.agents.installed, s.agents.sessions = true, true, agent.Sessions{}
	s.agents.sessions["cl"] = &agent.Session{ID: "cl", Root: root, Cwd: root, Goal: "fill the tab strip", Activity: "Editing tabs.go", State: agent.Working, Reported: true,
		Files:  []string{filepath.Join(root, "internal/app/tabs.go"), filepath.Join(lib, "flatui/kit/tabs.go")},
		Places: []agent.Place{{Top: root, Branch: "main", Files: 1}, {Top: lib, Branch: "tabs-fill", Files: 1}}}
	s.agents.sessions["cx"] = &agent.Session{ID: "cx", Agent: agent.Codex, Root: root, Cwd: root, Goal: "tidy the view", State: agent.Idle, Reported: true,
		Files:  []string{filepath.Join(root, "internal/app/view.go"), filepath.Join(root, "internal/app/tabs.go")},
		Places: []agent.Place{{Top: root, Branch: "main", Files: 2}}}
	s.selectAgent("cl")
	s.refreshTouches()
	return s
}
