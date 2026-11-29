package semdiff

import (
	"bytes"
	"context"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/lunguini/penne/internal/diff"
)

const (
	maxBytes       = 2 << 20
	maxLines       = 100_000
	maxNodes       = 400_000
	maxTokens      = 200_000
	maxCompareWork = 6_000_000
	errorByteLimit = 5
)

const (
	compareTimeout = 1500 * time.Millisecond
	parseTimeout   = 1500 * time.Millisecond
)

type workBudget struct {
	ctx   context.Context
	left  int
	nodes int
}

type stopComparison struct{}

// The result is all-or-nothing when comparison runs out of work or time.
func (b *workBudget) take(n int) {
	b.left -= n
	if b.left < 0 || b.ctx.Err() != nil {
		panic(stopComparison{})
	}
}

// Compare refines a line diff with syntax information. Unsupported or
// untrusted input returns a Result whose Why explains what was skipped.
func compare(ctx context.Context, lang string, a, b []string, ops []diff.Op) (result Result) {
	return compareWithTimeouts(ctx, lang, a, b, ops, compareTimeout, parseTimeout)
}

func compareWithTimeouts(ctx context.Context, lang string, a, b []string, ops []diff.Op, overallTimeout, parserTimeout time.Duration) (result Result) {
	if ctx == nil {
		ctx = context.Background()
	}
	entry := supportedEntry(lang) // its first use loads the grammar, off the clock
	workCtx, cancel := context.WithTimeout(ctx, overallTimeout)
	defer cancel()
	defer func() {
		stopped := recover()
		switch {
		case ctx.Err() != nil:
			result = Result{}
		case workCtx.Err() != nil || stopped == (stopComparison{}):
			result = Result{Why: "too large"}
		case stopped != nil:
			result = Result{Why: "does not parse"}
		}
	}()
	budget := &workBudget{ctx: workCtx, left: maxCompareWork, nodes: maxNodes}
	budget.take(0)
	if len(a) > maxLines || len(b) > maxLines || sourceSize(a) > maxBytes || sourceSize(b) > maxBytes {
		return Result{Why: "too large"}
	}
	changes, ok := changesFromOps(budget, a, b, ops)
	if !ok {
		return Result{Why: "does not parse"}
	}
	if entry == nil {
		return Result{Why: "language not supported"}
	}

	paths := make(map[treePath]int)
	ta, stop, err := parseSide(budget, entry, a, paths, parserTimeout)
	if err != nil || stop {
		if ctx.Err() != nil {
			return Result{}
		}
		if ta.tooLarge {
			return Result{Why: "too large"}
		}
		return Result{Why: "does not parse"}
	}
	if tooManyErrors(ta) {
		return Result{Why: "does not parse"}
	}
	tb, stop, err := parseSide(budget, entry, b, paths, parserTimeout)
	if err != nil || stop {
		if ctx.Err() != nil {
			return Result{}
		}
		if tb.tooLarge {
			return Result{Why: "too large"}
		}
		return Result{Why: "does not parse"}
	}
	if tooManyErrors(tb) {
		return Result{Why: "does not parse"}
	}
	if ctx.Err() != nil {
		return Result{}
	}

	result = Result{
		OK:      true,
		Changes: changes,
		Marks:   [2]map[int][][2]int{{}, {}},
		Pairs:   make(map[int]int),
	}
	// What moved is compared with where it went, not with what is in its
	// place: the rest of each change is compared without it.
	result.Moves = findMoves(budget, result.Changes, ta, tb, a, b)
	linkMoves(budget, &result)
	moved := [2]map[int]bool{{}, {}}
	for _, m := range result.Moves {
		budget.take(m.A1 - m.A0 + m.B1 - m.B0)
		for line := m.A0; line < m.A1; line++ {
			moved[0][line] = true
			if !m.Edited {
				result.Marks[0][line] = nil
			}
		}
		for line := m.B0; line < m.B1; line++ {
			moved[1][line] = true
			if !m.Edited {
				result.Marks[1][line] = nil
			}
		}
	}
	for i := range result.Changes {
		budget.take(1)
		change := &result.Changes[i]
		if changeHasError(*change, 0, ta) || changeHasError(*change, 1, tb) {
			// No move is in such a change.
			plainMarks(budget, change, a, b, &result)
			continue
		}
		oldTokens := unmoved(tokensIn(ta.tokens, lineRange(ta.starts, len(a), change.A0, change.A1, ta.source)), moved[0])
		newTokens := unmoved(tokensIn(tb.tokens, lineRange(tb.starts, len(b), change.B0, change.B1, tb.source)), moved[1])
		fillChange(budget, &result, change, oldTokens, newTokens, ta, tb, moved)
	}

	result.Renames = findRenames(budget, entry.Name, result.Changes, ta, tb, moved)
	result.Symbols = compareSymbols(budget, result.Changes, ta, tb, result.Moves, result.Renames)
	setChangeSymbols(budget, &result, ta.symbols, tb.symbols, ta, tb)
	mergeMarks(budget, &result, [2][]string{a, b})
	return result
}

