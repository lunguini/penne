package app

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/extension"
	"github.com/lunguini/penne/internal/lang"
	"github.com/lunguini/penne/internal/syntax"
)

// Extension packs (internal/extension): other editors' themes, snippets
// and language settings, converted when installed into Penne's
// extensions folder, read at startup and after every change, and listed
// in Settings ▸ Extensions. An enabled pack's themes join the theme
// choices, its snippets the live templates (under the user's own), its
// language settings the comment and surround commands. Nothing in a pack
// runs.

// Setting keys of the Extensions group.
const (
	keyExtEnable = "extensions.enable" // a pack's switch: key:id
	keyExtRemove = "extensions.remove" // a pack's Remove: key:id
	keyExtFile   = "extensions.file"   // Install from File…
	keyExtQuery  = "extensions.query"  // the Open VSX search field; + addSuffix its Search
	keyExtGet    = "extensions.get"    // a search result's Install: key:index
	keyExtNotes  = "extensions.notes"  // a pack's notes toggle: key:id
)

// extInstalledSection is the installed packs' section: its title says,
// once, that packs are data.
const extInstalledSection = "Installed · their code never runs"

// openVSXResults is how many extensions a search lists.
const openVSXResults = 20

// extensionsState is the installed packs and what the enabled ones give,
// and the Open VSX search on the Extensions page.
type extensionsState struct {
	packs   []installedPack
	loaded  bool
	loadErr string // a pack folder that did not read ("" none)
	// The search: the field, the query the results are for, and why it
	// failed ("" it did not).
	query               flatui.TextField
	searched, searchErr string
	searching           bool
	results             []extension.Listing
	// busy is what is happening to a pack, by id: "Installing…",
	// "Removing…". notesOpen: the packs whose notes show.
	busy      map[string]string
	notesOpen map[string]bool
}

// installedPack is a pack and its themes, made Flatte themes (conformed)
// once, off the loop, when the pack is read.
type installedPack struct {
	extension.Pack
	themes []packTheme
}

// packTheme is a pack's theme as the theme choices list it.
type packTheme struct {
	key, label string
	theme      theme.Theme
}

// extensionsDir is Penne's extensions folder: beside the settings.
func extensionsDir() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "extensions"), nil
}

// readPacks reads the packs in dir and makes their themes.
func readPacks(dir string) ([]installedPack, error) {
	packs, err := extension.Load(dir)
	out := make([]installedPack, 0, len(packs))
	for _, p := range packs {
		out = append(out, packOf(p))
	}
	return out, err
}

// packOf is p with its themes made.
func packOf(p extension.Pack) installedPack {
	ip := installedPack{Pack: p}
	for _, t := range p.Contributes.Themes {
		ip.themes = append(ip.themes, packTheme{key: p.ThemeKey(t), label: t.Label, theme: withShippedFonts(t.Flatte())})
	}
	return ip
}

// startExtensions is a window's packs as it opens: another window's, when
// one has read them (one load, sharedsettings.go), else read.
func (s *State) startExtensions(fx flatte.Effects[State]) {
	if peer := s.packsPeer(); peer != nil {
		s.packsRead(peer.packs, peer.loadErr)
		return
	}
	s.loadExtensions(fx)
}

// loadExtensions reads the installed packs off the loop, then applies
// the enabled ones.
func (s *State) loadExtensions(fx flatte.Effects[State]) {
	dirOf := s.deps.extensionsDir
	flatte.Latest(fx, "extensions.load",
		func(context.Context) ([]installedPack, error) {
			dir, err := dirOf()
			if err != nil {
				return nil, err
			}
			return readPacks(dir)
		},
		func(s *State, packs []installedPack, err error) {
			msg := ""
			if err != nil {
				msg = err.Error()
			}
			for _, w := range s.windowsNow() { // installed or removed: every window at once
				w.s.packsRead(packs, msg)
			}
		})
}

// packsRead makes packs the installed packs (loadErr: why not all were
// read) and applies them.
func (s *State) packsRead(packs []installedPack, loadErr string) {
	e := &s.settings.exts
	e.packs, e.loaded, e.loadErr = packs, true, loadErr
	s.packsChanged()
}

