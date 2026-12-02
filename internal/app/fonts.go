package app

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/penne/internal/fonts"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/window"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/fuzzy"
)

const (
	idFontPanel   = "font.panel"
	idFontQuery   = "font.query"
	idFontAll     = "font.all"
	fontRowPrefix = "font:"
	fontRows      = 12
	fontWidth     = 48 // panel columns, at most
)

// fontList is the installed font families, read off the loop.
type fontList struct {
	families []window.FontFamily
	loaded   bool // read at least once
	loading  bool
}

// fontPicker is the list a font setting picks from.
type fontPicker struct {
	key   string // keyFont, keyCodeFont or keyTermFont; "": closed
	query flatui.TextField
	// all lists every family for a fixed-width font (monoKey), monospaced
	// ones first; off, only those.
	all    bool
	items  []fontItem
	hits   []int // items shown, in order
	cursor int
	top    int
}

// fontItem is a row: a family, or the system's font ("").
type fontItem struct {
	name string
	mono bool
}

// installed reports whether family is in the list, ignoring case (CoreText
// does too).
func (l fontList) installed(family string) bool {
	if strings.EqualFold(family, fonts.Mono) { // shipped: there whatever the Mac has
		return true
	}
	for _, f := range l.families {
		if strings.EqualFold(f.Name, family) {
			return true
		}
	}
	return false
}

// missing reports a family set that the list says is not installed. With
// no list there is nothing to check against.
func (l fontList) missing(family string) bool {
	return family != "" && len(l.families) > 0 && !l.installed(family)
}

// loadFonts reads the installed families off the loop, unless a read is
// under way; each call reads afresh, so a family installed since shows.
func (s *State) loadFonts(fx flatte.Effects[State]) {
	if s.settings.fonts.loading {
		return
	}
	s.settings.fonts.loading = true
	list := s.deps.installedFonts
	flatte.Go(fx, "fonts.load",
		func(context.Context) ([]window.FontFamily, error) { return list(), nil },
		func(s *State, fams []window.FontFamily, _ error) {
			st := &s.settings
			st.fonts = fontList{families: withShipped(fams), loaded: true}
			if len(fams) > 0 && (st.field == keyFont || st.field == keyCodeFont || st.field == keyTermFont) {
				s.commitField(fx) // the field becomes the picker's button
			}
			if p := &st.fontPick; p.key != "" {
				p.rankKeeping(fams)
			}
		})
}

// fontPicking reports whether the font settings pick from a list.
func (st *settingsState) fontPicking() bool { return len(st.fonts.families) > 0 }

// shownAppearance is the appearance the window gets: a font family that
// is not installed is left to the system's, as the page says.
func (st *settingsState) shownAppearance() config.Appearance {
	a := st.cfg.Appearance
	if st.fonts.missing(strings.TrimSpace(a.Font)) {
		a.Font = ""
	}
	if st.fonts.missing(strings.TrimSpace(a.CodeFont)) {
		a.CodeFont = ""
	}
	return a
}

