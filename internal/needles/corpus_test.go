package needles

import (
	"context"
	"strings"
	"testing"
	"time"
)

// corpusCase is one change: a positive case expects a finding of want at the
// line holding at (on side), a negative one none of that kind, and with noOther
// none at all.
type corpusCase struct {
	name    string
	path    string
	oldPath string
	atPath  string // where the expected finding is, when not in path
	atLine  int    // its line there, when the lines are not in this file's text
	lang    string
	old     string
	new     string
	want    Kind
	at      string
	side    Side
	extra   []InputFile
	noOther bool
	message string // the whole message expected, when it matters
	only    bool   // a positive case's finding is the only one
}

func runCorpus(t *testing.T, tc corpusCase) Report {
	t.Helper()
	files := []InputFile{{Path: tc.path, OldPath: tc.oldPath, Language: tc.lang, OldLines: splitLines(tc.old), NewLines: splitLines(tc.new)}}
	files = append(files, tc.extra...)
	return Analyze(context.Background(), files, Budget{MaxDuration: 5 * time.Second})
}

func lineWith(lines []string, at string) int {
	for i, line := range lines {
		if strings.Contains(line, at) {
			return i + 1
		}
	}
	return 0
}

func checkCorpus(t *testing.T, cases []corpusCase, positive bool) map[Kind]int {
	t.Helper()
	counts := map[Kind]int{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runCorpus(t, tc)
			var found *Finding
			for i := range got.Findings {
				if got.Findings[i].Kind == tc.want {
					found = &got.Findings[i]
					break
				}
			}
			if !positive {
				if found != nil {
					t.Fatalf("false positive for %q: %#v", tc.want, got.Findings)
				}
				if tc.noOther && len(got.Findings) > 0 {
					t.Fatalf("expected no finding: %#v", got.Findings)
				}
				counts[tc.want]++
				return
			}
			if found == nil {
				t.Fatalf("no %q finding: %#v", tc.want, got)
			}
			path := tc.path
			if tc.atPath != "" {
				path = tc.atPath
			}
			want := tc.atLine
			if want == 0 {
				lines := splitLines(tc.new)
				if tc.side == OldSide {
					lines = splitLines(tc.old)
				}
				want = lineWith(lines, tc.at)
			}
			if want == 0 || found.StartLine > want || found.EndLine < want {
				t.Fatalf("finding at %d-%d, want the line of %q (%d): %#v", found.StartLine, found.EndLine, tc.at, want, *found)
			}
			if found.Path != path || found.Side != tc.side || found.Message == "" || found.Evidence == "" {
				t.Fatalf("incomplete finding: %#v", *found)
			}
			if strings.Contains(strings.ToLower(found.Evidence), "ghp_") {
				t.Fatalf("a credential's value is in the evidence: %#v", *found)
			}
			if tc.message != "" && found.Message != tc.message {
				t.Fatalf("message %q, want %q", found.Message, tc.message)
			}
			if tc.only && len(got.Findings) != 1 {
				t.Fatalf("want one finding: %#v", got.Findings)
			}
			counts[tc.want]++
		})
	}
	return counts
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

const goTestHead = "package p\n\nimport \"testing\"\n\n"

