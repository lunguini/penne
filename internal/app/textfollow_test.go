package app

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/syntax"
)

// followedFile is a file followCases are tied to, at its followed line.
type followedFile struct {
	name string
	line string
	rest string // the lines after it
	mark string // begins every other line
}

var followedFiles = []followedFile{
	{name: "x.md", line: "# Here **it** is", rest: "line\n# A section of its own, so that a fold of the one before hides little", mark: "line "},
	{name: "x.go", line: "func Here() {", rest: "\tprintln()\n\tprintln()\n}", mark: "var _ = "},
}

// followCase ties one kind of thing to a line of f, and finds it again (-1:
// it is nowhere).
type followCase struct {
	tie func(s *State, f *openFile, line int)
	at  func(s *State, f *openFile) int
	// spoken: a server said it, so a tab older than the disk has none.
	spoken bool
	// in is the one file it is in ("": each).
	in string
	// unedited: only in a window that is not typed in, whose view goes
	// with its caret.
	unedited bool
}

// followCases has a case for each of lineFollowers, and for what the
// document moves itself.
var followCases = map[string]followCase{
	"caret": {unedited: true,
		tie: func(s *State, f *openFile, line int) {
			s.viewForFile(f).SetSels([]editor.Sel{{Anchor: buffer.Pos{Line: line}, Cursor: buffer.Pos{Line: line}}}, 0)
		},
		at: func(s *State, f *openFile) int { return s.viewForFile(f).Cursor().Line }},
	"folds": {in: "x.go",
		tie: func(s *State, f *openFile, line int) {
			s.viewForFile(f).SetFolds([]editor.Fold{{Start: line, End: line + 3}})
		},
		at: func(s *State, f *openFile) int {
			if folds := s.viewForFile(f).Folds(); len(folds) > 0 {
				return folds[0].Start
			}
			return -1
		}},
	"closed files": {
		tie: func(s *State, f *openFile, line int) {
			s.restore.views = map[string]restore.View{f.path: {Line: line, AnchorLine: line, Scroll: line, Closed: 1}}
		},
		at: func(s *State, f *openFile) int {
			if v := s.restore.views[f.path]; v.Line == v.AnchorLine && v.Line == v.Scroll {
				return v.Line
			}
			return -1
		}},
	"scroll": {unedited: true,
		tie: func(s *State, _ *openFile, line int) { s.activePane().viewPos = viewPos{scroll: line} },
		at:  func(s *State, _ *openFile) int { return s.activePane().scroll }},
	"colors": {in: "x.md",
		tie: func(*State, *openFile, int) {},
		at: func(_ *State, f *openFile) int {
			return firstLineOf(f, func(i int) bool { return len(f.colors.Line(i)) > 0 })
		}},
	"live Markdown": {in: "x.md",
		tie: func(*State, *openFile, int) {},
		at: func(_ *State, f *openFile) int {
			d := f.decoration()
			return firstLineOf(f, func(i int) bool { return d != nil && d.Lines[i].Level == 1 })
		}},
	"semantic tokens": {spoken: true,
		tie: func(_ *State, f *openFile, line int) {
			f.tokens = semanticTokens{lines: map[int][]syntax.Span{line: {{End: 1}}}, covered: [][2]int{{line, line + 1}}}
		},
		at: func(_ *State, f *openFile) int {
			at := firstLineOf(f, func(i int) bool { return len(f.tokens.line(i)) > 0 })
			if len(f.tokens.covered) != 1 || f.tokens.covered[0] != [2]int{at, at + 1} {
				return -1
			}
			return at
		}},
	"problems": {spoken: true,
		tie: func(_ *State, f *openFile, line int) { f.diagnostics.items = []diagnostic{{line: line}} },
		at: func(_ *State, f *openFile) int {
			return firstLineOf(f, func(i int) bool { return len(f.diagnostics.line(i)) > 0 })
		}},
	"inlay hints": {spoken: true,
		tie: func(_ *State, f *openFile, line int) {
			f.inlays.lines = map[int]inlayLine{line: {text: f.doc.Line(line), hints: []inlayHint{{label: "x"}}}}
		},
		at: func(_ *State, f *openFile) int {
			return firstLineOf(f, func(i int) bool { return len(f.inlays.lines[i].hints) > 0 })
		}},
	"swatches": {spoken: true,
		tie: func(_ *State, f *openFile, line int) {
			f.extras.colors.lines = map[int]inlayLine{line: {text: f.doc.Line(line), hints: []inlayHint{{label: swatchMark}}}}
		},
		at: func(_ *State, f *openFile) int {
			return firstLineOf(f, func(i int) bool { return len(f.extras.colors.lines[i].hints) > 0 })
		}},
	"blame": {
		tie: func(_ *State, f *openFile, line int) {
			f.blame.lines = slices.Repeat([]int{-1}, f.doc.Lines())
			f.blame.lines[line] = 7
		},
		at: func(_ *State, f *openFile) int {
			if len(f.blame.lines) != f.doc.Lines() {
				return -1
			}
			return slices.Index(f.blame.lines, 7)
		}},
	"fold ranges": {in: "x.go",
		tie: func(_ *State, f *openFile, line int) { f.structure.folds = []editor.Fold{{Start: line, End: line + 3}} },
		at: func(_ *State, f *openFile) int {
			if len(f.structure.folds) == 0 {
				return -1
			}
			return f.structure.folds[0].Start
		}},
	"symbols": {in: "x.go",
		tie: func(_ *State, f *openFile, line int) {
			f.structure.symbols = []symbols.Symbol{{Name: "Here", Line: line, EndLine: line}}
			f.structure.scopes = buildScopes(f.structure.symbols)
		},
		at: func(_ *State, f *openFile) int {
			for i, sym := range f.structure.symbols {
				if sym.Name == "Here" && f.structure.scopes.syms[i] == sym {
					return sym.Line
				}
			}
			return -1
		}},
	"change markers": { // HEAD has not the line
		tie: func(*State, *openFile, int) {},
		at: func(_ *State, f *openFile) int {
			for _, c := range f.marks.changes {
				if c.A0 == 60 && c.Added() {
					return c.B0
				}
			}
			return -1
		}},
	"Go Back": {
		tie: func(s *State, f *openFile, line int) { s.navigationBack = []place{{path: f.path, line: line + 1}} },
		at:  func(s *State, _ *openFile) int { return s.navigationBack[0].line - 1 }},
	"bookmarks": {
		tie: func(s *State, f *openFile, line int) { s.bookmarks = []restore.Bookmark{{Path: f.path, Line: line}} },
		at:  func(s *State, _ *openFile) int { return s.bookmarks[0].Line }},
	"search results": {
		tie: func(s *State, f *openFile, line int) {
			p := buffer.Pos{Line: line}
			s.search.rows = []searchRow{{kind: searchHit, path: f.path, hit: search.Hit{Match: editor.Match{From: p, To: p}}}}
		},
		at: func(s *State, _ *openFile) int { return s.search.rows[0].hit.Match.To.Line }},
	"find matches": {
		tie: func(s *State, _ *openFile, _ int) {
			s.find.open, s.find.query.Value = true, "Here"
			s.syncFind(false)
		},
		at: func(s *State, _ *openFile) int {
			if len(s.find.matches) != 1 {
				return -1
			}
			return s.find.matches[0].From.Line
		}},
}

