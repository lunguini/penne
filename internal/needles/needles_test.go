package needles

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/penne/internal/diff"
)

func TestAnalyzeOrdersByKindAndCapsFindings(t *testing.T) {
	files := []InputFile{
		{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() {\n\twork()\n}"), NewLines: splitLines("package p\n\nfunc f() {\n\truntime.Breakpoint()\n\twork()\n}")},
		{Path: "p/a.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() error {\n\treturn nil\n}"), NewLines: splitLines("package p\n\nfunc f() error {\n\treturn nil //nolint:nilnil\n}")},
		{Path: "p/a_test.go", Language: "go", OldLines: splitLines("package p\n\nfunc TestA(t *testing.T) {\n\twork()\n}"), NewLines: splitLines("package p\n\nfunc TestA(t *testing.T) {\n\tt.Skip(\"x\")\n\twork()\n}")},
	}
	got := Analyze(context.Background(), files, Budget{})
	want := []Kind{TestsWeakened, CheckerSilenced, Leftover}
	if len(got.Findings) != len(want) || got.Omitted != 0 || got.Truncated {
		t.Fatalf("Analyze() = %#v", got)
	}
	for i, kind := range want {
		if got.Findings[i].Kind != kind {
			t.Fatalf("finding %d is %s, want %s: %#v", i, got.Findings[i].Kind, kind, got.Findings)
		}
	}
	got = Analyze(context.Background(), files, Budget{MaxFindings: 2})
	if len(got.Findings) != 2 || got.Omitted != 1 {
		t.Fatalf("cap of two = %d findings, %d omitted: %#v", len(got.Findings), got.Omitted, got)
	}
	var many []InputFile
	for i := range DefaultFindings + 3 {
		f := files[0]
		f.Path = fmt.Sprintf("p/%02d.go", i)
		many = append(many, f)
	}
	if got = Analyze(context.Background(), many, Budget{}); got.Omitted != 3 || len(got.Findings) != DefaultFindings {
		t.Fatalf("the default cap: %d findings, %d omitted", len(got.Findings), got.Omitted)
	}
	if got = Analyze(context.Background(), many, Budget{MaxFindings: 99}); got.Omitted != 0 || len(got.Findings) != len(many) {
		t.Fatalf("a caller may ask for more: %d findings, %d omitted", len(got.Findings), got.Omitted)
	}
}

func TestErrorsComeBeforeSilencedCheckers(t *testing.T) {
	if !less(Finding{Kind: ErrorsDropped, Path: "z"}, Finding{Kind: CheckerSilenced, Path: "a"}) {
		t.Fatal("a silenced checker comes before a dropped error")
	}
}

