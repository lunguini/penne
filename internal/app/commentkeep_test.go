package app

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/restore"
)

// What the user wrote in reviews is kept until they remove it.

// noted is a workspace with a comment not sent on session a.
func noted(body string) restore.Workspace {
	return restore.Workspace{Sessions: []agent.Session{{ID: "a", Goal: "g"}}, Comments: []restore.Comment{{ID: "1", Session: "a", Body: body}}}
}

// The rest of the workspace's state is gone: removed from the list, or a
// damaged file set aside.
func TestCommentsOfAForgottenWorkspaceComeBack(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	if err := restore.Save(dir, root, noted("not sent yet")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(restore.StoreFile(dir)); err != nil {
		t.Fatal(err)
	}
	s := launch(t, root, stateAt(dir)).State()
	if len(s.agents.comments) != 1 || s.agents.sessions["a"] == nil || !s.toolOn(toolFiles) {
		t.Fatalf("%+v, %+v", s.agents.comments, s.agents.sessions)
	}
}

// A workspace no folder or file opens again takes its comments with it, and
// says so.
func TestRemovingAWorkspaceWithComments(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	id := restore.NewID()
	w := noted("not sent yet")
	w.Name = "Both"
	if err := new(restore.Checkpoint).Save(dir, id, root, w); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	d.Send(flatte.MenuEvent{ID: mSwitchWorkspace})
	d.Settle()
	row := slices.IndexFunc(d.State().switcherChoices(), func(i restore.Info) bool { return i.ID == id })
	for i, button := range []int{1, 0} {
		pick(t, d, spaceRowPrefix+strconv.Itoa(row), "Remove from List")
		asked := quitAlert(t, d)
		if asked == nil || !strings.HasPrefix(asked.Message, "1 comment not sent") {
			t.Fatalf("asked %+v (notice %q)", asked, d.State().notice)
		}
		d.Answer(flatte.DialogResult{Button: button})
		d.Settle()
		if left := restore.Unsent(dir, id); left != 1-i {
			t.Fatalf("answer %d: %d left", button, left)
		}
	}
}