func firstLineOf(f *openFile, is func(i int) bool) int {
	for i := range f.doc.Lines() {
		if is(i) {
			return i
		}
	}
	return -1
}

func TestEveryLineFollowerHasACase(t *testing.T) {
	t.Parallel()
	own := map[string]bool{"caret": true, "folds": true} // the document's
	// What a window holds of an open file alone; anything else says how it
	// follows a closed one (lineFollower.closed).
	shown := map[string]string{
		"change markers": "the open file's, gone with it",
		"find matches":   "of the file shown",
		"scroll":         "of the panes that show it",
	}
	for _, fo := range lineFollowers {
		if fo.window != nil && (fo.closed.move == nil || fo.closed.in == nil) != (shown[fo.name] != "") {
			t.Errorf("%q: how does it follow a file that is not open?", fo.name)
		}
		if _, ok := followCases[fo.name]; !ok {
			t.Errorf("no case for %q", fo.name)
		}
		own[fo.name] = true
	}
	for name := range followCases {
		if !own[name] {
			t.Errorf("%q does not follow", name)
		}
	}
}

// Every kind of thing tied to a line is found on it again, in the window
// changed and in another, whatever changed the text above and below it.
func TestEverythingFollowsItsLine(t *testing.T) {
	for i := range 2 * len(followedFiles) {
		file, mode := followedFiles[i/2], []string{config.DiskChangesFollow, "ask"}[i%2]
		t.Run(file.name+" "+mode, func(t *testing.T) {
			t.Parallel()
			var head, now []string
			for i := range 120 {
				head = append(head, file.mark+strconv.Itoa(i))
				if now = append(now, head[i]); i == 59 {
					now = append(now, file.line)
				}
				if i == 62 {
					now, head = append(now, file.rest), append(head, file.rest)
				}
			}
			head[0], now[0] = "package a", "package a"
			name := "sub/" + file.name
			root := commitRepo(t, map[string]string{name: strings.Join(head, "\n") + "\n"}, map[string]string{name: strings.Join(now, "\n") + "\n"})
			settings := filepath.Join(t.TempDir(), "settings.json")
			writeSettings(t, settings, `{"editor":{"diskChanges":"`+strings.TrimSuffix(mode, "ask")+`"}}`)
			d, sh := launchShell(t, root, stateOff(), settingsAt(settings))
			openFolderIn(t, d, filepath.Join(root, "sub"))
			first, second := sh.windows[""], sh.windows[sh.order()[1]]
			openIn(t, d, first, name)
			openIn(t, d, second, file.name)
			focusWindow(d, first)
			f := first.s.currentFile().openFile
			marked := func() bool { // compared with HEAD, in both windows
				for _, w := range []*shellWindow{first, second} {
					if m := &w.s.currentFile().marks; !m.known || !m.asked || m.version != f.doc.Version() || len(m.changes) == 0 {
						return false
					}
				}
				return true
			}
			here := func() int { return firstLineOf(f, func(i int) bool { return f.doc.Line(i) == file.line }) }
			write := func(edit func([]string) []string) {
				t.Helper()
				lines := edit(f.doc.Text().LinesRange(nil, 0, f.doc.Lines()))
				if err := os.WriteFile(filepath.Join(root, name), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				d.Advance(checkEvery)
				d.Settle()
				if mode == "ask" {
					if !f.stale() {
						t.Fatal("not stale")
					}
					first.s.diskClick(idDiskUse, first.fx)
					d.Settle()
				}
				if f.disk != nil || f.doc.Dirty() {
					t.Fatal("the disk's version does not show")
				}
			}
			both := func(run func(v *editor.View)) { // carets above and below the line
				v := first.s.viewForFile(f)
				v.SetSels([]editor.Sel{{Anchor: buffer.Pos{Line: 3}, Cursor: buffer.Pos{Line: 3}}, {Anchor: buffer.Pos{Line: 100}, Cursor: buffer.Pos{Line: 100}}}, 0)
				run(v)
			}
			for _, step := range []struct {
				name string
				disk bool
				run  func()
			}{
				{"changed on disk", true, func() {
					write(func(l []string) []string {
						l[110] = file.mark + "changed"
						return slices.Concat(l[:1], []string{file.mark + "new1", file.mark + "new2", file.mark + "new3"}, l[1:])
					})
				}},
				{"removed on disk", true, func() {
					write(func(l []string) []string { return slices.Concat(l[:1], l[3:len(l)-9]) })
				}},
				{"typed", false, func() { both(func(*editor.View) { d.Send(key(flatte.KeyEnter)) }) }},
				{"undone", false, func() { d.Send(cmdKey('z')) }},
				{"redone", false, func() {
					d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'z', Mod: flatte.ModCtrl | flatte.ModShift})
				}},
				{"refactored", false, func() {
					first.s.replaceInFile(f, []editor.Replacement{
						{From: buffer.Pos{Line: 5}, To: buffer.Pos{Line: 7}, Text: file.mark + "one\n"},
						{From: buffer.Pos{Line: 90}, To: buffer.Pos{Line: 90}, Text: file.mark + "two\n"},
					}, first.fx)
				}},
				{"undone in the other window", false, func() {
					focusWindow(d, second)
					d.Send(cmdKey('z'))
					focusWindow(d, first)
				}},
			} {
				d.Settle()
				for range 200 {
					if !marked() {
						d.Advance(changePause)
					}
				}
				waitForShell(t, d, "the comparison with HEAD", func(*Shell) bool { return marked() })
				from, version := here(), f.doc.Version()
				for _, w := range []*shellWindow{first, second} {
					for _, c := range followCases {
						c.tie(w.s, w.s.currentFile().openFile, from)
					}
				}
				step.run()
				d.Settle()
				if f.doc.Version() == version || here() == from {
					t.Fatalf("%s: nothing changed above the line", step.name)
				}
				for i, w := range []*shellWindow{first, second} {
					for name, c := range followCases {
						if c.in != "" && c.in != file.name || c.unedited && !step.disk && i == 0 || c.unedited && step.name == "undone in the other window" || c.spoken && step.disk && mode == "ask" {
							continue
						}
						if at := c.at(w.s, w.s.currentFile().openFile); at != here() {
							t.Errorf("%s, window %d: %s on line %d went to %d, not %d", step.name, i+1, name, from, at, here())
						}
					}
				}
			}
		})
	}
}

