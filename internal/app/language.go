package app

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/syntax"
)

const (
	idLanguagePanel   = "language.panel"
	idLanguageQuery   = "language.query"
	idLanguageAlways  = "language.always"
	idLanguageStatus  = "status.language"
	idLanguageAnchor  = "language.anchor"
	languageRowPrefix = "language:"
	languageRows      = 12
)

type languagePicker struct {
	open bool
	root string
	path string
	// ext, when set, is the extension the choice is for (Settings ▸
	// Languages ▸ Add), anchored at anchor, instead of the open file.
	ext, anchor string
	query       flatui.TextField
	items       []languageItem
	hits        []fuzzy.Hit
	cursor      int
	top         int
}

type languageItem struct {
	name  string
	label string
}

func cloneStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	copy := make(map[string]string, len(values))
	for key, value := range values {
		copy[key] = value
	}
	return copy
}

// languageFor resolves the only language used for a path in the app:
// file choice, extension setting, then detection.
func (s *State) languageFor(path string) (name, source string) {
	if name, exists := s.restore.languages[path]; exists {
		if canonical, ok := syntax.ResolveLanguage(name); ok {
			return canonical, "file"
		}
	}
	if ext := filepath.Ext(path); ext != "" {
		if name, exists := s.settings.cfg.LanguageExtensions[strings.ToLower(ext)]; exists {
			if canonical, ok := syntax.ResolveLanguage(name); ok {
				return canonical, "extension"
			}
		}
	}
	return s.detectedLanguage(path), "detect"
}

func (s *State) detectedLanguage(path string) string {
	name, ok := syntax.Language(path)
	if !ok {
		return syntax.PlainText
	}
	return name
}

func colorsFor(path string, text syntax.Lines, lang string) *syntax.Colors {
	if lang == syntax.PlainText || lang == "" {
		return nil
	}
	return syntax.NewColorsForLanguage(path, text, lang)
}

// openLanguage shows the language picker for the active file.
func (s *State) openLanguage() {
	if !s.currentFile().ready() {
		return
	}
	s.closeOverlay()
	q := languagePicker{open: true, root: s.root, path: s.currentFile().path}
	q.items = append(q.items, languageItem{label: "Detect automatically"}, languageItem{name: syntax.PlainText, label: syntax.DisplayName(syntax.PlainText)})
	for _, lang := range syntax.Languages() {
		q.items = append(q.items, languageItem{name: lang.Name, label: lang.Label})
	}
	q.hits = fuzzy.Rank("", languageLabels(q.items), 0)
	current, source := s.languageFor(q.path)
	for i, hit := range q.hits {
		item := q.items[hit.Index]
		if source == "detect" && item.name == "" || source != "detect" && item.name == current {
			q.cursor = i
			break
		}
	}
	q.top = max(q.cursor-languageRows+1, 0)
	s.language = q
}

func languageLabels(items []languageItem) []string {
	labels := make([]string, len(items))
	for i, item := range items {
		labels[i] = item.label
	}
	return labels
}

// openLanguageForExt picks the language files ending in ext always use,
// below the control anchor.
func (s *State) openLanguageForExt(ext, anchor string) {
	s.closeOverlay()
	q := languagePicker{open: true, root: s.root, ext: ext, anchor: anchor}
	q.items = append(q.items, languageItem{name: syntax.PlainText, label: syntax.DisplayName(syntax.PlainText)})
	for _, lang := range syntax.Languages() {
		q.items = append(q.items, languageItem{name: lang.Name, label: lang.Label})
	}
	q.hits = fuzzy.Rank("", languageLabels(q.items), 0)
	if cur, ok := s.settings.cfg.LanguageExtensions[ext]; ok {
		for i, hit := range q.hits {
			if q.items[hit.Index].name == cur {
				q.cursor = i
			}
		}
	}
	q.top = max(q.cursor-languageRows+1, 0)
	s.language = q
}

func (s *State) closeLanguage() {
	s.cancelFieldPaste(&s.language.query)
	s.language = languagePicker{}
}

func (q *languagePicker) rank() {
	q.hits = fuzzy.Rank(q.query.Value, languageLabels(q.items), 0)
	q.cursor, q.top = 0, 0
}