// packInstalled puts p, just installed, among the packs (replacing an
// older install of it) in Load's order, and applies them.
func (s *State) packInstalled(p installedPack) {
	e := &s.settings.exts
	e.packs = slices.DeleteFunc(slices.Clone(e.packs), func(ip installedPack) bool { return ip.ID == p.ID })
	i, _ := slices.BinarySearchFunc(e.packs, p, func(a, b installedPack) int { return extension.ByName(a.Pack, b.Pack) })
	e.packs = slices.Insert(e.packs, i, p)
	s.packsChanged()
}

// packsChanged applies the enabled packs: their templates and themes (the
// chosen theme may be one of theirs).
func (s *State) packsChanged() {
	s.settings.resolveTemplates()
	s.syncThemeChoice()
	s.syncTermPalette()
}

// packEnabled reports whether pack id is on (packs are, unless turned off).
func (st *settingsState) packEnabled(id string) bool {
	return !slices.Contains(st.cfg.DisabledExtensions, id)
}

// enabledPacks are the packs that are on, in their order.
func (st *settingsState) enabledPacks() []installedPack {
	var out []installedPack
	for _, p := range st.exts.packs {
		if st.packEnabled(p.ID) {
			out = append(out, p)
		}
	}
	return out
}

// packTheme is the enabled packs' theme of key (as themeKey spells it).
func (st *settingsState) packTheme(key string) (packTheme, bool) {
	for _, p := range st.enabledPacks() {
		for _, t := range p.themes {
			if t.key == key {
				return t, true
			}
		}
	}
	return packTheme{}, false
}

// themeChoices are the Theme choices: Flatte's built-ins, then the
// enabled packs' themes (a label a built-in has too says its pack).
func (st *settingsState) themeChoices() []appearanceOption {
	out := slices.Clone(themeOptions)
	for _, p := range st.enabledPacks() {
		for _, t := range p.themes {
			label := t.label
			if slices.ContainsFunc(out, func(o appearanceOption) bool { return o.label == label }) {
				label += " (" + p.Name + ")"
			}
			out = append(out, appearanceOption{label, t.key})
		}
	}
	return out
}

// baseTheme is the theme a names: an enabled pack's, else a built-in
// (baseTheme).
func (st *settingsState) baseTheme(a config.Appearance) (theme.Theme, bool) {
	if t, ok := st.packTheme(themeKey(a.Theme)); ok {
		return t.theme, true
	}
	return baseTheme(a)
}

// themeFor is the design for a (themeFor), packs' themes included.
func (st *settingsState) themeFor(a config.Appearance) *theme.Theme {
	base, themed := st.baseTheme(a)
	return designFor(a, base, themed)
}

// knownTheme reports whether name is a theme Penne can show: a built-in
// or an enabled pack's.
func (st *settingsState) knownTheme(name string) bool {
	if _, ok := theme.ByName(name); ok {
		return true
	}
	_, ok := st.packTheme(themeKey(name))
	return ok
}

// packTemplates are the enabled packs' snippets for lang as live
// templates (a later pack's replaces an earlier one's of the same
// abbreviation); ones Penne cannot read as templates are left out.
func (st *settingsState) packTemplates() map[string][]codeTemplate {
	out := map[string][]codeTemplate{}
	for _, p := range st.enabledPacks() {
		for id, set := range p.Contributes.Snippets {
			for _, key := range slices.Sorted(maps.Keys(set)) {
				body := set[key].Body
				if lang.ValidTemplate(key, body) != nil {
					continue
				}
				out[id] = putTemplate(out[id], codeTemplate{key: key, body: body})
			}
		}
	}
	return out
}

// packLanguage is the enabled packs' settings for lang (the last pack's
// when several have them).
func (st *settingsState) packLanguage(lang string) (extension.Language, bool) {
	var found extension.Language
	ok := false
	for _, p := range st.enabledPacks() {
		for _, l := range p.Contributes.Languages {
			if l.ID == lang {
				found, ok = l, true
			}
		}
	}
	return found, ok
}