// linesHeld are the fields of the app's state that hold a line, or a text's
// lines, and why each is right when the text changes: a follower's name, or
// what else keeps it so.
var linesHeld = map[string]string{
	"app.viewPos.scroll":               "scroll",
	"app.changeMarks.text":             "change markers",
	"app.diagnostic.line":              "problems",
	"app.fileBlame.lines":              "blame",
	"app.structureCache.folds":         "fold ranges",
	"symbols.Symbol.Line":              "symbols",
	"symbols.Symbol.EndLine":           "symbols",
	"search.Hit.Match":                 "search results",
	"app.heldClip.was":                 "a text as it was when compared: from and to are places in it, and it never changes",
	"app.heldClip.from":                "a place in heldClip.was",
	"app.heldClip.to":                  "a place in heldClip.was",
	"app.servedHunks.disk":             "search results",
	"app.findState.matches":            "find matches",
	"app.place.line":                   "Go Back",
	"restore.Bookmark.Line":            "bookmarks",
	"restore.View.Line":                "closed files",
	"restore.View.AnchorLine":          "closed files",
	"anchor.Place.Line":                "a comment's anchor finds its lines by their text",
	"anchor.Span.Line":                 "a comment's anchor finds its lines by their text",
	"app.draft.text":                   "a comment's anchor finds its lines by their text",
	"app.blameHover.line":              "under the pointer: gone when it moves",
	"app.codeHover.pos":                "under the pointer: gone when it moves",
	"app.diagnosticHoverState.line":    "under the pointer: gone when it moves",
	"app.diagnosticHoverState.anchor":  "under the pointer: gone when it moves",
	"app.columnDrag.from":              "under the pointer: gone when it moves",
	"app.tagLink.at":                   "of the text at its version only",
	"app.tagLink.end":                  "of the text at its version only",
	"app.codeLink.line":                "of the text at its version only",
	"app.namePlace.line":               "of the text at its version only",
	"app.completion.asked":             "closes when the caret leaves its word",
	"app.completion.start":             "closes when the caret leaves its word",
	"app.docInfo.caret":                "closes when the text changes",
	"app.quickFix.caret":               "closes when the text changes",
	"app.prompt.name":                  "closes when the text changes",
	"app.navigationPopup.anchor":       "a popover, closed by going on",
	"app.navigationTarget.line":        "a popover, closed by going on",
	"app.hierarchyPopup.anchor":        "a popover, closed by going on",
	"app.hierarchyNode.at":             "a popover, closed by going on",
	"app.quickEntry.line":              "a popover, closed by going on",
	"app.renamePreviewOccurrence.line": "refused for another version of the text",
	"app.renamePreviewOccurrence.from": "refused for another version of the text",
	"app.renamePreviewOccurrence.to":   "refused for another version of the text",
	"app.textEdit.from":                "refused for another version of the text",
	"app.textEdit.to":                  "refused for another version of the text",
	"app.diffJump.line":                "rows of a diff, made anew with it",
	"app.changedFile.before":           "a text of its own",
	"app.changedFile.after":            "a text of its own",
	"app.diskChange.text":              "a text of its own",
	"app.fileDoc.lspDisk":              "a text of its own",
	"app.foldMarkAt.line":              "under the pointer: gone when it moves",
	"app.findPreview.text":             "the file at a version, made anew for another (followFindPreview)",
	"app.previewHit.line":              "the picked hit's, checked against the text (findPreview.shows)",
	"app.previewHit.match":             "the picked hit's, checked against the text (findPreview.shows)",
	"app.quickPreview.scroll":          "a popover, closed by going on",
	"app.mdDiagram.errLine":            "a line of the diagram's own source",
	"search.File.Text":                 "a text of its own",
	"app.crumbRow.line":                "made anew as it opens",
}

