package app

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/restore"
)

// marksRoot is a repository whose a.txt has line 5 changed, two lines
// added after 10 and lines 20 and 21 deleted, of 40.
func marksRoot(t *testing.T) string {
	t.Helper()
	was := strings.Split(numbered(40, nil), "\n")
	now := slices.Clone(was)
	now[4] = "five"
	now = slices.Delete(now, 19, 21)
	now = slices.Insert(now, 10, "new a", "new b")
	return commitRepo(t, map[string]string{"a.txt": strings.Join(was, "\n"), "b.txt": "b\n"}, map[string]string{"a.txt": strings.Join(now, "\n")})
}

// openMarked opens path and waits for its comparison with HEAD.
func openMarked(t *testing.T, d *flatest.Driver[State], path string) *openFile {
	t.Helper()
	openAll(t, d, path)
	s := d.State()
	f := s.currentFile().openFile
	waitFor(t, d, "the comparison with HEAD", func(*State) bool { return f.marks.known && f.marks.asked })
	s.focus.Select(int(PaneEditor))
	return f
}

// markedLines are the lines the frame marks, from 1, each with its marker.
func markedLines(d *flatest.Driver[State]) string {
	var out []string
	for _, row := range strings.Split(frameText(d.Frame()), "\n") {
		for _, m := range []string{addedMark, changedMark, deletedMark, deletedEnd} {
			if before, _, ok := strings.Cut(row, m); ok {
				words := strings.Fields(before)
				out = append(out, m+strings.Trim(words[len(words)-1], "│"))
			}
		}
	}
	return strings.Join(out, " ")
}

const marksShown = "╹5 ┃11 ┃12 ▔22"

func TestGutterMarksChanges(t *testing.T) {
	t.Parallel()
	d := launch(t, marksRoot(t))
	d.Resize(120, 50)
	f := openMarked(t, d, "a.txt")
	if got := markedLines(d); got != marksShown {
		t.Fatalf("marks %q, want %q\n%s", got, marksShown, frameText(d.Frame()))
	}
	var tips []string
	for _, n := range d.State().paneView(d.State().pane).changeNodes(true) {
		tips = append(tips, n.(layout.Col).Tooltip)
	}
	if want := []string{"Changed line 5", "Added lines 11–12", "2 lines deleted here"}; !slices.Equal(tips, want) {
		t.Fatalf("names %q, want %q", tips, want)
	}

	// They follow typing at once, before any comparison.
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 0, Col: 6}, false)
	d.Send(key(flatte.KeyEnter))
	typeText(d, "top")
	if got, want := markedLines(d), "┃2 ╹6 ┃12 ┃13 ▔23"; got != want {
		t.Fatalf("after typing %q, want %q", got, want)
	}
	d.Advance(changePause + 1)
	waitFor(t, d, "a comparison", func(*State) bool { return !f.marks.wait.waiting() })
	if got, want := markedLines(d), "┃2 ╹6 ┃12 ┃13 ▔23"; got != want {
		t.Fatalf("after the comparison %q, want %q", got, want)
	}
	for range 4 {
		d.Send(cmdKey('z'))
	}
	if got := markedLines(d); got != marksShown {
		t.Fatalf("undone %q, want %q", got, marksShown)
	}
	// Typing a line back to what it was takes its mark away.
	s.currentFile().doc.Select(buffer.Pos{Line: 4}, buffer.Pos{Line: 4, Col: 4})
	typeText(d, "line 5")
	if got, want := markedLines(d), "┃11 ┃12 ▔22"; got != want {
		t.Fatalf("line 5 back %q, want %q", got, want)
	}
}