// lineComment is lang's line comment: an enabled pack's, else the
// built-in one (syntax.LineComment).
func (s *State) lineComment(lang string) (string, bool) {
	if l, ok := s.settings.packLanguage(lang); ok && l.LineComment != "" {
		return l.LineComment, true
	}
	return syntax.LineComment(lang)
}

// blockComment is lang's block comment: an enabled pack's, else the
// built-in one (syntax.BlockComment).
func (s *State) blockComment(lang string) (open, close string, ok bool) {
	if l, ok := s.settings.packLanguage(lang); ok && l.BlockComment[0] != "" {
		return l.BlockComment[0], l.BlockComment[1], true
	}
	return syntax.BlockComment(lang)
}

// packPairs are the pairs an enabled pack lets Surround With wrap a
// selection in for lang: its surrounding pairs, then its brackets.
func (st *settingsState) packPairs(lang string) [][2]string {
	l, ok := st.packLanguage(lang)
	if !ok {
		return nil
	}
	var out [][2]string
	for _, p := range append(slices.Clone(l.SurroundingPairs), l.Brackets...) {
		if p[0] != "" && p[1] != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// pairsFor is lang's brackets and quotes for typing: an enabled pack's
// auto-closing pairs and its surrounding pairs (with its brackets), each
// as the pack has them, else the built-in ones (syntax.PairsFor). A pack's
// quote keeps the built-in "not in" of the same opener, else is not closed
// in a string or a comment.
func (s *State) pairsFor(lang string) syntax.Pairs {
	pairs := syntax.PairsFor(lang)
	l, ok := s.settings.packLanguage(lang)
	if !ok {
		return pairs
	}
	if len(l.AutoClosingPairs) > 0 {
		builtin := pairs.Auto
		pairs.Auto = nil
		for _, p := range l.AutoClosingPairs {
			if p[0] == "" || p[1] == "" {
				continue
			}
			pair := syntax.Pair{Open: p[0], Close: p[1]}
			if i := slices.IndexFunc(builtin, func(b syntax.Pair) bool { return b.Open == p[0] }); i >= 0 {
				pair.NotIn = builtin[i].NotIn
			} else if pair.IsQuote() {
				pair.NotIn = []string{syntax.InString, syntax.InComment}
			}
			pairs.Auto = append(pairs.Auto, pair)
		}
	}
	if wrap := s.settings.packPairs(lang); len(wrap) > 0 {
		pairs.Surround = nil
		for _, p := range wrap {
			pairs.Surround = append(pairs.Surround, syntax.Pair{Open: p[0], Close: p[1]})
		}
	}
	return pairs
}

// packOpens is whether an enabled pack's increase-indent pattern for lang
// matches code, a line's text before the caret (comment taken off); ok is
// false without such a pattern, or one Go's regexps cannot read.
func (s *State) packOpens(lang, code string) (opens, ok bool) {
	l, found := s.settings.packLanguage(lang)
	if !found || l.IncreaseIndent == "" {
		return false, false
	}
	re, err := regexp.Compile(l.IncreaseIndent)
	if err != nil {
		return false, false
	}
	return re.MatchString(code), true
}

// installExtensionDialog is File ▸ Install Extension from File…: a VS
// Code extension, or a Zed, IntelliJ or TextMate theme.
func (s *State) installExtensionDialog(fx flatte.Effects[State]) {
	s.chooseOpen(fx, "extensions.file", flatte.OpenDialog{Title: "Install Extension from File",
		Types: []string{"vsix", "tmTheme", "json", "icls", "xml", "jar", "zip"}},
		func(s *State, paths []string, err error) {
			switch {
			case err != nil:
				s.notice = "Could not show the open dialog: " + err.Error()
			case len(paths) > 0:
				s.installExtension(paths[0], fx)
			}
		})
}

// installExtension imports the file at path into a pack and installs
// it, off the loop.
func (s *State) installExtension(path string, fx flatte.Effects[State]) {
	s.installPack(filepath.Base(path), func(context.Context) (extension.Built, error) { return extension.Import(path) }, fx)
}

// installPack runs build and installs what it makes, off the loop, saying
// how it went; busy names it on the page meanwhile.
func (s *State) installPack(busy string, build func(context.Context) (extension.Built, error), fx flatte.Effects[State]) {
	dirOf := s.deps.extensionsDir
	s.setPackBusy(busy, "Installing…")
	flatte.Go(fx, "extensions.install:"+busy,
		func(ctx context.Context) (installedPack, error) {
			dir, err := dirOf()
			if err != nil {
				return installedPack{}, err
			}
			b, err := build(ctx)
			if err != nil {
				return installedPack{}, err
			}
			p, err := extension.Install(dir, b)
			if err != nil {
				return installedPack{}, err
			}
			if p, err = extension.LoadOne(dir, p.ID); err != nil {
				return installedPack{}, fmt.Errorf("%s did not read back: %w", b.ID, err)
			}
			return packOf(p), nil
		},
		func(s *State, p installedPack, err error) {
			s.setPackBusy(busy, "")
			if err != nil {
				s.notice = "Could not install " + busy + ": " + err.Error()
				return
			}
			s.notice = "Installed " + p.Name + ": " + packSummary(p.Pack)
			for _, w := range s.windowsNow() { // every window at once, as loadExtensions does
				w.s.packInstalled(p)
			}
		})
}

// installListing downloads result i of the Open VSX search and installs
// it.
func (s *State) installListing(i int, fx flatte.Effects[State]) {
	e := &s.settings.exts
	reg := s.deps.openVSX
	if i < 0 || i >= len(e.results) || reg == nil {
		return
	}
	l := e.results[i]
	if e.busy[l.ID()] != "" {
		return
	}
	s.installPack(l.ID(), func(ctx context.Context) (extension.Built, error) {
		file, err := reg.Download(ctx, l, os.TempDir())
		if err != nil {
			return extension.Built{}, err
		}
		defer os.Remove(file)
		return extension.ImportVSIX(file, extension.SourceOpenVSX)
	}, fx)
}

// removePack deletes pack id, off the loop.
func (s *State) removePack(id string, fx flatte.Effects[State]) {
	dirOf := s.deps.extensionsDir
	i := slices.IndexFunc(s.settings.exts.packs, func(p installedPack) bool { return p.ID == id })
	if i < 0 || s.settings.exts.busy[id] != "" {
		return
	}
	name := s.settings.exts.packs[i].Name
	s.setPackBusy(id, "Removing…")
	flatte.Go(fx, "extensions.remove:"+id,
		func(context.Context) (struct{}, error) {
			dir, err := dirOf()
			if err != nil {
				return struct{}{}, err
			}
			return struct{}{}, extension.Remove(dir, id)
		},
		func(s *State, _ struct{}, err error) {
			s.setPackBusy(id, "")
			if err != nil {
				s.notice = "Could not remove " + name + ": " + err.Error()
				return
			}
			s.notice = "Removed " + name
			s.loadExtensions(fx)
		})
}

func (s *State) setPackBusy(id, what string) {
	e := &s.settings.exts
	if what == "" {
		delete(e.busy, id)
		return
	}
	if e.busy == nil {
		e.busy = map[string]string{}
	}
	e.busy[id] = what
}

// searchExtensions searches Open VSX for the field's text, off the loop
// (a newer search replaces one under way).
func (s *State) searchExtensions(fx flatte.Effects[State]) {
	e := &s.settings.exts
	q := strings.TrimSpace(e.query.Value)
	reg := s.deps.openVSX
	if q == "" || q == e.searched && !e.searching && e.searchErr == "" {
		return
	}
	if reg == nil {
		e.searchErr = "Open VSX cannot be reached from here"
		return
	}
	e.searched, e.searching, e.searchErr = q, true, ""
	flatte.Latest(fx, "extensions.search",
		func(ctx context.Context) ([]extension.Listing, error) { return reg.Search(ctx, q, openVSXResults) },
		func(s *State, found []extension.Listing, err error) {
			e := &s.settings.exts
			e.searching, e.results = false, found
			if err != nil {
				e.results, e.searchErr = nil, "Open VSX: "+err.Error()
			}
		})
}

// extensionClick handles a press on the Extensions group's controls; it
// reports whether the settings changed (a pack turned on or off).
func (s *State) extensionClick(key, option string, fx flatte.Effects[State]) bool {
	st := &s.settings
	switch key {
	case keyExtEnable:
		c := &st.cfg
		if st.packEnabled(option) {
			c.DisabledExtensions = append(slices.Clone(c.DisabledExtensions), option)
			slices.Sort(c.DisabledExtensions)
		} else {
			c.DisabledExtensions = slices.DeleteFunc(slices.Clone(c.DisabledExtensions), func(id string) bool { return id == option })
			if len(c.DisabledExtensions) == 0 {
				c.DisabledExtensions = nil
			}
		}
		s.packsChanged()
		return true
	case keyExtRemove:
		s.removePack(option, fx)
	case keyExtNotes:
		e := &st.exts
		if e.notesOpen == nil {
			e.notesOpen = map[string]bool{}
		}
		e.notesOpen[option] = !e.notesOpen[option]
	case keyExtFile:
		s.commitField(fx)
		s.installExtensionDialog(fx)
	case keyExtQuery + addSuffix:
		st.field = keyExtQuery
		s.commitField(fx) // searches
	case keyExtGet:
		if i, err := strconv.Atoi(option); err == nil {
			s.installListing(i, fx)
		}
	}
	return false
}

// extensionSettings are the Extensions group's rows: the installed
// packs, then installing from a file or Open VSX and the search's results.
func (s *State) extensionSettings() []settingDef {
	st := &s.settings
	e := &st.exts
	button := func(id, label string, disabled bool) layout.Node {
		return layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + id}, Label: label, Disabled: disabled}
	}
	row := func(nodes ...layout.Node) func() layout.Node {
		return func() layout.Node {
			return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: nodes}
		}
	}
	var defs []settingDef
	for _, p := range e.packs {
		about := packMeta(p.Publisher, "v"+p.Version, packSources[p.Source]) + "\n" + packSummary(p.Pack)
		notes, failed := packNotes(p.Pack)
		controls := []layout.Node{switchOf(keyExtEnable+":"+p.ID, st.packEnabled(p.ID)), button(keyExtRemove+":"+p.ID, "Remove", false)}
		if busy := e.busy[p.ID]; busy != "" {
			controls = []layout.Node{layout.Label{Text: busy, Style: subtle}}
		}
		if len(notes) > 0 {
			// A quiet toggle, in the warning's color when something failed,
			// that opens the notes under the pack's lines.
			label, tone := fmt.Sprintf("%d %s", len(notes), pluralWord(len(notes), "note", "notes")), layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorSecondary}
			if e.notesOpen[p.ID] {
				label = "Hide notes"
				about += "\n\n" + strings.Join(notes, "\n")
			}
			if failed {
				tone.Color = layout.ColorWarning
			}
			controls = append(controls, layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + keyExtNotes + ":" + p.ID}, Plain: true, Style: tone, Label: label})
		}
		defs = append(defs, settingDef{key: keyExtEnable + ":" + p.ID, group: "extensions", section: extInstalledSection,
			name: p.Name, about: about, control: row(controls...), also: "extension pack theme snippets " + p.Publisher})
	}
	if len(e.packs) == 0 {
		about := "None yet. Themes, snippets and language settings come from VS Code extensions (Open VSX or a .vsix file), and Zed, IntelliJ and TextMate themes."
		if !e.loaded {
			about = "Reading the extensions folder…"
		}
		defs = append(defs, settingDef{key: keyExtEnable, group: "extensions", section: extInstalledSection, name: "Extensions", about: about,
			control: func() layout.Node { return layout.Row{} }})
	}
	if e.loadErr != "" {
		defs = append(defs, settingDef{key: keyExtEnable + ".error", group: "extensions", section: extInstalledSection, name: "Could not read",
			about: e.loadErr, control: func() layout.Node { return layout.Row{} }})
	}
	defs = append(defs, settingDef{key: keyExtFile, group: "extensions", section: "Install", name: "Install from a file",
		about:   "A VS Code extension (.vsix), a Zed theme (.json), an IntelliJ theme (.theme.json, .icls, plugin .jar) or a TextMate theme (.tmTheme). File ▸ Install Extension from File… does the same.",
		control: row(button(keyExtFile, "Choose File…", false)), also: "vsix zed intellij textmate sublime tmtheme"})
	query := e.query.Layout(setPrefix+keyExtQuery, st.field == keyExtQuery && s.focused() == PaneEditor)
	query.Placeholder, query.W = "Theme, language…", layout.Fixed(22)
	searchAbout := "Search the Open VSX registry of VS Code extensions; each download is checked against the registry's SHA-256."
	switch {
	case e.searching:
		searchAbout = "Searching Open VSX for “" + e.searched + "”…"
	case e.searchErr != "":
		searchAbout = e.searchErr
	case e.searched != "" && len(e.results) == 0:
		searchAbout = "Nothing on Open VSX matches “" + e.searched + "”."
	}
	defs = append(defs, settingDef{key: keyExtQuery, group: "extensions", section: "Install", name: "Search Open VSX", about: searchAbout,
		control: func() layout.Node { return settingInputAction(query, keyExtQuery, addSuffix, "Search") }, stacked: true, also: "open vsx marketplace"})
	for i, l := range e.results {
		label, disabled := "Install", false
		if busy := e.busy[l.ID()]; busy != "" {
			label, disabled = busy, true
		} else if j := slices.IndexFunc(e.packs, func(p installedPack) bool { return p.ID == l.ID() }); j >= 0 {
			label = "Reinstall"
			if e.packs[j].Version != l.Version {
				label = "Update"
			}
		}
		about := packMeta(l.Namespace, "v"+l.Version)
		if d := strings.TrimSpace(l.Description); d != "" {
			about += "\n" + d
		}
		// The button keeps to the right edge when the row stacks too.
		install := layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{layout.NewSpacer(), button(keyExtGet+":"+strconv.Itoa(i), label, disabled)}}
		defs = append(defs, settingDef{key: keyExtGet + ":" + strconv.Itoa(i), group: "extensions", section: "Open VSX",
			name: l.Title(), about: about, control: func() layout.Node { return install }})
	}
	return defs
}