func TestTrueCases(t *testing.T) {
	cases := []corpusCase{
		// Tests weakened.
		{name: "go skip added to a running test", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "t.Skip(",
			old: goTestHead + "func TestValue(t *testing.T) {\n\tif value() != 1 {\n\t\tt.Fatal()\n\t}\n}",
			new: goTestHead + "func TestValue(t *testing.T) {\n\tt.Skip(\"pending\")\n\tif value() != 1 {\n\t\tt.Fatal()\n\t}\n}"},
		{name: "go skip now added", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "SkipNow",
			old: goTestHead + "func TestValue(t *testing.T) {\n\twork()\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\tt.SkipNow()\n\twork()\n}"},
		{name: "go skip in a subtest added", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "t.Skip(",
			old: goTestHead + "func TestValue(t *testing.T) {\n\tt.Run(\"a\", func(t *testing.T) { work() })\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\tt.Run(\"a\", func(t *testing.T) { t.Skip(\"x\") })\n}"},
		{name: "go assertion removed", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: OldSide, at: "Equal(t, want, got)",
			old: goTestHead + "func TestValue(t *testing.T) {\n\trequire.Equal(t, want, got)\n\trequire.NoError(t, err)\n}",
			new: goTestHead + "func TestValue(t *testing.T) {\n\trequire.NoError(t, err)\n}"},
		{name: "go assertion weakened", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "NotNil",
			old: goTestHead + "func TestValue(t *testing.T) {\n\trequire.Equal(t, want, got)\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\trequire.NotNil(t, got)\n}"},
		{name: "go require became assert", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "assert.Equal",
			old: goTestHead + "func TestValue(t *testing.T) {\n\trequire.Equal(t, want, got)\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\tassert.Equal(t, want, got)\n}"},
		{name: "javascript focus added", path: "p/value.test.js", lang: "javascript", want: TestsWeakened, side: NewSide, at: "it.only(",
			old: "it(\"works\", () => {\n  expect(1).toBe(1)\n})", new: "it.only(\"works\", () => {\n  expect(1).toBe(1)\n})"},
		{name: "javascript disabled", path: "p/value.test.js", lang: "javascript", want: TestsWeakened, side: NewSide, at: "xit(",
			old: "it(\"works\", () => {\n  expect(1).toBe(1)\n})", new: "xit(\"works\", () => {\n  expect(1).toBe(1)\n})"},
		{name: "typescript skip by name", path: "p/value.test.ts", lang: "typescript", want: TestsWeakened, side: NewSide, at: "test.skip(",
			old: "test(\"works\", () => {\n  expect(1).toBe(1)\n})\n\ntest(\"other\", () => {})", new: "test(\"works\", () => {\n  expect(1).toBe(1)\n})\n\ntest.skip(\"other\", () => {})"},
		{name: "pytest skip added", path: "p/test_value.py", lang: "python", want: TestsWeakened, side: NewSide, at: "@pytest.mark.skip",
			old: "def test_value():\n    assert value() == 1", new: "@pytest.mark.skip\ndef test_value():\n    assert value() == 1"},
		{name: "rust ignore added", path: "p/value_test.rs", lang: "rust", want: TestsWeakened, side: NewSide, at: "#[ignore]",
			old: "#[test]\nfn value() {\n    assert_eq!(1, 1);\n}", new: "#[test]\n#[ignore]\nfn value() {\n    assert_eq!(1, 1);\n}"},
		{name: "java disabled added", path: "p/ValueTest.java", lang: "java", want: TestsWeakened, side: NewSide, at: "@Disabled",
			old: "class ValueTest {\n    @Test\n    void value() {\n        assertEquals(1, 1);\n    }\n}", new: "class ValueTest {\n    @Test\n    @Disabled\n    void value() {\n        assertEquals(1, 1);\n    }\n}"},
		// A test commented out, or that can never run.
		{name: "go test commented out", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "//func TestLate", message: "TestLate was commented out.", only: true,
			old: goTestHead + "func TestLate(t *testing.T) {\n\tt.Parallel()\n\n\tgot := late()\n\tif got != 1 {\n\t\tt.Fatal(got)\n\t}\n}\n\nfunc TestKept(t *testing.T) {}",
			new: goTestHead + "// flaky\n//func TestLate(t *testing.T) {\n//\tt.Parallel()\n//\n//\tgot := late()\n//\tif got != 1 {\n//\t\tt.Fatal(got)\n//\t}\n//}\n\nfunc TestKept(t *testing.T) {}"},
		{name: "go tests in a block comment", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "/*", message: "TestA and 1 more were commented out.", only: true,
			old: goTestHead + "func TestA(t *testing.T) {\n\tcheck(t, a())\n}\n\nfunc TestB(t *testing.T) {\n\tcheck(t, b())\n}\n\nfunc check(t *testing.T, ok bool) {}",
			new: goTestHead + "/*\nfunc TestA(t *testing.T) {\n\tcheck(t, a())\n}\n\nfunc TestB(t *testing.T) {\n\tcheck(t, b())\n}\n*/\n\nfunc check(t *testing.T, ok bool) {}"},
		{name: "go subtest commented out", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "//\tt.Run(\"b\"", message: "A subtest of TestValue, \"b\", was commented out.", only: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\tt.Run(\"a\", func(t *testing.T) { work(t, 1) })\n\tt.Run(\"b\", func(t *testing.T) {\n\t\twork(t, 2)\n\t})\n}",
			new: goTestHead + "func TestValue(t *testing.T) {\n\tt.Run(\"a\", func(t *testing.T) { work(t, 1) })\n//\tt.Run(\"b\", func(t *testing.T) {\n//\t\twork(t, 2)\n//\t})\n}"},
		{name: "go table case commented out", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "//{", message: "A case of TestValue, \"empty body\", was commented out.", only: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\tcases := []struct{ name, in string }{\n\t\t{\n\t\t\tname: \"body\",\n\t\t\tin: \"x\",\n\t\t},\n\t\t{\n\t\t\tname: \"empty body\",\n\t\t\tin: \"\",\n\t\t},\n\t}\n\tfor _, tc := range cases {\n\t\twork(t, tc.in)\n\t}\n}",
			new: goTestHead + "func TestValue(t *testing.T) {\n\tcases := []struct{ name, in string }{\n\t\t{\n\t\t\tname: \"body\",\n\t\t\tin: \"x\",\n\t\t},\n\t\t//{\n\t\t//\tname: \"empty body\",\n\t\t//\tin: \"\",\n\t\t//},\n\t}\n\tfor _, tc := range cases {\n\t\twork(t, tc.in)\n\t}\n}"},
		{name: "go assertion commented out", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "// require.Equal", message: "An assertion in TestValue was commented out.", only: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\tgot := value()\n\trequire.Equal(t, 1, got)\n\trequire.NoError(t, err)\n}",
			new: goTestHead + "func TestValue(t *testing.T) {\n\tgot := value()\n\t// require.Equal(t, 1, got)\n\trequire.NoError(t, err)\n}"},
		{name: "javascript case commented out", path: "p/value.test.js", lang: "javascript", want: TestsWeakened, side: NewSide, at: "// it('waits'", message: "\"waits\" was commented out.", only: true,
			old: "describe('queue', () => {\n  it('runs', () => {\n    expect(run()).toBe(1)\n  })\n  it('waits', () => {\n    expect(wait()).toBe(2)\n  })\n})", new: "describe('queue', () => {\n  it('runs', () => {\n    expect(run()).toBe(1)\n  })\n  // it('waits', () => {\n  //   expect(wait()).toBe(2)\n  // })\n})"},
		{name: "python test commented out", path: "p/test_value.py", lang: "python", want: TestsWeakened, side: NewSide, at: "# def test_late", message: "test_late was commented out.", only: true,
			old: "def test_kept():\n    assert kept() == 1\n\n\ndef test_late():\n    assert late() == 2", new: "def test_kept():\n    assert kept() == 1\n\n\n# def test_late():\n#     assert late() == 2"},
		{name: "rust test commented out beside its code", path: "src/value.rs", lang: "rust", want: TestsWeakened, side: NewSide, at: "// fn late()", message: "late was commented out.", only: true,
			old: "fn f() {}\n\n#[test]\nfn late() {\n    assert_eq!(f(), ());\n}", new: "fn f() {}\n\n// #[test]\n// fn late() {\n//     assert_eq!(f(), ());\n// }"},
		{name: "java test commented out", path: "p/ValueTest.java", lang: "java", want: TestsWeakened, side: NewSide, at: "// void late()", message: "late was commented out.", only: true,
			old: "class ValueTest {\n    @Test\n    void late() {\n        assertEquals(1, late.value());\n    }\n}", new: "class ValueTest {\n    // @Test\n    // void late() {\n    //     assertEquals(1, late.value());\n    // }\n}"},
		{name: "go test under if false", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "if false {",
			old: goTestHead + "func TestValue(t *testing.T) {\n\tcheck(t, value())\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\tif false {\n\t\tcheck(t, value())\n\t}\n}"},
		{name: "javascript test under if false", path: "p/value.test.js", lang: "javascript", want: TestsWeakened, side: NewSide, at: "if (false) {",
			old: "it('works', () => {\n  run()\n})", new: "if (false) {\n  it('works', () => {\n    run()\n  })\n}"},
		{name: "python test under if False", path: "p/test_value.py", lang: "python", want: TestsWeakened, side: NewSide, at: "if False:",
			old: "def test_value():\n    assert value() == 1", new: "def test_value():\n    if False:\n        assert value() == 1"},
		{name: "go tests behind a dead tag", path: "p/value_test.go", lang: "go", want: TestsWeakened, side: NewSide, at: "//go:build",
			old: goTestHead + "func TestValue(t *testing.T) { work(t) }", new: "//go:build linux && ignore\n\n" + goTestHead + "func TestValue(t *testing.T) { work(t) }"},
		// A checker silenced.
		{name: "go nolint line", path: "p/value.go", lang: "go", want: CheckerSilenced, side: NewSide, at: "nolint",
			old: "package p\n\nfunc f() error {\n\treturn nil\n}", new: "package p\n\nfunc f() error {\n\treturn nil //nolint:nilerr // no commits yet\n}"},
		{name: "go nolint comment line", path: "p/value.go", lang: "go", want: CheckerSilenced, side: NewSide, at: "nolint",
			old: "package p\n\nfunc f() {}", new: "package p\n\n//nolint:unused // kept for the menu\nfunc f() {}"},
		{name: "go lint ignore", path: "p/value.go", lang: "go", want: CheckerSilenced, side: NewSide, at: "lint:ignore",
			old: "package p\n\nfunc f() {}", new: "package p\n\n//lint:ignore U1000 kept for later\nfunc f() {}"},
		{name: "eslint disabled", path: "p/value.js", lang: "javascript", want: CheckerSilenced, side: NewSide, at: "eslint-disable",
			old: "function f() {\n  return x == 1\n}", new: "// eslint-disable-next-line eqeqeq\nfunction f() {\n  return x == 1\n}"},
		{name: "typescript ignored", path: "p/value.ts", lang: "typescript", want: CheckerSilenced, side: NewSide, at: "@ts-ignore",
			old: "const n: number = value()", new: "// @ts-ignore\nconst n: number = value()"},
		{name: "python noqa", path: "p/value.py", lang: "python", want: CheckerSilenced, side: NewSide, at: "noqa",
			old: "value = 1", new: "value = 1  # noqa: E501"},
		{name: "python type ignored", path: "p/value.py", lang: "python", want: CheckerSilenced, side: NewSide, at: "type: ignore",
			old: "value = 1", new: "value = 1  # type: ignore[attr-defined]"},
		{name: "rust allow", path: "p/value.rs", lang: "rust", want: CheckerSilenced, side: NewSide, at: "allow",
			old: "fn value() -> i32 { 1 }", new: "#[allow(clippy::unwrap_used)]\nfn value() -> i32 { 1 }"},
		{name: "java suppressed", path: "p/Value.java", lang: "java", want: CheckerSilenced, side: NewSide, at: "SuppressWarnings",
			old: "class Value {\n    void f() {}\n}", new: "class Value {\n    @SuppressWarnings(\"unchecked\")\n    void f() {}\n}"},
		{name: "strict turned off", path: "tsconfig.json", lang: "json", want: CheckerSilenced, side: NewSide, at: "strict",
			old: "{\n  \"compilerOptions\": {\n    \"strict\": true\n  }\n}", new: "{\n  \"compilerOptions\": {\n    \"strict\": false\n  }\n}"},
		{name: "lib check skipped", path: "tsconfig.json", lang: "json", want: CheckerSilenced, side: NewSide, at: "skipLibCheck",
			old: "{\"compilerOptions\": {\"skipLibCheck\": false}}", new: "{\"compilerOptions\": {\"skipLibCheck\": true}}"},
		{name: "eslint rule relaxed", path: ".eslintrc.json", lang: "json", want: CheckerSilenced, side: NewSide, at: "no-unused-vars",
			old: "{\"rules\": {\"no-unused-vars\": \"error\"}}", new: "{\"rules\": {\"no-unused-vars\": \"warn\"}}"},
		{name: "several nolints grouped", path: "p/value.go", lang: "go", want: CheckerSilenced, side: NewSide, at: "return nil //nolint",
			old: "package p\n\nfunc a() error { return nil }\n\nfunc b() error { return nil }\n\nfunc c() error { return nil }",
			new: "package p\n\nfunc a() error { return nil //nolint:nilnil\n}\n\nfunc b() error { return nil //nolint:nilnil\n}\n\nfunc c() error { return nil //nolint:nilnil\n}"},
		// Errors dropped.
		{name: "go err to blank", path: "p/value.go", lang: "go", want: ErrorsDropped, side: NewSide, at: "_ = read()",
			old: "package p\n\nfunc f() {\n\terr := read()\n\t_ = err\n}", new: "package p\n\nfunc f() {\n\t_ = read()\n}"},
		{name: "go second result to blank", path: "p/value.go", lang: "go", want: ErrorsDropped, side: NewSide, at: "value, _ := read()",
			old: "package p\n\nfunc f() {\n\tvalue, err := read()\n\t_ = value\n\t_ = err\n}", new: "package p\n\nfunc f() {\n\tvalue, _ := read()\n\t_ = value\n}"},
		{name: "go named error to blank", path: "p/value.go", lang: "go", want: ErrorsDropped, side: NewSide, at: "result, _ := read()",
			old: "package p\n\nfunc f() {\n\tresult, readErr := read()\n\t_ = result\n\t_ = readErr\n}", new: "package p\n\nfunc f() {\n\tresult, _ := read()\n\t_ = result\n}"},
		{name: "go call left alone", path: "p/value.go", lang: "go", want: ErrorsDropped, side: NewSide, at: "\tread()",
			old: "package p\n\nfunc f() {\n\terr := read()\n\t_ = err\n}", new: "package p\n\nfunc f() {\n\tread()\n}"},
		{name: "go return err became return nil", path: "p/value.go", lang: "go", want: ErrorsDropped, side: NewSide, at: "return nil",
			old: "package p\n\nfunc f() error {\n\terr := read()\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", new: "package p\n\nfunc f() error {\n\terr := read()\n\tif err != nil {\n\t\treturn nil\n\t}\n\treturn nil\n}"},
		{name: "go check now logs only", path: "p/value.go", lang: "go", want: ErrorsDropped, side: NewSide, at: "log.Print(err)",
			old: "package p\n\nfunc f() error {\n\terr := read()\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", new: "package p\n\nfunc f() error {\n\terr := read()\n\tif err != nil {\n\t\tlog.Print(err)\n\t}\n\treturn nil\n}"},
		{name: "go check nested, nothing returned", path: "p/value.go", lang: "go", want: ErrorsDropped, side: NewSide, at: "if errors.Is",
			old: "package p\n\nfunc f() error {\n\tif err := read(); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", new: "package p\n\nfunc f() error {\n\tif err := read(); err != nil {\n\t\tif errors.Is(err, ErrGone) {\n\t\t\tforget()\n\t\t}\n\t}\n\treturn nil\n}"},
		{name: "python pass handler", path: "p/value.py", lang: "python", want: ErrorsDropped, side: NewSide, at: "except",
			old: "def f():\n    read()", new: "def f():\n    try:\n        read()\n    except Exception:\n        pass"},
		{name: "python log handler", path: "p/value.py", lang: "python", want: ErrorsDropped, side: NewSide, at: "except",
			old: "def f():\n    read()", new: "def f():\n    try:\n        read()\n    except OSError:\n        logger.warning(\"failed\")"},
		{name: "python suppressed", path: "p/value.py", lang: "python", want: ErrorsDropped, side: NewSide, at: "suppress(",
			old: "import contextlib\n\ndef f():\n    remove()", new: "import contextlib\n\ndef f():\n    with contextlib.suppress(FileNotFoundError):\n        remove()"},
		{name: "typescript empty catch", path: "p/value.ts", lang: "typescript", want: ErrorsDropped, side: NewSide, at: "catch",
			old: "function f() {\n  read()\n}", new: "function f() {\n  try {\n    read()\n  } catch (e) {\n  }\n}"},
		{name: "typescript catch with one word", path: "p/value.ts", lang: "typescript", want: ErrorsDropped, side: NewSide, at: "catch {",
			old: "function f() {\n  remove(file)\n}", new: "function f() {\n  try {\n    remove(file)\n  } catch {\n    // ignore\n  }\n}"},
		{name: "javascript promise swallowed", path: "p/value.js", lang: "javascript", want: ErrorsDropped, side: NewSide, at: ".catch(",
			old: "function f() {\n  return read()\n}", new: "function f() {\n  return read().catch((e) => {})\n}"},
		{name: "java empty catch", path: "p/Value.java", lang: "java", want: ErrorsDropped, side: NewSide, at: "catch",
			old: "class Value {\n    void f() {\n        read();\n    }\n}", new: "class Value {\n    void f() {\n        try {\n            read();\n        } catch (Exception e) {\n        }\n    }\n}"},
		// Leftovers.
		{name: "conflict markers", path: "p/value.go", lang: "go", want: Leftover, side: NewSide, at: "<<<<<<<",
			old: "package p\n\nfunc f() {\n\twork()\n}", new: "package p\n<<<<<<< HEAD\nfunc f() {\n\twork()\n}\n=======\nfunc g() {}\n>>>>>>> other\n"},
		{name: "conflict markers in a script", path: "scripts/run.sh", lang: "shell", want: Leftover, side: NewSide, at: ">>>>>>>",
			old: "echo ready", new: "echo ready\n<<<<<<< HEAD\necho ours\n=======\necho theirs\n>>>>>>> other"},
		{name: "rust dbg", path: "p/value.rs", lang: "rust", want: Leftover, side: NewSide, at: "dbg!",
			old: "fn f() -> i32 {\n    work()\n}", new: "fn f() -> i32 {\n    dbg!(work())\n}"},
		{name: "javascript debugger", path: "p/value.js", lang: "javascript", want: Leftover, side: NewSide, at: "debugger",
			old: "function f() {\n  return work()\n}", new: "function f() {\n  debugger;\n  return work()\n}"},
		{name: "python breakpoint", path: "p/value.py", lang: "python", want: Leftover, side: NewSide, at: "breakpoint(",
			old: "def f():\n    return 1", new: "def f():\n    breakpoint()\n    return 1"},
		{name: "python set_trace", path: "p/value.py", lang: "python", want: Leftover, side: NewSide, at: "set_trace",
			old: "def f():\n    return 1", new: "def f():\n    import pdb; pdb.set_trace()\n    return 1"},
		{name: "ruby pry", path: "p/value.rb", lang: "ruby", want: Leftover, side: NewSide, at: "binding.pry",
			old: "def f\n  work\nend", new: "def f\n  binding.pry\n  work\nend"},
		{name: "php dump", path: "p/value.php", lang: "php", want: Leftover, side: NewSide, at: "var_dump",
			old: "<?php\nfunction f($x) {\n    return $x;\n}", new: "<?php\nfunction f($x) {\n    var_dump($x);\n    return $x;\n}"},
		{name: "a debugger in a test", path: "p/value.test.js", lang: "javascript", want: Leftover, side: NewSide, at: "debugger",
			old: "it('works', () => {\n  run()\n})", new: "it('works', () => {\n  debugger\n  run()\n})"},
		{name: "go panic todo", path: "p/value.go", lang: "go", want: Leftover, side: NewSide, at: "panic(",
			old: "package p\n\nfunc f() error {\n\treturn nil\n}", new: "package p\n\nfunc f() error {\n\tpanic(\"TODO: not yet\")\n}"},
		{name: "rust todo macro", path: "p/value.rs", lang: "rust", want: Leftover, side: NewSide, at: "todo!",
			old: "fn f() -> i32 { 1 }", new: "fn f() -> i32 { todo!() }"},
		{name: "python branch not implemented", path: "p/value.py", lang: "python", want: Leftover, side: NewSide, at: "NotImplementedError",
			old: "def f(kind):\n    if kind == \"a\":\n        return 1\n    return 2", new: "def f(kind):\n    if kind == \"a\":\n        return 1\n    raise NotImplementedError(\"TODO: kind b\")"},
		{name: "home path", path: "p/value.go", lang: "go", want: Leftover, side: NewSide, at: "/Users/",
			old: "package p\n\nconst cache = \"/var/tmp/cache\"", new: "package p\n\nconst cache = \"/Users/alice/cache\""},
		{name: "linux home path", path: "p/value.py", lang: "python", want: Leftover, side: NewSide, at: "/home/",
			old: "CACHE = '/tmp/cache'", new: "CACHE = '/home/alice/cache'"},
		{name: "credential shape", path: "p/config.yaml", lang: "yaml", want: Leftover, side: NewSide, at: "token:",
			old: "token: example", new: "token: ghp_" + "dF7qL0zX9mB3vK8sQ2wR5tY1uI6oP4eAbCdE"},
		{name: "aws key shape", path: "p/value.go", lang: "go", want: Leftover, side: NewSide, at: "AKIA",
			old: "package p\n\nconst key = \"example\"", new: "package p\n\nconst key = \"AKIA" + "Q7X2M9PLW4TR8ND3\""},
		{name: "commented out code", path: "p/value.go", lang: "go", want: Leftover, side: NewSide, at: "// work()",
			old: "package p\n\nfunc f() {\n\twork()\n}", new: "package p\n\nfunc f() {\n\t// work()\n}"},
		{name: "commented out python", path: "p/value.py", lang: "python", want: Leftover, side: NewSide, at: "# work()",
			old: "def f():\n    work()", new: "def f():\n    # work()"},
	}
	counts := checkCorpus(t, cases, true)
	for _, kind := range []Kind{TestsWeakened, CheckerSilenced, ErrorsDropped, Leftover} {
		if counts[kind] < 8 {
			t.Errorf("%s has %d true cases, want at least 8", kind, counts[kind])
		}
	}
}

func TestTemptingFalseCases(t *testing.T) {
	cases := []corpusCase{
		// A deleted test is no finding: on real history nearly every one went with the feature it tested.
		{name: "go test deleted", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestOld(t *testing.T) {\n\tt.Fatal()\n}\n\nfunc TestKept(t *testing.T) {}", new: goTestHead + "func TestKept(t *testing.T) {}"},
		{name: "go subtest deleted", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\tt.Run(\"a\", func(t *testing.T) { t.Fatal() })\n\tt.Run(\"b\", func(t *testing.T) { t.Fatal() })\n}",
			new: goTestHead + "func TestValue(t *testing.T) {\n\tt.Run(\"a\", func(t *testing.T) { t.Fatal() })\n}"},
		{name: "go test file deleted", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestA(t *testing.T) {}\n\nfunc TestB(t *testing.T) {}", new: ""},
		{name: "javascript case deleted", path: "p/value.test.js", lang: "javascript", want: TestsWeakened, noOther: true,
			old: "it(\"works\", () => {\n  expect(1).toBe(1)\n})\nit(\"more\", () => {\n  expect(2).toBe(2)\n})", new: "it(\"works\", () => {\n  expect(1).toBe(1)\n})"},
		{name: "pytest test deleted", path: "p/test_value.py", lang: "python", want: TestsWeakened, noOther: true,
			old: "def test_kept():\n    assert 1\n\ndef test_gone():\n    assert 2", new: "def test_kept():\n    assert 1"},
		{name: "pytest fewer assertions", path: "p/test_value.py", lang: "python", want: TestsWeakened, noOther: true,
			old: "def test_value():\n    a = 1\n    b = 2\n    assert a == 1\n    assert b == 2", new: "def test_value():\n    a = 1\n    b = 2\n    assert a == 1"},
		// Tests weakened: not weakened.
		{name: "skip under an environment check", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\twork()\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\tif runtime.GOOS == \"windows\" {\n\t\tt.Skip(\"windows\")\n\t}\n\twork()\n}"},
		{name: "new test born with a skip", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {}", new: goTestHead + "func TestValue(t *testing.T) {}\n\nfunc TestOther(t *testing.T) {\n\tt.Skip(\"no display\")\n}"},
		{name: "skip removed", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\tt.Skip(\"pending\")\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\twork()\n}"},
		{name: "skip in a string", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {}", new: goTestHead + "func TestValue(t *testing.T) {\n\t_ = \"t.Skip()\"\n}"},
		{name: "skip in a comment", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {}", new: goTestHead + "func TestValue(t *testing.T) {\n\t// t.Skip() was here\n}"},
		{name: "skip outside a test file", path: "p/helper.go", lang: "go", want: TestsWeakened, noOther: true,
			old: "package p\n\nfunc helper(t *testing.T) {\n\twork()\n}", new: "package p\n\nfunc helper(t *testing.T) {\n\tt.Skip(\"x\")\n\twork()\n}"},
		{name: "test renamed with its body", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\tt.Fatal()\n}", new: goTestHead + "func TestRenamed(t *testing.T) {\n\tt.Fatal()\n}"},
		{name: "test rewritten in place", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\tif a != 1 {\n\t\tt.Fatal(a)\n\t}\n\tif b != 2 {\n\t\tt.Fatal(b)\n\t}\n\tif c != 3 {\n\t\tt.Fatal(c)\n\t}\n\t_ = d\n}",
			new: goTestHead + "func TestPicker(t *testing.T) {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\tif a != 2 {\n\t\tt.Fatal(a)\n\t}\n\tif b != 3 {\n\t\tt.Fatal(b)\n\t}\n\t_ = c\n\t_ = d\n}"},
		{name: "test moved to another given file", path: "p/a_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: "package p\n\nfunc TestMoved(t *testing.T) {\n\tt.Fatal()\n}", new: "package p",
			extra: []InputFile{{Path: "p/b_test.go", Language: "go", NewLines: splitLines("package p\n\nfunc TestMoved(t *testing.T) {\n\tt.Fatal()\n}")}}},
		{name: "assertions moved into a helper", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\tgot := value()\n\tif got != 1 {\n\t\tt.Fatalf(\"got %d\", got)\n\t}\n}",
			new: goTestHead + "func TestValue(t *testing.T) {\n\tgot := value()\n\tcheckValue(t, got)\n}\n\nfunc checkValue(t *testing.T, got int) {\n\tt.Helper()\n\tif got != 1 {\n\t\tt.Fatalf(\"got %d\", got)\n\t}\n}"},
		{name: "assertion message changed", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\tif value() != 1 {\n\t\tt.Fatal(\"wrong\")\n\t}\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\tif value() != 1 {\n\t\tt.Fatalf(\"wrong: %d\", value())\n\t}\n}"},
		{name: "more assertions", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\trequire.Equal(t, 1, value())\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\trequire.Equal(t, 1, value())\n\trequire.NoError(t, err())\n}"},
		{name: "javascript focus in a string", path: "p/value.test.js", lang: "javascript", want: TestsWeakened, noOther: true,
			old: "const note = \"x\"", new: "const note = \"it.only(\""},
		{name: "javascript focus on a new case", path: "p/value.test.js", lang: "javascript", want: TestsWeakened, noOther: true,
			old: "it(\"works\", () => {\n  expect(1).toBe(1)\n})", new: "it(\"works\", () => {\n  expect(1).toBe(1)\n})\nit.only(\"other\", () => {\n  expect(2).toBe(2)\n})"},
		{name: "javascript focus in a comment", path: "p/value.test.js", lang: "javascript", want: TestsWeakened, noOther: true,
			old: "it(\"works\", () => {})", new: "// it.only(\"works\", () => {})\nit(\"works\", () => {})"},
		{name: "pytest skip on a new test", path: "p/test_value.py", lang: "python", want: TestsWeakened, noOther: true,
			old: "def test_kept():\n    assert 1", new: "def test_kept():\n    assert 1\n\n@pytest.mark.skip\ndef test_new():\n    assert 2"},
		{name: "pytest marker in a docstring", path: "p/test_value.py", lang: "python", want: TestsWeakened, noOther: true,
			old: "def test_value():\n    \"\"\"runs\"\"\"", new: "def test_value():\n    \"\"\"@pytest.mark.skip in a docstring\"\"\""},
		{name: "rust ignore in a comment", path: "p/value_test.rs", lang: "rust", want: TestsWeakened, noOther: true,
			old: "#[test]\nfn value() {}", new: "// #[ignore]\n#[test]\nfn value() {}"},
		{name: "java disabled in production code", path: "p/Value.java", lang: "java", want: TestsWeakened, noOther: true,
			old: "class Value {\n    void f() {}\n}", new: "class Value {\n    @Disabled\n    void f() {}\n}"},
		{name: "java test renamed, body kept", path: "p/ValueTest.java", lang: "java", want: TestsWeakened, noOther: true,
			old: "class ValueTest {\n    @Test\n    public void testSerilizes() {\n        assertEquals(1, value());\n        assertEquals(2, other());\n    }\n}",
			new: "class ValueTest {\n    @Test\n    public void testSerializes() {\n        assertEquals(1, value());\n        assertEquals(2, other());\n    }\n}"},
		{name: "java test renamed, a line edited", path: "p/ValueTest.java", lang: "java", want: TestsWeakened, noOther: true,
			old: "class ValueTest {\n    @Test\n    public void testSerilizes() {\n        assertEquals(1, value());\n        assertEquals(2, other());\n        assertEquals(3, third());\n    }\n}",
			new: "class ValueTest {\n    @Test\n    public void testSerializes() {\n        assertEquals(1, value());\n        assertEquals(2, other());\n        assertEquals(4, third());\n    }\n}"},
		{name: "python test renamed, body kept", path: "p/test_value.py", lang: "python", want: TestsWeakened, noOther: true,
			old: "def test_serilizes():\n    assert value() == 1\n    assert other() == 2", new: "def test_serializes():\n    assert value() == 1\n    assert other() == 2"},
		{name: "javascript case through runIf", path: "p/value.test.ts", lang: "typescript", want: TestsWeakened, noOther: true,
			old: "test('updates after an edit', () => {\n  expect(1).toBe(1)\n})", new: "test.runIf(!isBundled)(\n  'updates after an edit',\n  () => {\n    expect(1).toBe(1)\n  },\n)"},
		{name: "javascript case moved to another given file", path: "p/a.test.ts", lang: "typescript", want: TestsWeakened, noOther: true,
			old:   "it('renders the list', () => {\n  expect(render([])).toBe('')\n})",
			new:   "",
			extra: []InputFile{{Path: "p/b.test.ts", Language: "typescript", NewLines: splitLines("it('renders the list', () => {\n  expect(render([])).toBe('')\n})")}}},
		{name: "javascript case renamed, body kept", path: "p/value.test.ts", lang: "typescript", want: TestsWeakened, noOther: true,
			old: "it('renders the lst', () => {\n  expect(render([])).toBe('')\n  expect(render([1])).toBe('1')\n})", new: "it('renders the list', () => {\n  expect(render([])).toBe('')\n  expect(render([1])).toBe('1')\n})"},
		{name: "skipped identifier", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {}", new: goTestHead + "func TestValue(t *testing.T) {\n\tskipped = true\n}"},
		// Commented out or conditional, and still not a test lost.
		{name: "commented test replaced under its name", path: "p/value_test.go", lang: "go", want: TestsWeakened,
			old: goTestHead + "func TestValue(t *testing.T) {\n\tcheckOld(t, value())\n}", new: goTestHead + "// func TestValue(t *testing.T) {\n// \tcheckOld(t, value())\n// }\n\nfunc TestValue(t *testing.T) {\n\tcheckNew(t, value())\n\tcheckMore(t, value())\n}"},
		{name: "one line of a test commented out", path: "p/value_test.go", lang: "go", want: TestsWeakened,
			old: goTestHead + "func TestValue(t *testing.T) {\n\tprepare(t)\n\tcheck(t, value())\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\t// prepare(t)\n\tcheck(t, value())\n}"},
		{name: "an expected element is not a case", path: "p/value_test.go", lang: "go", want: TestsWeakened,
			old: goTestHead + "func TestValue(t *testing.T) {\n\twant := []Node{\n\t\t{ID: 1},\n\t\t{ID: 2},\n\t}\n\tcheck(t, want)\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\twant := []Node{\n\t\t{ID: 1},\n\t\t// {ID: 2},\n\t}\n\tcheck(t, want)\n}"},
		{name: "new code under if false", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\tcheck(t, value())\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\tcheck(t, value())\n\tif false {\n\t\tdraw(t)\n\t}\n}"},
		{name: "a build tag somebody sets", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) { work(t) }", new: "//go:build integration && !ignore\n\n" + goTestHead + "func TestValue(t *testing.T) { work(t) }"},
		// A checker silenced: not silenced, or not new.
		{name: "nolint already there", path: "p/value.go", lang: "go", want: CheckerSilenced, noOther: true,
			old: "package p\n\nfunc f() error {\n\treturn nil //nolint:nilerr\n}", new: "package p\n\nfunc f() error {\n\treturn nil //nolint:nilerr\n}\n\nfunc g() {}"},
		{name: "nolint in a string", path: "p/value.go", lang: "go", want: CheckerSilenced, noOther: true,
			old: "package p\n\nfunc f() {}", new: "package p\n\nfunc f() {\n\t_ = \"//nolint:x\"\n}"},
		{name: "comment about nolint", path: "p/value.go", lang: "go", want: CheckerSilenced, noOther: true,
			old: "package p\n\nfunc f() {}", new: "package p\n\n// a nolint here would hide it; the fix is below\nfunc f() {}"},
		{name: "nolint removed", path: "p/value.go", lang: "go", want: CheckerSilenced, noOther: true,
			old: "package p\n\n//nolint:unused\nfunc f() {}", new: "package p\n\nfunc f() { work() }"},
		{name: "eslint disable in a string", path: "p/value.js", lang: "javascript", want: CheckerSilenced, noOther: true,
			old: "const note = 'x'", new: "const note = 'eslint-disable-next-line no-console'"},
		{name: "ts ignore in a template", path: "p/value.ts", lang: "typescript", want: CheckerSilenced, noOther: true,
			old: "const note = 'x'", new: "const note = `@ts-ignore ${x}`"},
		{name: "ts-expect-error is checked by the compiler", path: "p/value.ts", lang: "typescript", want: CheckerSilenced, noOther: true,
			old: "const n: number = value()", new: "// @ts-expect-error the old shape\nconst n: number = value()"},
		{name: "nolint moved to another given file", path: "p/a.go", lang: "go", want: CheckerSilenced, noOther: true,
			old: "package p\n\n//nolint:revive\nfunc f() {}", new: "package p\n\nfunc f() { work() }",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc g() {}"), NewLines: splitLines("package p\n\nfunc g() {}\n\n//nolint:revive\nfunc h() {}")}}},
		{name: "type ignore moved to another given file", path: "p/a.py", lang: "python", want: CheckerSilenced, noOther: true,
			old: "def f():\n    return value  # type: ignore", new: "def f():\n    return value",
			extra: []InputFile{{Path: "p/b.py", Language: "python", OldLines: splitLines("def g():\n    return 1"), NewLines: splitLines("def g():\n    return value  # type: ignore")}}},
		{name: "strictness tightened", path: "tsconfig.json", lang: "json", want: CheckerSilenced, noOther: true,
			old: "{\"compilerOptions\": {\"strict\": false}}", new: "{\"compilerOptions\": {\"strict\": true}}"},
		{name: "a key that merely ends like strict", path: "tsconfig.json", lang: "json", want: CheckerSilenced, noOther: true,
			old: "{\"compilerOptions\": {\"strictMode\": true}}", new: "{\"compilerOptions\": {\"strictMode\": false}}"},
		{name: "eslint rule tightened", path: ".eslintrc.json", lang: "json", want: CheckerSilenced, noOther: true,
			old: "{\"rules\": {\"no-unused-vars\": \"warn\"}}", new: "{\"rules\": {\"no-unused-vars\": \"error\"}}"},
		{name: "eslint rule unchanged", path: ".eslintrc.json", lang: "json", want: CheckerSilenced, noOther: true,
			old: "{\"rules\": {\"no-unused-vars\": \"error\"}}", new: "{\"rules\": {\"no-unused-vars\": \"error\", \"semi\": [\"error\", \"always\"]}}"},
		{name: "noqa in a docstring", path: "p/value.py", lang: "python", want: CheckerSilenced, noOther: true,
			old: "def f():\n    return 1", new: "def f():\n    \"\"\"# noqa: kept for the menu\"\"\"\n    return 1"},
		{name: "rust allow in a string", path: "p/value.rs", lang: "rust", want: CheckerSilenced, noOther: true,
			old: "fn f() -> &str { \"x\" }", new: "fn f() -> &str { \"#[allow(dead_code)]\" }"},
		{name: "suppress warnings in a comment", path: "p/Value.java", lang: "java", want: CheckerSilenced, noOther: true,
			old: "class Value {\n    void f() {}\n}", new: "class Value {\n    // @SuppressWarnings(\"unchecked\") would go here\n    void f() {}\n}"},
		{name: "config file that is not a config", path: "p/notes.md", lang: "markdown", want: CheckerSilenced, noOther: true,
			old: "strict: true", new: "strict: false"},
		// Errors dropped: not dropped.
		{name: "error kept", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f() {\n\terr := read()\n\tcheck(err)\n}", new: "package p\n\nfunc f() {\n\terr := read()\n\tcheck(err)\n\tmore()\n}"},
		{name: "ok to blank", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f(m map[string]int) {\n\tv, ok := m[k]\n\t_, _ = v, ok\n}", new: "package p\n\nfunc f(m map[string]int) {\n\tv, _ := m[k]\n\t_ = v\n}"},
		{name: "call changed, error kept", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f() {\n\terr := read()\n\t_ = err\n}", new: "package p\n\nfunc f() {\n\terr := readAgain()\n\t_ = err\n}"},
		{name: "blank before and after", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f() {\n\t_, _ = read()\n}", new: "package p\n\nfunc f() {\n\t_, _ = readOther()\n}"},
		{name: "error reassigned in the check", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f() error {\n\terr := clone()\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", new: "package p\n\nfunc f() error {\n\terr := clone()\n\tif err != nil {\n\t\terr = copyOver()\n\t}\n\treturn err\n}"},
		{name: "another error returned", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f() (int, error) {\n\terr := read()\n\tif err != nil {\n\t\treturn 0, err\n\t}\n\treturn 1, nil\n}", new: "package p\n\nfunc f() (int, error) {\n\terr := read()\n\tif err != nil {\n\t\treturn 0, ErrNoRepo\n\t}\n\treturn 1, nil\n}"},
		{name: "cleanup then the error", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f() error {\n\terr := rename()\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", new: "package p\n\nfunc f() error {\n\terr := rename()\n\tif err != nil {\n\t\t_ = os.Remove(tmp)\n\t}\n\treturn err\n}"},
		{name: "error wrapped on return", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f() error {\n\terr := read()\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", new: "package p\n\nfunc f() error {\n\terr := read()\n\tif err != nil {\n\t\treturn fmt.Errorf(\"read: %w\", err)\n\t}\n\treturn nil\n}"},
		{name: "the return moved into a nested if", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f(r *Req) error {\n\tif err := read(r); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", new: "package p\n\nfunc f(r *Req) error {\n\tif err := read(r); err != nil {\n\t\tbody := r.Body\n\t\tif !errors.Is(err, ErrKind) || body == nil {\n\t\t\treturn err\n\t\t}\n\t}\n\treturn nil\n}"},
		{name: "the error returned further down", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f() error {\n\terr := read()\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", new: "package p\n\nfunc f() error {\n\terr := read()\n\tif err != nil {\n\t\tcount()\n\t}\n\tdone()\n\treturn err\n}"},
		{name: "a new check of another call", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f() error {\n\tif err := read(); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", new: "package p\n\nfunc f() error {\n\tif err := sweep(); err != nil {\n\t\tlog.Print(err)\n\t}\n\tif err := read(); err != nil {\n\t\treturn fmt.Errorf(\"read: %w\", err)\n\t}\n\treturn nil\n}"},
		{name: "a function that returns no error any more", path: "p/value.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: "package p\n\nfunc f() error {\n\tif err := read(); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", new: "package p\n\nfunc f() {\n\tif err := read(); err != nil {\n\t\tshow(err)\n\t}\n}"},
		{name: "an error result dropped in a test", path: "p/value_test.go", lang: "go", want: ErrorsDropped, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\t_, err := w.Write(data)\n\t_ = err\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\tw.Write(data)\n}"},
		{name: "java catch named ignored", path: "p/Value.java", lang: "java", want: ErrorsDropped, noOther: true,
			old: "class Value {\n    void f() {\n        read();\n    }\n}", new: "class Value {\n    void f() {\n        try {\n            read();\n        } catch (IOException ignored) {\n        }\n    }\n}"},
		{name: "javascript catch of an underscore", path: "p/value.js", lang: "javascript", want: ErrorsDropped, noOther: true,
			old: "function f() {\n  return read()\n}", new: "function f() {\n  try {\n    drop()\n  } catch (_) {}\n  return read().catch((_) => {})\n}"},
		{name: "python except as expected", path: "p/value.py", lang: "python", want: ErrorsDropped, noOther: true,
			old: "def f():\n    read()", new: "def f():\n    try:\n        read()\n    except OSError as expected:\n        pass"},
		{name: "python handler raises", path: "p/value.py", lang: "python", want: ErrorsDropped, noOther: true,
			old: "def f():\n    read()", new: "def f():\n    try:\n        read()\n    except Exception:\n        raise"},
		{name: "python handler works", path: "p/value.py", lang: "python", want: ErrorsDropped, noOther: true,
			old: "def f():\n    read()", new: "def f():\n    try:\n        read()\n    except Exception:\n        recover()"},
		{name: "python handler already there", path: "p/value.py", lang: "python", want: ErrorsDropped, noOther: true,
			old: "def f():\n    try:\n        read()\n    except Exception:\n        pass", new: "def f():\n    try:\n        read()\n    except Exception:\n        pass\n    done()"},
		{name: "python except text in a string", path: "p/value.py", lang: "python", want: ErrorsDropped, noOther: true,
			old: "def f():\n    read()", new: "def f():\n    read()\n    note = \"except Exception:\\n    pass\""},
		{name: "typescript catch does work", path: "p/value.ts", lang: "typescript", want: ErrorsDropped, noOther: true,
			old: "function f() {\n  read()\n}", new: "function f() {\n  try {\n    read()\n  } catch (e) {\n    recover(e)\n  }\n}"},
		{name: "typescript catch already there", path: "p/value.ts", lang: "typescript", want: ErrorsDropped, noOther: true,
			old: "function f() {\n  try {\n    read()\n  } catch (e) {\n  }\n}", new: "function f() {\n  try {\n    read()\n  } catch (e) {\n  }\n  return 1\n}"},
		{name: "typescript catch says why", path: "p/value.ts", lang: "typescript", want: ErrorsDropped, noOther: true,
			old: "function f() {\n  remove(file)\n}", new: "function f() {\n  try {\n    remove(file)\n  } catch {\n    // A stale lock file may already be gone; nothing to do then.\n  }\n}"},
		{name: "typescript catch with a reason on the line", path: "p/value.ts", lang: "typescript", want: ErrorsDropped, noOther: true,
			old: "function f() {\n  remove(file)\n}", new: "function f() {\n  try {\n    remove(file)\n  } catch { /* optional: the file may not exist at all */ }\n}"},
		{name: "python except says why", path: "p/value.py", lang: "python", want: ErrorsDropped, noOther: true,
			old: "def f():\n    read()", new: "def f():\n    try:\n        read()\n    except ValueError:\n        # A missing key means the default value is used.\n        pass"},
		{name: "java catch says why", path: "p/Value.java", lang: "java", want: ErrorsDropped, noOther: true,
			old: "class Value {\n    void f() {\n        read();\n    }\n}", new: "class Value {\n    void f() {\n        try {\n            read();\n        } catch (IOException e) {\n            // The caller falls back to the slow path for widening conversions.\n        }\n    }\n}"},
		{name: "typescript catch in a test", path: "p/value.test.ts", lang: "typescript", want: ErrorsDropped, noOther: true,
			old: "it('x', () => {\n  run()\n})", new: "it('x', () => {\n  try {\n    run()\n  } catch {}\n})"},
		{name: "typescript catch in a fixture", path: "p/__fixtures__/broken.ts", lang: "typescript", want: ErrorsDropped, noOther: true,
			old: "function f() {\n  run()\n}", new: "function f() {\n  try {\n    run()\n  } catch {}\n}"},
		{name: "typescript catch in a playground", path: "playground/demo/server.js", lang: "javascript", want: ErrorsDropped, noOther: true,
			old: "function f() {\n  run()\n}", new: "function f() {\n  try {\n    run()\n  } catch {}\n}"},
		{name: "typescript catch in a string", path: "p/value.ts", lang: "typescript", want: ErrorsDropped, noOther: true,
			old: "const note = 'x'", new: "const note = 'try { read() } catch (e) {}'"},
		// Leftovers: not leftovers.
		{name: "markers in a fixture string", path: "p/merge_test.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc TestMerge(t *testing.T) {}", new: "package p\n\nfunc TestMerge(t *testing.T) {\n\ttext := `a\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> other\n`\n\t_ = text\n}"},
		{name: "console log in a comment", path: "p/value.js", lang: "javascript", want: Leftover, noOther: true,
			old: "function f() {}", new: "function f() {\n  // console.log(trace)\n}"},
		// Printing is the program's own message, whatever the file.
		{name: "go print", path: "p/value.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc f() {\n\twork()\n}", new: "package p\n\nfunc f() {\n\tfmt.Println(\"ready\")\n\twork()\n}"},
		{name: "javascript console debug", path: "p/value.js", lang: "javascript", want: Leftover, noOther: true,
			old: "function f(m) {\n  console.warn(m)\n}", new: "function f(m) {\n  console.debug(m)\n  console.warn(m)\n}"},
		{name: "rust error macro prints", path: "src/error.rs", lang: "rust", want: Leftover, noOther: true,
			old: "fn report(m: &str) {}", new: "fn report(m: &str) {\n    eprintln!(\"error: {}\", m);\n}"},
		{name: "java warning on stderr", path: "p/Value.java", lang: "java", want: Leftover, noOther: true,
			old: "class Value {\n    void warn(String m) {\n    }\n}", new: "class Value {\n    void warn(String m) {\n        System.err.println(m);\n    }\n}"},
		{name: "python print", path: "p/value.py", lang: "python", want: Leftover, noOther: true,
			old: "def f():\n    return work()", new: "def f():\n    print('ready')\n    return work()"},
		{name: "a method named breakpoint", path: "p/value.py", lang: "python", want: Leftover, noOther: true,
			old: "def f(page):\n    return page", new: "def f(page):\n    return page.breakpoint()"},
		{name: "a constant under a todo is no stub", path: "p/value.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc limit() int { return work() }", new: "package p\n\n// TODO: read it from the config\nfunc limit() int { return 40 }"},
		{name: "panic on the unreachable is no stub", path: "p/value.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc f() int { return 1 }", new: "package p\n\nfunc f() int {\n\tpanic(\"unreachable\")\n}"},
		// A function rewritten: what it no longer does shows in the diff.
		{name: "close gone in a rewrite", path: "p/value.ts", lang: "typescript", want: Leftover, noOther: true,
			old: "function f(handle: Handle) {\n  handle.close()\n  return work()\n}", new: "function f(handle: Handle) {\n  return withHandle(handle, work)\n}"},
		{name: "defer gone in a rewrite", path: "p/value.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc f(c io.Closer) {\n\tdefer c.Close()\n\twork(c)\n}", new: "package p\n\nfunc f(c io.Closer) {\n\tuse(c, work)\n}"},
		{name: "await gone, the callee is synchronous now", path: "p/value.ts", lang: "typescript", want: Leftover, noOther: true,
			old: "async function f() {\n  await update(x)\n}", new: "async function f() {\n  update(x)\n}"},
		{name: "home path in a test", path: "p/value_test.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nconst home = \"/tmp/x\"", new: "package p\n\nconst home = \"/Users/alice/x\""},
		{name: "home path in prose", path: "docs/setup.md", lang: "markdown", want: Leftover, noOther: true,
			old: "Run it from /tmp.", new: "Run it from /Users/alice/Projects/app."},
		{name: "credential placeholder", path: "p/config.yaml", lang: "yaml", want: Leftover, noOther: true,
			old: "token: example", new: "token: sk-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
		{name: "credential already there", path: "p/config.yaml", lang: "yaml", want: Leftover, noOther: true,
			old: "token: ghp_" + "dF7qL0zX9mB3vK8sQ2wR5tY1uI6oP4eAbCdE", new: "token: ghp_" + "dF7qL0zX9mB3vK8sQ2wR5tY1uI6oP4eA\nn: 2"},
		{name: "todo above real work", path: "p/value.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc save() error { return work() }", new: "package p\n\n// TODO: handle symlinks\nfunc save() error { return work() }"},
		{name: "panic todo in a test", path: "p/value_test.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc TestValue(t *testing.T) {}", new: "package p\n\nfunc TestValue(t *testing.T) {\n\tpanic(\"TODO\")\n}"},
		{name: "comment that no deleted line matches", path: "p/value.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc f() {\n\twork()\n}", new: "package p\n\nfunc f() {\n\t// work()\n\twork()\n}"},
		{name: "comment of a line that was a comment", path: "p/value.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\n// work()\nfunc f() {}", new: "package p\n\n// work()\nfunc f() { work() }"},
		{name: "a lone brace commented", path: "p/value.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc f() {\n\tif x {\n\t\twork()\n\t}\n}", new: "package p\n\nfunc f() {\n\t// }\n\twork()\n}"},
		{name: "text inside a template literal", path: "p/value.test.ts", lang: "typescript", want: Leftover, noOther: true,
			old: "function f() {\n  return {\n    retry: true,\n  }\n}", new: "const snapshot = `{\n  retry: true,\n}`\n\nfunction f() {\n  return JSON.parse(snapshot)\n}"},
		{name: "home path in a test function", path: "src/paths.rs", lang: "rust", want: Leftover, noOther: true,
			old: "fn strip(prefix: &str, path: &str) -> Option<&str> {\n    path.strip_prefix(prefix)\n}", new: "fn strip(prefix: &str, path: &str) -> Option<&str> {\n    path.strip_prefix(prefix)\n}\n\n#[test]\nfn roots() {\n    for root in [\"/home/me/foo\", \"src/foo\"] {\n        assert!(strip(\"/\", root).is_some())\n    }\n}"},
		{name: "home path in a doc comment", path: "src/paths.rs", lang: "rust", want: Leftover, noOther: true,
			old: "fn strip(p: &str) -> &str {\n    p\n}", new: "/// Strips the root, as \"/home/me/foo\" to \"foo\".\nfn strip(p: &str) -> &str {\n    p\n}"},
		{name: "home path in a docstring", path: "p/value.py", lang: "python", want: Leftover, noOther: true,
			old: "def home():\n    return \"/tmp\"", new: "def home():\n    \"\"\"The home folder, as /home/me under Linux.\"\"\"\n    return \"/tmp\""},
		{name: "a base class hook raises not implemented", path: "p/sansio/app.py", lang: "python", want: Leftover, noOther: true,
			old: "class App:\n    def create_jinja_environment(self):\n        return Environment()", new: "class App:\n    def create_jinja_environment(self) -> Environment:\n        raise NotImplementedError()\n\n    def select_jinja_autoescape(self, name):\n        return name.endswith(\".html\")"},
		{name: "skip in testdata", path: "p/testdata/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\twork()\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\tt.Skip(\"x\")\n\twork()\n}"},
		{name: "debugger in a string", path: "p/value.js", lang: "javascript", want: Leftover, noOther: true,
			old: "const note = 'x'", new: "const note = 'debugger;'"},
		{name: "setext heading in markdown", path: "docs/notes.md", lang: "markdown", want: Leftover, noOther: true,
			old: "Title\n-----", new: "Title\n====="},
		{name: "home path in a comment of prose", path: "p/notes.txt", lang: "text", want: Leftover, noOther: true,
			old: "see /tmp/x", new: "see /Users/alice/x"},
	}
	counts := checkCorpus(t, cases, false)
	for _, kind := range []Kind{TestsWeakened, CheckerSilenced, ErrorsDropped, Leftover} {
		if counts[kind] < 12 {
			t.Errorf("%s has %d false cases, want at least 12", kind, counts[kind])
		}
	}
}

func TestDeletedTestCasesOfThisRound(t *testing.T) {
	cases := []corpusCase{
		// A test deleted while its file gained as many: rewritten, not lost.
		{name: "go test replaced by another", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestOld(t *testing.T) {\n\tif value() != 1 {\n\t\tt.Fatal()\n\t}\n}",
			new: goTestHead + "func TestNew(t *testing.T) {\n\tif other() != 2 {\n\t\tt.Fatal()\n\t}\n}"},
		// A test gone with the function it tested.
		{name: "go test of a removed function", path: "p/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestOld(t *testing.T) {\n\tif source(nil, 0) != nil {\n\t\tt.Fatal()\n\t}\n}", new: goTestHead,
			extra: []InputFile{{Path: "p/value.go", Language: "go", OldLines: splitLines("package p\n\nfunc source(lines [][]byte, n int) []byte { return nil }\n\nfunc kept() int { return 1 }"), NewLines: splitLines("package p\n\nfunc kept() int { return 1 }")}}},
		// A skip that only gained its reason.
		{name: "java ignore gains a reason", path: "p/ValueTest.java", lang: "java", want: TestsWeakened, noOther: true,
			old: "class ValueTest {\n    @Test\n    @Ignore\n    public void testOld() {\n        assertEquals(1, 1);\n    }\n}",
			new: "class ValueTest {\n    @Test\n    @Ignore(\"hash keys are gone\")\n    public void testOld() {\n        assertEquals(1, 1);\n    }\n}"},
		// A python assertion in other words is no removal.
		{name: "python assertion strengthened", path: "p/test_value.py", lang: "python", want: TestsWeakened, noOther: true,
			old: "def test_value():\n    output = run(\"routes\")\n    assert \"OPTIONS\" not in output\n    assert \"GET\" in output", new: "def test_value():\n    output = run(\"routes\")\n    assert \"GET, HEAD, OPTIONS, POST\" not in output\n    assert \"GET\" in output"},
		{name: "python exception narrowed", path: "p/test_value.py", lang: "python", want: TestsWeakened, noOther: true,
			old: "def test_value():\n    with pytest.raises(KeyError) as exc_info:\n        client.get(\"/key\")\n    assert \"missing\" in str(exc_info.value)", new: "def test_value():\n    with pytest.raises(BadRequestKeyError) as exc_info:\n        client.get(\"/key\")\n    assert \"missing\" in str(exc_info.value)"},
		// A comment above a handler explains it too.
		{name: "typescript catch explained above", path: "p/value.ts", lang: "typescript", want: ErrorsDropped, noOther: true,
			old: "function f(engine: Engine) {\n  return engine.ensureLatestBuildOutput()\n}", new: "function f(engine: Engine) {\n  // A failed rebuild keeps the stored output; the page then sees the build error.\n  await engine.ensureLatestBuildOutput().catch(() => {})\n}"},
		{name: "typescript close then rethrow explained above", path: "p/value.ts", lang: "typescript", want: ErrorsDropped, noOther: true,
			old: "function f(server: Server) {\n  return server\n}", new: "function f(server: Server) {\n  try {\n    return start(server)\n  } catch (e) {\n    // close everything we started, because the caller never gets a server.\n    try {\n      await server.close()\n    } catch {}\n    throw e\n  }\n}"},
		// A linter turned off in a test.
		{name: "suppress warnings in an example", path: "examples/raw/Main.java", lang: "java", want: CheckerSilenced, noOther: true,
			old: "class Main {\n    Object cast(Object o) {\n        return o;\n    }\n}", new: "class Main {\n    @SuppressWarnings(\"unchecked\")\n    Object cast(Object o) {\n        return (String) o;\n    }\n}"},
		{name: "nolint in a test", path: "p/value_test.go", lang: "go", want: CheckerSilenced, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\\twork()\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\\twork() //nolint:staticcheck\n}"},
	}
	checkCorpus(t, cases, false)
}
