package app

import (
	"os"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/vcs"
)

// askedToCommit is the question Commit asks, with a message written.
func askedToCommit(t *testing.T, d *flatest.Driver[State]) flatte.AlertDialog {
	t.Helper()
	s := d.State()
	openCommitPane(t, d)
	s.commit.msg.SetValue("message")
	s.commitNow(false, s.shared().each()[0].fx)
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil {
		t.Fatalf("not asked: %q", s.commit.err)
	}
	return *dlg.Alert
}

func committed(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	waitFor(t, d, "the commit", func(s *State) bool {
		return s.commit.busy == "" && strings.HasPrefix(s.notice, "Committed")
	})
}

// Commit All names the files with unsaved text, one git sees no change in
// too, and saves them into the commit first.
func TestCommitAllSavesUnsavedTextFirst(t *testing.T) {
	t.Parallel()
	for _, save := range []bool{true, false} {
		root := commitRepo(t, map[string]string{"a.txt": "one\n", "b.txt": "b\n"}, map[string]string{"a.txt": "two\n"})
		d := launch(t, root)
		for _, name := range []string{"a.txt", "b.txt"} {
			openAll(t, d, name)
			typeText(d, "NEW")
		}
		ask := askedToCommit(t, d)
		if ask.Title != "Nothing is staged. Commit all 2 changed files?" || ask.Message != "a.txt and b.txt have unsaved changes." || strings.Join(ask.Buttons, ",") != "Save and Commit,Commit Without Saving,Cancel" {
			t.Fatalf("asked %+v", ask)
		}
		wantA, wantB := "NEWtwo", "NEWb"
		if save {
			d.Answer(flatte.DialogResult{Button: 0})
		} else {
			d.Answer(flatte.DialogResult{Button: 1})
			wantA, wantB = "two", "b"
		}
		committed(t, d)
		if a, b := gitOut(t, root, "show", "HEAD:a.txt"), gitOut(t, root, "show", "HEAD:b.txt"); a != wantA || b != wantB {
			t.Errorf("save %v: committed %q and %q", save, a, b)
		}
		if dirty := d.State().files["a.txt"].doc.Dirty(); dirty == save {
			t.Errorf("save %v: a.txt unsaved %v", save, dirty)
		}
	}
}

// Unsaved text in a staged file is said; saving it does not stage it.
func TestCommitOfStagedFilesSaysWhatIsUnsaved(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "one\n", "b.txt": "b\n"}, map[string]string{"a.txt": "two\n"})
	gitOut(t, root, "add", "a.txt")
	d := launch(t, root)
	for _, name := range []string{"a.txt", "b.txt"} { // b.txt is not in the commit: nothing to say
		openAll(t, d, name)
		typeText(d, "NEW")
	}
	openCommitPane(t, d)
	waitFor(t, d, "the staged file", inArea(vcs.Staged, "a.txt"))
	ask := askedToCommit(t, d)
	if ask.Title != "Save changes to a.txt before committing?" || ask.Message != "The commit has what is staged, without these changes." || ask.Buttons[0] != "Save and Commit" {
		t.Fatalf("asked %+v", ask)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	committed(t, d)
	if a := gitOut(t, root, "show", "HEAD:a.txt"); a != "two" {
		t.Errorf("committed %q, not what was staged", a)
	}
	if got := readFile(t, root, "a.txt"); !strings.HasPrefix(got, "NEW") || !d.State().files["b.txt"].doc.Dirty() {
		t.Errorf("a.txt on disk %q; b.txt unsaved %v", got, d.State().files["b.txt"].doc.Dirty())
	}
}

// A save that fails stops the commit, and Cancel makes none.
func TestCommitStopsWhenTheSaveFails(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "one\n"}, map[string]string{"a.txt": "two\n"})
	d := launch(t, root)
	openAll(t, d, "a.txt")
	typeText(d, "NEW")
	askedToCommit(t, d)
	d.Answer(flatte.DialogResult{Button: 2})
	d.Settle()
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o755) })
	askedToCommit(t, d)
	d.Answer(flatte.DialogResult{Button: 0})
	waitFor(t, d, "the end", func(s *State) bool { return s.commit.busy == "" && s.commit.err != "" })
	if s := d.State(); !strings.HasPrefix(s.commit.err, "Not committed. Could not save a.txt") || gitOut(t, root, "log", "-1", "--format=%s") == "message" {
		t.Errorf("said %q; last commit %q", s.commit.err, gitOut(t, root, "log", "-1", "--format=%s"))
	}
}