// A new field that holds a line has to say here how it follows its text.
func TestNoFieldThatHoldsALineIsForgotten(t *testing.T) {
	t.Parallel()
	positions := []string{"buffer.Pos", "buffer.Text", "editor.Match", "editor.Fold", "lsp.Range"}
	found, seen := map[string]bool{}, map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(ty reflect.Type) {
		if seen[ty] {
			return
		}
		seen[ty] = true
		switch ty.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			walk(ty.Elem())
		case reflect.Map:
			walk(ty.Key())
			walk(ty.Elem())
		case reflect.Struct:
			pkg, ours := strings.CutPrefix(ty.PkgPath(), "github.com/lunguini/penne/internal/")
			if !ours {
				return
			}
			for i := range ty.NumField() {
				f := ty.Field(i)
				walk(f.Type)
				of := f.Type
				for of.Kind() == reflect.Pointer || of.Kind() == reflect.Slice {
					of = of.Elem()
				}
				name := strings.ToLower(f.Name)
				holds := slices.Contains(positions, of.String()) || of.Kind() == reflect.Int && (strings.HasSuffix(name, "line") || f.Name == "scroll" || f.Name == "lines" && f.Type.Kind() == reflect.Slice)
				if holds && slices.Contains([]string{"app", "restore", "search", "symbols", "anchor"}, pkg) {
					found[ty.String()+"."+f.Name] = true
				}
			}
		}
	}
	walk(reflect.TypeFor[State]())
	for name := range found {
		if linesHeld[name] == "" {
			t.Errorf("%s holds a line: say in linesHeld how it follows the text (a new row of lineFollowers?)", name)
		}
	}
	for name := range linesHeld {
		if !found[name] {
			t.Errorf("%s is gone: take it out of linesHeld", name)
		}
	}
}

