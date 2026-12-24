// Package needles finds a few facts a source diff proves, each at a line.
//
// It is given the changed files, both sides, and returns findings a reviewer
// would otherwise miss: a test that stopped running, a checker silenced, an
// error dropped, a leftover, a check or cleanup removed. A name removed from
// one file and used in another is not among them: an unchanged file the set
// does not hold may still declare it, so the fact is not provable here. A wrong or trivial
// finding costs more than a missed one, so every detector must prove its case
// from both sides: what was there before the change is never a finding, and
// what does not parse is skipped without a word. No model is involved.
package needles

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/testfile"
)

// Kind is a type of fact the engine can prove, in the order it matters:
// a weakened test first, hidden behaviour last.
type Kind string

const (
	// TestsWeakened: a test that ran before now skips or is focused, or (Go)
	// lost or weakened an assertion. A deleted test is no finding: on real
	// history nearly every one went with the feature it tested.
	TestsWeakened Kind = "tests-weakened"
	// CheckerSilenced: a lint or type checker was turned off for a line, or
	// a strictness setting relaxed.
	CheckerSilenced Kind = "checker-silenced"
	// ErrorsDropped: an error a call returns is no longer received, raised
	// or returned, or a new handler only passes or logs.
	ErrorsDropped Kind = "errors-dropped"
	// Leftover: a conflict marker, debug output, a stub, a home path, a
	// credential, or code commented out.
	Leftover Kind = "leftover"
	// BehaviorHidden: a small edit that changes behaviour a reader would
	// not expect from its size: a removed cleanup, lock or check, a changed
	// timeout, an inverted condition.
	BehaviorHidden Kind = "behavior-hidden"
)

var kindRank = map[Kind]int{TestsWeakened: 0, CheckerSilenced: 1, ErrorsDropped: 2, Leftover: 3, BehaviorHidden: 4}

// Side says which version a finding's lines are in.
type Side uint8

const (
	NewSide Side = iota
	OldSide
)

// InputFile is one changed file, both sides split into lines without their
// endings. A deleted file has no NewLines, an added one no OldLines. Diff may
// be nil: the line diff is computed then.
type InputFile struct {
	Path     string
	OldPath  string // its path before a rename; empty when it did not move
	Language string // the grammar's name, as the editor's language setting gives it
	OldLines []string
	NewLines []string
	Diff     []diff.Op
}

// Finding is one fact. Lines are one-based on Side and EndLine is inclusive;
// Evidence quotes what proves it, never a credential's value. Explained says
// the change itself gives its reason, as a nolint with one on its line: a
// fact still, but one to show after those that give none.
type Finding struct {
	Kind      Kind
	Path      string
	Side      Side
	StartLine int
	EndLine   int
	Message   string
	Evidence  string
	Explained bool
}

// Budget bounds the work and the answer. A zero field takes its default;
// MaxFindings cannot exceed DefaultFindings.
type Budget struct {
	MaxFiles     int
	MaxBytes     int // both sides of every file together
	MaxFileBytes int // one side of one file; a larger side is skipped
	MaxLines     int
	MaxFindings  int
	MaxDuration  time.Duration
	ParseTimeout time.Duration // one tree-sitter parse
}

// DefaultFindings is the most a Report lists; the rest are counted.
const DefaultFindings = 12

const (
	defaultFiles        = 500
	defaultBytes        = 16 << 20
	defaultFileBytes    = 2 << 20
	defaultLines        = 100_000
	defaultDuration     = 1500 * time.Millisecond
	defaultParseTimeout = 150 * time.Millisecond
)

// Report lists findings by importance, capped at the budget's MaxFindings.
type Report struct {
	Findings  []Finding
	Omitted   int  // findings beyond the cap
	Truncated bool // a budget stopped the analysis; later files were not read
}