// packMeta is a pack's (or a listing's) quiet line: who made it, its
// version, where it came from.
func packMeta(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" || p == "v" }), " · ")
}

// packSources say where a pack came from, briefly.
var packSources = map[string]string{
	extension.SourceVSCode: "VS Code", extension.SourceOpenVSX: "Open VSX", extension.SourceZed: "Zed",
	extension.SourceIntelliJ: "IntelliJ", extension.SourceTextMate: "TextMate",
}

// packSummary counts what a pack gives: "1 theme · 3 snippets · language
// settings".
func packSummary(p extension.Pack) string {
	c := p.Contributes
	count := func(n int, one, many string) string { return fmt.Sprintf("%d %s", n, pluralWord(n, one, many)) }
	var parts []string
	if n := len(c.Themes); n > 0 {
		parts = append(parts, count(n, "theme", "themes"))
	}
	snippets := 0
	for _, set := range c.Snippets {
		snippets += len(set)
	}
	if snippets > 0 {
		parts = append(parts, count(snippets, "snippet", "snippets"))
	}
	if len(c.Languages) > 0 {
		parts = append(parts, "language settings")
	}
	if n := len(c.Grammars); n > 0 {
		parts = append(parts, count(n, "grammar", "grammars"))
	}
	if n := len(c.IconThemes); n > 0 {
		parts = append(parts, count(n, "icon theme", "icon themes"))
	}
	if len(parts) == 0 {
		return "nothing"
	}
	return strings.Join(parts, " · ")
}

// packNotes are what a pack's notes row opens to, as sentences: what its
// import skipped, themes still below the contrast floors, and what it
// keeps unused; failed reports whether anything was skipped.
func packNotes(p extension.Pack) (notes []string, failed bool) {
	notes = append(notes, p.Skipped...)
	for _, t := range p.Contributes.Themes {
		if n := len(t.Problems); n > 0 {
			notes = append(notes, fmt.Sprintf("%s has %d %s below the contrast floors even after lifting.", t.Label, n, pluralWord(n, "color pair", "color pairs")))
		}
	}
	return append(notes, p.Notes...), len(p.Skipped) > 0
}