// Supported grammars provide token marks even when layout cannot be classified.
var supportedNames = map[string]struct{}{
	"go": {}, "javascript": {}, "typescript": {}, "tsx": {},
	"python": {}, "rust": {}, "java": {}, "c": {}, "cpp": {}, "c_sharp": {},
	"ruby": {}, "php": {}, "swift": {}, "kotlin": {},
	"json": {}, "toml": {}, "html": {}, "css": {},
}

func supportedEntry(name string) *grammars.LangEntry {
	entry := grammars.DetectLanguageByName(strings.TrimSpace(name))
	if entry == nil || entry.Language == nil {
		return nil
	}
	if _, ok := supportedNames[entry.Name]; !ok {
		return nil
	}
	return entry
}

type parsedSide struct {
	language    string
	source      []byte
	starts      []int
	tokens      []leafToken
	errors      [][2]int
	hasErrors   bool
	symbols     []rawSymbol
	tooLarge    bool
	lineCount   int
	sourceLines []string
	cgo         bool
	escaped     bool
}

func parseSide(budget *workBudget, entry *grammars.LangEntry, lines []string, paths map[treePath]int, parserTimeout time.Duration) (side parsedSide, stopped bool, err error) {
	ctx := budget.ctx
	side.language = entry.Name
	side.sourceLines = lines
	side.source = []byte(strings.Join(lines, "\n"))
	side.cgo = entry.Name == "go" && (bytes.Contains(side.source, []byte(`"C"`)) || bytes.Contains(side.source, []byte("`C`")))
	side.escaped = entry.Name == "java" && bytes.Contains(side.source, []byte(`\u`))
	side.lineCount = len(lines)
	side.starts = lineStarts(lines)
	language := entry.Language()
	parser := gotreesitter.NewParser(language)
	parser.SetTimeoutMicros(uint64(parserTimeout / time.Microsecond))
	parser.SetMemoryBudgetBytes(128 << 20)
	parser.SetParseWorkLimits(gotreesitter.ParseWorkLimits{StackDepthLimit: 10_000, NodeLimit: maxNodes})
	var cancelled uint32
	parser.SetCancellationFlag(&cancelled)
	stopCancel := context.AfterFunc(ctx, func() { atomic.StoreUint32(&cancelled, 1) })
	defer stopCancel()

	var tree *gotreesitter.Tree
	if entry.TokenSourceFactory != nil {
		tree, err = parser.ParseWithTokenSource(side.source, entry.TokenSourceFactory(side.source, language))
	} else {
		tree, err = parser.Parse(side.source)
	}
	if err != nil {
		return side, false, err
	}
	if tree == nil {
		return side, false, nil
	}
	defer tree.Release()
	if ctx.Err() != nil {
		return side, true, nil
	}
	if tree.ParseStoppedEarly() {
		reason := tree.ParseStopReason()
		side.tooLarge = reason == gotreesitter.ParseStopNodeLimit || reason == gotreesitter.ParseStopStackDepthLimit || reason == gotreesitter.ParseStopMemoryBudget
		return side, true, nil
	}
	root := tree.RootNode()
	if root == nil {
		return side, false, nil
	}
	walkNode(budget, root, language, &side, paths, treePath{})
	side.hasErrors = root.HasError()
	side.errors = mergeErrors(side.errors)
	if !finishSymbols(budget, &side) {
		side.tooLarge = true
		return side, true, nil
	}
	return side, false, nil
}

func sourceSize(lines []string) int {
	n := max(len(lines)-1, 0)
	for _, line := range lines {
		n += len(line)
	}
	return n
}

func lineStarts(lines []string) []int {
	starts := make([]int, len(lines))
	offset := 0
	for i, line := range lines {
		starts[i] = offset
		offset += len(line) + 1
	}
	return starts
}

func lineRange(starts []int, count, from, to int, source []byte) [2]int {
	offset := func(line int) int {
		if line >= count {
			return len(source)
		}
		if line < 0 {
			return 0
		}
		return starts[line]
	}
	return [2]int{offset(from), offset(to)}
}