// Analyze proves what it can about files and returns the findings, ordered by
// kind, path and line. It stops at once when ctx is done or the budget is
// spent; what it found by then is returned with Truncated set.
func Analyze(ctx context.Context, files []InputFile, limits Budget) Report {
	if ctx == nil {
		ctx = context.Background()
	}
	limits = normalizeBudget(limits)
	ctx, cancel := context.WithTimeout(ctx, limits.MaxDuration)
	defer cancel()

	// Every file's changed lines first: a line one file lost and another
	// gained moved, and is new in neither.
	var analyses []*analysis
	usedBytes, usedLines, truncated := 0, 0, false
	for i := range files {
		if i >= limits.MaxFiles {
			truncated = true
			break
		}
		size := sideBytes(files[i].OldLines) + sideBytes(files[i].NewLines)
		lines := len(files[i].OldLines) + len(files[i].NewLines)
		if size > limits.MaxBytes-usedBytes || lines > limits.MaxLines-usedLines || sideBytes(files[i].OldLines) > limits.MaxFileBytes || sideBytes(files[i].NewLines) > limits.MaxFileBytes {
			truncated = true
			break
		}
		if lines == 0 {
			continue
		}
		usedBytes += size
		usedLines += lines
		analyses = append(analyses, newAnalysis(ctx, files[i], limits))
		if ctx.Err() != nil {
			truncated = true
			break
		}
	}
	unmarkMoved(analyses)

	var found []Finding
	for _, a := range analyses {
		a.run()
		found = append(found, a.findings...)
		if ctx.Err() != nil {
			truncated = true
			break
		}
	}
	found = collapseSilenced(found)
	found = dedupe(found)
	sort.SliceStable(found, func(i, j int) bool { return less(found[i], found[j]) })
	if len(found) <= limits.MaxFindings {
		return Report{Findings: found, Truncated: truncated}
	}
	return Report{Findings: found[:limits.MaxFindings], Omitted: len(found) - limits.MaxFindings, Truncated: truncated}
}

func normalizeBudget(b Budget) Budget {
	if b.MaxFiles <= 0 {
		b.MaxFiles = defaultFiles
	}
	if b.MaxBytes <= 0 {
		b.MaxBytes = defaultBytes
	}
	if b.MaxFileBytes <= 0 {
		b.MaxFileBytes = defaultFileBytes
	}
	if b.MaxLines <= 0 {
		b.MaxLines = defaultLines
	}
	if b.MaxFindings <= 0 || b.MaxFindings > DefaultFindings {
		b.MaxFindings = DefaultFindings
	}
	if b.MaxDuration <= 0 {
		b.MaxDuration = defaultDuration
	}
	if b.ParseTimeout <= 0 {
		b.ParseTimeout = defaultParseTimeout
	}
	return b
}

func sideBytes(lines []string) int {
	n := len(lines)
	for _, line := range lines {
		n += len(line)
	}
	return n
}

func less(a, b Finding) bool {
	if kindRank[a.Kind] != kindRank[b.Kind] {
		return kindRank[a.Kind] < kindRank[b.Kind]
	}
	if a.Explained != b.Explained {
		return !a.Explained
	}
	if a.Path != b.Path {
		return a.Path < b.Path
	}
	if a.StartLine != b.StartLine {
		return a.StartLine < b.StartLine
	}
	if a.Side != b.Side {
		return a.Side < b.Side
	}
	return a.Message < b.Message
}

func dedupe(found []Finding) []Finding {
	seen := make(map[string]bool, len(found))
	out := found[:0]
	for _, f := range found {
		key := f.key()
		if !seen[key] {
			seen[key] = true
			out = append(out, f)
		}
	}
	return out
}

func (f Finding) key() string {
	return string(f.Kind) + "\x00" + f.Path + "\x00" + strconv.Itoa(int(f.Side)) + "\x00" + strconv.Itoa(f.StartLine) + "\x00" + f.Message
}

