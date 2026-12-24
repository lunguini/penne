package vcs

import (
	"strconv"
	"strings"
	"testing"
)

// drawGraph lays out a recorded history, given child first as
// "hash:parent,parent" lines, and draws each row.
func drawGraph(history ...string) string {
	var g Graph
	var rows []string
	for _, line := range history {
		hash, ps, _ := strings.Cut(line, ":")
		var parents []string
		if ps != "" {
			parents = strings.Split(ps, ",")
		}
		rows = append(rows, g.Add(hash, parents).Text())
	}
	return strings.Join(rows, "\n")
}

func TestGraphLayouts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		history []string
		want    string
	}{
		{"linear", []string{"c:b", "b:a", "a:"}, "●\n●\n●"},
		{"merge", []string{"m:a,b", "b:a", "a:"}, "●─╮\n│ ●\n●─╯"},
		{"fork", []string{"x:a", "y:a", "a:"}, "●\n│ ●\n●─╯"},
		{"octopus", []string{"o:p1,p2,p3", "p3:", "p2:", "p1:"}, "●─┬─╮\n│ │ ●\n│ ●\n●"},
		{"criss-cross", []string{"m2:b,a", "m1:a,b", "b:r", "a:r", "r:"}, "●─╮\n├─┼─●\n● │ │\n│ ●─╯\n●─╯"},
		// Two branches side by side, the second merged into the first,
		// then a lane freed and taken by a later tip.
		{"lane reuse", []string{"m:a,f", "f:a", "a:r", "t:r", "r:"}, "●─╮\n│ ●\n●─╯\n│ ●\n●─╯"},
		// A parent the list never reaches (a shallow clone, a filter) keeps
		// its lane to the end.
		{"missing parent", []string{"b:a", "c:z", "a:"}, "●\n│ ●\n● │"},
	}
	for _, c := range cases {
		if got := drawGraph(c.history...); got != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got, c.want)
		}
	}
}

func TestGraphColorsFollowLines(t *testing.T) {
	t.Parallel()
	var g Graph
	m := g.Add("m", []string{"a", "b"})
	b := g.Add("b", []string{"a"})
	a := g.Add("a", nil)
	if m.Color != a.Color {
		t.Errorf("the first parent's line keeps the commit's color: %d, %d", m.Color, a.Color)
	}
	if b.Color == m.Color {
		t.Error("a merged branch has a color of its own")
	}
	if m.Cells[1].Across != b.Color || a.Cells[1].Across != b.Color {
		t.Errorf("the lines to and from the branch are in its color: %+v %+v", m.Cells[1], a.Cells[1])
	}
}

// A long history lays out a row at a time without its lanes growing.
func TestGraphStaysNarrow(t *testing.T) {
	t.Parallel()
	var g Graph
	widest := 0
	for i := range 10000 {
		h, p := "c"+strconv.Itoa(i), "c"+strconv.Itoa(i+1)
		var row GraphRow
		if i%10 == 0 {
			row = g.Add(h, []string{p, "s" + strconv.Itoa(i)})
			widest = max(widest, len(row.Cells))
			row = g.Add("s"+strconv.Itoa(i), []string{p})
		} else {
			row = g.Add(h, []string{p})
		}
		widest = max(widest, len(row.Cells))
	}
	if widest > 2 {
		t.Errorf("lanes grew to %d", widest)
	}
}

// A recorded history in git's own order where clocks disagree: a parent
// listed before its child is put after it, the rest kept in order, and the
// graph is whole again.
func TestTopoOrderPutsSkewedHistoryRight(t *testing.T) {
	t.Parallel()
	commit := func(h string, ps ...string) LogCommit { return LogCommit{CommitInfo: CommitInfo{Hash: h}, Parents: ps} }
	listed := []LogCommit{
		commit("a", "r"),      // its parent r skewed ahead
		commit("m", "c", "f"), // the merge of c and f
		commit("f", "r"),
		commit("r"),
		commit("c", "a"), // dated before a, listed after it
	}
	got, moved := TopoOrder(listed)
	var order []string
	var g Graph
	var rows []string
	for _, c := range got {
		order = append(order, c.Hash)
		rows = append(rows, g.Add(c.Hash, c.Parents).Text())
	}
	if !moved || strings.Join(order, "") != "mfcar" {
		t.Fatalf("order %v moved %v", order, moved)
	}
	if want := "●─╮\n│ ●\n● │\n● │\n●─╯"; strings.Join(rows, "\n") != want {
		t.Errorf("graph:\n%s", strings.Join(rows, "\n"))
	}
	if same, moved := TopoOrder(got); moved || len(same) != len(got) {
		t.Error("an ordered list moved")
	}
}

// Hundreds of branches open at once keep a row to maxLanes: a commit past
// them sits on the last one.
func TestGraphKeepsItsWidth(t *testing.T) {
	var g Graph
	for i := range 200 {
		tip := string(rune('a'+i%26)) + strings.Repeat("x", i)
		if r := g.Add(tip, []string{"root"}); len(r.Cells) > maxLanes || r.Node >= len(r.Cells) {
			t.Fatalf("row %d: node %d of %d lanes", i, r.Node, len(r.Cells))
		}
	}
	if r := g.Add("root", nil); r.Node != 0 || len(r.Cells) > maxLanes {
		t.Fatalf("root: %+v", r)
	}
	if r := g.Add("next", nil); len(r.Cells) != 1 {
		t.Fatalf("after them all: %+v", r)
	}
}