// withShipped is the installed families with the font Penne ships, which
// every Mac has for Penne whether or not it is installed.
func withShipped(fams []window.FontFamily) []window.FontFamily {
	if len(fams) == 0 {
		return fams // no list: fonts are typed
	}
	for _, f := range fams {
		if strings.EqualFold(f.Name, fonts.Mono) {
			return fams
		}
	}
	return slices.SortedFunc(slices.Values(append(slices.Clip(fams), window.FontFamily{Name: fonts.Mono, Monospace: true})),
		func(a, b window.FontFamily) int {
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
}

// monoKey reports a font setting that lists fixed-width families first.
func monoKey(key string) bool { return key == keyCodeFont || key == keyTermFont }

// codeFamily is the family code is set in: the code font chosen, else the
// one Penne ships.
func (st *settingsState) codeFamily() string {
	if f := st.shownAppearance().CodeFont; strings.TrimSpace(f) != "" {
		return strings.TrimSpace(f)
	}
	return fonts.Mono
}

// fontOf is the family a font setting has ("": the system's, or for the
// terminal the code font).
func (st *settingsState) fontOf(key string) string {
	switch key {
	case keyCodeFont:
		return strings.TrimSpace(st.cfg.Appearance.CodeFont)
	case keyTermFont:
		return strings.TrimSpace(st.cfg.Terminal.Font)
	}
	return strings.TrimSpace(st.cfg.Appearance.Font)
}

// systemFontName is what a font setting's empty value shows as.
func systemFontName(key string) string {
	switch key {
	case keyCodeFont:
		return "System monospaced"
	case keyTermFont:
		return "Same as code"
	}
	return "System"
}

// openFontPicker shows the list for a font setting, the current family
// under the cursor.
func (s *State) openFontPicker(key string, fx flatte.Effects[State]) {
	s.closeOverlay()
	st := &s.settings
	cur := st.fontOf(key)
	p := fontPicker{key: key}
	if monoKey(key) {
		// A proportional family set as a fixed-width font is listed.
		for _, f := range st.fonts.families {
			if strings.EqualFold(f.Name, cur) && !f.Monospace {
				p.all = true
			}
		}
	}
	p.rank(st.fonts.families)
	p.find(cur)
	st.fontPick = p
	s.loadFonts(fx)
}

func (s *State) closeFontPicker() {
	s.cancelFieldPaste(&s.settings.fontPick.query)
	s.settings.fontPick = fontPicker{}
}

// rank lists the families matching the query: the system's first, then
// for a fixed-width font the monospaced ones, each group best match first.
func (p *fontPicker) rank(fams []window.FontFamily) {
	code := monoKey(p.key)
	p.items = append(p.items[:0], fontItem{})
	for _, f := range fams {
		if !code || f.Monospace || p.all {
			p.items = append(p.items, fontItem{name: f.Name, mono: f.Monospace})
		}
	}
	labels := make([]string, len(p.items))
	for i, it := range p.items {
		labels[i] = it.name
	}
	labels[0] = systemFontName(p.key)
	hits := fuzzy.Rank(p.query.Value, labels, 0)
	p.hits = p.hits[:0]
	for _, group := range []func(fontItem, int) bool{
		func(_ fontItem, i int) bool { return i == 0 },
		func(it fontItem, i int) bool { return i > 0 && (!code || it.mono) },
		func(it fontItem, i int) bool { return i > 0 && code && !it.mono },
	} {
		for _, h := range hits {
			if group(p.items[h.Index], h.Index) {
				p.hits = append(p.hits, h.Index)
			}
		}
	}
	p.cursor, p.top = 0, 0
}

// rankKeeping ranks again, keeping the cursor on its family.
func (p *fontPicker) rankKeeping(fams []window.FontFamily) {
	cur, ok := p.current()
	p.rank(fams)
	if ok {
		p.find(cur.name)
	}
}

// current is the item under the cursor.
func (p *fontPicker) current() (fontItem, bool) {
	if p.cursor < 0 || p.cursor >= len(p.hits) {
		return fontItem{}, false
	}
	return p.items[p.hits[p.cursor]], true
}

// find puts the cursor on family's row, when it is listed.
func (p *fontPicker) find(family string) {
	for i, h := range p.hits {
		if strings.EqualFold(p.items[h].name, family) {
			p.cursor = i
			p.top = max(i-fontRows+1, 0)
			return
		}
	}
}

func (p *fontPicker) move(n int) {
	if len(p.hits) == 0 {
		return
	}
	p.cursor = min(max(p.cursor+n, 0), len(p.hits)-1)
	switch {
	case p.cursor < p.top:
		p.top = p.cursor
	case p.cursor >= p.top+fontRows:
		p.top = p.cursor - fontRows + 1
	}
}

// chooseFont makes the family under the cursor the setting's, and closes
// the list.
func (s *State) chooseFont(fx flatte.Effects[State]) {
	st := &s.settings
	it, ok := st.fontPick.current()
	key := st.fontPick.key
	s.closeFontPicker()
	if !ok {
		return
	}
	switch key {
	case keyCodeFont:
		st.cfg.Appearance.CodeFont = it.name
	case keyTermFont:
		st.cfg.Terminal.Font = it.name
	default:
		st.cfg.Appearance.Font = it.name
	}
	st.resetSize()
	s.saveSettings(fx)
}

func (s *State) fontKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	p := &s.settings.fontPick
	switch {
	case k.Key == flatte.KeyEscape:
		s.closeFontPicker()
	case k.Key == flatte.KeyEnter:
		s.chooseFont(fx)
	case k.Key == flatte.KeyUp || k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModCtrl) && k.Rune == 'k':
		p.move(-1)
	case k.Key == flatte.KeyDown || k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModCtrl) && k.Rune == 'j':
		p.move(1)
	case k.Key == flatte.KeyPageUp:
		p.move(-fontRows)
	case k.Key == flatte.KeyPageDown:
		p.move(fontRows)
	default:
		s.inputEvent(k, fx)
	}
}

