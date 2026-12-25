package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
)

// A rename of a method knows an implementation in a file where another window
// has unsaved lines above it, whether the asked server has those lines or
// that window's own server: the rename is refused with the reason, and the
// implementation is not left behind with the old name.
func TestMethodRenameWithAnotherWindowsUnsavedText(t *testing.T) {
	t.Parallel()
	for name, oneServer := range map[string]bool{"on this server": true, "on a server of its own": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := restoreRoot(t, map[string]string{
				"go.mod":       "module example.com/w\n\ngo 1.21\n",
				"log.go":       "package w\n\ntype Logger interface{ Logf(string) }\n",
				"sub/note.txt": "x\n",
				"file.go":      "package w\n\ntype File struct{}\n\nfunc (*File) Logf(string) {}\n",
			})
			d, sh := launchShell(t, root, stateOff(), withGopls(t))
			openFolderIn(t, d, filepath.Join(root, "sub"))
			first, second := sh.windows[""], sh.windows[sh.order()[1]]
			disk := filepath.Join(root, "file.go")
			if oneServer { // both had it open, and this one closed it
				focusWindow(d, first)
				openIn(t, d, first, "file.go")
				waitForShell(t, d, "gopls", func(*Shell) bool { return first.s.currentFile().lspVersion > 0 })
				focusWindow(d, second)
				openIn(t, d, second, disk)
				focusWindow(d, first)
				first.s.closeTab("file.go", first.fx)
				d.Settle()
			}
			focusWindow(d, second)
			openIn(t, d, second, disk)
			typeIn(d, "// above")
			d.Send(key(flatte.KeyEnter))
			d.Settle()
			focusWindow(d, first)
			openIn(t, d, first, "log.go")
			waitForShell(t, d, "gopls", func(*Shell) bool { return first.s.currentFile().lspVersion > 0 })
			s, edited := first.s, second.s.currentFile()
			if !edited.doc.Dirty() || s.files["file.go"] != nil {
				t.Fatal("file.go is not unsaved in the other window alone")
			}
			if _, has := s.navigationSources()[s.diskPath("file.go")]; has != oneServer {
				t.Fatalf("this window's servers have the unsaved file.go: %v, want %v", has, oneServer)
			}

			s.currentFile().doc.SetCursor(buffer.Pos{Line: 2, Col: 23}, false)
			d.Send(shift(flatte.KeyF6))
			d.Settle()
			typeIn(d, "Writef")
			d.Send(key(flatte.KeyEnter))
			waitForShell(t, d, "the rename's answer", func(*Shell) bool { return s.renamePreview != nil || s.notice != "" })
			if s.renamePreview != nil {
				d.Send(key(flatte.KeyEnter))
				waitForShell(t, d, "the rename", func(*Shell) bool { return s.renamePreview == nil && s.notice != "" })
			}
			here := strings.Contains(s.currentFile().doc.Text().String(), "Writef")
			there := strings.Contains(edited.doc.Text().String(), "Writef")
			if here || there || !strings.Contains(s.notice, "file.go has unsaved edits in another window") {
				t.Fatalf("%q: interface renamed %v, implementation %v", s.notice, here, there)
			}
		})
	}
}
