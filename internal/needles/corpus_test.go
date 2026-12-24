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
}

// HalfFinished is the kind that was dropped: a name removed from one changed
// file and used in another is no proof while an unchanged file may declare it.
// The cases below hold that nothing of it comes back.
const HalfFinished Kind = "half-finished"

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
		{name: "go debug print", path: "p/value.go", lang: "go", want: Leftover, side: NewSide, at: "fmt.Println",
			old: "package p\n\nfunc f() {\n\twork()\n}", new: "package p\n\nfunc f() {\n\tfmt.Println(\"trace\")\n\twork()\n}"},
		{name: "go builtin print", path: "p/value.go", lang: "go", want: Leftover, side: NewSide, at: "println(",
			old: "package p\n\nfunc f() {\n\twork()\n}", new: "package p\n\nfunc f() {\n\tprintln(n)\n\twork()\n}"},
		{name: "javascript console log", path: "p/value.js", lang: "javascript", want: Leftover, side: NewSide, at: "console.log",
			old: "function f() {\n  return work()\n}", new: "function f() {\n  console.log('trace')\n  return work()\n}"},
		{name: "python print", path: "p/value.py", lang: "python", want: Leftover, side: NewSide, at: "print(",
			old: "def f():\n    return work()", new: "def f():\n    print('trace')\n    return work()"},
		{name: "rust dbg", path: "p/value.rs", lang: "rust", want: Leftover, side: NewSide, at: "dbg!",
			old: "fn f() -> i32 {\n    work()\n}", new: "fn f() -> i32 {\n    dbg!(work())\n}"},
		{name: "javascript debugger", path: "p/value.js", lang: "javascript", want: Leftover, side: NewSide, at: "debugger",
			old: "function f() {\n  return work()\n}", new: "function f() {\n  debugger;\n  return work()\n}"},
		{name: "python breakpoint", path: "p/value.py", lang: "python", want: Leftover, side: NewSide, at: "breakpoint(",
			old: "def f():\n    return 1", new: "def f():\n    breakpoint()\n    return 1"},
		{name: "go panic todo", path: "p/value.go", lang: "go", want: Leftover, side: NewSide, at: "panic(",
			old: "package p\n\nfunc f() error {\n\treturn nil\n}", new: "package p\n\nfunc f() error {\n\tpanic(\"TODO: not yet\")\n}"},
		{name: "rust todo macro", path: "p/value.rs", lang: "rust", want: Leftover, side: NewSide, at: "todo!",
			old: "fn f() -> i32 { 1 }", new: "fn f() -> i32 { todo!() }"},
		{name: "python branch not implemented", path: "p/value.py", lang: "python", want: Leftover, side: NewSide, at: "NotImplementedError",
			old: "def f(kind):\n    if kind == \"a\":\n        return 1\n    return 2", new: "def f(kind):\n    if kind == \"a\":\n        return 1\n    raise NotImplementedError(\"TODO: kind b\")"},
		{name: "go stub with a todo comment", path: "p/value.go", lang: "go", want: Leftover, side: NewSide, at: "func save",
			old: "package p\n\nfunc save() error { return nil }", new: "package p\n\n// TODO: implement\nfunc save() error { return nil }"},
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
		// Behaviour hidden in a small diff.
		{name: "defer close removed", path: "p/value.go", lang: "go", want: BehaviorHidden, side: OldSide, at: "defer c.Close()",
			old: "package p\n\nfunc f(c io.Closer) {\n\tdefer c.Close()\n\twork(c)\n}", new: "package p\n\nfunc f(c io.Closer) {\n\twork(c)\n}"},
		{name: "defer unlock removed", path: "p/value.go", lang: "go", want: BehaviorHidden, side: OldSide, at: "defer m.Unlock()",
			old: "package p\n\nfunc f(m *sync.Mutex) {\n\tm.Lock()\n\tdefer m.Unlock()\n\twork()\n}", new: "package p\n\nfunc f(m *sync.Mutex) {\n\tm.Lock()\n\twork()\n\tm.Unlock()\n}"},
		{name: "defer became a plain call", path: "p/value.go", lang: "go", want: BehaviorHidden, side: OldSide, at: "defer c.Close()",
			old: "package p\n\nfunc f(c io.Closer) {\n\tdefer c.Close()\n\twork(c)\n}", new: "package p\n\nfunc f(c io.Closer) {\n\twork(c)\n\tc.Close()\n}"},
		{name: "lock removed", path: "p/value.go", lang: "go", want: BehaviorHidden, side: OldSide, at: "mu.Lock()",
			old: "package p\n\nfunc f(mu *sync.Mutex) {\n\tmu.Lock()\n\tdefer mu.Unlock()\n\twork()\n}", new: "package p\n\nfunc f(mu *sync.Mutex) {\n\tdefer mu.Unlock()\n\twork()\n}"},
		{name: "timer stop removed", path: "p/value.go", lang: "go", want: BehaviorHidden, side: OldSide, at: "timer.Stop()",
			old: "package p\n\nfunc f() {\n\ttimer := time.NewTimer(time.Second)\n\t<-timer.C\n\ttimer.Stop()\n}", new: "package p\n\nfunc f() {\n\ttimer := time.NewTimer(time.Second)\n\t<-timer.C\n}"},
		{name: "timeout changed", path: "p/value.go", lang: "go", want: BehaviorHidden, side: NewSide, at: "WithTimeout",
			old: "package p\n\nfunc f(ctx context.Context) {\n\tctx, cancel := context.WithTimeout(ctx, 5*time.Second)\n\tdefer cancel()\n}", new: "package p\n\nfunc f(ctx context.Context) {\n\tctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)\n\tdefer cancel()\n}"},
		{name: "timeout const changed", path: "p/value.go", lang: "go", want: BehaviorHidden, side: NewSide, at: "requestTimeout =",
			old: "package p\n\nconst requestTimeout = 2 * time.Minute", new: "package p\n\nconst requestTimeout = 10 * time.Second"},
		{name: "parsed duration changed", path: "p/value.go", lang: "go", want: BehaviorHidden, side: NewSide, at: "ParseDuration",
			old: "package p\n\nfunc f() {\n\td, _ := time.ParseDuration(\"30s\")\n\t_ = d\n}", new: "package p\n\nfunc f() {\n\td, _ := time.ParseDuration(\"3s\")\n\t_ = d\n}"},
		{name: "guard removed", path: "p/value.go", lang: "go", want: BehaviorHidden, side: OldSide, at: "authorized",
			old: "package p\n\nfunc f(u *User) {\n\tif !authorized(u) {\n\t\treturn\n\t}\n\twork()\n}", new: "package p\n\nfunc f(u *User) {\n\twork()\n}"},
		{name: "permission check removed", path: "p/value.go", lang: "go", want: BehaviorHidden, side: OldSide, at: "hasPermission",
			old: "package p\n\nfunc f(u *User) {\n\tif !s.hasPermission(u, \"write\") {\n\t\treturn\n\t}\n\twork()\n}", new: "package p\n\nfunc f(u *User) {\n\twork()\n}"},
		{name: "condition inverted", path: "p/value.go", lang: "go", want: BehaviorHidden, side: NewSide, at: "!x",
			old: "package p\n\nfunc f(x bool) {\n\tif x {\n\t\twork()\n\t}\n\tother()\n}", new: "package p\n\nfunc f(x bool) {\n\tif !x {\n\t\twork()\n\t}\n\tother()\n}"},
		{name: "boundary widened", path: "p/value.go", lang: "go", want: BehaviorHidden, side: NewSide, at: "n <= 5",
			old: "package p\n\nfunc f(n int) bool {\n\tif n < 5 {\n\t\treturn true\n\t}\n\treturn false\n}", new: "package p\n\nfunc f(n int) bool {\n\tif n <= 5 {\n\t\treturn true\n\t}\n\treturn false\n}"},
		{name: "equality flipped", path: "p/value.go", lang: "go", want: BehaviorHidden, side: NewSide, at: "a != b",
			old: "package p\n\nfunc f(a, b string) bool {\n\tif a == b {\n\t\treturn true\n\t}\n\treturn false\n}", new: "package p\n\nfunc f(a, b string) bool {\n\tif a != b {\n\t\treturn true\n\t}\n\treturn false\n}"},
		{name: "await removed", path: "p/value.ts", lang: "typescript", want: BehaviorHidden, side: NewSide, at: "const x = read()",
			old: "async function f() {\n  const x = await read()\n  return x\n}", new: "async function f() {\n  const x = read()\n  return x\n}"},
		{name: "python lock removed", path: "p/value.py", lang: "python", want: BehaviorHidden, side: OldSide, at: "lock.acquire()",
			old: "def f(lock):\n    lock.acquire()\n    try:\n        work()\n    finally:\n        lock.release()", new: "def f(lock):\n    try:\n        work()\n    finally:\n        lock.release()"},
		{name: "typescript close removed", path: "p/value.ts", lang: "typescript", want: BehaviorHidden, side: OldSide, at: "handle.close()",
			old: "function f(handle: Handle) {\n  handle.close()\n  return work()\n}", new: "function f(handle: Handle) {\n  return work()\n}"},
	}
	counts := checkCorpus(t, cases, true)
	for _, kind := range []Kind{TestsWeakened, CheckerSilenced, ErrorsDropped, Leftover, BehaviorHidden} {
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
		{name: "print in package main", path: "cmd/tool/main.go", lang: "go", want: Leftover, noOther: true,
			old: "package main\n\nfunc main() {}", new: "package main\n\nfunc main() {\n\tfmt.Println(\"ready\")\n}"},
		{name: "print under cmd", path: "cmd/tool/run.go", lang: "go", want: Leftover, noOther: true,
			old: "package tool\n\nfunc run() { work() }", new: "package tool\n\nfunc run() {\n\tfmt.Println(\"ready\")\n\twork()\n}"},
		{name: "console log in a string", path: "p/value.js", lang: "javascript", want: Leftover, noOther: true,
			old: "const note = 'x'", new: "const note = 'console.log(\"x\")'"},
		{name: "console log in a comment", path: "p/value.js", lang: "javascript", want: Leftover, noOther: true,
			old: "function f() {}", new: "function f() {\n  // console.log(trace)\n}"},
		{name: "print in a python script", path: "scripts/tool.py", lang: "python", want: Leftover, noOther: true,
			old: "def main():\n    work()\n\nif __name__ == \"__main__\":\n    main()", new: "def main():\n    print('ready')\n    work()\n\nif __name__ == \"__main__\":\n    main()"},
		{name: "print in a test", path: "p/value_test.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc TestValue(t *testing.T) {}", new: "package p\n\nfunc TestValue(t *testing.T) {\n\tfmt.Println(\"trace\")\n}"},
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
		{name: "build script prints", path: "build.rs", lang: "rust", want: Leftover, noOther: true,
			old: "fn main() {\n    println!(\"cargo:rerun-if-changed=build.rs\");\n}", new: "fn main() {\n    println!(\"cargo:rerun-if-changed=build.rs\");\n    println!(\"cargo:rustc-env=VERSION={}\", version());\n}"},
		{name: "example prints", path: "examples/demo/main.rs", lang: "rust", want: Leftover, noOther: true,
			old: "fn main() {\n    work()\n}", new: "fn main() {\n    println!(\"ready\")\n    work()\n}"},
		{name: "playground prints", path: "playground/demo/server.js", lang: "javascript", want: Leftover, noOther: true,
			old: "function start() {\n  listen(5173)\n}", new: "function start() {\n  listen(5173)\n  console.log('http://localhost:5173')\n}"},
		{name: "home path in a test function", path: "src/paths.rs", lang: "rust", want: Leftover, noOther: true,
			old: "fn strip(prefix: &str, path: &str) -> Option<&str> {\n    path.strip_prefix(prefix)\n}", new: "fn strip(prefix: &str, path: &str) -> Option<&str> {\n    path.strip_prefix(prefix)\n}\n\n#[test]\nfn roots() {\n    for root in [\"/home/me/foo\", \"src/foo\"] {\n        assert!(strip(\"/\", root).is_some())\n    }\n}"},
		{name: "home path in a doc comment", path: "src/paths.rs", lang: "rust", want: Leftover, noOther: true,
			old: "fn strip(p: &str) -> &str {\n    p\n}", new: "/// Strips the root, as \"/home/me/foo\" to \"foo\".\nfn strip(p: &str) -> &str {\n    p\n}"},
		{name: "home path in a docstring", path: "p/value.py", lang: "python", want: Leftover, noOther: true,
			old: "def home():\n    return \"/tmp\"", new: "def home():\n    \"\"\"The home folder, as /home/me under Linux.\"\"\"\n    return \"/tmp\""},
		{name: "a base class hook raises not implemented", path: "p/sansio/app.py", lang: "python", want: Leftover, noOther: true,
			old: "class App:\n    def create_jinja_environment(self):\n        return Environment()", new: "class App:\n    def create_jinja_environment(self) -> Environment:\n        raise NotImplementedError()\n\n    def select_jinja_autoescape(self, name):\n        return name.endswith(\".html\")"},
		{name: "print moved to another given file", path: "p/a.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc f() {\n\tfmt.Println(\"ready\")\n}", new: "package p\n\nfunc f() {\n\twork()\n}",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc g() {}"), NewLines: splitLines("package p\n\nfunc g() {\n\tfmt.Println(\"ready\")\n}")}}},
		{name: "print in testdata", path: "p/testdata/sample.go", lang: "go", want: Leftover, noOther: true,
			old: "package sample\n\nfunc f() {}", new: "package sample\n\nfunc f() {\n\tfmt.Println(\"ready\")\n}"},
		{name: "print in a generated file", path: "p/tables_gen.go", lang: "go", want: Leftover, noOther: true,
			old: "// Code generated by the tool. DO NOT EDIT.\n\npackage p\n\nfunc f() {}", new: "// Code generated by the tool. DO NOT EDIT.\n\npackage p\n\nfunc f() {\n\tfmt.Println(\"ready\")\n}"},
		{name: "print in a protobuf file", path: "p/api.pb.go", lang: "go", want: Leftover, noOther: true,
			old: "package p\n\nfunc f() {}", new: "package p\n\nfunc f() {\n\tfmt.Println(\"ready\")\n}"},
		{name: "skip in testdata", path: "p/testdata/value_test.go", lang: "go", want: TestsWeakened, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\twork()\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\tt.Skip(\"x\")\n\twork()\n}"},
		{name: "debugger in a string", path: "p/value.js", lang: "javascript", want: Leftover, noOther: true,
			old: "const note = 'x'", new: "const note = 'debugger;'"},
		{name: "setext heading in markdown", path: "docs/notes.md", lang: "markdown", want: Leftover, noOther: true,
			old: "Title\n-----", new: "Title\n====="},
		{name: "home path in a comment of prose", path: "p/notes.txt", lang: "text", want: Leftover, noOther: true,
			old: "see /tmp/x", new: "see /Users/alice/x"},
		// Half finished is gone: a name removed from a changed file may be declared in an unchanged one the set does not hold.
		{name: "function removed, used elsewhere", path: "p/a.go", atPath: "p/b.go", atLine: 4, lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc helper() int { return 1 }", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() int { return helper() }"), NewLines: splitLines("package p\n\nfunc f() int {\n\treturn helper() + 1\n}")}}},
		{name: "type removed, used elsewhere", path: "p/a.go", atPath: "p/b.go", atLine: 3, lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\ntype Options struct{ N int }", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f(o Options) { work() }"), NewLines: splitLines("package p\n\nfunc f(o Options) {\n\twork(o.N)\n}")}}},
		{name: "const removed, used elsewhere", path: "p/a.go", atPath: "p/b.go", atLine: 4, lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nconst maxRows = 10", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() int { return maxRows }"), NewLines: splitLines("package p\n\nfunc f() int {\n\treturn maxRows * 2\n}")}}},
		{name: "var removed, used in the same file", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nvar version = \"1\"\n\nfunc f() string { return version }", new: "package p\n\nfunc f() string {\n\treturn version + \"!\"\n}"},
		{name: "removed, used in a test", path: "p/a_test.go", atPath: "p/b_test.go", atLine: 4, lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc fixture() string { return \"x\" }", new: "package p",
			extra: []InputFile{{Path: "p/b_test.go", Language: "go", OldLines: splitLines("package p\n\nfunc TestB(t *testing.T) { _ = fixture() }"), NewLines: splitLines("package p\n\nfunc TestB(t *testing.T) {\n\t_ = fixture() + \"y\"\n}")}}},
		{name: "removed, used as a value", path: "p/a.go", atPath: "p/b.go", atLine: 4, lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nvar handle = open()", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() { use(handle) }"), NewLines: splitLines("package p\n\nfunc f() {\n\tuse(handle)\n}")}}},
		{name: "removed method-free function, used in a closure", path: "p/a.go", atPath: "p/b.go", atLine: 4, lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc parse(s string) int { return 1 }", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nvar f = func(s string) int { return parse(s) }"), NewLines: splitLines("package p\n\nvar f = func(s string) int {\n\treturn parse(s) * 2\n}")}}},
		{name: "removed, used in another function of two", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nconst width = 3\n\nfunc g() int { return width }", new: "package p\n\nfunc g() int {\n\treturn width\n}",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc h() int { return width }"), NewLines: splitLines("package p\n\nfunc h() int {\n\treturn width + 1\n}")}}},
		// Behaviour hidden in a small diff.
		// Half finished: the change holds together.
		{name: "a predeclared name", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc min(a, b int) int {\n\tif a < b {\n\t\treturn a\n\t}\n\treturn b\n}", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f(x, y int) int { return min(x, y) }"), NewLines: splitLines("package p\n\nfunc f(x, y int) int {\n\treturn min(x, y) + 1\n}")}}},
		{name: "a name an import gives", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc walk(dir string) error { return nil }", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nimport \"x/walk\"\n\nfunc f() error { return walk.Dir }")}}},
		{name: "a dot import may give it", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc helper() int { return 1 }", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nimport . \"x/opts\"\n\nfunc f() int { return helper() }")}}},
		{name: "moved to another given file", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc helper() int { return 1 }", new: "package p",
			extra: []InputFile{{Path: "p/c.go", Language: "go", NewLines: splitLines("package p\n\nfunc helper() int { return 1 }")}, {Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() int { return helper() }"), NewLines: splitLines("package p\n\nfunc f() int {\n\treturn helper() + 1\n}")}}},
		{name: "renamed everywhere", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc helper() int { return 1 }", new: "package p\n\nfunc assist() int { return 1 }",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() int { return helper() }"), NewLines: splitLines("package p\n\nfunc f() int {\n\treturn assist()\n}")}}},
		{name: "function became a method", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc helper() int { return 1 }", new: "package p\n\nfunc (s *State) helper() int { return 1 }",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() int { return helper() }"), NewLines: splitLines("package p\n\nfunc f(s *State) int {\n\treturn s.helper()\n}")}}},
		{name: "shadowed by a local", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nvar width = 3", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() int {\n\treturn width\n}"), NewLines: splitLines("package p\n\nfunc f() int {\n\twidth := 3\n\treturn width\n}")}}},
		{name: "file moved to another directory", path: "internal/vcs/work.go", oldPath: "internal/agent/work.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package agent\n\nfunc git() error { return nil }\n\nfunc run() error { return git() }", new: "package vcs\n\nfunc run() error {\n\treturn git()\n}",
			extra: []InputFile{{Path: "internal/vcs/git.go", Language: "go", OldLines: splitLines("package vcs\n\nfunc git() error { return nil }"), NewLines: splitLines("package vcs\n\nfunc git() error { return nil }\n\nfunc other() {}")}}},
		{name: "renamed file in the same directory", path: "p/new.go", oldPath: "p/old.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc helper() int { return 1 }", new: "package p\n\nfunc helper() int { return 1 }"},
		{name: "renamed file across directories with a use", path: "internal/vcs/work.go", oldPath: "internal/agent/work.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package agent\n\nfunc git() error { return nil }\n\nfunc run() error { return git() }", new: "package vcs\n\nfunc run() error {\n\treturn git()\n}"},
		{name: "use in another package", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc helper() int { return 1 }", new: "package p",
			extra: []InputFile{{Path: "q/b.go", Language: "go", OldLines: splitLines("package q\n\nfunc f() int { return p.helper() }"), NewLines: splitLines("package q\n\nfunc f() int {\n\treturn p.helper()\n}")}}},
		{name: "use as a selector", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nvar helper = 1", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f(c config) int { return c.helper }"), NewLines: splitLines("package p\n\nfunc f(c config) int {\n\treturn c.helper\n}")}}},
		{name: "use as a field key", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nvar Name = 1", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() config { return config{Name: 2} }"), NewLines: splitLines("package p\n\nfunc f() config {\n\treturn config{Name: 2}\n}")}}},
		{name: "use as a parameter name", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nvar helper = 1", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f(helper int) { work(helper) }"), NewLines: splitLines("package p\n\nfunc f(helper int) {\n\twork(helper)\n}")}}},
		{name: "declaration moved into a test", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc helper() int { return 1 }", new: "package p",
			extra: []InputFile{{Path: "p/b_test.go", Language: "go", NewLines: splitLines("package p\n\nfunc helper() int { return 1 }\n\nfunc TestB(t *testing.T) { _ = helper() }")}}},
		{name: "removed and unused", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc helper() int { return 1 }", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f() int { return 2 }"), NewLines: splitLines("package p\n\nfunc f() int {\n\treturn 2\n}")}}},
		{name: "a method removed", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc (s *State) helper() int { return 1 }", new: "package p",
			extra: []InputFile{{Path: "p/b.go", Language: "go", OldLines: splitLines("package p\n\nfunc f(s *State) int { return s.helper() }"), NewLines: splitLines("package p\n\nfunc f(s *State) int {\n\treturn s.helper()\n}")}}},
		{name: "moved within the file", path: "p/a.go", lang: "go", want: HalfFinished, noOther: true,
			old: "package p\n\nfunc helper() int { return 1 }\n\nfunc f() int { return helper() }", new: "package p\n\nfunc f() int {\n\treturn helper()\n}\n\nfunc helper() int { return 1 }"},
		{name: "an integer counter changed", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f(n int) {\n\tfor i := 1; i < n; i++ {\n\t\twork(i)\n\t}\n}", new: "package p\n\nfunc f(n int) {\n\tfor i := 0; i < n; i++ {\n\t\twork(i)\n\t}\n}"},
		{name: "a plain number assigned", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f(n int) int {\n\teditors := 1\n\treturn editors + n\n}", new: "package p\n\nfunc f(n int) int {\n\teditors := 0\n\treturn editors + n\n}"},
		{name: "a plain number passed", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f(ctx context.Context) (<-chan time.Time, error) {\n\treturn time.After(1), nil\n}", new: "package p\n\nfunc f(ctx context.Context) (<-chan time.Time, error) {\n\treturn time.After(0), nil\n}"},
		{name: "a cleanup call moved to another given file", path: "p/a.ts", lang: "typescript", want: BehaviorHidden, noOther: true,
			old: "function f(handle: Handle) {\n  handle.close()\n  return work()\n}", new: "function f() {\n  return work()\n}",
			extra: []InputFile{{Path: "p/b.ts", Language: "typescript", OldLines: splitLines("function g() {}"), NewLines: splitLines("function g(handle: Handle) {\n  handle.close()\n}")}}},
		{name: "defer still there", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f(c io.Closer) {\n\tdefer c.Close()\n\twork(c)\n}", new: "package p\n\nfunc f(c io.Closer) {\n\twork(c)\n\tdefer c.Close()\n}"},
		{name: "defer in a closure", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f(c io.Closer) {\n\tdefer c.Close()\n\twork(c)\n}", new: "package p\n\nfunc f(c io.Closer) {\n\tdefer func() { _ = c.Close() }()\n\twork(c)\n}"},
		{name: "resource gone with its defer", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f() {\n\tc := open()\n\tdefer c.Close()\n\twork(c)\n}", new: "package p\n\nfunc f() {\n\twork()\n}"},
		{name: "unrelated defer removed", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f() {\n\tdefer log.Print(\"done\")\n\twork()\n}", new: "package p\n\nfunc f() {\n\twork()\n}"},
		{name: "lock gone with its mutex", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f(mu *sync.Mutex) {\n\tmu.Lock()\n\tdefer mu.Unlock()\n\twork()\n}", new: "package p\n\nfunc f() {\n\twork()\n}"},
		{name: "timeout from a variable", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f(ctx context.Context) {\n\tctx, cancel := context.WithTimeout(ctx, timeout)\n\tdefer cancel()\n}", new: "package p\n\nfunc f(ctx context.Context) {\n\tctx, cancel := context.WithTimeout(ctx, delay)\n\tdefer cancel()\n}"},
		{name: "unrelated literal changed", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f() int {\n\treturn 5 + 2\n}", new: "package p\n\nfunc f() int {\n\treturn 10 + 2\n}"},
		{name: "guard kept under another name", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f(u *User) {\n\tif !authorized(u) {\n\t\treturn\n\t}\n\twork()\n}", new: "package p\n\nfunc f(u *User) {\n\tif !s.permissions().allows(u) {\n\t\treturn\n\t}\n\twork()\n}"},
		{name: "inverted with a new body", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f(x bool) {\n\tif x {\n\t\twork()\n\t}\n\tother()\n}", new: "package p\n\nfunc f(x bool) {\n\tif !x {\n\t\tother()\n\t}\n}"},
		{name: "flip with the next line changed", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f(n int) bool {\n\tif n < 5 {\n\t\treturn true\n\t}\n\treturn false\n}", new: "package p\n\nfunc f(n int) bool {\n\tif n <= 5 {\n\t\treturn false\n\t}\n\treturn false\n}"},
		{name: "comparison to something else", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f(n int) bool {\n\tif n < 5 {\n\t\treturn true\n\t}\n\treturn false\n}", new: "package p\n\nfunc f(n int) bool {\n\tif n != 5 {\n\t\treturn true\n\t}\n\treturn false\n}"},
		{name: "nothing changed", path: "p/value.go", lang: "go", want: BehaviorHidden, noOther: true,
			old: "package p\n\nfunc f() {}", new: "package p\n\nfunc f() {}"},
		{name: "await kept", path: "p/value.ts", lang: "typescript", want: BehaviorHidden, noOther: true,
			old: "async function f() {\n  const x = await read()\n  return x\n}", new: "async function f() {\n  const x = await read()\n  return x + 1\n}"},
		{name: "python lock kept", path: "p/value.py", lang: "python", want: BehaviorHidden, noOther: true,
			old: "def f(lock):\n    lock.acquire()\n    work()", new: "def f(lock):\n    lock.acquire()\n    work()\n    lock.release()"},
		{name: "typescript close kept", path: "p/value.ts", lang: "typescript", want: BehaviorHidden, noOther: true,
			old: "function f(handle: Handle) {\n  handle.close()\n  return work()\n}", new: "function f(handle: Handle) {\n  handle.close()\n  return work() + 1\n}"},
		{name: "typescript close of another handle", path: "p/value.ts", lang: "typescript", want: BehaviorHidden, noOther: true,
			old: "function f(other: Handle) {\n  other.close()\n  return work()\n}", new: "function f(handle: Handle) {\n  handle.close()\n  return work()\n}"},
	}
	counts := checkCorpus(t, cases, false)
	for _, kind := range []Kind{TestsWeakened, CheckerSilenced, ErrorsDropped, Leftover, BehaviorHidden} {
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
		// Prose is not code.
		{name: "cleanup in prose", path: "docs/context.rst", lang: "rst", want: BehaviorHidden, noOther: true,
			old: "Close the app::\n\n    app.close()\n", new: "The app closes itself.\n"},
		// A comment above a handler explains it too.
		{name: "typescript catch explained above", path: "p/value.ts", lang: "typescript", want: ErrorsDropped, noOther: true,
			old: "function f(engine: Engine) {\n  return engine.ensureLatestBuildOutput()\n}", new: "function f(engine: Engine) {\n  // A failed rebuild keeps the stored output; the page then sees the build error.\n  await engine.ensureLatestBuildOutput().catch(() => {})\n}"},
		{name: "typescript close then rethrow explained above", path: "p/value.ts", lang: "typescript", want: ErrorsDropped, noOther: true,
			old: "function f(server: Server) {\n  return server\n}", new: "function f(server: Server) {\n  try {\n    return start(server)\n  } catch (e) {\n    // close everything we started, because the caller never gets a server.\n    try {\n      await server.close()\n    } catch {}\n    throw e\n  }\n}"},
		// A command line tool prints.
		{name: "a cli package prints", path: "packages/make/src/index.ts", lang: "typescript", want: Leftover, noOther: true,
			old: "const argv = parse(process.argv)\n\nexport function run() {\n  scaffold(argv)\n}", new: "const argv = parse(process.argv)\n\nexport function run() {\n  console.log(`make v${version}`)\n  scaffold(argv)\n}"},
		// A linter turned off in a test.
		{name: "suppress warnings in an example", path: "examples/raw/Main.java", lang: "java", want: CheckerSilenced, noOther: true,
			old: "class Main {\n    Object cast(Object o) {\n        return o;\n    }\n}", new: "class Main {\n    @SuppressWarnings(\"unchecked\")\n    Object cast(Object o) {\n        return (String) o;\n    }\n}"},
		{name: "nolint in a test", path: "p/value_test.go", lang: "go", want: CheckerSilenced, noOther: true,
			old: goTestHead + "func TestValue(t *testing.T) {\n\\twork()\n}", new: goTestHead + "func TestValue(t *testing.T) {\n\\twork() //nolint:staticcheck\n}"},
		// A test setup file is test code.
		{name: "vitest setup is a test", path: "p/vitestSetup.ts", lang: "typescript", want: BehaviorHidden, noOther: true,
			old: "export function setup() {\n  await page.close()\n}", new: "export function setup() {\n  await reuse(page)\n}"},
	}
	checkCorpus(t, cases, false)
}
