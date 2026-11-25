package semdiff

import (
	"context"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lunguini/penne/internal/diff"
	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

const (
	maxBytes              = 2 << 20
	maxTokens             = 200_000
	maxComparedTokenBytes = 16 << 20
	maxSymbolTokenWork    = 1_000_000
	errorByteLimit        = 5
)

var parseTimeout = 1500 * time.Millisecond

// Compare refines a line diff with syntax information. Unsupported or
// untrusted input returns a Result whose Why explains what was skipped.
func compare(ctx context.Context, lang string, a, b []string, ops []diff.Op) (result Result) {
	defer func() {
		if recover() != nil {
			result = Result{Why: "does not parse"}
		}
	}()
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return Result{}
	}
	if sourceSize(a) > maxBytes || sourceSize(b) > maxBytes {
		return Result{Why: "too large"}
	}
	changes, ok := changesFromOps(a, b, ops)
	if !ok {
		return Result{Why: "does not parse"}
	}
	entry := supportedEntry(lang)
	if entry == nil {
		return Result{Why: "language not supported"}
	}

	ta, stop, err := parseSide(ctx, entry, a)
	if err != nil || stop {
		if ctx.Err() != nil {
			return Result{}
		}
		if ta.tooLarge {
			return Result{Why: "too large"}
		}
		return Result{Why: "does not parse"}
	}
	if len(ta.tokens) > maxTokens {
		return Result{Why: "too large"}
	}
	if tooManyErrors(ta) {
		return Result{Why: "does not parse"}
	}
	tb, stop, err := parseSide(ctx, entry, b)
	if err != nil || stop {
		if ctx.Err() != nil {
			return Result{}
		}
		if tb.tooLarge {
			return Result{Why: "too large"}
		}
		return Result{Why: "does not parse"}
	}
	if len(tb.tokens) > maxTokens {
		return Result{Why: "too large"}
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
	result.Moves = findMoves(result.Changes, ta, tb, a, b)
	moved := [2]map[int]bool{{}, {}}
	for _, m := range result.Moves {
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
	comparedTokenBytes := 0
	for i := range result.Changes {
		if ctx.Err() != nil {
			return Result{}
		}
		change := &result.Changes[i]
		if changeHasError(*change, 0, ta) || changeHasError(*change, 1, tb) {
			// No move is in such a change.
			plainMarks(change, a, b, &result)
			continue
		}
		oldTokens := unmoved(tokensIn(ta.tokens, lineRange(ta.starts, len(a), change.A0, change.A1, ta.source)), moved[0])
		newTokens := unmoved(tokensIn(tb.tokens, lineRange(tb.starts, len(b), change.B0, change.B1, tb.source)), moved[1])
		comparedTokenBytes += tokenBytes(oldTokens) + tokenBytes(newTokens)
		if comparedTokenBytes > maxComparedTokenBytes {
			return Result{Why: "too large"}
		}
		fillChange(&result, change, a, b, oldTokens, newTokens, ta, tb, moved)
	}

	result.Renames = findRenames(result.Changes, ta, tb, moved)
	result.Symbols = compareSymbols(result.Changes, ta, tb, result.Moves)
	setChangeSymbols(&result, ta.symbols, tb.symbols, ta, tb)
	linkMoves(&result)
	finalizeMarks(&result, a, b)
	if ctx.Err() != nil {
		return Result{}
	}
	return result
}

// supportedNames is deliberately narrow. Prose, data, and layout formats
// such as Markdown, YAML, Makefiles, CSV, diffs, and commit messages do not
// have formatting semantics that this token/tree comparison can guarantee.
// JSON, TOML, HTML, and CSS are included only because exact tokens and tree
// shape make the formatting claim conservative for those grammars.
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
	source      []byte
	starts      []int
	tokens      []leafToken
	errors      [][2]int
	hasErrors   bool
	symbols     []rawSymbol
	tooLarge    bool
	lineCount   int
	sourceLines []string
}

func parseSide(ctx context.Context, entry *grammars.LangEntry, lines []string) (side parsedSide, stopped bool, err error) {
	side.sourceLines = lines
	side.source = []byte(strings.Join(lines, "\n"))
	side.lineCount = len(lines)
	side.starts = lineStarts(lines)
	language := entry.Language()
	parser := gotreesitter.NewParser(language)
	parser.SetTimeoutMicros(uint64(parseTimeout / time.Microsecond))
	parser.SetMemoryBudgetBytes(128 << 20)
	parser.SetParseWorkLimits(gotreesitter.ParseWorkLimits{StackDepthLimit: 10_000, NodeLimit: 1_200_000})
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
	walkTree(root, language, side.source, side.starts, &side.tokens, &side.errors, &side.symbols)
	side.hasErrors = root.HasError()
	if !finishSymbols(&side) {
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
	for _, e := range parsed.errors {
		if r[0] == r[1] {
			if e[0] <= r[0] && r[0] <= e[1] {
				return true
			}
		} else if e[0] < r[1] && r[0] < e[1] {
			return true
		}
	}
	return false
}

func tooManyErrors(side parsedSide) bool {
	if !side.hasErrors {
		return false
	}
	if len(side.errors) == 0 {
		return true
	}
	ranges := append([][2]int(nil), side.errors...)
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i][0] != ranges[j][0] {
			return ranges[i][0] < ranges[j][0]
		}
		return ranges[i][1] < ranges[j][1]
	})
	covered, start, end := 0, -1, -1
	for _, r := range ranges {
		if r[0] == r[1] {
			r[1]++
		}
		if start < 0 {
			start, end = r[0], r[1]
		} else if r[0] <= end {
			end = max(end, r[1])
		} else {
			covered += end - start
			start, end = r[0], r[1]
		}
	}
	if start >= 0 {
		covered += end - start
	}
	total := max(len(side.source), 1)
	return covered*100 > total*errorByteLimit
}

func changesFromOps(a, b []string, ops []diff.Op) ([]Change, bool) {
	ai, bi := 0, 0
	var changes []Change
	last := diff.Kind(255)
	for i := 0; i < len(ops); {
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
			for k := 0; k < op.A1-op.A0; k++ {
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
					if seenInsert || step.A1 <= step.A0 || step.B1 != step.B0 {
						return nil, false
					}
					change.A1 = step.A1
					ai = step.A1
				case diff.Insert:
					if step.B1 <= step.B0 || step.A1 != step.A0 {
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

func plainMarks(change *Change, a, b []string, result *Result) {
	oldCount, newCount := change.A1-change.A0, change.B1-change.B0
	for i := 0; i < min(oldCount, newCount); i++ {
		ra, rb, ok := diff.Words(a[change.A0+i], b[change.B0+i])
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
