package syntax

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

// outline is marks as "<a" (a start tag that is done), "<a…" (one that is
// not), "<a/" (alone) and "</a".
func outline(marks []TagMark) string {
	var out []string
	for _, m := range marks {
		s := "<" + m.Name
		switch {
		case m.Closing:
			s = "</" + m.Name
		case m.Alone:
			s += "/"
		}
		if !m.Done {
			s += "…"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestTagMarks(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, lang, text, want string }{
		{"a component", "vue", "<script setup lang=\"ts\">\nconst a = b<c>(d) > e\n</script>\n<template>\n  <a :b=\"c > d\" @e=\"() => f\">{{ g > h }}<br><i/></a>\n</template>", "<script </script <template <a <br/ <i/ </a </template"},
		{"a tag not finished", "vue", "<template>\n  <a\n  <b>\n</template>", "<template <a… <b </template"},
		{"an end tag not finished", "vue", "<p>a</", "<p </…"},
		{"HTML's own", "html", "<!DOCTYPE html>\n<DIV><BR><p/></DIV><!-- <a> -->", "<DIV <BR/ <p </DIV"},
		{"Astro's fragments", "astro", "---\nconst a = b<c>()\n---\n<><p>a</p></>", "< <p </p </"},
		{"an element", "tsx", "const a = <div className=\"b\" c={d > e ? f : g}>h > i {j < k} </div>;", "<div </div"},
		{"nested, with code", "tsx", "return (\n  <ul>\n    {xs.map((x) => <li key={x}>{`${x} <b>`}</li>)}\n    <br /><A.B />\n    <></>\n  </ul>\n)", "<ul <li </li <br/ <A.B/ < </ </ul"},
		{"comparisons and generics", "tsx", "if (a <b && c> d) {}\nconst x = useState<string>(y);\nconst f = <T,>(a: T) => a;\nconst g = <T extends B>(a: T) => a;\nconst h = <TValue>(a: TValue) => a;\ntype F = <Key>(a: Key) => void;\nlet m: Map<string, Array<Foo>>", ""},
		{"strings, comments and regular expressions", "tsx", "const a = '<b>' + \"<c>\"; // <d>\n/* <e> */ const f = /<g>/; const h = `<i>${<j />}</k>`", "<j/"},
		{"a generic component", "tsx", "(<List<string> items={a}></List>)", "<List </List"},
		{"no end yet, code after", "tsx", "function a() {\n  return <div>\n}\nfunction b() {\n  return <p>c</p>\n}", "<div <p </p"},
		{"no end yet, in braces", "tsx", "<ul>{a && <li>}</ul>", "<ul <li </ul"},
		{"an open quote", "tsx", "const a = <b c=\"d>\n</b>", "<b…"},
		{"no JSX", "typescript", "const a = <b>c", ""},
	} {
		if got := outline(TagMarks(c.lang, strings.Split(c.text, "\n"))); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTagPairsAndNeeds(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, text, need string }{
		{"all closed", "<a><b></b></a>", ""},
		{"an inner one open", "<a><b></a>", "b"},
		{"one of the same name open", "<a><a></a>", "a a"},
		{"a stray end", "</b><a></a>", ""},
		{"a sibling's end is not its", "<a><b></b><b></a>", "b"},
	} {
		marks := TagMarks("html", []string{c.text})
		pairs := TagPairs(marks)
		var need []string
		for i := range marks {
			if NeedsEnd(marks, pairs, i) {
				need = append(need, marks[i].Name)
			}
		}
		if got := strings.Join(need, " "); got != c.need {
			t.Errorf("%s: %q need an end, want %q", c.name, got, c.need)
		}
	}
	marks := TagMarks("html", []string{"<a><b></b><c>", "d</c></a>"})
	if open := OpenTags(marks, buffer.Pos{Line: 1}); len(open) != 2 || marks[open[1]].Name != "c" || marks[open[1]].End != (buffer.Pos{Col: 13}) {
		t.Errorf("open: %v of %+v", open, marks)
	}
}

// Whatever is half typed, reading ends and places are in the text.
func FuzzTagMarks(f *testing.F) {
	for _, s := range []string{"<a b={`${<c/>}`}>", "return <a>{b}</", "<a<b<c>", "/[/]<a>/", "<a '", "}<>}"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, lang := range []string{"tsx", "vue", "svelte", "astro"} {
			lines := strings.Split(s, "\n")
			for _, m := range TagMarks(lang, lines) {
				if line := lines[m.At.Line]; !strings.HasPrefix(line[m.At.Col:], m.Name) || m.Done && (m.End.Col < 1 || m.End.Col > len(lines[m.End.Line]) || lines[m.End.Line][m.End.Col-1] != '>') {
					t.Fatalf("%s: %+v is not in %q", lang, m, s)
				}
			}
		}
	})
}

// TestTagMarksOfRealFiles balances every tag of a project, when one is
// named: PENNE_TAG_FILES=<folder>.
func TestTagMarksOfRealFiles(t *testing.T) {
	root := os.Getenv("PENNE_TAG_FILES")
	if root == "" {
		t.Skip("set PENNE_TAG_FILES to a folder")
	}
	files, bad := 0, 0
	err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		lang, ok := Language(path)
		if err != nil || !e.Type().IsRegular() || !ok || !HasTags(lang) {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil || len(b) > 256<<10 {
			return err
		}
		marks := TagMarks(lang, strings.Split(string(b), "\n"))
		files++
		for i, end := range TagPairs(marks) {
			if m := marks[i]; end < 0 && !m.Closing && !m.Alone {
				bad++
				t.Logf("%s:%d: <%s> has no end", path, m.At.Line+1, m.Name)
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d files, %d with a tag left open", files, bad)
}
