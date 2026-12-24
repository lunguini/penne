package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte/flatest"
)

// allAccepted opens session a's review of a.txt, accepts it all, and is back
// on its page, which says so.
func allAccepted(t *testing.T, open ...string) (*flatest.Driver[State], string, *changeList) {
	t.Helper()
	d, root, dv := reviewing(t, open...)
	s := d.State()
	s.acceptChanges(dv, true)
	cl := backToPage(t, d)
	waitFor(t, d, "the page read", func(*State) bool { return cl.reviews != nil && !cl.symbolsReading && !cl.listing })
	wantLeft(t, d, cl, "All reviewed")
	return d, root, cl
}

func wantLeft(t *testing.T, d *flatest.Driver[State], cl *changeList, want string) {
	t.Helper()
	if got := d.State().reviewLeft(cl); got != want {
		t.Fatalf("the page says %q, want %q\n%s", got, want, frameText(d.Frame()))
	}
}

// walkSays is what Next Unreviewed Change says when it goes nowhere.
func walkSays(d *flatest.Driver[State]) string {
	d.State().notice = ""
	d.Send(nextKey)
	d.Settle()
	return d.State().notice
}

// Text kept or typed over a version on disk that the review does not show:
// the page, its row and the walk say that one was not seen, until it is.
func TestReviewSaysWhenTheDiskDiffers(t *testing.T) {
	t.Parallel()
	for name, keep := range map[string]bool{"kept": true, "not answered": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, root, _ := allAccepted(t, "a.txt")
			s := d.State()
			openAll(t, d, "a.txt")
			if !keep { // an edit, and its undoing by hand: unsaved, and accepted as it is
				f := s.currentFile()
				f.doc.MarkSaved(^uint64(0))
			}
			putFile(t, filepath.Join(root, "a.txt"), strings.Replace(readFile(t, root, "a.txt"), "five", "NOT SEEN", 1))
			tick(d)
			if s.currentFile().disk == nil {
				t.Fatal("not asked")
			}
			if keep {
				clickTarget(t, d, idDiskKeep)
				d.Settle()
			}
			cl := openReviewPage(t, d, root)
			tick(d)
			wantLeft(t, d, cl, "1 file differs on disk")
			wantIn(t, d, "differs on disk")
			if frame := frameText(d.Frame()); strings.Contains(frame, "✓") {
				t.Fatalf("a check on it:\n%s", frame)
			}
			if got := walkSays(d); got != "Every change is reviewed, except 1 file that differs on disk" {
				t.Fatalf("the walk says %q", got)
			}
			// The disk's version shown, its change is one to review.
			openAll(t, d, "a.txt")
			f := s.currentFile().openFile
			s.useDisk(f, nil, s.shared().each()[0].fx)
			d.Settle()
			cl = openReviewPage(t, d, root)
			wantLeft(t, d, cl, "1 change left")
		})
	}
}

// A file written with no report from the agent, and the same number of
// lines changed: the page follows within a look at the disk.
func TestReviewFollowsTheDisk(t *testing.T) {
	t.Parallel()
	d, root, cl := allAccepted(t)
	putFile(t, filepath.Join(root, "a.txt"), strings.Replace(readFile(t, root, "a.txt"), "TWO", "2", 1))
	tick(d)
	wantLeft(t, d, cl, "1 change left")
}

// Unsaved text typed after the page was read, its diff closed.
func TestReviewFollowsAnUnsavedBuffer(t *testing.T) {
	t.Parallel()
	d, _, cl := allAccepted(t, "a.txt")
	s := d.State()
	for key := range s.diffs {
		s.closeTab(diffTab(key), s.shared().each()[0].fx)
	}
	openAll(t, d, "a.txt")
	typeText(d, "new ")
	if got := s.reviewLeft(cl); got == "All reviewed" {
		t.Fatalf("%q of text typed since", got)
	}
	tick(d)
	wantLeft(t, d, cl, "1 change left")
	d.Send(cmdKey('s'))
	d.Settle()
	tick(d)
	wantLeft(t, d, cl, "1 change left")
}

// A listing that fails leaves the old one on screen, and does not vouch
// for it.
func TestReviewNotRefreshed(t *testing.T) {
	t.Parallel()
	d, root, cl := allAccepted(t)
	index := filepath.Join(root, ".git", "index")
	if err := os.Rename(index, index+".was"); err != nil { // its times matter to git
		t.Fatal(err)
	}
	putFile(t, index, "not an index")
	d.State().loadChanges(cl, d.State().shared().each()[0].fx)
	d.Settle()
	wantLeft(t, d, cl, notRefreshed)
	if got := walkSays(d); !strings.Contains(got, "could not be refreshed") {
		t.Fatalf("the walk says %q", got)
	}
	if err := os.Rename(index+".was", index); err != nil {
		t.Fatal(err)
	}
	tick(d)
	wantLeft(t, d, cl, "All reviewed")
}

// A file that starts to differ with no report from the session.
func TestReviewHearsOfANewFile(t *testing.T) {
	t.Parallel()
	a := follow(t, listRepo(t, nil))
	a.start()
	a.edit("a.txt", listEdit)
	dv := openReview(t, a.d, a.root)
	a.d.State().acceptChanges(dv, true)
	cl, _ := a.page()
	wantLeft(t, a.d, cl, "All reviewed")
	a.write("b.txt", "someone's\n")
	a.d.Advance(gitStatusEvery)
	a.d.Settle()
	wantLeft(t, a.d, cl, "All its edits reviewed")
}
