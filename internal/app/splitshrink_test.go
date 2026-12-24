package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// A file that gets shorter in one split still shows in the other, which was
// scrolled to what is gone, however it got shorter.
func TestOtherSplitFollowsAShorterFile(t *testing.T) {
	t.Parallel()
	short := "line 1\nline 2 \n"
	for _, view := range []string{"plain", "wrapped", "live", "folded"} {
		for change, long := range map[string]bool{"typed": true, "refactored": true, "disk": true, "undone": false} {
			t.Run(view+" "+change, func(t *testing.T) {
				t.Parallel()
				name, text := "a.txt", numbered(200, map[int]string{2: "line 2 "})
				if view == "live" {
					name = "a.md"
				}
				if view == "wrapped" {
					text = numbered(200, map[int]string{1: "line 1" + strings.Repeat(" and more", 30), 2: "line 2 ", 190: strings.Repeat("and more ", 30)})
				}
				content := text
				if !long {
					content = short
				}
				root := restoreRoot(t, map[string]string{name: content})
				d := launch(t, root, followDisk(t))
				d.Resize(200, 40)
				openAll(t, d, name)
				s := d.State()
				if view == "wrapped" {
					s.settings.cfg.Editor.SoftWrap = true
				}
				f := s.currentFile().openFile
				if !long { // made long here, to be undone
					s.viewForFile(f).SetCursor(buffer.Pos{Line: 1}, false)
					d.Send(flatte.PasteEvent{Text: strings.TrimSuffix(text, "\n")})
				}
				d.Send(flatte.MenuEvent{ID: mSplit})
				d.Settle()
				if len(s.panes) != 2 || s.softWrap() != (view == "wrapped") || s.liveShown() != (view == "live") {
					t.Fatalf("%d panes, wrapped %v, live %v", len(s.panes), s.softWrap(), s.liveShown())
				}
				other := &s.panes[1-s.pane]
				if view == "folded" {
					f.doc.View(other.viewID).SetFolds([]editor.Fold{{Start: 20, End: 90}})
				}
				other.scroll = 180
				d.Settle()
				if !strings.Contains(frameText(d.Frame()), " 184 ") {
					t.Fatalf("the other split did not scroll")
				}
				switch change {
				case "typed":
					s.viewForFile(f).SetSels([]editor.Sel{{Anchor: buffer.Pos{Line: 3}, Cursor: buffer.Pos{Line: f.doc.Lines() - 1}}}, 0)
					d.Send(key(flatte.KeyDelete))
				case "refactored":
					s.replaceInFile(f, []editor.Replacement{{From: buffer.Pos{Line: 3}, To: buffer.Pos{Line: f.doc.Lines() - 1}}}, flatte.Effects[State]{})
				case "undone":
					d.Send(cmdKey('z'))
				case "disk":
					if err := os.WriteFile(filepath.Join(root, name), []byte(short), 0o644); err != nil {
						t.Fatal(err)
					}
					tick(d)
				}
				d.Settle()
				if n := strings.Count(frameText(d.Frame()), "line 2 "); n != 2 {
					t.Fatalf("%d splits show the text; the other is at %d of %d lines", n, other.scroll, f.doc.Lines())
				}
			})
		}
	}
}

// In a window too, where live Markdown has rows of their real heights, and
// when the text shortens in another window.
func TestOtherSplitFollowsAShorterTallFile(t *testing.T) {
	eachWrap(t, func(t *testing.T, s *State, _ bool) {
		handle(s, flatte.MenuEvent{ID: mSplit})
		s.paneBodies = map[int]layout.Rect{1 - s.pane: s.editorBody}
		v := s.paneView(1 - s.pane)
		if !v.tall() {
			t.Fatal("the other split is not tall")
		}
		v.placeTall(v.lastRow(), 0)
		if at := viewTop(v); at == 0 || !approx(at, endTop(v)) {
			t.Fatalf("the other split is at %v of %v", at, endTop(v))
		}
		f := s.currentFile()
		f.doc.SetSels([]editor.Sel{{Anchor: buffer.Pos{Line: 9}, Cursor: buffer.Pos{Line: f.doc.Lines() - 1}}}, 0)
		handle(s, key(flatte.KeyDelete))
		if v = s.paneView(1 - s.pane); viewTop(v) > endTop(v)+1e-6 {
			t.Fatalf("the other split is at %v of %v", viewTop(v), endTop(v))
		}
	})
}

func TestOtherWindowFollowsAShorterFile(t *testing.T) {
	t.Parallel()
	d, _, first, second, disk := sharedWindows(t)
	focusWindow(d, first)
	typeIn(d, "x")
	v := first.s.currentFile().doc
	for i := range 200 {
		v.Insert(fmt.Sprintf("line %d\n", i))
	}
	first.s.afterEdit(editor.Edit{Lines: 1}, first.fx)
	d.Settle()
	second.s.activePane().scroll = 180
	d.Settle()
	v.SetSels([]editor.Sel{{Cursor: buffer.Pos{Line: 199}}}, 0)
	d.Send(key(flatte.KeyDelete))
	d.Settle()
	if frame, ok := d.WindowFrame(second.id); !ok || !strings.Contains(frameText(frame), "line 199") {
		t.Fatalf("the other window (%s) is blank, at %d:\n%s", disk, second.s.activePane().scroll, frameText(frame))
	}
}

// A split scrolled sideways, or into the rows of a wrapped line, is not left
// past what a shortened line still has; nor is a tab out of view.
func TestOtherSplitFollowsAShorterLine(t *testing.T) {
	t.Parallel()
	for _, wrap := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrapped %v", wrap), func(t *testing.T) {
			t.Parallel()
			long := strings.Repeat("and more ", 100)
			d := launch(t, restoreRoot(t, map[string]string{"a.txt": "one\n" + long + "\nthree\n", "b.txt": "b\n"}))
			d.Resize(200, 12)
			openAll(t, d, "a.txt")
			s := d.State()
			s.settings.cfg.Editor.SoftWrap = wrap
			d.Send(flatte.MenuEvent{ID: mSplit})
			d.Settle()
			other := &s.panes[1-s.pane]
			tab := &s.activePane().tabs[len(s.activePane().tabs)-1]
			hidden := &viewPos{scroll: 1, col: 500}
			if wrap {
				other.scroll, other.col = 1, 500
			} else {
				other.left = 600
			}
			d.Settle()
			if wrap && other.col < 400 || !wrap && other.left != 600 {
				t.Fatalf("the other split is at %+v", other.viewPos)
			}
			f := s.currentFile().openFile
			v := s.viewForFile(f)
			v.SetSels([]editor.Sel{{Anchor: buffer.Pos{Line: 1, Col: 8}, Cursor: buffer.Pos{Line: 1, Col: len(long)}}}, 0)
			tab.pos = hidden
			d.Send(key(flatte.KeyDelete))
			if hidden.col > 8 {
				t.Errorf("a tab out of view keeps column %d of 8", hidden.col)
			}
			d.Settle()
			if n := strings.Count(frameText(d.Frame()), "and more"); n != 2 {
				t.Errorf("%d splits show the line; the other is at %+v", n, other.viewPos)
			}
		})
	}
}