// Moving the changes with each edit gives a script that is right for the
// text, and the same marks as a comparison when the lines are distinct.
func TestChangesFollowRandomEdits(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	for round := range 200 {
		base := strings.Split(numbered(30, nil), "\n")
		text := buffer.New(base)
		m := changeMarks{base: base, text: text}
		for step := range 30 {
			from := r.IntN(text.Lines())
			to := min(from+r.IntN(4), text.Lines()-1)
			var repl []string
			for i := range r.IntN(4) {
				if r.IntN(2) == 0 {
					repl = append(repl, base[r.IntN(len(base))])
				} else {
					repl = append(repl, fmt.Sprintf("new %d.%d.%d", round, step, i))
				}
			}
			was := text.LinesRange(nil, 0, text.Lines())
			now := slices.Concat(was[:from], repl, was[to:])
			if len(now) == 0 {
				continue
			}
			next := text.WithLines(now)
			m.edit(editor.HunksBetween(text, next), next)
			text = next
			// Applied to HEAD's lines, the changes give the text.
			var got []string
			a := 0
			for i, c := range m.changes {
				if c.A0 < a || c.A0 == c.A1 && c.B0 == c.B1 || i > 0 && c.B0 <= m.changes[i-1].B1 && c.A0 <= m.changes[i-1].A1 {
					t.Fatalf("round %d step %d: changes %v", round, step, m.changes)
				}
				got = append(append(got, base[a:c.A0]...), now[c.B0:c.B1]...)
				a = c.A1
			}
			if got = append(got, base[a:]...); !slices.Equal(got, now) {
				t.Fatalf("round %d step %d: %v\ngives %q\nnot   %q", round, step, m.changes, got, now)
			}
		}
	}
}

func TestStepBetweenChangesInTheEditor(t *testing.T) {
	t.Parallel()
	d := launch(t, marksRoot(t))
	d.Resize(120, 16)
	openMarked(t, d, "a.txt")
	s := d.State()
	at := func(line int, notice string) {
		t.Helper()
		if c := s.currentFile().doc.Cursor(); c.Line != line-1 || !strings.Contains(s.notice, notice) || notice == "" && s.notice != "" {
			t.Fatalf("caret %+v, notice %q; want line %d, %q", c, s.notice, line, notice)
		}
		if _, ok := s.paneView(s.pane).lineRow(line - 1); !ok {
			t.Fatalf("line %d is out of view", line)
		}
	}
	prev := flatte.KeyEvent{Key: flatte.KeyF7, Mod: flatte.ModShift}
	for _, line := range []int{5, 11, 22} {
		d.Send(nextChange)
		at(line, "")
	}
	d.Send(nextChange)
	at(22, "No more changes below")
	d.Send(cmdKey('[')) // Go Back
	d.Settle()
	at(11, "")
	d.Send(prev)
	at(5, "")
	d.Send(prev)
	at(5, "No more changes above")

	openMarked(t, d, "b.txt")
	d.Send(nextChange)
	at(1, "No changes since the last commit")
}

func TestChangePopover(t *testing.T) {
	t.Parallel()
	d := launch(t, marksRoot(t))
	d.Resize(120, 50)
	f := openMarked(t, d, "a.txt")
	s := d.State()
	was := f.doc.Text().String()
	clickTarget(t, d, idMarkPrefix+"0")
	if text := frameText(d.Frame()); s.activeOverlay() != overlayPeek || !strings.Contains(text, "Changed since the last commit") || strings.Count(text, "line 5 ") != 1 {
		t.Fatalf("no popover with the old line:\n%s", text)
	}
	clickTarget(t, d, idPeekNext)
	if text := frameText(d.Frame()); !strings.Contains(text, "Added since") || strings.Contains(text, "Copy") || s.currentFile().doc.Cursor().Line != 10 {
		t.Fatalf("the next change's popover:\n%s", text)
	}
	d.Send(nextChange)
	if text := frameText(d.Frame()); !strings.Contains(text, "Deleted since") || !strings.Contains(text, "line 20") || !strings.Contains(text, "line 21") {
		t.Fatalf("the deletion's popover:\n%s", text)
	}
	d.Send(nextChange)
	if !strings.Contains(s.notice, "No more changes below") || s.activeOverlay() != overlayPeek {
		t.Fatalf("past the last: notice %q", s.notice)
	}
	clickTarget(t, d, idPeekRevert)
	if got := markedLines(d); got != "╹5 ┃11 ┃12" || s.activeOverlay() != overlayNone {
		t.Fatalf("after Revert %q", got)
	}
	d.Send(cmdKey('z')) // one step
	if f.doc.Text().String() != was || markedLines(d) != marksShown {
		t.Fatalf("undo left %q", markedLines(d))
	}

	// By keyboard: the change at the caret, Tab and Enter; a letter closes
	// it and is typed.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 11, Col: 0}, false)
	peek := flatte.KeyEvent{Key: flatte.KeyF7, Mod: flatte.ModAlt | flatte.ModShift}
	d.Send(peek)
	if s.peek.focus != idPeekRevert {
		t.Fatalf("Peek Change: focus %q", s.peek.focus)
	}
	d.Send(key(flatte.KeyTab))
	if s.peek.focus != idPeekDiff {
		t.Fatalf("Tab: focus %q", s.peek.focus)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift})
	d.Send(key(flatte.KeyEnter))
	if got := markedLines(d); got != "╹5 ▔20" {
		t.Fatalf("after reverting the added lines %q", got)
	}
	d.Send(cmdKey('z'))
	d.Send(peek)
	d.Send(char('x'))
	if s.activeOverlay() != overlayNone || !strings.HasPrefix(f.doc.Line(11), "x") {
		t.Fatalf("typing over the popover: line %q", f.doc.Line(11))
	}
	d.Send(cmdKey('z'))
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4}, false)
	d.Send(cmdKey('z', flatte.ModAlt)) // Revert Change
	if got := markedLines(d); got != "┃11 ┃12 ▔22" {
		t.Fatalf("Revert Change left %q", got)
	}
	d.Send(cmdKey('z', flatte.ModAlt))
	if !strings.Contains(s.notice, "No change here") {
		t.Fatalf("no change at the caret: notice %q", s.notice)
	}

	// Show Diff lands on it.
	clickTarget(t, d, idMarkPrefix+"1")
	clickTarget(t, d, idPeekDiff)
	waitFor(t, d, "the diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed })
	if dv := s.shownDiff(); dv.path != "a.txt" || dv.rev != "HEAD" || !strings.Contains(frameText(d.Frame()), "line 21") {
		t.Fatalf("Show Diff:\n%s", frameText(d.Frame()))
	}
}