// Analyzing again reads only what is not as it was, and that by the whole
// change: a line another file lost makes this one's a move.
func TestMemoryReadsOnlyWhatChanged(t *testing.T) {
	stop := InputFile{Path: "p/a.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() {\n\twork()\n}"), NewLines: splitLines("package p\n\nfunc f() {\n\truntime.Breakpoint()\n\twork()\n}")}
	other := InputFile{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc g() {}"), NewLines: splitLines("package p\n\nfunc g() { work() }")}
	var m Memory
	if got := m.Analyze(context.Background(), []InputFile{stop, other}, Budget{}); len(got.Findings) != 1 {
		t.Fatalf("first: %#v", got)
	}
	for key, found := range m.found { // what is known is told, not read again
		for i := range found {
			m.found[key][i].Message = "known"
		}
	}
	got := m.Analyze(context.Background(), []InputFile{other, stop}, Budget{})
	if len(got.Findings) != 1 || got.Findings[0].Message != "known" {
		t.Fatalf("again: %#v", got)
	}
	other.OldLines = splitLines("package p\n\nfunc g() {\n\truntime.Breakpoint()\n}")
	if got = m.Analyze(context.Background(), []InputFile{stop, other}, Budget{}); len(got.Findings) != 0 {
		t.Fatalf("the stop moved here from the other file: %#v", got)
	}
	if len(m.found) != 2 {
		t.Fatalf("%d files kept", len(m.found))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stop.NewLines = append(stop.NewLines, "// end")
	if got = m.Analyze(ctx, []InputFile{stop}, Budget{}); !got.Truncated {
		t.Fatal("a cancelled analysis says it is whole")
	}
	if got = m.Analyze(context.Background(), []InputFile{stop}, Budget{}); len(got.Findings) != 1 {
		t.Fatalf("a file given up half way is taken for clean: %#v", got)
	}
}

func TestAnalyzeStopsAtItsBudget(t *testing.T) {
	nolint := InputFile{Path: "p/a.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() error {\n\treturn nil\n}"), NewLines: splitLines("package p\n\nfunc f() error {\n\treturn nil //nolint:nilnil\n}")}
	prints := InputFile{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc g() {}"), NewLines: splitLines("package p\n\nfunc g() {\n\truntime.Breakpoint()\n}")}

	got := Analyze(context.Background(), []InputFile{nolint, prints}, Budget{MaxFiles: 1})
	if !got.Truncated || got.Unread != 1 || len(got.Findings) != 1 || got.Findings[0].Kind != CheckerSilenced {
		t.Fatalf("one file read: %#v", got)
	}
	got = Analyze(context.Background(), []InputFile{prints, nolint}, Budget{MaxLines: 10})
	if !got.Truncated || len(got.Findings) != 1 || got.Findings[0].Kind != Leftover {
		t.Fatalf("lines spent on the first file: %#v", got)
	}
	enough := sideBytes(prints.OldLines) + sideBytes(prints.NewLines)
	got = Analyze(context.Background(), []InputFile{prints, nolint}, Budget{MaxBytes: enough})
	if !got.Truncated || len(got.Findings) != 1 || got.Findings[0].Kind != Leftover {
		t.Fatalf("bytes spent on the first file: %#v", got)
	}
	got = Analyze(context.Background(), []InputFile{nolint}, Budget{MaxFileBytes: 20})
	if !got.Truncated || len(got.Findings) != 0 {
		t.Fatalf("a side over MaxFileBytes is skipped: %#v", got)
	}
	nolint.NewLines = append(nolint.NewLines, "// "+strings.Repeat("x", 400))
	got = Analyze(context.Background(), []InputFile{nolint, prints}, Budget{MaxFileBytes: 200})
	if !got.Truncated || got.Unread != 1 || len(got.Findings) != 1 || got.Findings[0].Path != "p/b.go" {
		t.Fatalf("one large file keeps the next from being read: %#v", got)
	}
}

func TestAnalyzeStopsAtOnceWhenCancelled(t *testing.T) {
	file := InputFile{Path: "p/a.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() error {\n\treturn nil\n}"), NewLines: splitLines("package p\n\nfunc f() error {\n\treturn nil //nolint:nilnil\n}")}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	got := Analyze(ctx, []InputFile{file}, Budget{})
	if len(got.Findings) != 0 || time.Since(started) > 50*time.Millisecond {
		t.Fatalf("a cancelled Analyze() = %#v after %v", got, time.Since(started))
	}
	// Done while a file is being read: nothing of it is reported.
	slow := []InputFile{file, file, file, file, file}
	got = Analyze(context.Background(), slow, Budget{MaxDuration: time.Microsecond})
	if time.Since(started) > time.Second {
		t.Fatalf("a budget of a microsecond took %v", time.Since(started))
	}
	_ = got
}

func TestAnalyzeUsesAGivenDiffOrChecksIt(t *testing.T) {
	old := splitLines("package p\n\nfunc f() error {\n\treturn nil\n}")
	new := splitLines("package p\n\nfunc f() error {\n\treturn nil //nolint:nilnil\n}")
	ops := diff.Lines(old, new)
	one := Analyze(context.Background(), []InputFile{{Path: "p/a.go", Language: "go", OldLines: old, NewLines: new, Diff: ops}}, Budget{})
	none := Analyze(context.Background(), []InputFile{{Path: "p/a.go", Language: "go", OldLines: old, NewLines: new}}, Budget{})
	if len(one.Findings) != 1 || len(none.Findings) != 1 || one.Findings[0].Message != none.Findings[0].Message {
		t.Fatalf("with a diff %#v, without %#v", one, none)
	}
	// A diff that does not describe the lines is recomputed, not trusted.
	stale := []diff.Op{{Kind: diff.Equal, A0: 0, A1: len(old), B0: 0, B1: len(new)}}
	got := Analyze(context.Background(), []InputFile{{Path: "p/a.go", Language: "go", OldLines: old, NewLines: new, Diff: stale}}, Budget{})
	if len(got.Findings) != 1 {
		t.Fatalf("a stale diff hid the finding: %#v", got)
	}
}