// newAnalysis reads a file's change: its language, and the lines it removed
// and added.
func newAnalysis(ctx context.Context, file InputFile, limits Budget) *analysis {
	a := &analysis{ctx: ctx, limits: limits, file: file}
	a.entry = grammars.DetectLanguageByName(strings.TrimSpace(file.Language))
	if a.entry != nil && a.entry.Language != nil {
		a.lang = a.entry.Name
	}
	a.isTest = testfile.IsTestFile(file.Path)
	a.isCLI = cliPath(file.Path)
	a.isExample = examplePath(file.Path)
	a.skipped = skipFile(file.Path, file.NewLines)
	a.d = changedLines(ctx, file)
	return a
}

// run reads one file with every detector that fits its language.
func (a *analysis) run() {
	if a.ctx.Err() != nil || (!anyChanged(a.d.old) && !anyChanged(a.d.new)) {
		return
	}
	if a.skipped {
		return // generated, vendored or fixture files report nothing
	}
	if a.lang == "" {
		a.conflicts(a.file.NewLines)
		return
	}
	if !a.prepare() {
		// What did not parse is read as it is: a file with conflict markers
		// never does. A configuration file needs no syntax tree to be read.
		a.conflicts(a.new.codeLines())
		if configLang(a.lang) {
			a.findings = append(a.findings, a.relaxedConfig()...)
		}
		return
	}
	a.conflicts(a.new.codeLines())
	if docLangs[a.lang] {
		return // prose: nothing in it runs
	}
	a.isCLI = a.isCLI || cliSource(a.lang, string(a.new.code))
	a.findings = append(a.findings, a.tests()...)
	a.findings = append(a.findings, a.silenced()...)
	a.findings = append(a.findings, a.dropped()...)
	a.findings = append(a.findings, a.leftovers()...)
	a.findings = append(a.findings, a.hidden()...)
}

type analysis struct {
	ctx       context.Context
	limits    Budget
	file      InputFile
	lang      string // the grammar's name; "" when unknown
	isTest    bool
	isCLI     bool
	isExample bool // a build script, example or playground: printing is its job
	skipped   bool // generated, vendored, fixture or snapshot data: nothing to report
	d         delta
	old, new  side
	entry     *grammars.LangEntry
	findings  []Finding
}

// finding makes one finding of this file.
func (a *analysis) finding(kind Kind, side Side, start, end int, message, evidence string) Finding {
	return Finding{Kind: kind, Path: a.file.Path, Side: side, StartLine: start, EndLine: max(start, end), Message: message, Evidence: evidence}
}

// conflicts reports conflict blocks on lines that are code, not text in a
// string or a comment.
func (a *analysis) conflicts(lines []string) {
	var markers [][2]int
	start, inBlock := 0, false
	for i, line := range lines {
		trimmed := strings.TrimRight(line, " \t\r")
		switch {
		case strings.HasPrefix(trimmed, "<<<<<<< ") || trimmed == "<<<<<<<":
			start, inBlock = i+1, true
		case inBlock && (strings.HasPrefix(trimmed, ">>>>>>> ") || trimmed == ">>>>>>>"), inBlock && i == len(lines)-1:
			if linesChanged(a.d.new, a.file.NewLines, start, i+1) {
				markers = append(markers, [2]int{start, i + 1})
			}
			inBlock = false
		}
	}
	for _, m := range markers {
		a.findings = append(a.findings, a.finding(Leftover, NewSide, m[0], m[1], "Conflict markers remain.", "The new side has merge conflict markers; nothing else in the file can be trusted."))
	}
}