// What a window holds of a file it does not have open is on its line again
// after Penne changed the file there, and after Undo.
func TestEverythingFollowsItsLineInAClosedFile(t *testing.T) {
	t.Parallel()
	for _, fo := range lineFollowers {
		if fo.closed.move == nil {
			continue
		}
		t.Run(fo.name, func(t *testing.T) {
			t.Parallel()
			text := "one\ntwo\nthree\n"
			root := restoreRoot(t, map[string]string{"a.txt": text, "b.txt": text})
			d := launch(t, root)
			openAll(t, d, "a.txt")
			s, c, b := d.State(), followCases[fo.name], loadingFile("b.txt")
			c.tie(s, b, 2)
			e := insertEdit(s, "a.txt", 0, "new\nlines\n")
			e.Files = append(e.Files, insertEdit(s, "b.txt", 0, "new\nlines\n").Files...)
			s.applyWorkspaceEdit(e, editBase{label: "Fix"}, firstFx(s), func(_ *State, ok bool, reason string) {
				if !ok {
					t.Error(reason)
				}
			})
			d.Settle()
			if at := c.at(s, b); at != 4 {
				t.Errorf("on line %d, not 4", at)
			}
			d.Send(flatte.MenuEvent{ID: mUndo})
			answerUndo(t, d, 0)
			if at := c.at(s, b); at != 2 {
				t.Errorf("after Undo on line %d, not 2", at)
			}
		})
	}
}