func TestAnalyzeSkipsWhatItCannotRead(t *testing.T) {
	files := []InputFile{
		{Path: "p/a.go", Language: "go", OldLines: nil, NewLines: splitLines("not go at all {{{")},
		{Path: "p/b.txt", Language: "", OldLines: splitLines("nothing"), NewLines: splitLines("nolint: everything")},
		{Path: "p/c.go", Language: "go", OldLines: splitLines("package p"), NewLines: splitLines("package p")},
	}
	got := Analyze(context.Background(), files, Budget{})
	if len(got.Findings) != 0 || got.Truncated {
		t.Fatalf("unreadable or unchanged files give nothing: %#v", got)
	}
	// A conflict marker is read even where nothing parses.
	files[0].NewLines = splitLines("package p\n<<<<<<< HEAD\nfunc ours() {}\n=======\nfunc theirs() {}\n>>>>>>> other")
	got = Analyze(context.Background(), files[:1], Budget{})
	if len(got.Findings) != 1 || got.Findings[0].Kind != Leftover || got.Findings[0].StartLine != 2 || got.Findings[0].EndLine != 6 {
		t.Fatalf("conflict block: %#v", got)
	}
}

// benchFile is a hundred lines of ordinary Go on each side, a ninth of the
// lines changed: a hundred of them make the review budget's 20k changed lines.
func benchFile(i int) InputFile {
	old, new := make([]string, 0, 110), make([]string, 0, 110)
	head := []string{"package bench", "", "import (", "\t\"context\"", "\t\"io\"", "\t\"sync\"", ")", ""}
	old, new = append(old, head...), append(new, head...)
	for f := 0; f < 9; f++ {
		body := []string{
			fmt.Sprintf("func step%d%d(c io.Closer, ctx context.Context, n int) error {", i, f),
			fmt.Sprintf("\tmu := &sync.Mutex{} // step %d%d", i, f),
			"\tmu.Lock()",
			"\tdefer mu.Unlock()",
			"\tctx, cancel := context.WithTimeout(ctx, 5*time.Second)",
			fmt.Sprintf("\tdefer cancel() // v%d", f),
			fmt.Sprintf("\tif err := read(n); err != nil { // step %d%d", i, f),
			"\t\treturn err",
			"\t}",
			"\t_ = c",
			"\treturn nil",
			"}",
			"",
		}
		changed := append([]string(nil), body...)
		changed[4] = "\tctx, cancel := context.WithTimeout(ctx, 10*time.Second)"
		changed[6] = fmt.Sprintf("\tif err := read(n); err != nil { // changed %d%d", i, f)
		changed[7] = "\t\tlog.Print(err)"
		changed[9] = "\t_, _ = c, err"
		old = append(old, body...)
		new = append(new, changed...)
	}
	return InputFile{Path: fmt.Sprintf("p/file%d.go", i), Language: "go", OldLines: old, NewLines: new}
}

func BenchmarkAnalyze100Files20KChangedLines(b *testing.B) {
	files := make([]InputFile, 100)
	changed := 0
	for i := range files {
		files[i] = benchFile(i)
		changed += len(files[i].OldLines) + len(files[i].NewLines)
	}
	if changed < 20_000 {
		b.Fatalf("the fixture has %d changed lines, want 20k", changed)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := Analyze(context.Background(), files, Budget{})
		b.StopTimer()
		if got.Truncated {
			b.Fatalf("the default budget did not finish: %#v", got)
		}
		if len(got.Findings) == 0 {
			b.Fatalf("the fixture found nothing")
		}
		b.StartTimer()
	}
}