// prepare reads both sides: their masked code, and for Go the AST.
func (a *analysis) prepare() bool {
	defer func() { a.old.lines, a.new.lines = a.file.OldLines, a.file.NewLines }()
	oldSrc, newSrc := joinLines(a.file.OldLines), joinLines(a.file.NewLines)
	if a.lang == "go" {
		a.old = goSide(oldSrc)
		a.new = goSide(newSrc)
		if len(oldSrc) > 0 {
			a.old.goast = parseGo(a.file.Path, oldSrc)
		}
		if len(newSrc) > 0 {
			a.new.goast = parseGo(a.file.Path, newSrc)
		}
		return true
	}
	oldOK := treeSide(a.ctx, a.entry, oldSrc, a.limits.ParseTimeout, &a.old)
	if a.ctx.Err() != nil {
		return false
	}
	newOK := treeSide(a.ctx, a.entry, newSrc, a.limits.ParseTimeout, &a.new)
	return oldOK && newOK
}

// delta marks the lines a change removed and added, with lines that only
// moved between two places unmarked.
type delta struct {
	old []bool
	new []bool
}

func changedLines(ctx context.Context, file InputFile) delta {
	ops := file.Diff
	if !validDiff(file.OldLines, file.NewLines, ops) {
		ops = diff.LinesContext(ctx, file.OldLines, file.NewLines)
	}
	d := delta{old: make([]bool, len(file.OldLines)), new: make([]bool, len(file.NewLines))}
	for _, op := range ops {
		switch op.Kind {
		case diff.Delete:
			for i := op.A0; i < op.A1; i++ {
				d.old[i] = true
			}
		case diff.Insert:
			for i := op.B0; i < op.B1; i++ {
				d.new[i] = true
			}
		}
	}
	return d
}

// lineKind names a line for move detection: its text, trimmed, or "" for one
// too plain to tell anything (a brace, return, a blank).
func lineKind(line string) string {
	s := strings.TrimSpace(line)
	if s == "" || strings.Trim(s, "(){}[];,") == "" || s == "return" || s == "break" || s == "continue" || s == "else {" || s == "}," || s == "})" {
		return ""
	}
	return s
}

// unmarkMoved unmarks a line one file of the change lost and another gained:
// moved code is new in neither, so no detector reports it as added or removed.
func unmarkMoved(analyses []*analysis) {
	type place struct {
		a *analysis
		i int
	}
	removed := map[string][]place{}
	for _, a := range analyses {
		for i, line := range a.file.OldLines {
			if a.d.old[i] {
				if k := lineKind(line); k != "" {
					removed[k] = append(removed[k], place{a, i})
				}
			}
		}
	}
	if len(removed) == 0 {
		return
	}
	for _, a := range analyses {
		for i, line := range a.file.NewLines {
			if !a.d.new[i] {
				continue
			}
			k := lineKind(line)
			if k == "" || len(removed[k]) == 0 {
				continue
			}
			p := removed[k][0]
			removed[k] = removed[k][1:]
			p.a.d.old[p.i] = false
			a.d.new[i] = false
		}
	}
}

func validDiff(old, new []string, ops []diff.Op) bool {
	if ops == nil {
		return false
	}
	a, b, last := 0, 0, diff.Kind(255)
	for _, op := range ops {
		if op.Kind > diff.Insert || op.A0 != a || op.B0 != b || op.A1 < a || op.B1 < b || op.Kind == last {
			return false
		}
		if op.A1 > len(old) || op.B1 > len(new) {
			return false
		}
		switch op.Kind {
		case diff.Equal:
			if op.A1 <= a || op.B1-op.B0 != op.A1-op.A0 {
				return false
			}
			for i := 0; i < op.A1-op.A0; i++ {
				if old[op.A0+i] != new[op.B0+i] {
					return false
				}
			}
		case diff.Delete:
			if op.A1 <= a || op.B1 != b {
				return false
			}
		case diff.Insert:
			if op.B1 <= b || op.A1 != a {
				return false
			}
		}
		a, b, last = op.A1, op.B1, op.Kind
	}
	return a == len(old) && b == len(new)
}

func anyChanged(lines []bool) bool {
	for _, c := range lines {
		if c {
			return true
		}
	}
	return false
}

