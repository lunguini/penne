package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/vcs"
)

// accessTreeOf is what a screen reader is told of s's window.
func accessTreeOf(t *testing.T, s *State) []layout.AccessNode {
	t.Helper()
	wl := realWindowLayout(t)
	m := realMetrics(wl, theme.Default())
	m.Access = true
	return settledScene(s, wl, m, 140, 44).Access
}

func accessNamed(t *testing.T, nodes []layout.AccessNode, id string) layout.AccessNode {
	t.Helper()
	for _, n := range nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no element %q", id)
	return layout.AccessNode{}
}

func TestFilesRowsSayWhatTheyAre(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
	s.gitStates = map[string]vcs.FileState{"cmd": vcs.FileModified, "cmd/demo": vcs.FileModified, "cmd/demo/main.go": vcs.FileModified, "README.md": vcs.FileUntracked}
	nodes := accessTreeOf(t, s)
	for id, want := range map[string]string{
		"cmd":              "cmd: folder, has changes 1 open",
		"cmd/demo":         "demo: folder, has changes 2 open",
		"cmd/demo/main.go": "main.go: file, modified 3 leaf",
		"docs":             "docs: folder 1 closed",
		"README.md":        "README.md: file, new 1 leaf",
	} {
		n := accessNamed(t, nodes, treeRowPrefix+id)
		state := "leaf"
		if n.Expandable {
			state = map[bool]string{true: "open", false: "closed"}[n.Expanded]
		}
		if got := fmt.Sprintf("%s: %s %d %s", n.Label, n.Value, n.Level, state); got != want || n.Role != layout.AccessRow {
			t.Errorf("%s says %q (role %d), want %q", id, got, n.Role, want)
		}
	}
}

func TestTabsSayWhichFileTheyClose(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
	s.currentFile().doc.Insert("x")
	closes := 0
	for _, n := range accessTreeOf(t, s) {
		if strings.Contains(n.ID, tabClosPrefix) {
			closes++
			if n.Label != "Close main.go" || n.Help != "Unsaved — close" {
				t.Errorf("a close button says %q (%q)", n.Label, n.Help)
			}
		}
	}
	if closes != 1 {
		t.Fatalf("%d close buttons", closes)
	}
}

// Each change of a diff is a group: which it is, whether it is picked and
// reviewed, and its removed and added lines, named so and without the signs
// and numbers drawn around them.
func TestADiffSaysItsChanges(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s := agentReviewSnapshot(t)
	dv := s.shownDiff()
	hs, keys := dv.hunks(), dv.hunkKeys()
	if len(hs) < 2 {
		t.Fatalf("%d changes", len(hs))
	}
	dv.pos, dv.at = 0.5, 2
	acc := s.reviewAccepted(dv)
	nodes := accessTreeOf(t, s)
	groups := 0
	for i, n := range nodes {
		if n.Role != layout.AccessGroup || !strings.HasPrefix(n.Label, "Change ") {
			continue
		}
		groups++
		at := groups - 1
		if want := changeName(at, len(hs)); n.Label != want {
			t.Errorf("group %d says %q, want %q", at, n.Label, want)
		}
		for word, is := range map[string]bool{"picked": dv.hunkPicked(hs[at]), "reviewed": acc[keys[at]]} {
			if strings.Contains(", "+n.Value+",", " "+word+",") != is {
				t.Errorf("%s says %q; %s: %v", n.Label, n.Value, word, is)
			}
		}
		if n.Selected != (at == 1) {
			t.Errorf("%s selected %v", n.Label, n.Selected)
		}
		var old, now string
		for _, c := range nodes {
			if c.Parent == i && strings.HasPrefix(c.Label, "Removed line") {
				old += c.Value + "\n"
			} else if c.Parent == i && strings.HasPrefix(c.Label, "Added line") {
				now += c.Value + "\n"
			}
		}
		as, bs := opLines(dv.ops[hs[at].from:hs[at].to])
		var wantOld, wantNow string
		for _, a := range as {
			wantOld += dv.base.Lines[a] + "\n"
		}
		for _, b := range bs {
			wantNow += dv.work[b] + "\n"
		}
		if old != wantOld || now != wantNow {
			t.Errorf("%s has removed %q, added %q; want %q, %q", n.Label, old, now, wantOld, wantNow)
		}
	}
	if groups != len(hs) {
		t.Fatalf("%d groups for %d changes", groups, len(hs))
	}
}

func TestReviewRowsSayWhatIsLeft(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s := reviewPageSnapshot(t)
	said := map[string]int{}
	for _, n := range accessTreeOf(t, s) {
		if n.Role != layout.AccessRow || !strings.HasPrefix(n.ID, changeRowPrefix) {
			continue
		}
		t.Logf("%s: %s", n.Label, n.Value)
		if !strings.HasPrefix(n.Label, "modified ") && !strings.HasPrefix(n.Label, "added ") && !strings.HasPrefix(n.Label, "deleted ") {
			t.Errorf("a row starts %q", n.Label)
		}
		for _, words := range []string{"left to review", "Reviewed", "lines added"} {
			if strings.Contains(n.Label, words) || strings.Contains(n.Label, strings.Replace(words, "lines", "line", 1)) {
				said[words]++
			}
		}
	}
	if said["left to review"] == 0 || said["lines added"] == 0 {
		t.Fatalf("rows say %v", said)
	}
}
