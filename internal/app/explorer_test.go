package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/vcs"
)

// explorerFiles is a workspace as people have them: a Vue 3 and TypeScript
// app beside a Go service, with CI, long names, ignored output and the usual
// configuration files.
const explorerFiles = `
.dockerignore .env .env.production .gitignore .editorconfig Dockerfile LICENSE Makefile README.md docker-compose.yml
.github/CODEOWNERS .github/workflows/build-and-test.yml .github/workflows/release.yml
db/migrations/0001_create_customers.sql db/migrations/0002_add_invoice_number.sql
scripts/deploy.sh scripts/seed_database.py
service/go.mod service/go.sum service/cmd/server/main.go
service/internal/billing/invoice.go service/internal/billing/invoice_test.go service/internal/billing/tax.go
service/internal/httpapi/middleware/auth/session.go service/internal/httpapi/middleware/auth/session_test.go
web/.eslintrc.cjs web/.prettierrc web/index.html web/package.json web/pnpm-lock.yaml web/tsconfig.json web/vite.config.ts web/vitest.config.ts
web/public/favicon.ico web/public/robots.txt web/public/fonts/Inter-Variable.woff2 web/public/images/logo.svg web/public/images/empty-state.png
web/node_modules/vue/index.js web/dist/assets/index-4f2a.js
web/src/App.vue web/src/main.ts web/src/env.d.ts
web/src/assets/base.css web/src/assets/main.scss
web/src/components/AppHeader.vue web/src/components/CustomerSubscriptionRenewalReminderDialog.vue
web/src/components/InvoiceTable.vue web/src/components/InvoiceTable.spec.ts web/src/components/icons/IconInvoice.vue web/src/components/icons/IconUser.vue
web/src/composables/useInvoices.ts web/src/composables/usePagination.ts
web/src/router/index.ts web/src/stores/customers.ts web/src/stores/invoices.ts
web/src/views/CustomersView.vue web/src/views/InvoicesView.vue web/src/views/SettingsView.vue
web/tests/e2e/checkout.spec.ts web/tests/e2e/login.spec.ts web/tests/setup.ts
`