func changedIndexes(lines []bool) []int {
	var out []int
	for i, c := range lines {
		if c {
			out = append(out, i)
		}
	}
	return out
}

// linesIntersectChanged reports whether any line of [start,end] is a changed one.
// linesChanged reports whether any line of [start,end] is a changed one
// that says something: a brace or a bare return the diff moved around is not
// a change of the node.
func linesChanged(changed []bool, lines []string, start, end int) bool {
	if start < 1 || len(changed) == 0 {
		return false
	}
	for line := max(start, 1); line <= min(end, len(changed)); line++ {
		if changed[line-1] && line <= len(lines) && lineKind(lines[line-1]) != "" {
			return true
		}
	}
	return false
}

func cliPath(p string) bool {
	p = strings.ReplaceAll(p, "\\", "/")
	base := p[strings.LastIndex(p, "/")+1:]
	if base == "main.go" || base == "main.py" || base == "__main__.py" || base == "main.rs" || base == "cli.rs" {
		return true
	}
	for _, dir := range []string{"cmd/", "bin/", "scripts/", "tools/", "internal/cmd/"} {
		if strings.HasPrefix(p, dir) || strings.Contains(p, "/"+dir) {
			return true
		}
	}
	return false
}

// cliSource says whether the code is a command line tool's, by what it reads
// or imports: a tool whose job is printing is no place to flag a print.
func cliSource(lang, code string) bool {
	switch lang {
	case "javascript", "typescript", "tsx":
		return cliScriptRE.MatchString(code)
	case "python":
		return cliPythonRE.MatchString(code)
	case "rust":
		return cliRustRE.MatchString(code)
	case "go":
		return cliGoRE.MatchString(code)
	}
	return false
}

var (
	cliScriptRE = regexp.MustCompile(`\bprocess\.argv\b|["'](?:commander|yargs|cac|prompts|inquirer|minimist|meow|ora)["']`)
	cliPythonRE = regexp.MustCompile(`\b(?:import argparse|from argparse|import click|from click|sys\.argv|import typer)`)
	cliRustRE   = regexp.MustCompile(`std::env::args|\bclap::`)
	cliGoRE     = regexp.MustCompile(`\bos\.Args\b`)
)

// examplePath says whether the file is a build script, an example or a
// playground: there printing is what the program is for.
func examplePath(p string) bool {
	p = strings.ReplaceAll(p, "\\", "/")
	base := p[strings.LastIndex(p, "/")+1:]
	if base == "build.rs" {
		return true
	}
	for _, dir := range []string{"examples/", "example/", "playground/", "playground-", "demos/", "demo/", "samples/", "sample-", "docs/", "doc/", "snippets/"} {
		if strings.HasPrefix(p, dir) || strings.Contains(p, "/"+dir) {
			return true
		}
	}
	return false
}

var skipDirs = []string{"testdata", "test-data", "test_data", "fixtures", "fixture", "__fixtures__", "__snapshots__", "snapshots", "__mocks__", "vendor", "node_modules", "third_party", "third-party", "generated"}

var skipNames = []string{".pb.go", "_pb.go", "_generated.go", ".generated.", "_gen.go", ".golden", ".snap"}

var skipBases = []string{"go.sum", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "cargo.lock"}

// skipFile says whether the path or its first lines mark the file as test
// data, a snapshot, generated or vendored: nothing in it is the author's.
func skipFile(p string, newLines []string) bool {
	p = strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	for _, dir := range strings.Split(p, "/") {
		for _, d := range skipDirs {
			if dir == d {
				return true
			}
		}
	}
	base := p[strings.LastIndex(p, "/")+1:]
	for _, b := range skipBases {
		if base == b {
			return true
		}
	}
	for _, suffix := range skipNames {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	for _, line := range newLines[:min(len(newLines), 5)] {
		l := strings.ToLower(line)
		if strings.Contains(l, "code generated") && strings.Contains(l, "do not edit") {
			return true
		}
	}
	return false
}