// fontMouse handles the list; hovering does not move its cursor.
func (s *State) fontMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	p := &s.settings.fontPick
	switch {
	case m.Button == flatte.MouseWheelUp:
		p.top = max(p.top-wheelLines, 0)
	case m.Button == flatte.MouseWheelDown:
		p.top = max(min(p.top+wheelLines, len(p.hits)-fontRows), 0)
	case m.Target == idFontQuery:
		s.inputEvent(m, fx)
	case m.Action != flatte.MousePress || m.Button != flatte.MouseLeft:
	case m.Target == idFontPanel:
	case m.Target == idFontAll:
		p.all = !p.all
		p.rankKeeping(s.settings.fonts.families)
	case strings.HasPrefix(m.Target, fontRowPrefix):
		i, err := strconv.Atoi(strings.TrimPrefix(m.Target, fontRowPrefix))
		if err == nil && i >= 0 && i < len(p.hits) {
			p.cursor = i
			s.chooseFont(fx)
		}
	default:
		s.closeFontPicker()
	}
}

// fontControl is a font setting's control on the page: the family, which
// opens the list, and a warning when it is not installed.
func (s *State) fontControl(key string) layout.Node {
	st := &s.settings
	cur := st.fontOf(key)
	label := cur
	if label == "" {
		label = systemFontName(key)
	}
	btn := layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + key, W: layout.Grow(1)}, Label: label + " ▾"}
	kids := []layout.Node{btn}
	if st.fonts.missing(cur) {
		using := systemFontName(key)
		if key == keyTermFont {
			using = "the code font"
		}
		kids = append(kids, layout.Label{Text: "Not installed, using " + using, Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorWarning}, Wrap: true})
	}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Fixed(28)}, Children: kids}
}

func (s *State) fontPanel(frameW int, g bool) layout.Node {
	st := &s.settings
	p := &st.fontPick
	in := p.query.Layout(idFontQuery, true)
	in.Placeholder, in.W = "Filter fonts", layout.Grow(1)
	field := layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{in}}
	if g {
		field.NodeBase = layout.NodeBase{H: layout.ControlSize(), NoPadding: true}
	}
	children := []layout.Node{field}
	if monoKey(p.key) {
		all := layout.Toggle{NodeBase: layout.NodeBase{ID: idFontAll}, Kind: layout.ToggleCheckbox, Label: "Show all fonts", Checked: p.all}
		children = append(children, layout.Row{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{all}})
	}
	children = append(children, &layout.Spacer{NodeBase: layout.NodeBase{H: layout.Points(4)}})
	cur := st.fontOf(p.key)
	var rows []layout.Node
	for i := p.top; i < min(p.top+fontRows, len(p.hits)); i++ {
		it := p.items[p.hits[i]]
		label := it.name
		if label == "" {
			label = systemFontName(p.key)
		}
		marker := " "
		if strings.EqualFold(it.name, cur) {
			marker = "✓"
		}
		style := subtle
		if i == p.cursor {
			style = body
		}
		kids := []layout.Node{
			layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(2)}, Text: marker, Style: style},
			layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: label, Style: style, Truncate: true},
		}
		if g && it.name != "" { // a sample in the family itself
			kids = append(kids, layout.Label{Text: "Abc 123", Style: layout.TextStyle{Role: layout.TextMeta, Font: it.name}})
		}
		rows = append(rows, layout.Row{
			NodeBase: layout.NodeBase{ID: fontRowPrefix + strconv.Itoa(i), H: layout.RowSize(), PadLeft: 1, PadRight: 1, Box: layout.Box{Selected: i == p.cursor, Interactive: true, Round: true}},
			Align:    layout.AlignCenter,
			Children: kids,
		})
	}
	if len(p.hits) == 0 {
		rows = append(rows, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1}, Text: "No matching fonts", Style: subtle})
	}
	children = append(children, layout.Col{Children: rows})
	return kit.Popover{ID: idFontPanel, Anchor: setPrefix + p.key, Width: layout.Fixed(min(fontWidth, max(frameW-4, 20))), Children: children}.Layout()
}