func changeHasError(change Change, side int, parsed parsedSide) bool {
	r := lineRange(parsed.starts, parsed.lineCount, change.A0, change.A1, parsed.source)
	if side == 1 {
		r = lineRange(parsed.starts, parsed.lineCount, change.B0, change.B1, parsed.source)
	}
	if r[0] == r[1] {
		i := sort.Search(len(parsed.errors), func(i int) bool { return parsed.errors[i][1] >= r[0] })
		return i < len(parsed.errors) && parsed.errors[i][0] <= r[0]
	}
	i := sort.Search(len(parsed.errors), func(i int) bool { return parsed.errors[i][1] > r[0] })
	return i < len(parsed.errors) && parsed.errors[i][0] < r[1]
}

func mergeErrors(ranges [][2]int) [][2]int {
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i][0] != ranges[j][0] {
			return ranges[i][0] < ranges[j][0]
		}
		return ranges[i][1] < ranges[j][1]
	})
	out := ranges[:0]
	for _, r := range ranges {
		if n := len(out); n > 0 && r[0] <= out[n-1][1] {
			out[n-1][1] = max(out[n-1][1], r[1])
		} else {
			out = append(out, r)
		}
	}
	return out
}

func tooManyErrors(side parsedSide) bool {
	if !side.hasErrors {
		return false
	}
	if len(side.errors) == 0 {
		return true
	}
	covered := 0
	for _, span := range side.errors {
		covered += span[1] - span[0]
	}
	total := max(len(side.source), 1)
	return covered*100 > total*errorByteLimit
}

func changesFromOps(budget *workBudget, a, b []string, ops []diff.Op) ([]Change, bool) {
	ai, bi := 0, 0
	var changes []Change
	last := diff.Kind(255)
	for i := 0; i < len(ops); {
		budget.take(1)
		op := ops[i]
		if op.A0 != ai || op.B0 != bi || op.A0 < 0 || op.B0 < 0 || op.A1 < op.A0 || op.B1 < op.B0 {
			return nil, false
		}
		if op.A1 > len(a) || op.B1 > len(b) || op.Kind == last {
			return nil, false
		}
		switch op.Kind {
		case diff.Equal:
			if op.A1 <= op.A0 || op.A1-op.A0 != op.B1-op.B0 {
				return nil, false
			}
			for k := range op.A1 - op.A0 {
				budget.take(1)
				if a[op.A0+k] != b[op.B0+k] {
					return nil, false
				}
			}
			ai, bi = op.A1, op.B1
			last = diff.Equal
			i++
		case diff.Delete, diff.Insert:
			change := Change{A0: ai, A1: ai, B0: bi, B1: bi}
			seenInsert := false
			for i < len(ops) && ops[i].Kind != diff.Equal {
				step := ops[i]
				if step.A0 != ai || step.B0 != bi || step.Kind == last {
					return nil, false
				}
				switch step.Kind {
				case diff.Delete:
					if seenInsert || step.A1 <= step.A0 || step.A1 > len(a) || step.B1 != step.B0 {
						return nil, false
					}
					change.A1 = step.A1
					ai = step.A1
				case diff.Insert:
					if step.B1 <= step.B0 || step.B1 > len(b) || step.A1 != step.A0 {
						return nil, false
					}
					seenInsert = true
					change.B1 = step.B1
					bi = step.B1
				default:
					return nil, false
				}
				last = step.Kind
				i++
			}
			if change.A0 == change.A1 && change.B0 == change.B1 {
				return nil, false
			}
			changes = append(changes, change)
		default:
			return nil, false
		}
	}
	if ai != len(a) || bi != len(b) {
		return nil, false
	}
	return changes, true
}

func plainMarks(budget *workBudget, change *Change, a, b []string, result *Result) {
	oldCount, newCount := change.A1-change.A0, change.B1-change.B0
	for i := 0; i < min(oldCount, newCount); i++ {
		ra, rb, ok := wordMarks(budget, a[change.A0+i], b[change.B0+i])
		if !ok {
			continue
		}
		result.Marks[0][change.A0+i] = ra
		result.Marks[1][change.B0+i] = rb
	}
}

func sortSymbols(symbols []Symbol) {
	sort.SliceStable(symbols, func(i, j int) bool {
		if symbols[i].B0 != symbols[j].B0 {
			if symbols[i].B0 == symbols[i].B1 {
				return false
			}
			if symbols[j].B0 == symbols[j].B1 {
				return true
			}
			return symbols[i].B0 < symbols[j].B0
		}
		if symbols[i].A0 != symbols[j].A0 {
			return symbols[i].A0 < symbols[j].A0
		}
		if symbols[i].Name != symbols[j].Name {
			return symbols[i].Name < symbols[j].Name
		}
		return symbols[i].Kind < symbols[j].Kind
	})
}