func TestRevertAtTheFilesEnds(t *testing.T) {
	t.Parallel()
	for name, c := range map[string][2]string{
		"last lines deleted":  {"a\nb\nc\nd\n", "a\nb\n"},
		"last lines added":    {"a\nb\n", "a\nb\nc\nd\n"},
		"first lines deleted": {"a\nb\nc\n", "c\n"},
		"first lines added":   {"c\n", "a\nb\nc\n"},
		"all changed":         {"a\nb\n", "x\ny\nz\n"},
		"CRLF":                {"a\r\nb\r\nc\r\n", "a\r\nc\r\n"},
		"no final newline":    {"a\nb\nc", "a"},
		"emptied":             {"a\nb\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := launch(t, commitRepo(t, map[string]string{"a.txt": c[0]}, map[string]string{"a.txt": c[1]}))
			f := openMarked(t, d, "a.txt")
			if len(f.marks.changes) != 1 {
				t.Fatalf("changes %v", f.marks.changes)
			}
			if markedLines(d) == "" {
				t.Fatalf("nothing marked:\n%s", frameText(d.Frame()))
			}
			d.Send(nextChange)
			d.Send(cmdKey('z', flatte.ModAlt))
			if got, want := f.doc.Text().Lines(), strings.Count(strings.TrimSuffix(c[0], "\n"), "\n")+1; got != want || len(f.marks.changes) != 0 {
				t.Fatalf("reverted to %q, changes %v", f.doc.Text().FileString(), f.marks.changes)
			}
			if strings.Contains(c[0], "\r") != strings.Contains(f.doc.Text().FileString(), "\r") {
				t.Fatalf("line endings: %q", f.doc.Text().FileString())
			}
		})
	}
}

