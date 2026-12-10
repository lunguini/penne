package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/restore"
)

func TestBookmarksToggleMnemonicListAndJump(t *testing.T) {
	t.Parallel()
	d := templating(t, "main.go", "package main\n\nfunc f() {\n\twork()\n}\n", 3)
	s := d.State()
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Line: 3, Col: 2}, false)
	d.Send(key(flatte.KeyF3))
	d.Settle()
	if len(s.bookmarks) != 1 || s.bookmarks[0].Key != "" || !strings.Contains(frameText(d.Frame()), "●") {
		t.Fatalf("anonymous bookmark not shown: %+v\n%s", s.bookmarks, frameText(d.Frame()))
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyF3, Mod: flatte.ModAlt})
	d.Settle()
	if s.navigation == nil || s.navigation.kind != navigationBookmarkKeys {
		t.Fatal("Alt+F3 did not open the mnemonic picker")
	}
	if !strings.Contains(frameText(d.Frame()), "Available") {
		t.Fatalf("picker does not show available keys:\n%s", frameText(d.Frame()))
	}
	d.Send(char('a'))
	d.Settle()
	if !s.hasBookmark("A") || s.navigation != nil {
		t.Fatalf("typing A did not set a mnemonic bookmark: %+v", s.bookmarks)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyF3, Mod: flatte.ModAlt})
	d.Settle()
	for range 10 {
		d.Send(key(flatte.KeyUp))
	}
	d.Settle()
	clickTarget(t, d, idNavigationRow+"0")
	d.Settle()
	if !s.hasBookmark("0") {
		t.Fatalf("clicking key 0 did not set it: %+v", s.bookmarks)
	}
	f.doc.SetCursor(buffer.Pos{Line: 0, Col: 0}, false)
	jump := flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '0', Mod: flatte.ModCtrl}
	d.Send(jump)
	d.Settle()
	if got := f.doc.Cursor().Line; got != 3 {
		t.Fatalf("Ctrl+0 landed on line %d, want 3", got)
	}
	d.Send(cmdKey('['))
	d.Settle()
	if got := f.doc.Cursor().Line; got != 0 {
		t.Fatalf("bookmark jump was not recorded in navigation history: line %d", got)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyF3, Mod: flatte.ModSuper})
	d.Settle()
	if s.navigation == nil || s.navigation.kind != navigationBookmarks {
		t.Fatal("⌘F3 did not open Bookmarks")
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "main.go:4") || !strings.Contains(frame, "work()") {
		t.Fatalf("bookmark row omits file, line, or text:\n%s", frame)
	}
	d.Send(key(flatte.KeyDelete))
	d.Settle()
	if len(s.bookmarks) != 2 {
		t.Fatalf("Delete did not remove the selected bookmark: %+v", s.bookmarks)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.navigation != nil || f.doc.Cursor().Line != 3 {
		t.Fatalf("Enter did not jump from Bookmarks: popup=%v line=%d", s.navigation != nil, f.doc.Cursor().Line)
	}
}

func TestBookmarksFollowLineEditsAndPersist(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"main.go": "a\nb\nc\nd\n"})
	d := launch(t, root, stateAt(dir))
	openAll(t, d, "main.go")
	s := d.State()
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Line: 3, Col: 0}, false)
	d.Send(key(flatte.KeyF3))
	d.Settle()
	f.doc.SetCursor(buffer.Pos{Line: 0, Col: 0}, false)
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.bookmarks[0].Line; got != 4 {
		t.Fatalf("bookmark after inserting above: %d, want 4", got)
	}
	f.doc.SetCursor(buffer.Pos{Line: 0, Col: 0}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'k', Mod: flatte.ModSuper | flatte.ModShift})
	d.Settle()
	if got := s.bookmarks[0].Line; got != 3 {
		t.Fatalf("bookmark after deleting above: %d, want 3", got)
	}
	d.Advance(autosaveEvery)
	abs, _ := filepath.Abs(root)
	w, ok, err := restore.Load(dir, abs)
	if err != nil || !ok || len(w.Bookmarks) != 1 || w.Bookmarks[0].Path != "main.go" || w.Bookmarks[0].Line != 3 {
		t.Fatalf("persisted bookmarks: %+v, ok=%v err=%v", w.Bookmarks, ok, err)
	}
	d = launch(t, root, stateAt(dir))
	d.Settle()
	if got := d.State().bookmarks; !slices.Equal(got, w.Bookmarks) {
		t.Fatalf("restored bookmarks: %+v, want %+v", got, w.Bookmarks)
	}
	if _, err := os.Stat(filepath.Join(root, "main.go")); err != nil {
		t.Fatal(err)
	}
}