func FuzzAnalyze(f *testing.F) {
	f.Add("go", "p/value.go", "package p\nfunc f() { err := read() }", "package p\nfunc f() { _ = read() }")
	f.Add("go", "p/value_test.go", "package p\nfunc TestValue(t *testing.T) { t.Fatal() }", "package p\nfunc TestValue(t *testing.T) { t.Skip() }")
	f.Add("go", "p/value.go", "package p", "package p\n<<<<<<< HEAD\n=======\n>>>>>>> x")
	f.Add("go", "p/value.go", "package p\nfunc f() {\n\tdefer c.Close()\n}", "")
	f.Add("javascript", "p/value.test.js", "it(\"works\", () => {})", "it.only(\"works\", () => {})")
	f.Add("typescript", "p/value.ts", "const x = 1", "// @ts-ignore\nconst x = await read()")
	f.Add("python", "p/test_value.py", "def test_value():\n    assert 1", "@pytest.mark.skip\ndef test_value():\n    assert 1")
	f.Add("rust", "p/value.rs", "fn f() {}", "#[allow(dead_code)]\nfn f() { todo!() }")
	f.Add("java", "p/Value.java", "class V { void f() {} }", "class V { @SuppressWarnings(\"x\") void f() {} }")
	f.Add("json", "tsconfig.json", "{\"strict\": true}", "{\"strict\": false}")
	f.Add("markdown", "README.md", "Title\n=====", "<<<<<<< HEAD\nTitle\n=======\n>>>>>>> x")
	f.Add("", "p/none", "\x00\xff\xfe", "<<<<<<<")
	f.Add("go", "p/value.go", strings.Repeat("func f() { err := read() }\n", 300), strings.Repeat("func f() { _ = read() }\n", 300))
	f.Add("go", "p/value.go", "package p\nfunc f() { s := \"\\\"\" }", "package p\nfunc f() { s := ` raw \n string ` }")
	f.Fuzz(func(t *testing.T, language, path, old, new string) {
		if len(language)+len(path)+len(old)+len(new) > 16<<10 {
			t.Skip()
		}
		Analyze(context.Background(), []InputFile{
			{Path: path, Language: language, OldLines: splitLines(old), NewLines: splitLines(new)},
			{Path: path + "x", Language: language, OldLines: splitLines(new), NewLines: splitLines(old)},
		}, Budget{MaxDuration: 20 * time.Millisecond, MaxBytes: 32 << 10, MaxLines: 2048})
	})
}

