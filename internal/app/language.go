package app

import (
	"maps"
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
	"github.com/lunguini/penne/internal/lang"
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
	listScroll
}

type languageItem struct {
	name  string
	label string
}

// described is what the language called id is said to be (its folder in
// internal/lang).
func described(id string) *lang.Language { return lang.For(id) }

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

// languageChoices are the languages chosen: for files, by path, and for
// extensions.
type languageChoices struct{ files, extensions map[string]string }

// languageChoices is a copy of them, to read off the loop.
func (s *State) languageChoices() languageChoices {
	return languageChoices{maps.Clone(s.restore.languages), maps.Clone(s.settings.cfg.LanguageExtensions)}
}

// languageFor resolves the only language used for a path in the app:
// file choice, extension setting, then detection.
func (s *State) languageFor(path string) (name, source string) {
	return languageChoices{s.restore.languages, s.settings.cfg.LanguageExtensions}.of(path)
}

// of is languageFor with these choices.
func (c languageChoices) of(path string) (name, source string) {
	if name, exists := c.files[path]; exists {
		if canonical, ok := syntax.ResolveLanguage(name); ok {
			return canonical, "file"
		}
	}
	if ext := filepath.Ext(path); ext != "" {
		if name, exists := c.extensions[strings.ToLower(ext)]; exists {
			if canonical, ok := syntax.ResolveLanguage(name); ok {
				return canonical, "extension"
			}
		}
	}
	return detectedLanguage(path), "detect"
}

func detectedLanguage(path string) string {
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
	q.top = max(q.cursor-s.popoverRows(languageRows, 2)+1, 0)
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
	q.top = max(q.cursor-s.popoverRows(languageRows, 2)+1, 0)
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
	default:
		if n, ok := listStep(k, s.popoverRows(languageRows, 2)); ok {
			q.move(n, s.popoverRows(languageRows, 2))
			return
		}
		s.inputEvent(k, fx)
	}
}

func (q *languagePicker) move(n, rows int) {
	q.listScroll.move(n, len(q.hits))
	q.reveal(q.cursor, rows)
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
	lang := q.items[q.hits[q.cursor].Index].name
	if always {
		always, ok := s.alwaysLanguage()
		if !ok {
			return // the button is off too: the list stays, to choose in
		}
		s.setLanguage(q.path, always, true, fx)
	} else {
		s.setLanguage(q.path, lang, false, fx)
	}
	s.closeLanguage()
}

// alwaysLanguage is the language the picker's row would give every file with
// the open one's extension, and whether that changes anything: a file with no
// extension has none to give, and the language its extension has already is
// not to be fixed by a press before one was picked.
func (s *State) alwaysLanguage() (lang string, ok bool) {
	q := &s.language
	if q.cursor < 0 || q.cursor >= len(q.hits) {
		return "", false
	}
	current, source := s.languageFor(q.path)
	if lang = q.items[q.hits[q.cursor].Index].name; lang == "" {
		lang = current
	}
	return lang, filepath.Ext(q.path) != "" && (lang != current || source == "file")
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
	f.colors, f.coloring = nil, false
	if !f.light() {
		f.colors = colorsFor(f.path, f.doc.Text(), lang)
	}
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
	case q.wheel(m, len(q.hits), s.popoverRows(languageRows, 2)):
	case m.Target == idLanguageQuery:
		s.inputEvent(m, fx)
	case m.Action != flatte.MousePress || m.Button != flatte.MouseLeft:
	case m.Target == idLanguagePanel:
	case m.Target == idLanguageAlways:
		s.chooseLanguage(true, fx)
	case strings.HasPrefix(m.Target, languageRowPrefix):
		i, ok := listRowOf(m.Target, languageRowPrefix) // the row, or its detail column
		if ok && i >= 0 && i < len(q.hits) {
			q.cursor = i
			s.chooseLanguage(false, fx)
		}
	default:
		s.closeLanguage()
	}
}

func (s *State) languageStatusClick(target string) bool {
	switch target {
	case idLanguageStatus:
		s.openLanguage()
	case idIndentStatus:
		s.openIndent()
	default:
		return false
	}
	return true
}

func (s *State) languagePanel(frameW int, g bool, _ *theme.Palette) layout.Node {
	q := &s.language
	in := q.query.Layout(idLanguageQuery, true)
	in.Placeholder, in.W = "Filter languages", layout.Grow(1)
	current, source := s.languageFor(q.path)
	var rows []kit.ListRow
	for i := q.top; i < min(q.top+s.popoverRows(languageRows, 2), len(q.hits)); i++ {
		item := q.items[q.hits[i].Index]
		row := kit.ListRow{ID: languageRowPrefix + strconv.Itoa(i), Title: item.label, Selected: i == q.cursor, Glyph: " "}
		switch item.name {
		case "":
			row.Title += "  ·  " + syntax.DisplayName(current)
			if source == "detect" {
				row.Glyph = "→"
			}
		case current:
			row.Icon = layout.IconCheck
		}
		rows = append(rows, row)
	}
	anchor := idLanguageAnchor
	if q.anchor != "" {
		anchor = q.anchor
	}
	var header []layout.Node
	if ext := filepath.Ext(q.path); ext != "" && q.ext == "" {
		label := "Always for " + strings.ToLower(ext)
		lang, ok := s.alwaysLanguage()
		if ok {
			label = "Always " + syntax.DisplayName(lang) + " for " + strings.ToLower(ext)
		}
		header = []layout.Node{layout.NewSpacer(), layout.Button{NodeBase: layout.NodeBase{ID: idLanguageAlways}, Label: label, Disabled: !ok}}
	}
	return kit.Popover{ID: idLanguagePanel, Anchor: anchor, Width: pickerWidth(frameW, g), Header: header, Field: in, FieldIcon: layout.IconSearch,
		Rows: rows, Empty: "No matching languages"}.Layout()
}