// What git cannot compare is not marked, and the step says why.
func TestNothingToMark(t *testing.T) {
	t.Parallel()
	look := func(t *testing.T, root, path, why string) {
		t.Helper()
		d := launch(t, root)
		f := openMarked(t, d, path)
		if got := markedLines(d); got != "" || len(f.marks.changes) != 0 {
			t.Fatalf("marked %q", got)
		}
		typeText(d, "x")
		if len(f.marks.changes) != 0 {
			t.Fatalf("marked after typing: %v", f.marks.changes)
		}
		d.Send(nextChange)
		if !strings.Contains(d.State().notice, why) {
			t.Fatalf("notice %q, want %q", d.State().notice, why)
		}
	}
	const absent = "does not have this file"
	t.Run("untracked", func(t *testing.T) {
		t.Parallel()
		look(t, commitRepo(t, map[string]string{"a.txt": "a\n"}, map[string]string{"n.txt": "n\n"}), "n.txt", absent)
	})
	t.Run("staged", func(t *testing.T) {
		t.Parallel()
		root := commitRepo(t, map[string]string{"a.txt": "a\n"}, map[string]string{"n.txt": "n\n"})
		gitIn(t, root, "add", ".")
		look(t, root, "n.txt", absent)
	})
	t.Run("no commit", func(t *testing.T) {
		t.Parallel()
		root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
		if err := exec.Command("git", "init", "-q", root).Run(); err != nil {
			t.Skip("no git")
		}
		look(t, root, "a.txt", absent)
	})
	t.Run("no repository", func(t *testing.T) {
		t.Parallel()
		look(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}), "a.txt", "Not in a git repository")
	})
	t.Run("binary in HEAD", func(t *testing.T) {
		t.Parallel()
		look(t, commitRepo(t, map[string]string{"a.txt": "a\x00b\n"}, map[string]string{"a.txt": "text\n"}), "a.txt", "cannot be compared")
	})
}

// Only the text counts: other line endings, a final newline gone.
func TestEndingsAreNotMarked(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "a\nb\n", "b.txt": "a\nb\n", "e.txt": ""}, map[string]string{"a.txt": "a\r\nb\r\n", "b.txt": "a\nb"})
	d := launch(t, root)
	for _, path := range []string{"a.txt", "b.txt", "e.txt"} {
		if f := openMarked(t, d, path); len(f.marks.changes) != 0 || f.marks.why != "" {
			t.Errorf("%s: %v, %q", path, f.marks.changes, f.marks.why)
		}
	}
}

// A commit, a save and a change on disk are followed.
func TestChangesFollowGitAndTheDisk(t *testing.T) {
	t.Parallel()
	root := marksRoot(t)
	d, do := placesDoing(t, root)
	f := openMarked(t, d, "a.txt")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(numbered(40, map[int]string{3: "three"})), 0o644); err != nil {
		t.Fatal(err)
	}
	do(func(s *State, fx flatte.Effects[State]) { s.useDisk(f, nil, fx) })
	waitFor(t, d, "the disk's text", func(*State) bool { return f.doc.Line(2) == "three" && f.marks.asked })
	waitFor(t, d, "its marks", func(*State) bool { return markedLines(d) == "╹3" })
	if out, err := exec.Command("git", "-C", root, "commit", "-qam", "three").CombinedOutput(); err != nil {
		t.Fatalf("commit: %v %s", err, out)
	}
	do(func(s *State, fx flatte.Effects[State]) { s.reblame(s.root, fx) }) // HEAD moved
	waitFor(t, d, "the marks gone", func(*State) bool { return markedLines(d) == "" })
	typeText(d, "x")
	d.Send(flatte.MenuEvent{ID: mSave})
	waitFor(t, d, "the save", func(*State) bool { return !f.saving && !f.doc.Dirty() && f.marks.known })
	if got := markedLines(d); got != "╹1" {
		t.Fatalf("after the save %q", got)
	}
}