func TestASilencerWithItsReasonIsExplainedAndComesLast(t *testing.T) {
	files := []InputFile{
		{Path: "p/a.go", Language: "go", OldLines: splitLines("package p\n\nfunc a() {}"), NewLines: splitLines("package p\n\nfunc a() {} //nolint:revive // public API: renaming would break users")},
		{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc b() {}"), NewLines: splitLines("package p\n\nfunc b() {} //nolint:revive")},
		{Path: "p/c.go", Language: "go", OldLines: splitLines("package p\n\nfunc c() {}"), NewLines: splitLines("package p\n\nfunc c() {}\n\n//nolint:staticcheck // kept for the old clients until they move\nfunc d() {}")},
	}
	files = append(files, InputFile{Path: "p/D.java", Language: "java", OldLines: splitLines("class D {\n    public static D INSTANCE;\n}"), NewLines: splitLines("class D {\n    // Set while the class loads, so thread-safe; read after that only.\n    @SuppressWarnings(\"ConstantField\")\n    public static volatile D INSTANCE;\n}")})
	got := Analyze(context.Background(), files, Budget{})
	if len(got.Findings) != 4 {
		t.Fatalf("four silencings: %#v", got)
	}
	byPath := map[string]Finding{}
	for _, f := range got.Findings {
		byPath[f.Path] = f
	}
	if got.Findings[0].Path != "p/b.go" || got.Findings[0].Explained || !strings.Contains(got.Findings[0].Message, "nolint") {
		t.Fatalf("the one without a reason comes first: %#v", got.Findings)
	}
	a, c, d := byPath["p/a.go"], byPath["p/c.go"], byPath["p/D.java"]
	if !a.Explained || !strings.Contains(a.Evidence, "public API: renaming would break users") {
		t.Fatalf("a reason on the line makes it explained, with the reason kept: %#v", a)
	}
	if !c.Explained || !strings.Contains(c.Evidence, "kept for the old clients") {
		t.Fatalf("a reason after a directive on its own line: %#v", c)
	}
	if !d.Explained || !strings.Contains(d.Evidence, "Set while the class loads") {
		t.Fatalf("an annotation with its reason above it is explained: %#v", d)
	}
}

func TestALinterUpgradeIsOneFindingForTheChange(t *testing.T) {
	var files []InputFile
	for i := 0; i < 6; i++ {
		files = append(files, InputFile{Path: fmt.Sprintf("p/file%d.go", i), Language: "go", OldLines: splitLines("package p\n\nfunc f() error {\n\treturn nil\n}"), NewLines: splitLines("package p\n\nfunc f() error {\n\treturn nil // type: ignore\n}")})
		files[i].NewLines = splitLines(fmt.Sprintf("package p\n\nfunc f() error {\n\treturn nil //nolint:nilnil%d // because the callers accept it\n}", i))
	}
	got := Analyze(context.Background(), files, Budget{})
	if len(got.Findings) != 1 || got.Findings[0].Kind != CheckerSilenced {
		t.Fatalf("six files silence a checker: %#v", got)
	}
	f := got.Findings[0]
	if !strings.HasPrefix(f.Message, "6 files silence the checker: 6 directives.") || !f.Explained {
		t.Fatalf("one finding for the change, explained: %#v", f)
	}
	if len(f.Places) != 6 || f.Places[0] != (Place{"p/file0.go", 4}) || f.Places[5] != (Place{"p/file5.go", 4}) {
		t.Fatalf("it tells every place: %#v", f.Places)
	}
	// Up to five files, each file keeps its own.
	got = Analyze(context.Background(), files[:5], Budget{})
	if len(got.Findings) != 5 {
		t.Fatalf("five files keep a finding each: %#v", got)
	}
}

func TestCommentedOutCodeIsOneFindingPerBlock(t *testing.T) {
	old := "package p\n\n// f works.\nfunc f() {\n\tx := read()\n\tif x == nil {\n\t\treturn\n\t}\n\n\ty := decode(x)\n\twork(y)\n}"
	for name, tc := range map[string]struct {
		new        string
		start, end int
	}{
		"lines that match nothing between": {"package p\n\n// f works.\nfunc f() {\n\t// Off for now:\n\t// x := read()\n\t// if x == nil {\n\t// \treturn\n\t// }\n\t//\n\t// y := decode(x)\n\twork(3)\n}", 5, 11},
		"a blank line between":             {"package p\n\n// f works.\nfunc f() {\n\t// x := read()\n\t// if x == nil {\n\t// \treturn\n\t// }\n\n\t// y := decode(x)\n\twork(3)\n}", 5, 10},
		"an older comment above is not it": {"package p\n\n// f works.\n//func f() {\n//\tx := read()\n//}\n", 4, 6},
		"a block comment around the lines": {"package p\n\n// f works.\nfunc f() {\n\t/*\n\tx := read()\n\tif x == nil {\n\t\treturn\n\t}\n\n\ty := decode(x)\n\twork(y)\n\t*/\n}", 5, 13},
	} {
		got := Analyze(context.Background(), []InputFile{{Path: "p/f.go", Language: "go", OldLines: splitLines(old), NewLines: splitLines(tc.new)}}, Budget{})
		if len(got.Findings) != 1 || got.Findings[0].Kind != Leftover || got.Findings[0].StartLine != tc.start || got.Findings[0].EndLine != tc.end {
			t.Errorf("%s: want one finding over %d-%d: %#v", name, tc.start, tc.end, got)
		}
	}
}

func TestEvidenceNeverShowsACredential(t *testing.T) {
	line := "\tuse(\"ghp_" + "dF7qL0zX9mB3vK8sQ2wR5tY1uI6oP4eAbCdE\")"
	got := Analyze(context.Background(), []InputFile{{Path: "p/f.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() {\n" + line + "\n}"), NewLines: splitLines("package p\n\nfunc f() {\n//" + line + "\n}")}}, Budget{})
	if len(got.Findings) != 2 {
		t.Fatalf("the commented line and its credential: %#v", got)
	}
	for _, f := range got.Findings {
		if strings.Contains(f.Evidence+f.Message, "dF7qL0") {
			t.Fatalf("the credential is shown: %#v", f)
		}
	}
}