func (s *State) languageKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	q := &s.language
	switch {
	case k.Key == flatte.KeyEscape:
		s.closeLanguage()
	case k.Key == flatte.KeyEnter && k.Mod.Contains(flatte.ModAlt):
		s.chooseLanguage(true, fx)
	case k.Key == flatte.KeyEnter:
		s.chooseLanguage(false, fx)
	case k.Key == flatte.KeyUp || k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModCtrl) && k.Rune == 'k':
		q.move(-1)
	case k.Key == flatte.KeyDown || k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModCtrl) && k.Rune == 'j':
		q.move(1)
	case k.Key == flatte.KeyPageUp:
		q.move(-languageRows)
	case k.Key == flatte.KeyPageDown:
		q.move(languageRows)
	default:
		s.inputEvent(k, fx)
	}
}

func (q *languagePicker) move(n int) {
	if len(q.hits) == 0 {
		return
	}
	q.cursor = min(max(q.cursor+n, 0), len(q.hits)-1)
	switch {
	case q.cursor < q.top:
		q.top = q.cursor
	case q.cursor >= q.top+languageRows:
		q.top = q.cursor - languageRows + 1
	}
}

func (s *State) chooseLanguage(always bool, fx flatte.Effects[State]) {
	q := &s.language
	if q.ext != "" {
		if s.root == q.root && q.cursor >= 0 && q.cursor < len(q.hits) {
			s.addExtensionLanguage(q.ext, q.items[q.hits[q.cursor].Index].name, fx)
		}
		s.closeLanguage()
		return
	}
	if s.root != q.root || s.currentFile().path != q.path || !s.currentFile().ready() || q.cursor < 0 || q.cursor >= len(q.hits) {
		s.closeLanguage()
		return
	}
	item := q.items[q.hits[q.cursor].Index]
	lang := item.name
	if always {
		if ext := filepath.Ext(q.path); ext != "" {
			if lang == "" {
				lang, _ = s.languageFor(q.path)
			}
			s.setLanguage(q.path, lang, true, fx)
		}
	} else {
		s.setLanguage(q.path, lang, false, fx)
	}
	s.closeLanguage()
}

func (s *State) setLanguage(path, lang string, always bool, fx flatte.Effects[State]) {
	if always {
		ext := strings.ToLower(filepath.Ext(path))
		if ext == "" {
			return
		}
		if lang == "" {
			lang, _ = s.languageFor(path)
		}
		canonical, ok := syntax.ResolveLanguage(lang)
		if !ok {
			return
		}
		settings := s.settings.cfg.LanguageExtensions
		copy := make(map[string]string, len(settings)+1)
		for key, value := range settings {
			copy[key] = value
		}
		copy[ext] = canonical
		s.settings.cfg.LanguageExtensions = copy
		if s.restore.languages != nil {
			delete(s.restore.languages, path)
		}
		s.saveSettings(fx)
	} else if lang == "" {
		if s.restore.languages != nil {
			delete(s.restore.languages, path)
		}
	} else {
		canonical, ok := syntax.ResolveLanguage(lang)
		if !ok {
			return
		}
		if s.restore.languages == nil {
			s.restore.languages = map[string]string{}
		}
		s.restore.languages[path] = canonical
	}
	s.refreshLanguages(fx)
	s.writeState(fx)
}

// refreshLanguages replaces stale colors when a file or extension choice
// changes. The text, selections and undo history stay in their buffers.
func (s *State) refreshLanguages(fx flatte.Effects[State]) {
	for path, f := range s.files {
		if !f.ready() {
			continue
		}
		lang, _ := s.languageFor(path)
		s.setFileLanguage(f, lang, fx)
	}
	s.syncProjectSymbolIndex(nil, fx) // indexed files read in another language now
	for _, dv := range s.diffs {
		if dv.loading || dv.err != nil {
			continue
		}
		lang, _ := s.languageFor(dv.path)
		dv.colors = [2]*syntax.Colors{
			colorsFor(dv.path, buffer.New(dv.base.Lines), lang),
			colorsFor(dv.path, buffer.New(dv.disk), lang),
		}
		dv.coloring = [2]bool{}
	}
	s.colorizeDiff(fx)
}