// The markers stay beside the fold chevron, the bookmark, the problem mark,
// with blame and soft wrap on, without line numbers, and a fold shows that
// it hides changes.
func TestMarksBesideTheGuttersOthers(t *testing.T) {
	t.Parallel()
	src := "package a\n\nfunc f() {\n\tprintln(1)\n\tprintln(2)\n}\n\n// " + strings.Repeat("long ", 40) + "\nvar x = 1\n"
	now := strings.Replace(strings.Replace(src, "println(2)", "println(3)", 1), "// long", "// Long", 1)
	d := launch(t, commitRepo(t, map[string]string{"a.go": src}, map[string]string{"a.go": now}))
	d.Resize(120, 40)
	f := openMarked(t, d, "a.go")
	s := d.State()
	if got := markedLines(d); got != "╹5 ╹8" {
		t.Fatalf("marks %q", got)
	}
	s.toggleBookmark()
	d.Send(flatte.MenuEvent{ID: mAnnotate})
	waitFor(t, d, "the blame", func(*State) bool { return len(f.blame.lines) > 0 })
	if got := markedLines(d); got != "╹5 ╹8" {
		t.Fatalf("with blame %q\n%s", got, frameText(d.Frame()))
	}
	d.Send(flatte.MenuEvent{ID: mAnnotate})
	d.Send(flatte.MenuEvent{ID: mSoftWrap})
	if n := strings.Count(frameText(d.Frame()), changedMark); n < 3 {
		t.Fatalf("a wrapped line is marked on %d rows in all:\n%s", n, frameText(d.Frame()))
	}
	d.Send(flatte.MenuEvent{ID: mSoftWrap})
	s.currentFile().doc.ToggleFold(editor.Fold{Start: 2, End: 5})
	d.Settle()
	if text := frameText(d.Frame()); !strings.Contains(text, "3 ▸"+changedMark) || markedLines(d) == "" {
		t.Fatalf("the fold hides its change:\n%s", text)
	}
	clickTarget(t, d, idMarkPrefix+"0") // the marker's cell, not the chevron
	if s.activeOverlay() != overlayPeek || len(s.currentFile().doc.Folds()) != 1 {
		t.Fatal("a press on the fold's marker did not open it")
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(nextChange)
	if s.currentFile().doc.Cursor().Line != 4 || len(s.currentFile().doc.Folds()) != 0 {
		t.Fatalf("into the fold: caret %+v, folds %v", s.currentFile().doc.Cursor(), s.currentFile().doc.Folds())
	}
	s.settings.cfg.Editor.HideLineNumbers = true
	d.Send(flatte.LeaveEvent{})
	if text := frameText(d.Frame()); strings.Count(text, "  "+changedMark) < 2 {
		t.Fatalf("without line numbers:\n%s", text)
	}
}

// The wheel over a marker scrolls the code.
func TestWheelOverAMark(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": numbered(200, nil)}, map[string]string{"a.txt": numbered(200, map[int]string{3: "three"})})
	d := launch(t, root)
	openMarked(t, d, "a.txt")
	r := frameLayout(d).Rects[idMarkPrefix+"0"]
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	if d.State().currentFile().scroll == 0 {
		t.Fatal("the wheel over a marker did not scroll")
	}
}

// A live Markdown file in a window has rows of other heights: each marker's
// place is beside its line, and a press there opens it.
func TestMarksInLiveMarkdown(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.md": mdText}, map[string]string{"a.md": strings.Replace(mdText, "## Usage", "## Use", 1)})
	d := launchWindow(t, root)
	f := openMarked(t, d, "a.md")
	s := d.State()
	clickTarget(t, d, idMarkPrefix+"0")
	if s.activeOverlay() != overlayPeek {
		t.Fatal("the press did not open the change")
	}
	s.line = 20
	v := s.paneView(s.pane)
	if !v.live() || !v.tall() || len(f.marks.changes) != 1 {
		t.Fatalf("live %v tall %v changes %v", v.live(), v.tall(), f.marks.changes)
	}
	nodes := v.changeNodes(true)
	_, y, _, _ := v.positionPoint(buffer.Pos{Line: 6}, true)
	if len(nodes) != 1 || y <= 6 || nodes[0].(layout.Col).At.Y != y {
		t.Fatalf("the marker is not beside its line, at %v: %+v", y, nodes)
	}
}

func TestLineChangesOfMatchesTheDiff(t *testing.T) {
	t.Parallel()
	base := []string{"a", "b", "c", "d"}
	got, err := lineChangesOf(context.Background(), base, buffer.New([]string{"a", "x", "c", "d", "e"}))
	want := editor.Hunks{{A0: 1, A1: 2, B0: 1, B1: 2}, {A0: 4, A1: 4, B0: 4, B1: 5}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v %v, want %v", got, err, want)
	}
}

// changeMarksSnapshot is a Go file with added, changed and deleted lines
// marked beside a bookmark, a problem and a fold, a change's popover open.
func changeMarksSnapshot(t *testing.T) *State {
	t.Helper()
	was := "package cart\n\nimport \"errors\"\n\n// Item is one line of a cart.\ntype Item struct {\n\tName  string\n\tPrice int\n\tCount int\n}\n\n// Total adds up the items.\nfunc Total(items []Item) (int, error) {\n\tsum := 0\n\tfor _, it := range items {\n\t\tif it.Count < 0 {\n\t\t\treturn 0, errors.New(\"count\")\n\t\t}\n\t\tsum += it.Price * it.Count\n\t}\n\treturn sum, nil\n}\n\n// Empty reports a cart with nothing in it.\n// It is here for the page.\nfunc Empty(items []Item) bool {\n\treturn len(items) == 0\n}\n\nfunc names(items []Item) []string {\n\tvar out []string\n\tfor _, it := range items {\n\t\tout = append(out, it.Name)\n\t}\n\treturn out\n}\n"
	now := strings.NewReplacer(
		"\tCount int\n", "\tCount int\n\tTaxed bool\n\tNote  string\n",
		"\t\tif it.Count < 0 {\n\t\t\treturn 0, errors.New(\"count\")\n", "\t\tif it.Count <= 0 {\n\t\t\treturn 0, errors.New(\"a count must be positive\")\n",
		"// It is here for the page.\n", "",
		"out = append(out, it.Name)", "out = append(out, it.Name+it.Note)",
	).Replace(was)
	d := openWorkspace(t, commitRepo(t, map[string]string{"cart.go": was}, map[string]string{"cart.go": now}), 120)
	d.Resize(120, 40)
	f := openMarked(t, d, "cart.go")
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 17, Col: 2}, false)
	s.bookmarks = append(s.bookmarks, restore.Bookmark{Path: f.path, Line: 10, Key: "1"})
	f.diagnostics.items = []diagnostic{{line: 11, from: 0, to: 1, severity: lsp.SeverityWarning, message: "unused"}, {line: 26, from: 5, to: 10, severity: lsp.SeverityError, message: "unused"}}
	s.currentFile().doc.ToggleFold(editor.Fold{Start: 30, End: 36})
	s.openPeek(1, false)
	return s
}