// explorerRoot writes explorerFiles to a folder.
func explorerRoot(t testing.TB) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "storefront")
	for _, name := range strings.Fields(explorerFiles) {
		text := "x\n"
		switch name {
		case ".gitignore":
			text = "node_modules/\ndist/\n.env\n"
		case "web/src/components/InvoiceTable.vue":
			text = "<script setup lang=\"ts\">\nimport { useInvoices } from '../composables/useInvoices'\n\nconst { rows } = useInvoices()\n</script>\n\n<template>\n  <table>\n    <tr v-for=\"row in rows\" :key=\"row.id\">\n      <td>{{ row.number }}</td>\n    </tr>\n  </table>\n</template>\n"
		}
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// explorerState shows explorerRoot with a component open, folders open
// around it and some files changed.
func explorerState(t testing.TB) *State {
	t.Helper()
	s := testScannedState(t, explorerRoot(t), "web/src/components/InvoiceTable.vue")
	for _, dir := range []string{".github", ".github/workflows", "service", "service/internal", "service/internal/billing", "web", "web/public", "web/src/stores", "web/src/components/icons"} {
		s.expand(dir)
	}
	s.gitStates = s.treeStates(map[string]vcs.FileState{
		filepath.Join(s.root, "web/src/components/InvoiceTable.vue"):     vcs.FileModified,
		filepath.Join(s.root, "web/src/stores/invoices.ts"):              vcs.FileModified,
		filepath.Join(s.root, "web/src/components/icons/IconUser.vue"):   vcs.FileUntracked,
		filepath.Join(s.root, "service/internal/billing/tax.go"):         vcs.FileAdded,
		filepath.Join(s.root, "web/src/components/InvoiceTable.spec.ts"): vcs.FileAdded,
	})
	s.focus.Select(int(PaneTree))
	s.selectTreeID("web/src/components/InvoiceTable.vue")
	return s
}

func (tc treeCase) row(id string) int {
	tc.t.Helper()
	i, ok := tc.s.tree.IndexOf(id)
	if !ok {
		tc.t.Fatalf("no row %q among %v", id, rowIDs(tc.s))
	}
	return i
}

type treeCase struct {
	t  *testing.T
	d  *flatest.Driver[State]
	s  *State
	fx flatte.Effects[State]
}

func explorer(t *testing.T) treeCase {
	t.Helper()
	d, fx := launchFx(t, explorerRoot(t))
	d.State().focus.Select(int(PaneTree))
	return treeCase{t, d, d.State(), fx}
}

// launchFx is launch, with the Effects the app was started with.
func launchFx(t *testing.T, root string, options ...testOption) (*flatest.Driver[State], flatte.Effects[State]) {
	t.Helper()
	app := App(testState(t, root, options...))
	var fx flatte.Effects[State]
	capturesFx(&app, &fx)
	d := flatest.Start(app, 160)
	t.Cleanup(d.Close)
	d.Settle()
	return d, fx
}

// clickTreeRow is one click on a file of Files: it opens as it is let go.
func clickTreeRow(d *flatest.Driver[State], id string, fx flatte.Effects[State]) {
	m := pressTarget(treeRowPrefix+id, 1)
	Handle(d.State(), m, fx)
	m.Action = flatte.MouseRelease
	Handle(d.State(), m, fx)
}

func pressTarget(target string, clicks int) flatte.MouseEvent {
	return flatte.MouseEvent{Target: target, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: clicks}
}

// Folders that hold only one folder share a row, which is all of them to
// what opens, selects or folds one, and stay open when they part.
func TestFoldersWithOneFolderShareARow(t *testing.T) {
	t.Parallel()
	tc := explorer(t)
	s := tc.s
	s.expand("service")
	s.expand("service/internal")
	const chain = "service/internal/httpapi/middleware/auth"
	if row := s.tree.VisibleRows()[tc.row(chain)]; row.Label != "httpapi/middleware/auth" || row.Depth != 2 {
		t.Fatalf("joined row %+v", row)
	}
	if _, ok := s.tree.IndexOf("service/internal/httpapi"); ok {
		t.Error("a joined folder has a row of its own too")
	}
	s.reveal(chain + "/session.go")
	if s.tree.CursorID() != chain+"/session.go" {
		t.Fatalf("revealed %q", s.tree.CursorID())
	}
	s.reveal("service/internal/httpapi") // in the middle of the row
	if s.tree.CursorID() != chain {
		t.Errorf("the middle of a joined row selects %q", s.tree.CursorID())
	}
	if err := os.WriteFile(filepath.Join(s.root, "service/internal/httpapi/server.go"), []byte("package httpapi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.scan(tc.fx)
	tc.d.Settle()
	tc.row("service/internal/httpapi/server.go")
	tc.row(chain + "/session.go") // still open, now under middleware/auth
	s.settings.cfg.Files.NoJoinFolders = true
	s.rebuildTree()
	tc.row("service/internal/httpapi/middleware")
}

func TestCollapseAllExpandAndSelectOpened(t *testing.T) {
	t.Parallel()
	tc := explorer(t)
	s, d, fx := tc.s, tc.d, tc.fx
	top := len(s.tree.VisibleRows())
	s.selectTreeID("web")
	d.Send(flatte.MenuEvent{ID: mExpandFolder})
	tc.row("web/src/components/icons/IconUser.vue")
	for _, shut := range []string{"web/node_modules", "service"} { // ignored, and beside it
		if s.tree.VisibleRows()[tc.row(shut)].Expanded {
			t.Errorf("Expand opened %s", shut)
		}
	}
	openAll(t, d, "web/src/main.ts")
	s.tree.Scroll(8)
	Handle(d.State(), pressTarget(idTreeCollapse, 1), fx)
	if got := len(s.tree.VisibleRows()); got != top || s.tree.CursorID() != "web" || s.tree.Offset() != 0 {
		t.Fatalf("collapsed to %d rows (want %d), on %q, scrolled %d", got, top, s.tree.CursorID(), s.tree.Offset())
	}
	d.Send(key(flatte.KeyDown)) // another event does not open it again
	if got := len(s.tree.VisibleRows()); got != top {
		t.Fatalf("the open file opened the tree again: %d rows", got)
	}
	Handle(d.State(), pressTarget(idTreeOpened, 1), fx)
	if s.tree.CursorID() != "web/src/main.ts" || s.focused() != PaneTree {
		t.Fatalf("Select Opened File went to %q, focus %v", s.tree.CursorID(), s.focused())
	}
}

// Files follows the shown file however it came to show, and stays put when
// told to; Select Opened File works then too.
func TestFilesFollowsTheOpenFile(t *testing.T) {
	t.Parallel()
	tc := explorer(t)
	s, d, fx := tc.s, tc.d, tc.fx
	openAll(t, d, "web/src/main.ts", "service/go.mod")
	d.Send(flatte.MenuEvent{ID: mPrevTab})
	if s.tree.CursorID() != "web/src/main.ts" {
		t.Fatalf("the previous tab's file is not followed: on %q", s.tree.CursorID())
	}
	s.settings.cfg.Files.NoFollow = true
	d.Send(flatte.MenuEvent{ID: mNextTab})
	if s.currentFile().path != "service/go.mod" || s.tree.CursorID() != "web/src/main.ts" {
		t.Fatalf("showing %q, tree on %q", s.currentFile().path, s.tree.CursorID())
	}
	s.openAt(place{path: "README.md", line: 1}, fx)
	d.Settle()
	if s.tree.CursorID() != "web/src/main.ts" {
		t.Fatalf("a jump moved the tree to %q", s.tree.CursorID())
	}
	d.Send(flatte.MenuEvent{ID: mSelectOpened})
	if s.tree.CursorID() != "README.md" {
		t.Fatalf("Select Opened File went to %q", s.tree.CursorID())
	}
}

// A filter being typed leaves the tree alone, and the follow of a file shown
// meanwhile waits for the filter's end: it is not counted as done.
func TestFilesFollowsAfterItsFilterEnds(t *testing.T) {
	t.Parallel()
	tc := explorer(t)
	s, d := tc.s, tc.d
	openAll(t, d, "web/src/main.ts", "service/go.mod")
	d.Send(flatte.MenuEvent{ID: mPrevTab})
	if s.tree.CursorID() != "web/src/main.ts" {
		t.Fatalf("the tree is not on the open file: %q", s.tree.CursorID())
	}
	s.focus.Select(int(PaneTree))
	typeText(d, "/read")
	d.Settle()
	if !s.treeFind.active || s.filesTree() == &s.tree {
		t.Fatal("the filter is not showing")
	}
	d.Send(flatte.MenuEvent{ID: mNextTab})
	d.Settle()
	if s.currentFile().path != "service/go.mod" || s.filesTree() == &s.tree {
		t.Fatalf("showing %q, the filter still shows %v", s.currentFile().path, s.treeFind.active)
	}
	s.focus.Select(int(PaneTree)) // back in Files
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if s.treeFind.active {
		t.Fatal("Escape left the filter on")
	}
	if s.tree.CursorID() != "service/go.mod" || !s.expanded("service") {
		t.Fatalf("the filter's end left the tree on %q (service expanded %v), want the shown file",
			s.tree.CursorID(), s.expanded("service"))
	}
}

// Space and one click preview, Enter and two keep; Space leaves the keyboard
// in the tree. A folder's double click opens it, not opens and shuts it.
func TestTreeKeysAndClicks(t *testing.T) {
	t.Parallel()
	tc := explorer(t)
	s, d, fx := tc.s, tc.d, tc.fx
	preview := func() bool { return s.activeTabs()[s.activePane().shown].preview }
	s.selectTreeID("README.md")
	d.Send(char(' '))
	d.Settle()
	if s.currentFile().path != "README.md" || !preview() || s.focused() != PaneTree {
		t.Fatalf("Space: %q, preview %v, focus %v", s.currentFile().path, preview(), s.focused())
	}
	d.Send(key(flatte.KeyEnter))
	if preview() || s.focused() != PaneEditor {
		t.Fatalf("Enter: preview %v, focus %v", preview(), s.focused())
	}
	clickTreeRow(d, "Makefile", fx)
	d.Settle()
	if s.currentFile().path != "Makefile" || !preview() {
		t.Fatal("one click did not preview")
	}
	Handle(d.State(), pressTarget(treeRowPrefix+"Makefile", 2), fx)
	if preview() {
		t.Fatal("two clicks did not keep")
	}
	Handle(d.State(), pressTarget(treeRowPrefix+"scripts", 1), fx)
	Handle(d.State(), pressTarget(treeRowPrefix+"scripts", 2), fx)
	if !s.expanded("scripts") {
		t.Error("a double click left the folder shut")
	}
	s.selectTreeID("scripts/deploy.sh")
	d.Send(key(flatte.KeyLeft))
	if s.tree.CursorID() != "scripts" || !s.expanded("scripts") {
		t.Errorf("← on a file: on %q", s.tree.CursorID())
	}
	d.Send(key(flatte.KeyLeft))
	if s.expanded("scripts") {
		t.Error("← on an open folder did not shut it")
	}
	d.Send(key(flatte.KeyRight))
	d.Send(key(flatte.KeyRight))
	if s.tree.CursorID() != "scripts/deploy.sh" {
		t.Errorf("→ → went to %q", s.tree.CursorID())
	}
}

// The marked line leads from the top folder down to the open file, one
// folder's line at a time.
func TestTheMarkedLineLeadsToTheOpenFile(t *testing.T) {
	t.Parallel()
	s := explorerState(t)
	lit := func(id string) int {
		i, ok := s.tree.IndexOf(id)
		if !ok {
			t.Fatalf("no row %q", id)
		}
		return s.litLevel(s.tree.VisibleRows()[i])
	}
	for id, want := range map[string]int{
		"web": 0, "service/go.mod": 0,
		"web/public": 1, "web/public/robots.txt": 1, "web/src": 1, // web's line, down to src
		"web/src/components":                    2,
		"web/src/components/icons/IconUser.vue": 3,
		"web/src/components/InvoiceTable.vue":   3,
		"web/src/router":                        0, // past it
		"web/index.html":                        0,
	} {
		if got := lit(id); got != want {
			t.Errorf("%s: level %d marked, want %d", id, got, want)
		}
	}
	s.tree.Toggle("web/src/components") // the file folded away: down to its folder
	if a, b := lit("web/src/components"), lit("web/src/router"); a != 2 || b != 0 {
		t.Errorf("with the file folded away: %d and %d, want 2 and 0", a, b)
	}
}

// A changed file has its color and letter; a closed folder holding it only a
// dot after its name, an open one nothing.
func TestAChangedFoldersMarkIsQuiet(t *testing.T) {
	t.Parallel()
	s := explorerState(t)
	if got := icons(rowNode(t, s, "web")); slices.Contains(got, layout.IconDot) {
		t.Errorf("an open folder: %v", got)
	}
	s.tree.Toggle("web")
	if got := icons(rowNode(t, s, "web")); got[len(got)-1] != layout.IconDot {
		t.Errorf("a closed folder with changes: %v", got)
	}
}

func TestFileIconsCanBePlain(t *testing.T) {
	t.Parallel()
	s := explorerState(t)
	if s.fileIconColor("App.vue") != layout.ColorGreen || s.fileIconColor("a_test.go") != s.fileIconColor("a.go") {
		t.Fatal("a kind's icon lacks its hue")
	}
	s.settings.cfg.Files.Icons = config.IconsPlain
	if s.fileIconColor("App.vue") != layout.ColorDefault || s.folderIconColor() != layout.ColorDefault {
		t.Error("plain icons have a color")
	}
}

// What was open, selected and scrolled to in Files comes back.
func TestTheTreeComesBackAsItWasLeft(t *testing.T) {
	t.Parallel()
	root, dir := explorerRoot(t), withState(t)
	d, fx := launchFx(t, root, stateAt(dir))
	s := d.State()
	d.Resize(160, 20)
	openAll(t, d, "README.md")
	s.focus.Select(int(PaneTree))
	s.selectTreeID("web")
	d.Send(flatte.MenuEvent{ID: mExpandFolder})
	s.selectTreeID("web/src/App.vue")
	s.tree.Scroll(5)
	d.Settle()
	open, at, selected := rowIDs(s), s.tree.Offset(), s.tree.CursorID()
	if at == 0 {
		t.Fatal("nothing scrolled")
	}
	s.writeState(fx)
	d.Settle()
	d.Close()

	d = flatest.Start(App(testState(t, root, stateAt(dir))), 160)
	t.Cleanup(d.Close)
	d.Resize(160, 20)
	d.Settle()
	s = d.State()
	d.Send(key(flatte.KeyF12))
	if got := rowIDs(s); !slices.Equal(got, open) {
		t.Errorf("rows %v\nwant %v", got, open)
	}
	if s.tree.Offset() != at || s.tree.CursorID() != selected {
		t.Errorf("scrolled %d on %q, want %d on %q", s.tree.Offset(), s.tree.CursorID(), at, selected)
	}
}

// A frame of the tree costs what it draws, not what the project has.
func TestATreeFrameDoesNotGrowWithTheProject(t *testing.T) {
	cost := func(files int) float64 {
		root := t.TempDir()
		for i := range files {
			if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("file%05d.vue", i)), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		s := testScannedState(t, root, "file00001.vue")
		s.treeRows = 30
		s.tree.SetHeight(30)
		s.treePane(120, true)
		return testing.AllocsPerRun(5, func() { s.treePane(120, true) })
	}
	if small, large := cost(100), cost(4000); large > small*1.1 {
		t.Errorf("%v allocations with 4000 files, %v with 100", large, small)
	}
}

// view is where one is: a tab, the caret, and what of the file shows.
type view struct {
	path string
	at   buffer.Pos
	pos  viewPos
	pane int
}

func viewOf(s *State) view {
	return view{s.currentFile().path, s.currentFile().doc.Cursor(), s.activePane().viewPos, s.pane}
}

// Ten ways of going somewhere, each from a caret with the view scrolled off
// centre: Back lands on that very view, Forward undoes it.
func TestBackAndForwardLandOnTheExactView(t *testing.T) {
	t.Parallel()
	const caller = 60
	lines := func(name string) string {
		var b strings.Builder
		b.WriteString("package p\n\n")
		for i := 3; i < 200; i++ {
			switch {
			case name == "a" && i == caller:
				b.WriteString("var x = Target()\n")
			case name == "b" && i == 120:
				b.WriteString("func Target() int { return 1 } // needle\n")
			default:
				fmt.Fprintf(&b, "// %s %d\n", name, i)
			}
		}
		return b.String()
	}
	for name, goes := range map[string]func(d *flatest.Driver[State], fx flatte.Effects[State]){
		"tree click": func(d *flatest.Driver[State], fx flatte.Effects[State]) {
			clickTreeRow(d, "c.go", fx)
		},
		"definition": func(d *flatest.Driver[State], fx flatte.Effects[State]) {
			d.Send(flatte.MenuEvent{ID: mGoToDefinition})
		},
		"next tab": func(d *flatest.Driver[State], fx flatte.Effects[State]) { d.Send(flatte.MenuEvent{ID: mNextTab}) },
		"launcher": func(d *flatest.Driver[State], fx flatte.Effects[State]) {
			d.Send(flatte.MenuEvent{ID: mGoToFile})
			typeText(d, "c.go")
			d.Settle()
			d.Send(key(flatte.KeyEnter))
		},
		"line in the file": func(d *flatest.Driver[State], fx flatte.Effects[State]) {
			d.Send(flatte.MenuEvent{ID: mGoToLine})
			typeText(d, "150")
			d.Settle()
			d.Send(key(flatte.KeyEnter))
		},
		"search hit": func(d *flatest.Driver[State], fx flatte.Effects[State]) {
			d.Send(flatte.MenuEvent{ID: mSearchPane})
			typeSearch(d, "needle")
			d.Send(key(flatte.KeyEnter))
			d.Send(key(flatte.KeyDown))
			d.Send(key(flatte.KeyEnter))
		},
		"split": func(d *flatest.Driver[State], fx flatte.Effects[State]) {
			d.Send(flatte.MenuEvent{ID: mSplit})
			d.Settle()
			clickTreeRow(d, "c.go", fx)
		},
		"closed tab": func(d *flatest.Driver[State], fx flatte.Effects[State]) {
			Handle(d.State(), pressTarget(treeRowPrefix+"c.go", 2), fx)
			d.Settle()
			s := d.State()
			s.requestCloseTab(s.tabIndex("a.go"), fx)
		},
		"end of the file": func(d *flatest.Driver[State], fx flatte.Effects[State]) {
			d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModSuper})
		},
		"command line place": func(d *flatest.Driver[State], fx flatte.Effects[State]) {
			d.State().openAt(place{path: "c.go", line: 90, col: 2}, fx)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, fx := launchFx(t, restoreRoot(t, map[string]string{"a.go": lines("a"), "b.go": lines("b"), "c.go": lines("c")}))
			d.Resize(160, 40)
			s := d.State()
			openAll(t, d, "b.go", "a.go")
			for range caller - 1 {
				d.Send(key(flatte.KeyDown))
			}
			for range len("var x = T") {
				d.Send(key(flatte.KeyRight))
			}
			d.Send(flatte.MouseEvent{X: 80, Y: 10, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
			d.Send(flatte.MouseEvent{X: 80, Y: 10, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
			here := viewOf(s)
			if here.path != "a.go" || here.pos.scroll == 0 {
				t.Fatalf("starts at %+v", here)
			}
			goes(d, fx)
			d.Settle()
			there := viewOf(s)
			if there == here {
				t.Fatal("went nowhere")
			}
			for range 2 {
				Handle(s, flatte.MouseEvent{Target: idEditorBody, Button: flatte.MouseBack, Action: flatte.MousePress}, fx)
				d.Settle()
				if got := viewOf(s); got.path != here.path || got.at != here.at || got.pos != here.pos {
					t.Fatalf("Back to %+v, want %+v", got, here)
				}
				Handle(s, flatte.MouseEvent{Target: idEditorBody, Button: flatte.MouseForward, Action: flatte.MousePress}, fx)
				d.Settle()
				if got := viewOf(s); got.path != there.path || got.at != there.at || got.pos != there.pos {
					t.Fatalf("Forward to %+v, want %+v", got, there)
				}
			}
		})
	}
}

// Last Edit Location goes to where text last changed, then to the edit
// before it, and the way back is Go Back's.
func TestLastEditLocation(t *testing.T) {
	t.Parallel()
	d := launch(t, historyRoot(t))
	s := d.State()
	openAll(t, d, "a.go")
	typeText(d, "x")
	for range 30 {
		d.Send(key(flatte.KeyDown))
	}
	typeText(d, "y")
	openAll(t, d, "b.go")
	last := flatte.MenuEvent{ID: mLastEdit}
	for _, line := range []int{30, 0} {
		d.Send(last)
		d.Settle()
		if s.currentFile().path != "a.go" || s.currentFile().doc.Cursor().Line != line {
			t.Fatalf("at %q %+v, want a.go line %d", s.currentFile().path, s.currentFile().doc.Cursor(), line)
		}
	}
	d.Send(last)
	if s.notice != "No earlier edit" {
		t.Errorf("notice %q", s.notice)
	}
	d.Send(flatte.MenuEvent{ID: mGoBack})
	d.Send(flatte.MenuEvent{ID: mGoBack})
	d.Settle()
	if s.currentFile().path != "b.go" {
		t.Errorf("two steps back show %q", s.currentFile().path)
	}
}

// The header's buttons say where they lead and are off when that is
// nowhere.
func TestHistoryButtons(t *testing.T) {
	t.Parallel()
	d, fx := launchFx(t, historyRoot(t))
	s := d.State()
	button := func(i int) layout.Row { return s.historyButtons().(layout.Row).Children[i].(layout.Row) }
	openAll(t, d, "a.go")
	if button(0).Box.Interactive || button(1).Box.Interactive {
		t.Fatal("on with nowhere to go")
	}
	openAll(t, d, "b.go")
	if b := button(0); !b.Box.Interactive || !strings.HasPrefix(b.Tooltip, "Back to a.go:1") {
		t.Fatalf("Back: %+v", b.NodeBase)
	}
	clickHistory(d, fx, idGoBack)
	if b := button(1); s.currentFile().path != "a.go" || !b.Box.Interactive || !strings.HasPrefix(b.Tooltip, "Forward to b.go:1") {
		t.Fatalf("showing %q, Forward: %+v", s.currentFile().path, b.NodeBase)
	}
	clickHistory(d, fx, idGoForward)
	if s.currentFile().path != "b.go" {
		t.Fatalf("Forward showed %q", s.currentFile().path)
	}
}

// clickHistory presses and lets go of Back or Forward: which acts on the
// release, as a hold lists the places instead.
func clickHistory(d *flatest.Driver[State], fx flatte.Effects[State], button string) {
	Handle(d.State(), pressTarget(button, 1), fx)
	Handle(d.State(), flatte.MouseEvent{Target: button, Button: flatte.MouseLeft, Action: flatte.MouseRelease}, fx)
	d.Settle()
}

// Back held down, or pressed with the right button, lists where it can go:
// a row is that many steps, and a hold's release picks the row it is over.
func TestHistoryButtonsListThePlaces(t *testing.T) {
	t.Parallel()
	d, fx := launchFx(t, restoreRoot(t, map[string]string{"a.go": "a\n", "b.go": "b\n", "c.go": "c\n", "d.go": "d\n"}))
	s := d.State()
	openAll(t, d, "a.go", "b.go", "c.go", "d.go")
	release := func(target string) flatte.MouseEvent {
		return flatte.MouseEvent{Target: target, Button: flatte.MouseLeft, Action: flatte.MouseRelease}
	}
	list := func() string {
		if s.navigation == nil {
			return "closed"
		}
		var out []string
		for _, p := range s.navigation.targets {
			out = append(out, p.path)
		}
		return strings.Join(out, " ")
	}
	Handle(s, pressTarget(idGoBack, 1), fx)
	d.Advance(historyHoldDelay)
	if got := list(); got != "c.go b.go a.go" {
		t.Fatalf("held, the list is %s", got)
	}
	Handle(s, release(idGoBack), fx) // let go over the button: the list stays
	if got := list(); got != "c.go b.go a.go" || s.currentFile().path != "d.go" {
		t.Fatalf("let go: %s, showing %s", got, s.currentFile().path)
	}
	Handle(s, pressTarget(navigationRowID(1), 1), fx)
	d.Settle()
	if s.currentFile().path != "b.go" || len(s.navigationForward) != 2 {
		t.Fatalf("the second row shows %s, %d ahead", s.currentFile().path, len(s.navigationForward))
	}
	right := pressTarget(idGoForward, 1)
	right.Button = flatte.MouseRight
	Handle(s, right, fx)
	if got := list(); got != "c.go d.go" {
		t.Fatalf("a right press lists %s", got)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != "d.go" {
		t.Fatalf("Enter on the last row shows %s", s.currentFile().path)
	}
	Handle(s, pressTarget(idGoBack, 1), fx) // dragged into the list and let go there
	d.Advance(historyHoldDelay)
	Handle(s, release(navigationRowID(2)), fx)
	d.Settle()
	if s.currentFile().path != "a.go" || s.navigation != nil {
		t.Fatalf("let go over the last row: %s, list %s", s.currentFile().path, list())
	}
	Handle(s, pressTarget(idGoForward, 1), fx) // let go elsewhere: nothing
	Handle(s, release(idTabs), fx)
	d.Advance(historyHoldDelay)
	if s.currentFile().path != "a.go" || s.navigation != nil {
		t.Fatalf("a press dragged off acted: %s, list %s", s.currentFile().path, list())
	}
}

// Back and Forward are in the window's header at every width, whole, with
// the search beside them.
func TestHistoryButtonsAlwaysHaveAPlace(t *testing.T) {
	t.Parallel()
	m := windowMetrics
	for _, names := range [][]string{{"penne"}, {"a-long-workspace-name-that-goes-on"}, {"penne", "vue"}, {"penne", "a-long-workspace-name", "flatte", "smolify", "website", "infrastructure", "notes", "design-system"}} {
		sh := shellOf(t, names...)
		n := sh.natives[0]
		s := sh.windows[n.shown].s
		s.branches.info.Branch = "feature/a-branch-with-a-long-name-too"
		for cols := WindowOptions().MinWidth; cols <= 240; cols += 5 {
			w := float64(cols) * m.Column
			var sc layout.Scene
			for range 3 { // as the host settles it
				sc = layout.LayoutScene(View(s, flatte.RenderContext{Width: cols, Height: 40, Graphical: true}).Root, w, 40*m.Line, m)
				s.rects = map[string]layout.Rect{}
				for id, r := range sc.Rects {
					s.rects[id] = r.Cells(m)
				}
			}
			back, forward, search := sc.Rects[idGoBack], sc.Rects[idGoForward], sc.Rects[idGoToFile]
			if back.W < 20 || back.W != forward.W || back.X+back.W > forward.X+0.5 || forward.X+forward.W > search.X+0.5 || search.X-forward.X-forward.W > 12 || search.X+search.W > w {
				t.Fatalf("%d workspaces, %d columns: back %+v, forward %+v, search %+v", len(names), cols, back, forward, search)
			}
		}
	}
}

// A file renamed since it was left is still the way back, at the same view.
func TestBackFollowsARenamedFile(t *testing.T) {
	t.Parallel()
	d, fx := launchFx(t, historyRoot(t))
	d.Resize(160, 20)
	s := d.State()
	openAll(t, d, "a.go")
	for range 25 {
		d.Send(key(flatte.KeyDown))
	}
	d.Send(flatte.MouseEvent{X: 80, Y: 8, Button: flatte.MouseWheelUp, Action: flatte.MousePress})
	here := viewOf(s)
	Handle(s, pressTarget(treeRowPrefix+"b.go", 2), fx)
	d.Settle()
	pick(t, d, treeRowPrefix+"a.go", "Rename…")
	typeText(d, "z") // over the selected stem
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mGoBack})
	d.Settle()
	if got := viewOf(s); got.path != "z.go" || got.at != here.at || got.pos != here.pos {
		t.Fatalf("Back to %+v, want z.go at %+v", got, here)
	}
}

// A cut-off name spends its room on the name, unless its ending is what tells
// it from another or no icon does.
func TestACutOffNameKeepsOnlyAnEndingThatSaysSomething(t *testing.T) {
	t.Parallel()
	s := explorerState(t)
	for id, want := range map[string]int{
		"web/src/components/AppHeader.vue":         0,
		"web/src/components/InvoiceTable.vue":      len(".vue"),
		"web/src/components/InvoiceTable.spec.ts":  len(".spec.ts"),
		"web/src/env.d.ts":                         len(".d.ts"),
		"service/internal/billing/tax.go":          0,
		"service/internal/billing/invoice_test.go": len("_test.go"),
	} {
		if got := s.nameEnd(flatui.TreeRow{ID: id, Label: baseName(id)}, true); got != want {
			t.Errorf("%s keeps %d bytes, want %d", id, got, want)
		}
	}
	if got := s.nameEnd(flatui.TreeRow{ID: "notes.xyz", Label: "notes.xyz"}, true); got != 4 {
		t.Errorf("a kind without an icon keeps %d", got)
	}
	if got := s.nameEnd(flatui.TreeRow{ID: "a.vue", Label: "a.vue"}, false); got != 4 {
		t.Errorf("a terminal, without icons, keeps %d", got)
	}
}

// Files opens a quarter of a 1280 point window wide, as IntelliJ's does, and
// leaves a small one's editor its room.
func TestTheWindowsFilesPaneGrowsWithIt(t *testing.T) {
	t.Parallel()
	s := explorerState(t)
	s.line = 19
	for frame, want := range map[int]int{80: 24, 120: 30, 140: 30, 163: 40, 240: 40} {
		if got := s.treeWidth(frame); got != want {
			t.Errorf("in %d columns %d, want %d", frame, got, want)
		}
	}
}
