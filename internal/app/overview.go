package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
	"github.com/lunguini/penne/internal/semdiff"
)

const (
	idDiffOverview        = "diff.overview"
	diffOverviewRowPrefix = "diff.overview:"
	// overviewMax is how many declarations a diff lists above its lines;
	// the rest are a click away in the symbol picker.
	overviewMax = 6
)

// symbolMark is how a change to a declaration reads: a sign, a word and
// their style.
func symbolMark(w semdiff.What, dc diffColors) (sign, word string, style layout.TextStyle) {
	switch w {
	case semdiff.Added:
		return "+", "added", layout.TextStyle{Fg: dc.addSign.GetForeground()}
	case semdiff.Removed:
		return "−", "deleted", layout.TextStyle{Fg: dc.delSign.GetForeground()}
	case semdiff.Renamed:
		return "→", "renamed", layout.TextStyle{Color: layout.ColorInfo}
	case semdiff.Moved:
		return "↕", "moved", layout.TextStyle{Color: layout.ColorInfo}
	case semdiff.Reformatted:
		return "≈", "formatting", subtle
	default:
		return "Δ", "modified", layout.TextStyle{Color: layout.ColorWarning}
	}
}

// symbolName is a declaration's name as a change shows it.
func symbolName(sym semdiff.Symbol) string {
	switch {
	case sym.What == semdiff.Renamed && sym.Old != "":
		return sym.Old + " → " + sym.Name
	case sym.Name == "":
		return sym.Old
	}
	return sym.Name
}

// kindStyle is a declaration's kind as a change shows it.
var kindStyle = layout.TextStyle{Color: layout.ColorAccent}

// kindsOf are the kinds of syms, which each of their rows keeps the room
// for, so that their names line up.
func kindsOf(syms []semdiff.Symbol) []layout.Run {
	var kinds []layout.Run
	for _, sym := range syms {
		if r := (layout.Run{Text: sym.Kind, Style: kindStyle}); !slices.Contains(kinds, r) {
			kinds = append(kinds, r)
		}
	}
	return kinds
}

// signLabel is a row's sign, all of them as wide as the widest.
func signLabel(sign string, style layout.TextStyle) layout.Node {
	return layout.Label{Text: sign, Style: style, Reserve: []layout.Run{{Text: "→"}, {Text: "≈"}, {Text: "Δ"}}}
}

// symbolRow is one changed declaration: sign, kind, name, what happened.
func symbolRow(id string, sym semdiff.Symbol, kinds []layout.Run, padLeft int, dc diffColors) layout.Node {
	sign, word, style := symbolMark(sym.What, dc)
	return layout.Row{
		NodeBase: layout.NodeBase{ID: id, W: layout.Grow(1), H: layout.RowSize(), PadLeft: padLeft, PadRight: 1, Gap: 1, Box: layout.Box{Round: true, Interactive: true}},
		Align:    layout.AlignCenter,
		Children: []layout.Node{
			signLabel(sign, style),
			layout.Label{Text: sym.Kind, Style: kindStyle, Reserve: kinds},
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: symbolName(sym), Truncate: true},
			layout.Label{Text: word, Style: style},
		},
	}
}

func configSymbolRow(id string, change configChange, padLeft int, dc diffColors) layout.Node {
	sign, _, style := symbolMark(change.symbol.What, dc)
	return layout.Row{
		NodeBase: layout.NodeBase{ID: id, W: layout.Grow(1), H: layout.RowSize(), PadLeft: padLeft, PadRight: 1, Gap: 1, Box: layout.Box{Round: true, Interactive: true}},
		Align:    layout.AlignCenter,
		Children: []layout.Node{
			signLabel(sign, style),
			layout.Label{Text: change.symbol.Kind, Style: kindStyle},
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: configChangeText(change), Truncate: true},
		},
	}
}

// symbolTally counts syms by what happened to them: "1 added · 2 modified".
func symbolTally(syms []semdiff.Symbol, dc diffColors) []layout.Run {
	order := []semdiff.What{semdiff.Added, semdiff.Modified, semdiff.Removed, semdiff.Renamed, semdiff.Moved, semdiff.Reformatted}
	counts := map[semdiff.What]int{}
	for _, sym := range syms {
		counts[sym.What]++
	}
	var runs []layout.Run
	for _, w := range order {
		if counts[w] == 0 {
			continue
		}
		if len(runs) > 0 {
			runs = append(runs, layout.Run{Text: " · ", Style: subtle})
		}
		_, word, style := symbolMark(w, dc)
		runs = append(runs, layout.Run{Text: strconv.Itoa(counts[w]) + " " + word, Style: style})
	}
	return runs
}

// overviewSymbols are the declarations a diff lists above its lines, in
// file order, or none while it has none to show.
func (s *State) overviewSymbols(dv *diffView) []diffSymbolItem {
	if dv != nil && isConfigPath(dv.path) {
		if s.diffText || !dv.configOK {
			return nil
		}
		return configSymbolItems(dv.configChanges)
	}
	if dv == nil || !s.semanticActive(dv) || len(dv.semantic.Symbols) == 0 {
		return nil
	}
	return symbolItems(dv.semantic.Symbols)
}

// diffOverview lists what the diff changes, declaration by declaration,
// so it reads before its lines do. Nil when there is nothing to list.
func (s *State) diffOverview(dv *diffView, g bool, p *theme.Palette) layout.Node {
	return s.diffOverviewAt(s.paneView(s.pane), dv, g, p)
}

func (s *State) diffOverviewAt(v paneView, dv *diffView, g bool, p *theme.Palette) layout.Node {
	items := s.overviewSymbols(dv)
	if len(items) == 0 {
		return nil
	}
	shown := items
	if len(items) > overviewMax {
		shown = items[:overviewMax-1]
	}
	syms := make([]semdiff.Symbol, len(shown))
	for i, item := range shown {
		syms[i] = item.symbol
	}
	dc := diffColorsOf(p)
	kinds := kindsOf(syms)
	rows := make([]layout.Node, 0, len(shown)+1)
	for i, item := range shown {
		if isConfigPath(dv.path) {
			rows = append(rows, configSymbolRow(v.id(diffOverviewRowPrefix)+strconv.Itoa(i), dv.configChanges[i], 1, dc))
		} else {
			rows = append(rows, symbolRow(v.id(diffOverviewRowPrefix)+strconv.Itoa(i), item.symbol, kinds, 1, dc))
		}
	}
	if more := len(items) - len(shown); more > 0 {
		h := layout.Fixed(1)
		if g {
			h = layout.ControlSize()
		}
		label := fmt.Sprintf("All %d symbols…", len(items))
		if isConfigPath(dv.path) {
			label = fmt.Sprintf("All %d properties…", len(items))
		}
		rows = append(rows, layout.Button{
			NodeBase: layout.NodeBase{ID: v.id(idDiffSymbols), H: h, PadLeft: 1, PadRight: 1, Box: layout.Box{Round: true, Interactive: true}},
			Label:    label, Style: subtle, Plain: true,
		})
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: v.id(idDiffOverview), W: layout.Grow(1), PanePadding: true}, Children: rows}
}

// overviewClick jumps to the declaration clicked in a diff's overview.
func (s *State) overviewClick(target string) bool {
	n, ok := strings.CutPrefix(target, diffOverviewRowPrefix)
	if !ok {
		return false
	}
	dv := s.shownDiff()
	items := s.overviewSymbols(dv)
	if i, err := strconv.Atoi(n); err == nil && i >= 0 && i < len(items) {
		s.jumpToSymbol(dv, items[i].symbol)
	}
	return true
}