// The popover keeps no command back, by the menu or a chord: what means a
// change means the one shown, not the caret's, and any other closes it and
// runs. Close Tab closes only the popover.
func TestPeekPassesCommandsOn(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]func(*flatest.Driver[State], string){
		"menu": func(d *flatest.Driver[State], id string) { d.Send(flatte.MenuEvent{ID: id}) },
		"key":  func(d *flatest.Driver[State], id string) { d.Send(d.State().bindings(id)[0].first) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := launch(t, marksRoot(t))
			f, s := openMarked(t, d, "a.txt"), d.State()
			s.viewForFile(f).SetCursor(buffer.Pos{Line: 10}, false) // on the second change
			s.openPeek(0, false)
			run(d, mNextChange)
			if s.activeOverlay() != overlayPeek || s.peek.c != f.marks.changes[1] {
				t.Fatalf("next: overlay %d, %+v", s.activeOverlay(), s.peek.c)
			}
			run(d, mPrevChange)
			run(d, mRevertChange)
			if a, b := f.doc.Line(4), f.doc.Line(10); a != "line 5" || b != "new a" {
				t.Fatalf("reverted another change: %q, %q", a, b)
			}
			s.openPeek(0, false)
			run(d, mToggleFiles)
			if s.activeOverlay() != overlayNone || s.focused() != PaneTree {
				t.Fatalf("a command behind it: overlay %d, focus %d", s.activeOverlay(), s.focused())
			}
			s.focus.Select(int(PaneEditor))
			s.openPeek(0, false)
			run(d, mCloseTab)
			if s.activeOverlay() != overlayNone || s.currentFile().path != "a.txt" {
				t.Fatalf("Close Tab: overlay %d, tabs %q", s.activeOverlay(), tabPaths(s))
			}
		})
	}
}

// Over a terminal the change commands have no file of the pane's: they say
// so and touch nothing, whichever file was used last.
func TestChangeCommandsOverATerminal(t *testing.T) {
	t.Parallel()
	d := launch(t, marksRoot(t))
	f := openMarked(t, d, "a.txt")
	s := d.State()
	withTerminal(t, d)
	if s.activePane().terminal() == nil {
		t.Fatal("no terminal shows")
	}
	before := f.doc.Version()
	for _, id := range []string{mNextChange, mPrevChange, mPeekChange, mRevertChange} {
		s.notice = ""
		s.menu(id, flatte.Effects[State]{})
		if s.notice == "" || s.activeOverlay() != overlayNone || f.doc.Version() != before {
			t.Errorf("%s: notice %q, overlay %d", id, s.notice, s.activeOverlay())
		}
	}
}