func (s *State) setFileLanguage(f *openFile, lang string, fx flatte.Effects[State]) {
	if f.lang == lang {
		return
	}
	f.lang = lang
	f.colors = colorsFor(f.path, f.doc.Text(), lang)
	f.coloring = false
	f.structure = structureCache{}
	s.ensureStructure(f, fx)
	near := 0
	if s.showsFile(f) {
		near = s.activePane().scroll
	}
	s.colorizeAt(f, near+max(s.editorRows, 1)/2, fx)
}

// languageMouse handles the picker without changing its selection on hover.
func (s *State) languageMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	q := &s.language
	switch {
	case m.Button == flatte.MouseWheelUp:
		q.top = max(q.top-wheelLines, 0)
	case m.Button == flatte.MouseWheelDown:
		q.top = max(min(q.top+wheelLines, len(q.hits)-languageRows), 0)
	case m.Target == idLanguageQuery:
		s.inputEvent(m, fx)
	case m.Action != flatte.MousePress || m.Button != flatte.MouseLeft:
	case m.Target == idLanguagePanel:
	case m.Target == idLanguageAlways:
		s.chooseLanguage(true, fx)
	case strings.HasPrefix(m.Target, languageRowPrefix):
		i, err := strconv.Atoi(strings.TrimPrefix(m.Target, languageRowPrefix))
		if err == nil && i >= 0 && i < len(q.hits) {
			q.cursor = i
			s.chooseLanguage(false, fx)
		}
	default:
		s.closeLanguage()
	}
}

func (s *State) languageStatusClick(target string) bool {
	if target != idLanguageStatus {
		return false
	}
	s.openLanguage()
	return true
}

func (s *State) languagePanel(frameW int, g bool, _ *theme.Palette) layout.Node {
	q := &s.language
	in := q.query.Layout(idLanguageQuery, true)
	in.Placeholder, in.W = "Filter languages", layout.Grow(1)
	field := layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{in}}
	if g {
		field.NodeBase = layout.NodeBase{H: layout.ControlSize(), NoPadding: true}
	}
	current, source := s.languageFor(q.path)
	var rows []layout.Node
	end := min(q.top+languageRows, len(q.hits))
	for i := q.top; i < end; i++ {
		hit := q.hits[i]
		item := q.items[hit.Index]
		label := item.label
		if item.name == "" {
			label += "  ·  " + syntax.DisplayName(current)
		}
		marker := " "
		switch {
		case item.name != "" && item.name == current:
			marker = "✓"
		case item.name == "" && source == "detect":
			marker = "→"
		}
		style := subtle
		if i == q.cursor {
			style = body
		}
		rows = append(rows, layout.Row{
			NodeBase: layout.NodeBase{ID: languageRowPrefix + strconv.Itoa(i), H: layout.RowSize(), PadLeft: 1, PadRight: 1, Box: layout.Box{Selected: i == q.cursor, Interactive: true, Round: true}},
			Children: []layout.Node{
				layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(2)}, Text: marker, Style: style},
				layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: label, Style: style, Truncate: true},
			},
		})
	}
	if len(q.hits) == 0 {
		rows = append(rows, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1}, Text: "No matching languages", Style: subtle})
	}
	children := []layout.Node{field, &layout.Spacer{NodeBase: layout.NodeBase{H: layout.Points(4)}}, layout.Col{Children: rows}}
	anchor := idLanguageAnchor
	if q.anchor != "" {
		anchor = q.anchor
	}
	if ext := filepath.Ext(q.path); ext != "" && q.ext == "" {
		btn := layout.Button{NodeBase: layout.NodeBase{ID: idLanguageAlways}, Label: "Always for " + strings.ToLower(ext), Disabled: len(q.hits) == 0}
		children = append(children, layout.Row{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1, PadRight: 1}, Children: []layout.Node{layout.NewSpacer(), btn}})
	}
	return kit.Popover{ID: idLanguagePanel, Anchor: anchor, Width: pickerWidth(frameW, g), Children: children}.Layout()
}
