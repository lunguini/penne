package anchor

import (
	"strconv"
	"strings"
	"testing"
)

const traced = `package a

import "fmt"

func one() {
	fmt.Println("one")
	save()
	fmt.Println("done")
}

func two() {
	fmt.Println("two")
}
`

func TestFate(t *testing.T) {
	lines := func(s string) []string { return strings.Split(strings.TrimSuffix(s, "\n"), "\n") }
	edit := func(old, now string) []string {
		out := strings.Replace(traced, old, now, 1)
		if out == traced {
			t.Fatalf("no %q", old)
		}
		return lines(out)
	}
	was := Read(lines(traced))
	save := was.Trace(6, 1)
	for _, c := range []struct {
		name string
		of   Trace
		now  []string
		want Fate
		at   Span
	}{
		{"as it was", save, lines(traced), Same, Span{Here, 6, 1}},
		{"moved down", save, lines("// a\n// b\n" + traced), Same, Span{Here, 8, 1}},
		{"changed elsewhere", save, edit(`"two"`, `"2"`), Same, Span{Here, 6, 1}},
		{"a line below", save, edit("\tsave()\n", "\tsave()\n\tcheck()\n"), Beside, Span{Here, 6, 1}},
		{"a line above", save, edit("\tsave()\n", "\tlock()\n\tsave()\n"), Beside, Span{Here, 7, 1}},
		{"edited", save, edit("\tsave()\n", "\tif err := save(); err != nil {\n\t\treturn\n\t}\n"), Altered, Span{Changed, 6, 3}},
		{"edited with those around it", save, edit("\tfmt.Println(\"one\")\n\tsave()\n\tfmt.Println(\"done\")\n", "\trun(save)\n"), Altered, Span{Changed, 5, 1}},
		{"taken out", save, edit("\tsave()\n", ""), Removed, Span{Gone, 6, 0}},
		{"taken out with its function", save, edit("func one() {\n\tfmt.Println(\"one\")\n\tsave()\n\tfmt.Println(\"done\")\n}\n\n", ""), Removed, Span{Gone, 4, 0}},
		{"the file is gone", save, nil, Removed, Span{Gone, 0, 0}},
		{"a file is gone past its top", Read(make([]string, 100)).Trace(60, 1), nil, Removed, Span{Gone, 0, 0}},
		{"another text", Read(lines("a\nb\nc")).Trace(1, 1), lines("x\nx\nx"), Altered, Span{Changed, 0, 3}},
		{"half of them", was.Trace(5, 3), edit("\tsave()\n", ""), Altered, Span{Changed, 5, 2}},
		{"a place between", was.Trace(6, 0), lines(traced), Same, Span{Here, 6, 0}},
		{"a line put there", was.Trace(6, 0), edit("\tsave()\n", "\tlock()\n\tsave()\n"), Altered, Span{Changed, 6, 1}},
		{"nothing known", Trace{}, lines(traced), Untold, Span{State: Gone}},
		{"too many to trace", Read(make([]string, 900)).Trace(0, 900), lines(traced), Untold, Span{State: Gone}},
	} {
		got, at := Read(c.now).Fate(c.of)
		if got != c.want || at != c.at {
			t.Errorf("%s: %d at %+v, want %d at %+v", c.name, got, at, c.want, c.at)
		}
	}
}

// Lines alike all around tell nothing, and it is not guessed.
func TestFateOfLinesAlike(t *testing.T) {
	brace := strings.Split(strings.Repeat("}\n", 200), "\n")
	if got, _ := Read(brace[:150]).Fate(Read(brace).Trace(90, 1)); got != Untold {
		t.Fatalf("told %d", got)
	}
}

// Fate reads where each line is from an index a Text makes once, not
// through its lines again: twins of the neighbours it asked of, come since,
// change nothing (a look again could tell nothing then). A Text's lines
// do not change; the test adds to the hashes to tell the two apart.
func TestFateIndexesTheLinesOnce(t *testing.T) {
	lines := make([]string, 1000)
	for i := range lines {
		lines[i] = "line " + strconv.Itoa(i)
	}
	now := Read(lines)
	tr := now.Trace(0, 1)
	if fate, at := now.Fate(tr); fate != Same || at != (Span{Here, 0, 1}) {
		t.Fatalf("as it was: %d at %+v", fate, at)
	}
	now.hashes = append(now.hashes, now.hashes[1:traceAround+1]...) // a twin of each line it could ask of
	if fate, at := now.Fate(tr); fate != Same || at != (Span{Here, 0, 1}) {
		t.Fatalf("looked through the lines again: %d at %+v, want %d at {Here 0 1}", fate, at, Same)
	}
}

func FuzzFate(f *testing.F) {
	f.Add("a\nb\nc\nd", "a\nx\nc\nd", 1, 1)
	f.Add("a\na\nb", "", 0, 2)
	f.Fuzz(func(t *testing.T, was, now string, line, n int) {
		a, b := strings.Split(was, "\n"), strings.Split(now, "\n")
		tr := Read(a).Trace(line, n)
		if _, at := Read(b).Fate(tr); at.Line < 0 || at.N < 0 || at.Line+at.N > len(b) {
			t.Fatalf("outside: %+v of %d", at, len(b))
		}
		if fate, _ := Read(a).Fate(tr); fate != Same && fate != Untold {
			t.Fatalf("the same text: %d", fate)
		}
	})
}
