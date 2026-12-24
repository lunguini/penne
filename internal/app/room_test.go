package app

import (
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/vcs"
)

// In a window too low for the Commit pane's form the message is under the
// list, in its scroll, and comes into view when it takes the keyboard.
func TestALowCommitPaneScrollsToItsMessage(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}, map[string]string{"a.txt": "aa\n", "b.txt": "bb\n"})
	d := launch(t, root)
	d.Resize(120, 12)
	openCommitPane(t, d)
	s := d.State()
	d.Send(key(flatte.KeyEscape)) // to the list
	d.Settle()
	if _, low := s.commitRoom(); !low {
		t.Fatal("the pane has room for its form")
	}
	rects := frameLayout(d).Rects
	if list := rects[idCommitView]; list.H < 2 || rects[idCommitButton].H != 1 {
		t.Fatalf("list %+v, button %+v:\n%s", list, rects[idCommitButton], frameText(d.Frame()))
	}
	s.commit.typing = true
	typeText(d, "Say it")
	d.Settle()
	view, message := frameLayout(d).Rects[idCommitView], frameLayout(d).Rects[idCommitMessage]
	if got := s.commit.msg.Value(); got != "Say it" || message.Y < view.Y || message.Y >= view.Y+view.H {
		t.Fatalf("message %q at %+v, the view %+v:\n%s", got, message, view, frameText(d.Frame()))
	}
	clickTarget(t, d, idCommitButton)
	if dlg, ok := d.Dialog(); !ok || dlg.Alert == nil {
		t.Fatal("Commit did not ask what to commit")
	}
	if n := len(s.commit.work.Entries); n != 2 || !inArea(vcs.Unstaged, "a.txt")(s) {
		t.Fatalf("%d entries", n)
	}
}
