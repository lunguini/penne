package app

import (
	"context"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/workspace"
)

// Project launcher (⌘P): files, commands, settings and agent sessions.
const (
	idQuickOpen      = "qo"
	idQuickOpenQuery = "qo.query"
	idQuickAnchor    = "qo.anchor"
	quickRowPrefix   = "qo:"

	quickRows               = 12  // result rows shown at once
	quickLimit              = 200 // results ranked and kept
	quickWidth              = 84  // panel columns, at most
	quickPoints             = 520 // panel width in a window, at most
	recentFiles             = 20  // opened files remembered for the empty query
	quickRecentFiles        = 6
	quickOpenTabs           = 8
	quickRecentCommandLimit = 4
	quickGroupLimit         = 8    // rows a section other than Files shows for a query
	launchedLimit           = 60   // launcher picks remembered, repeats kept
	quickChordGap           = "  " // between a command's chords (⌘P  ⇧⇧)
)

type quickMode uint8

const (
	quickGeneral quickMode = iota
	quickCommands
	quickFileSymbols    // @: the current file's definitions
	quickProjectSymbols // #: the project's
	quickLine           // :: a line (and column) in the current file
)

type quickEntryKind uint8

const (
	quickEntryFile quickEntryKind = iota
	quickEntryCommand
	quickEntrySetting
	quickEntryAction // an agent session
	quickEntrySymbol
	quickEntryTerminal
	quickEntryBranch
	quickEntryLine  // go to a line in the current file
	quickEntryCalc  // an arithmetic result, copied on Enter
	quickEntryTheme // a theme to switch to (Settings ▸ Theme's choices)
)

// quickOpen is the finder's state. candidates is a snapshot of the workspace's
// files taken when it opens (recently opened first), never mutated
// afterwards, so ranking can read it off the loop.
type quickOpen struct {
	open            bool
	generation      uint64
	stale           bool
	pending         bool
	pendingKey      string
	pendingCursor   int
	pendingTop      int
	acceptWhenReady bool
	keepPreview     bool
	preview         *quickPreview
	places          map[string]place // choosing between these (choosePlace), not going to a file
	query           flatui.TextField
	candidates      []quickCandidate
	catalog         quickCatalog

	hits       []quickHit // file results, kept separate to preserve Quick Open ranking
	entries    []quickEntry
	message    string
	rankedQ    string        // the query entries were ranked for
	server     serverSymbols // the language servers' answer to '#' (quickopen_wsymbols.go)
	listScroll               // cursor: an index into entries; top: the first shown
}

type quickCandidate struct {
	path    string
	label   string
	ignored bool
	recent  bool
	open    bool // a file tab shows it
}

// quickHit is a ranked file.
type quickHit struct {
	quickCandidate
	pos   []int // matched rune indexes into label
	score int
}

type quickEntry struct {
	kind          quickEntryKind
	group         string
	key           string
	file          quickHit
	commandID     string
	settingKey    string
	settingGroup  string
	actionID      string
	symbolPath    string
	symbol        symbols.Symbol
	projectSymbol bool
	label         string
	detail        string
	shortcut      string
	text          string
	labelRunes    int
	pos           []int
	score         int
	icon          layout.IconName
	glyph         string // drawn in the icon's place in a window, before the label in a terminal (the calculator's "=")
	flips, on     bool   // a switch setting, which Enter turns on or off, and its state
	line, col     int    // quickEntryLine's place, from 1
	result        string // quickEntryCalc's value
}

type quickCommand struct {
	id, label, section, shortcut, text string
}

type quickSetting struct {
	def       settingDef
	text      string
	flips, on bool // a switch, and whether it is on
}

// quickAction is a place to go: an agent session, a terminal, a branch.
type quickAction struct {
	kind                           quickEntryKind
	group, id, label, detail, text string
	icon                           layout.IconName
}

// quickCatalog is what the launcher searches besides files, read on the
// loop when it opens so ranking can run off it.
type quickCatalog struct {
	commands []quickCommand
	settings []quickSetting
	actions  []quickAction
	symbols  []quickSymbolSource // the project's definitions (nil: not indexed yet)
	launched []string            // State.launched
	current  string              // the current file, for ":" ("": none)
	lines    int                 // its lines
}

type quickRank struct {
	hits    []quickHit
	entries []quickEntry
	message string
}

// openQuick shows the finder with an empty query listing recent files.
func (s *State) openQuick() {
	s.openQuickMode(quickGeneral)
}

// quickPrefixes is what the query starts with to search in a mode.
var quickPrefixes = [...]string{quickCommands: ">", quickFileSymbols: "@", quickProjectSymbols: "#", quickLine: ":"}

// openQuickMode opens the launcher searching in mode, its prefix typed:
// "#" for symbols, ":" for a line. A symbol mode ranks off the loop, so
// its caller reranks (rerank) as typing would.
func (s *State) openQuickMode(mode quickMode) {
	s.closeOverlay()
	q := &s.quick
	q.generation++
	q.open = true
	q.stale, q.pending = false, false
	q.query = flatui.TextField{}
	q.query.InsertText(quickPrefixes[mode])
	q.candidates = s.quickCandidates()
	q.catalog = s.quickCatalog()
	q.cursor, q.top = 0, 0
	result := rankQuickEntries(q.candidates, q.catalog, q.query.Value, q.places != nil)
	q.hits, q.entries, q.message = result.hits, result.entries, result.message
	q.rankedQ = q.query.Value
	// Enter on the empty query goes back to the previous file.
	if mode == quickGeneral && q.query.Value == "" && len(q.hits) > 1 && q.hits[0].path == s.currentFile().path {
		for i, entry := range q.entries {
			if entry.kind == quickEntryFile && entry.file.path != s.currentFile().path {
				q.cursor = i
				break
			}
		}
	}
}

func (s *State) closeQuick() {
	if !s.quick.keepPreview {
		s.restoreQuickPreview()
	}
	s.cancelFieldPaste(&s.quick.query)
	s.quick = quickOpen{generation: s.quick.generation + 1}
}

func (s *State) quickCatalog() quickCatalog {
	catalog := quickCatalog{launched: slices.Clone(s.launched)}
	if f := s.currentFile(); f.ready() && !isPage(f.path) {
		catalog.current, catalog.lines = f.path, f.doc.Lines()
	}
	if s.projectSymbols.ready && s.projectSymbols.root == s.root {
		catalog.symbols = s.projectQuickSymbolSources()
	}
	for _, c := range commands {
		label := strings.TrimSuffix(c.label, "…")
		shortcut := s.chord(c.id)
		if tap := s.tapChord(c.id); tap != "" { // ⇧⇧ beside ⌘P, on keycaps of its own
			shortcut = strings.TrimPrefix(shortcut+quickChordGap+tap, quickChordGap)
		}
		section := menuOf(c.id)
		catalog.commands = append(catalog.commands, quickCommand{
			id: c.id, label: label, section: section, shortcut: shortcut,
			text: quickDisplayText(label, section, shortcut),
		})
	}
	for _, def := range s.settingDefinitions() {
		if !launchable(def) {
			continue
		}
		section := groupTitle(def.group) + " · " + def.section
		setting := quickSetting{def: def, text: quickDisplayText(def.name, section, def.also)}
		if settingSwitch(def.key) {
			if t, ok := def.control().(layout.Toggle); ok {
				setting.flips, setting.on = true, t.Checked
			}
		}
		catalog.settings = append(catalog.settings, setting)
	}
	for _, sess := range s.shownSessions() {
		label := sess.Title()
		if label == "" {
			label = "Agent session " + sess.ID
			if sess.Cwd != "" {
				label = filepath.Base(sess.Cwd)
			}
		}
		verb := "Open"
		if sess.State == agent.Done {
			verb = "Resume"
		}
		label = verb + " " + label
		detail := "Agent session · " + sess.ID
		if sess.Cwd != "" {
			detail += " · " + filepath.Base(sess.Cwd)
		}
		detail += " · " + sess.State.String()
		catalog.actions = append(catalog.actions, quickAction{
			kind: quickEntryAction, group: "Agent sessions", id: sess.ID, label: label, detail: detail,
			text: quickDisplayText(label, detail, ""), icon: layout.IconSparkle,
		})
	}
	for _, tm := range s.terms.list {
		detail := "Terminal"
		if tm.dir != "" {
			detail += " · " + tildePath(tm.dir)
		}
		if s.terminalHidden(tm) {
			detail += " · hidden"
		}
		catalog.actions = append(catalog.actions, quickAction{
			kind: quickEntryTerminal, group: "Terminals", id: strconv.Itoa(tm.id), label: tm.name(), detail: detail,
			text: quickDisplayText(tm.name(), detail, ""), icon: layout.IconTerminal,
		})
	}
	current := strings.ToLower(strings.TrimSpace(s.settings.cfg.Appearance.Theme))
	if _, ok := theme.ByName(current); !ok {
		current = "" // an unknown name is Flatte's own
	}
	for i, o := range themeOptions {
		detail := "Switch theme"
		if o.value == current {
			detail = "Current theme"
		}
		catalog.actions = append(catalog.actions, quickAction{
			kind: quickEntryTheme, group: "Themes", id: strconv.Itoa(i), label: o.label, detail: detail,
			text: quickDisplayText(o.label, detail, ""), icon: layout.IconSliders,
		})
	}
	if s.branchAvailable() {
		for _, b := range s.branches.info.Local {
			detail := "Switch branch"
			if b.Current {
				detail = "Current branch"
			}
			catalog.actions = append(catalog.actions, quickAction{
				kind: quickEntryBranch, group: "Branches", id: b.Name, label: b.Name, detail: detail,
				text: quickDisplayText(b.Name, detail, ""), icon: layout.IconBranch,
			})
		}
	}
	return catalog
}

// settingSwitch reports a setting the launcher turns on or off in place.
func settingSwitch(key string) bool { return switchField(&config.Settings{}, key) != nil }

// launchable reports a setting the launcher lists: not a command's
// shortcut, which the launcher lists as the command itself, nor a
// keymap conflict's choices.
func launchable(def settingDef) bool {
	return !strings.HasPrefix(def.key, keyShortcutPrefix) && !strings.HasPrefix(def.key, conflictPrefix)
}

func quickDisplayText(label, detail, shortcut string) string {
	text := label
	if detail != "" {
		text += "  " + detail
	}
	if shortcut != "" {
		text += "  " + shortcut
	}
	return text
}

func (s *State) rememberQuickCommand(id string) {
	if id == mGoToFile || id == mCommandPalette || id == mQuit {
		return
	}
	for _, c := range commands {
		if c.id == id {
			s.rememberLaunched(quickCommandKey(id))
			return
		}
	}
}

// rememberLaunched puts a launcher entry's key at the front of what was
// used, kept with the workspace: the empty launcher lists the recent ones,
// and the more often and lately one was used, the higher it ranks.
func (s *State) rememberLaunched(key string) {
	s.launched = slices.Insert(s.launched, 0, key)
	s.launched = s.launched[:min(len(s.launched), launchedLimit)]
}

func quickCommandKey(id string) string { return "command:" + id }

// launchBonus is what having used key adds to its rank: more for each
// time, more for the recent times.
func launchBonus(launched []string, key string) int {
	bonus := 0
	for i, k := range launched {
		if k == key {
			bonus += max(2, 10-i/3)
		}
	}
	return min(bonus, 40)
}

// quickCandidates lists every file in the scanned tree: recently opened
// ones first (most recent first), then the rest in tree order. Files under
// ignored folders that were never expanded are not known yet, so they are
// not listed.
func (s *State) quickCandidates() (candidates []quickCandidate) {
	seen := map[string]bool{}
	open := map[string]bool{}
	for _, pane := range s.panes {
		for _, tab := range pane.tabs {
			if tab.terminal == nil && tab.path != "" && !isPage(tab.path) {
				open[tab.path] = true
			}
		}
	}
	add := func(p string, ignored, recent bool) {
		path, label := p, p
		if f := s.folderOf(p); f != nil {
			label = f.name + ": " + strings.TrimPrefix(p, f.path+"/")
			path = filepath.Clean(p)
		} else if len(s.folders) > 0 && !filepath.IsAbs(p) {
			label = baseName(s.rootAbs()) + ": " + p // every result names its folder once there are several
		}
		if !seen[path] {
			seen[path] = true
			candidates = append(candidates, quickCandidate{path: path, label: label, ignored: ignored, recent: recent, open: open[p]})
		}
	}
	for _, p := range s.recent {
		if !s.hiddenEntry(workspace.Entry{Path: p, Ignored: s.ignored[p]}) {
			add(p, s.ignored[p], true)
		}
	}
	var walk func(es []workspace.Entry)
	walk = func(es []workspace.Entry) {
		for _, e := range es {
			if s.hiddenEntry(e) {
				continue
			}
			if e.Dir {
				walk(e.Children)
			} else {
				add(e.Path, e.Ignored, false)
			}
		}
	}
	walk(s.entries.Children)
	for _, f := range s.folders {
		walk(f.entries.Children)
	}
	return candidates
}

// rankQuick ranks paths for query: project files first, gitignored ones
// after them, quickLimit in all.
func rankQuick(candidates []quickCandidate, query string) []quickHit {
	var hits []quickHit
	for _, wantIgnored := range []bool{false, true} {
		var idx []int
		var sub []string
		for i, file := range candidates {
			if file.ignored == wantIgnored {
				idx, sub = append(idx, i), append(sub, file.label)
			}
		}
		first := len(hits)
		for _, h := range fuzzy.Rank(query, sub, quickLimit-len(hits)) {
			hit := quickHit{quickCandidate: candidates[idx[h.Index]], pos: h.Pos, score: h.Score}
			if query != "" && hit.recent {
				hit.score += recentFileBonus
			}
			hits = append(hits, hit)
		}
		if query != "" {
			sort.SliceStable(hits[first:], func(i, j int) bool { return hits[first+i].score > hits[first+j].score })
		}
		if len(hits) >= quickLimit {
			break
		}
	}
	return hits
}

// recentFileBonus lifts a recently opened file over others that match a
// query about as well.
const recentFileBonus = 12

// parseQuickQuery is the launcher's mode, from the query's first
// character, and what is left to search for.
func parseQuickQuery(value string) (quickMode, string) {
	switch {
	case strings.HasPrefix(value, ">"):
		return quickCommands, strings.TrimSpace(value[1:])
	case strings.HasPrefix(value, "@"):
		return quickFileSymbols, strings.TrimSpace(value[1:])
	case strings.HasPrefix(value, "#"):
		return quickProjectSymbols, strings.TrimSpace(value[1:])
	case strings.HasPrefix(value, ":"):
		return quickLine, strings.TrimSpace(value[1:])
	default:
		return quickGeneral, value
	}
}

// symbolMode is the launcher's symbol mode, or quickGeneral when it is not
// searching symbols (picking a place to open is never a symbol search).
func (q *quickOpen) symbolMode() quickMode {
	if mode, _ := parseQuickQuery(q.query.Value); q.places == nil && (mode == quickFileSymbols || mode == quickProjectSymbols) {
		return mode
	}
	return quickGeneral
}

func quickPathQuery(query string) bool {
	return strings.ContainsAny(query, "/\\") || strings.HasPrefix(query, ".") || strings.HasPrefix(query, "~") || strings.Contains(filepath.Base(query), ".")
}

func rankQuickEntries(candidates []quickCandidate, catalog quickCatalog, input string, places bool) quickRank {
	if places {
		result := quickRank{hits: rankQuick(candidates, input)}
		for _, hit := range result.hits {
			result.entries = append(result.entries, quickFileEntry(hit, "Files"))
		}
		return result
	}
	mode, query := parseQuickQuery(input)
	switch mode {
	case quickCommands:
		return quickRank{entries: rankQuickCommands(catalog.commands, query, "Commands", catalog.launched)}
	case quickLine:
		return quickLineRank(catalog.current, catalog.lines, query)
	}
	result := quickRank{hits: rankQuick(candidates, query)}
	if query == "" {
		result.entries = quickEmptyEntries(result.hits, catalog)
		return result
	}
	files := make([]quickEntry, 0, len(result.hits))
	for _, hit := range result.hits {
		files = append(files, quickFileEntry(hit, "Files"))
	}
	if value, ok := calculate(query); ok {
		result.entries = append(result.entries, quickEntry{
			kind: quickEntryCalc, group: "Calculator", key: "calc", label: value, detail: strings.TrimSpace(strings.TrimPrefix(query, "=")),
			labelRunes: len([]rune(value)), result: value, glyph: "=",
		})
	}
	groups := [][]quickEntry{
		firstOf(rankQuickCommands(catalog.commands, query, "Commands", catalog.launched), quickGroupLimit),
		firstOf(rankQuickSettings(catalog.settings, query, catalog.launched), quickGroupLimit),
	}
	groups = append(groups, rankQuickActions(catalog.actions, query, catalog.launched)...)
	if len([]rune(query)) >= 2 && catalog.symbols != nil {
		groups = append(groups, firstOf(rankQuickSymbols(catalog.symbols, query, true), quickGroupLimit))
	}
	if quickPathQuery(query) {
		groups = append([][]quickEntry{files}, groups...)
	} else {
		groups = append(groups, files)
		sort.SliceStable(groups, func(i, j int) bool {
			return quickGroupScore(groups[i]) > quickGroupScore(groups[j])
		})
	}
	for _, group := range groups {
		result.entries = append(result.entries, group...)
	}
	return result
}

// quickEmptyEntries is the launcher before anything is typed: open tabs,
// recently opened files, what was used lately (else a few suggestions),
// then every other file.
func quickEmptyEntries(hits []quickHit, catalog quickCatalog) []quickEntry {
	var entries []quickEntry
	shown := make([]bool, len(hits))
	take := func(group string, limit int, want func(quickHit) bool) {
		for i, hit := range hits {
			if !shown[i] && want(hit) {
				entries = append(entries, quickFileEntry(hit, group))
				shown[i] = true
				limit--
				if limit == 0 {
					return
				}
			}
		}
	}
	take("Open tabs", quickOpenTabs, func(h quickHit) bool { return h.open })
	take("Recent files", quickRecentFiles, func(h quickHit) bool { return h.recent })
	restGroup := "More files"
	if len(entries) == 0 {
		take("Files", quickRecentFiles, func(quickHit) bool { return true })
	}
	if len(entries) == 0 {
		restGroup = "Files"
	}
	entries = append(entries, quickRecentEntries(catalog)...)
	for i, hit := range hits {
		if !shown[i] {
			entries = append(entries, quickFileEntry(hit, restGroup))
		}
	}
	return entries
}

// quickLineRank is ":line" or ":line:column" in the current file, of
// lines lines.
func quickLineRank(current string, lines int, query string) quickRank {
	if current == "" {
		return quickRank{message: "Open a file to go to a line"}
	}
	if strings.TrimSpace(query) == "" {
		return quickRank{message: "Type a line of " + baseName(current) + " (1–" + strconv.Itoa(lines) + "), or line:column"}
	}
	lineText, colText, hasCol := strings.Cut(query, ":")
	line, err := strconv.Atoi(strings.TrimSpace(lineText))
	col := 1
	if err == nil && hasCol {
		col, err = strconv.Atoi(strings.TrimSpace(colText))
	}
	if err != nil || line < 1 || col < 1 {
		return quickRank{message: "Type a line number, like :42 or :42:7"}
	}
	label := "Go to line " + strconv.Itoa(line)
	if hasCol {
		label += ", column " + strconv.Itoa(col)
	}
	return quickRank{entries: []quickEntry{{
		kind: quickEntryLine, group: "Go to line", key: "line", label: label, detail: baseName(current),
		labelRunes: len([]rune(label)), line: line, col: col, icon: layout.IconArrowRight,
	}}}
}

func firstOf(entries []quickEntry, n int) []quickEntry { return entries[:min(len(entries), n)] }

func quickGroupScore(entries []quickEntry) int {
	if len(entries) == 0 {
		return -1
	}
	return entries[0].score
}

// quickRecentEntries is what was used lately from the launcher or the
// menus, most recent first, each once; with nothing used yet, a few
// suggested commands.
func quickRecentEntries(catalog quickCatalog) []quickEntry {
	byKey := map[string]quickEntry{}
	for _, c := range catalog.commands {
		byKey[quickCommandKey(c.id)] = quickCommandEntry(c, "Recently used", nil, 0)
	}
	for _, setting := range catalog.settings {
		e := quickSettingEntry(setting, nil, 0)
		e.group = "Recently used"
		byKey[e.key] = e
	}
	for _, action := range catalog.actions {
		e := quickActionEntry(action, nil, 0)
		e.group = "Recently used"
		byKey[e.key] = e
	}
	var out []quickEntry
	seen := make(map[string]bool)
	for _, key := range catalog.launched {
		e, ok := byKey[key]
		if !ok || seen[key] || key == quickCommandKey(mGoToFile) || key == quickCommandKey(mCommandPalette) || key == quickCommandKey(mQuit) {
			continue
		}
		seen[key] = true
		out = append(out, e)
		if len(out) == quickRecentCommandLimit {
			break
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, id := range []string{mNewTerm, mNewAgent, mSettings} {
		if e, ok := byKey[quickCommandKey(id)]; ok {
			e.group = "Suggested commands"
			out = append(out, e)
		}
	}
	return out
}

// rankFuzzy ranks texts for query, each hit's score lifted by how often
// and lately its key was used, best first.
func rankFuzzy(texts, keys []string, query string, launched []string) []fuzzy.Hit {
	hits := fuzzy.Rank(query, texts, quickLimit)
	if len(launched) == 0 {
		return hits
	}
	for i := range hits {
		hits[i].Score += launchBonus(launched, keys[hits[i].Index])
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	return hits
}

func rankQuickCommands(commands []quickCommand, query, group string, launched []string) []quickEntry {
	texts, keys := make([]string, len(commands)), make([]string, len(commands))
	for i, c := range commands {
		texts[i], keys[i] = c.text, quickCommandKey(c.id)
	}
	var entries []quickEntry
	for _, hit := range rankFuzzy(texts, keys, query, launched) {
		entries = append(entries, quickCommandEntry(commands[hit.Index], group, hit.Pos, hit.Score))
	}
	return entries
}

func rankQuickSettings(settings []quickSetting, query string, launched []string) []quickEntry {
	texts, keys := make([]string, len(settings)), make([]string, len(settings))
	for i, setting := range settings {
		texts[i], keys[i] = setting.text, quickSettingKey(setting.def)
	}
	var entries []quickEntry
	for _, hit := range rankFuzzy(texts, keys, query, launched) {
		entries = append(entries, quickSettingEntry(settings[hit.Index], hit.Pos, hit.Score))
	}
	return entries
}

// rankQuickActions ranks the places to go, a group for each kind in the
// order the catalog lists them.
func rankQuickActions(actions []quickAction, query string, launched []string) [][]quickEntry {
	texts, keys := make([]string, len(actions)), make([]string, len(actions))
	for i, action := range actions {
		texts[i], keys[i] = action.text, quickActionKey(action)
	}
	var groups [][]quickEntry
	at := map[string]int{}
	for _, hit := range rankFuzzy(texts, keys, query, launched) {
		action := actions[hit.Index]
		i, ok := at[action.group]
		if !ok {
			i = len(groups)
			at[action.group] = i
			groups = append(groups, nil)
		}
		if len(groups[i]) < quickGroupLimit {
			groups[i] = append(groups[i], quickActionEntry(action, hit.Pos, hit.Score))
		}
	}
	return groups
}

func quickSettingKey(def settingDef) string { return "setting:" + def.group + "/" + def.key }

func quickActionKey(action quickAction) string {
	switch action.kind {
	case quickEntryTerminal:
		return "terminal:" + action.id
	case quickEntryBranch:
		return "branch:" + action.id
	case quickEntryTheme:
		return "theme:" + action.id
	}
	return "action:" + action.id
}

func quickSettingEntry(setting quickSetting, pos []int, score int) quickEntry {
	def := setting.def
	return quickEntry{
		kind: quickEntrySetting, group: "Settings", key: quickSettingKey(def),
		settingKey: def.key, settingGroup: def.group, label: def.name,
		detail: groupTitle(def.group) + " · " + def.section, // also is search words, not shown
		text:   setting.text, labelRunes: len([]rune(def.name)), pos: pos, score: score,
		icon: layout.IconGear, flips: setting.flips, on: setting.on,
	}
}

func quickActionEntry(action quickAction, pos []int, score int) quickEntry {
	return quickEntry{
		kind: action.kind, group: action.group, key: quickActionKey(action),
		actionID: action.id, label: action.label, detail: action.detail,
		text: action.text, labelRunes: len([]rune(action.label)), pos: pos, score: score, icon: action.icon,
	}
}

func quickFileEntry(hit quickHit, group string) quickEntry {
	return quickEntry{kind: quickEntryFile, group: group, key: "file:" + hit.path, file: hit, label: hit.label, pos: hit.pos, score: hit.score}
}

func quickCommandEntry(command quickCommand, group string, pos []int, score int) quickEntry {
	return quickEntry{
		kind: quickEntryCommand, group: group, key: quickCommandKey(command.id),
		commandID: command.id, label: command.label, detail: command.section,
		shortcut: command.shortcut, text: command.text,
		labelRunes: len([]rune(command.label)), pos: pos, score: score, icon: menuIcon(command.id),
	}
}

// rerank ranks for the current query off the loop; a newer query
// supersedes it.
func (s *State) rerank(fx flatte.Effects[State]) {
	q := &s.quick
	q.generation++
	q.stale, q.pending = true, false
	generation, query := q.generation, q.query.Value
	rank, message, final := s.quickRanker(fx)
	if rank == nil { // nothing to rank yet, or ever
		q.hits, q.entries, q.message = nil, nil, message
		if final {
			q.rankedQ, q.stale, q.acceptWhenReady = query, false, false
		}
		return
	}
	flatte.Latest(fx, "quickopen.rank",
		func(context.Context) (quickRank, error) { return rank(), nil },
		func(s *State, result quickRank, _ error) {
			q := &s.quick
			if !q.open || q.query.Value != query || q.generation != generation {
				return
			}
			q.hits, q.entries, q.message, q.rankedQ = result.hits, result.entries, result.message, query
			q.cursor, q.top = 0, 0
			q.stale, q.pending = false, false
			if q.acceptWhenReady {
				q.acceptWhenReady = false
				s.quickAccept(q.cursor, fx, false)
			}
		})
}

// quickRanker is how the current query ranks, a function of what it reads
// now that can run off the loop. With nothing to rank, rank is nil and
// message says why: final when that will not change (no file is open),
// else the symbols it needs are on their way.
func (s *State) quickRanker(fx flatte.Effects[State]) (rank func() quickRank, message string, final bool) {
	q := &s.quick
	input, places := q.query.Value, q.places != nil
	_, needle := parseQuickQuery(input)
	switch q.symbolMode() {
	case quickFileSymbols:
		current := s.currentFile()
		if !current.ready() {
			return nil, "Open a source file to search its symbols", true
		}
		if !s.structureNow(current.openFile, fx) {
			return nil, "Reading current file symbols…", false
		}
		sources := []quickSymbolSource{{path: current.path, openPath: current.path, symbols: current.structure.symbols}}
		return func() quickRank { return quickRank{entries: rankQuickSymbols(sources, needle, false)} }, "", false
	case quickProjectSymbols:
		if !s.projectSymbols.ready || s.projectSymbols.root != s.root {
			return nil, "Building project symbol index…", false
		}
		if !s.unsavedStructureNow(fx) {
			return nil, "Reading unsaved files' symbols…", false
		}
		sources := mergeServerSymbols(s.projectQuickSymbolSources(), s.serverSymbolSources(needle, fx))
		return func() quickRank { return quickRank{entries: rankQuickSymbols(sources, needle, true)} }, "", false
	}
	candidates, catalog := q.candidates, q.catalog
	return func() quickRank { return rankQuickEntries(candidates, catalog, input, places) }, "", false
}

func (s *State) refreshQuickTree(fx flatte.Effects[State]) {
	q := &s.quick
	if !q.open || q.places != nil {
		return
	}
	selected := ""
	oldCursor, oldTop := q.cursor, q.top
	if q.cursor >= 0 && q.cursor < len(q.entries) {
		selected = q.entries[q.cursor].key
	}
	if q.pending {
		selected = q.pendingKey
		oldCursor, oldTop = q.pendingCursor, q.pendingTop
	}
	q.candidates = s.quickCandidates()
	if q.symbolMode() != quickGeneral {
		s.rerank(fx)
		return
	}
	query, catalog := q.query.Value, q.catalog
	q.stale, q.pending = true, true
	q.pendingKey, q.pendingCursor, q.pendingTop = selected, oldCursor, oldTop
	q.generation++
	generation := q.generation
	candidates := q.candidates
	flatte.Latest(fx, "quickopen.rank",
		func(context.Context) (quickRank, error) {
			return rankQuickEntries(candidates, catalog, query, false), nil
		},
		func(s *State, result quickRank, err error) {
			q := &s.quick
			if err != nil || !q.open || q.places != nil || q.query.Value != query || q.generation != generation {
				return
			}
			setQuickResults(q, result, query, selected, oldCursor, oldTop)
			q.stale, q.pending = false, false
		})
}

func setQuickResults(q *quickOpen, result quickRank, query, selected string, cursor, top int) {
	q.hits, q.entries, q.message, q.rankedQ = result.hits, result.entries, result.message, query
	q.cursor = min(max(cursor, 0), max(len(result.entries)-1, 0))
	if selected != "" {
		for i, entry := range result.entries {
			if entry.key == selected {
				q.cursor = i
				break
			}
		}
	}
	q.top = min(max(top, 0), max(len(result.entries)-quickRows, 0))
	q.reveal(q.cursor, quickRows)
}

// freshQuick makes results match the query before an action when Enter
// arrives before the background ranking lands.
func (s *State) freshQuick(fx flatte.Effects[State]) bool {
	q := &s.quick
	if q.rankedQ == q.query.Value && !q.stale {
		return true
	}
	// Symbols can be many: they rank off the loop, and Enter waits for them.
	if q.symbolMode() != quickGeneral || q.places == nil && q.catalog.symbols != nil && q.query.Value != "" {
		q.acceptWhenReady = true
		s.rerank(fx)
		return false
	}
	result := rankQuickEntries(q.candidates, q.catalog, q.query.Value, q.places != nil)
	if q.pending {
		setQuickResults(q, result, q.query.Value, q.pendingKey, q.pendingCursor, q.pendingTop)
	} else {
		q.hits, q.entries, q.message, q.rankedQ = result.hits, result.entries, result.message, q.query.Value
		q.cursor, q.top = 0, 0
	}
	q.stale, q.pending = false, false
	return true
}

func (s *State) quickKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	q := &s.quick
	switch {
	case k.Key == flatte.KeyEscape:
		s.closeQuick()
	case s.is(k, mCommandPalette):
		s.menu(mCommandPalette, fx)
	case k.Key == flatte.KeyEnter && k.Mod.Contains(flatte.ModSuper):
		if !s.freshQuick(fx) {
			return
		}
		s.quickAccept(q.cursor, fx, true)
	case k.Key == flatte.KeyEnter:
		if !s.freshQuick(fx) {
			return
		}
		s.quickAccept(q.cursor, fx, false)
	case k.Key == flatte.KeyUp || (k.Key == flatte.KeyCharacter && k.Mod == flatte.ModCtrl && k.Rune == 'k'):
		s.moveQuick(-1)
	case k.Key == flatte.KeyDown || (k.Key == flatte.KeyCharacter && k.Mod == flatte.ModCtrl && k.Rune == 'j'):
		s.moveQuick(1)
	case k.Key == flatte.KeyPageUp:
		s.moveQuick(-quickRows)
	case k.Key == flatte.KeyPageDown:
		s.moveQuick(quickRows)
	case k.Key == flatte.KeyTab && (k.Mod == 0 || k.Mod == flatte.ModShift):
		s.moveQuick(q.sectionStep(k.Mod == flatte.ModShift))
	case primaryLetter(k, 'p'):
		s.moveQuick(1) // ⌘P again steps down, as in other editors
	default:
		s.inputEvent(k, fx)
	}
}

// moveQuick steps the launcher's cursor and previews a symbol it lands on:
// every key that moves it goes through here.
func (s *State) moveQuick(n int) {
	s.quick.move(n)
	s.previewQuickSelection()
}

// sectionStep is how far the cursor moves to the first row of the next
// section (back: of the one before), round the end of the list.
func (q *quickOpen) sectionStep(back bool) int {
	if q.cursor < 0 || q.cursor >= len(q.entries) {
		return 0
	}
	var starts []int
	in := 0 // the cursor's section, an index into starts
	for i := range q.entries {
		if i == 0 || q.entries[i].group != q.entries[i-1].group {
			starts = append(starts, i)
		}
		if i == q.cursor {
			in = len(starts) - 1
		}
	}
	next := in + 1
	if back {
		next = in - 1
	}
	next = (next + len(starts)) % len(starts)
	return starts[next] - q.cursor
}

// move steps the cursor, clamped, keeping it in the shown window.
func (q *quickOpen) move(n int) {
	if len(q.entries) == 0 {
		return
	}
	q.listScroll.move(n, len(q.entries))
	q.reveal(q.cursor, quickRows)
	q.rememberPendingSelection()
}

func (q *quickOpen) rememberPendingSelection() {
	if !q.pending {
		return
	}
	q.pendingCursor, q.pendingTop = q.cursor, q.top
	if q.cursor >= 0 && q.cursor < len(q.entries) {
		q.pendingKey = q.entries[q.cursor].key
	}
}

// quickAccept runs entry i and closes the launcher.
func (s *State) quickAccept(i int, fx flatte.Effects[State], alternate bool) {
	q := &s.quick
	if i < 0 || i >= len(q.entries) {
		return
	}
	entry := q.entries[i]
	switch entry.kind {
	case quickEntryFile:
		path := entry.file.path
		at, chosen := q.places[path]
		s.closeQuick()
		if chosen {
			s.openAt(at, fx)
			return
		}
		if filepath.IsAbs(path) {
			path = nameIn(s.root, path)
		}
		s.openQuickFile(path, alternate, fx)
	case quickEntryCommand:
		s.closeQuick()
		s.menu(entry.commandID, fx)
	case quickEntrySetting:
		s.rememberLaunched(entry.key)
		if entry.flips && !alternate {
			s.flipQuickSetting(i, fx)
			return
		}
		var def settingDef
		for _, setting := range q.catalog.settings {
			if setting.def.key == entry.settingKey && setting.def.group == entry.settingGroup {
				def = setting.def
				break
			}
		}
		s.closeQuick()
		if def.key != "" {
			s.openSetting(def, fx)
		}
	case quickEntryAction:
		s.rememberLaunched(entry.key)
		s.closeQuick()
		s.openAgentAction(entry.actionID, fx)
	case quickEntryTerminal:
		s.rememberLaunched(entry.key)
		s.closeQuick()
		s.goToTerminal(entry.actionID)
	case quickEntryBranch:
		s.rememberLaunched(entry.key)
		s.closeQuick()
		s.requestBranchCheckout(branchAction{kind: actBranchCheckout, name: entry.actionID}, fx)
	case quickEntryTheme:
		s.rememberLaunched(entry.key)
		s.closeQuick()
		if i, err := strconv.Atoi(entry.actionID); err == nil && s.themeChosen(i) {
			s.syncThemeChoice()
			s.saveSettings(fx)
		}
	case quickEntryLine:
		path := q.catalog.current
		s.closeQuick()
		if f := s.files[path]; f != nil && f.ready() {
			// The column is a character's, as the line shows it; Go Back
			// returns to where the caret was.
			line := min(entry.line, f.doc.Lines())
			col := f.doc.Tabs().ColAt(f.doc.Line(line-1), entry.col-1) + 1
			s.openAt(place{path: path, line: line, col: col}, fx)
			s.focus.Select(int(PaneEditor))
		}
	case quickEntryCalc:
		s.closeQuick()
		fx.SetClipboard(entry.result)
		s.notice = "Copied " + entry.result
	case quickEntrySymbol:
		s.acceptQuickSymbol(entry, fx, alternate)
	}
}

// flipQuickSetting turns entry i's switch setting on or off and saves
// it; the launcher stays open on the row, which shows the new state.
func (s *State) flipQuickSetting(i int, fx flatte.Effects[State]) {
	q := &s.quick
	entry := &q.entries[i]
	if !s.flipSetting(entry.settingKey) {
		return
	}
	s.saveSettings(fx)
	entry.on = !entry.on
	for j := range q.catalog.settings {
		if setting := &q.catalog.settings[j]; setting.def.key == entry.settingKey && setting.def.group == entry.settingGroup {
			setting.on = entry.on
		}
	}
}

// goToTerminal shows terminal id, giving it a tab first when hidden.
func (s *State) goToTerminal(id string) {
	for _, tm := range s.terms.list {
		if strconv.Itoa(tm.id) != id {
			continue
		}
		if !s.placeTerminal(tm, true) {
			s.notice = "No room for another terminal pane"
			return
		}
		s.terms.open = true
		s.showTerminal(tm)
		return
	}
}

func (s *State) openQuickFile(path string, alternate bool, fx flatte.Effects[State]) {
	if alternate {
		other := -1
		if s.split() {
			for _, pane := range s.splits.leaves() {
				if pane != s.pane && s.paneFileAt(pane) != nil {
					other = pane
					break
				}
			}
		}
		if other >= 0 {
			s.activatePane(other)
		} else if s.canSplit() {
			s.splitEditor(dropRight)
		}
	}
	s.openTab(path, true, fx)
	s.reveal(path)
}

func (s *State) openSetting(def settingDef, fx flatte.Effects[State]) {
	st := &s.settings
	s.commitField(fx)
	s.closeFontPicker()
	s.cancelFieldPaste(&st.query)
	st.group, st.scroll, st.field = def.group, glide{}, ""
	st.recording, st.choiceOpen = "", ""
	st.query = flatui.TextField{}
	st.query.InsertText(strings.Join([]string{def.name, def.section, groupTitle(def.group)}, " "))
	s.openSettings(fx)
}

func (s *State) openAgentAction(id string, fx flatte.Effects[State]) {
	s.hideSessions = false
	s.focus.Select(int(PaneSessions))
	if sess := s.agents.sessions[id]; sess != nil {
		if sess.State == agent.Done {
			s.resumeSession(sess, fx)
		} else {
			s.showSession(sess, fx)
		}
	}
}

func (s *State) quickMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	q := &s.quick
	switch {
	case q.wheel(m, len(q.entries), quickRows):
		q.rememberPendingSelection()
	case m.Button != flatte.MouseLeft:
	case strings.HasPrefix(m.Target, quickRowPrefix):
		if i, err := strconv.Atoi(strings.TrimPrefix(m.Target, quickRowPrefix)); err == nil {
			s.quickAccept(i, fx, false)
		}
	case m.Target == idQuickOpenQuery:
		s.inputEvent(m, fx)
	case m.Target == idQuickOpen:
	default:
		s.closeQuick()
	}
}

// quickPanel is the project launcher: a query field over grouped results,
// as a centered layer above the frame — in a window, grown out of the title
// bar's search field (Over it, centered on it).
func (s *State) quickPanel(frameW int, g bool) layout.Node {
	q := &s.quick
	in := q.query.Layout(idQuickOpenQuery, true)
	in.Placeholder = "Search files, commands, symbols, settings…"
	if q.places != nil {
		in.Placeholder = "Which file?"
	}
	in.W = layout.Grow(1)

	end := min(q.top+quickRows, len(q.entries))
	rows := make([]kit.ListRow, 0, max(end-q.top, 0))
	for i := q.top; i < end; i++ {
		row := quickEntryRow(i, q.entries[i], i == q.cursor, g)
		row.Group = q.entries[i].group
		rows = append(rows, row)
	}
	empty := q.message
	if empty == "" {
		empty = "No matching results"
		if q.places != nil {
			empty = "No matching files"
		}
	}
	pop := kit.Popover{ID: idQuickOpen, Anchor: idQuickAnchor, Width: pickerWidth(frameW, g), Field: in, Rows: rows, Empty: empty, Footer: q.footer()}
	if g { // the title bar's search field opens into it: one surface, the query where the field was
		pop.Anchor, pop.Over, pop.FieldIcon = idGoToFile, true, layout.IconSearch
	}
	return pop.Layout()
}

// footer is the launcher's hint: the prefixes before anything is typed,
// then what Enter (and ⌘Enter, Tab) do on the selected row.
func (q *quickOpen) footer() string {
	if q.places != nil {
		return ""
	}
	if q.query.Value == "" {
		return ">  commands     @  symbols in file     #  all symbols     :42  go to line     2*21  calculate"
	}
	if q.cursor < 0 || q.cursor >= len(q.entries) {
		return ""
	}
	entry := q.entries[q.cursor]
	hint := ""
	switch entry.kind {
	case quickEntryFile:
		hint = "↩ open     ⌘↩ open to the side"
	case quickEntrySymbol:
		hint = "↩ go to definition"
		if entry.projectSymbol {
			hint += "     ⌘↩ open to the side"
		}
	case quickEntryCommand:
		hint = "↩ run"
	case quickEntrySetting:
		hint = "↩ show in Settings"
		if entry.flips {
			hint = "↩ turn " + map[bool]string{true: "off", false: "on"}[entry.on] + "     ⌘↩ show in Settings"
		}
	case quickEntryAction:
		hint = "↩ " + strings.ToLower(strings.Fields(entry.label)[0]) + " session"
	case quickEntryTerminal:
		hint = "↩ show terminal"
	case quickEntryBranch:
		hint = "↩ switch to branch"
	case quickEntryTheme:
		hint = "↩ switch theme"
	case quickEntryLine:
		hint = "↩ go to line"
	case quickEntryCalc:
		hint = "↩ copy result"
	}
	if q.entries[0].group != q.entries[len(q.entries)-1].group {
		hint += "     ⇥ next section"
	}
	return hint
}

func quickEntryRow(i int, entry quickEntry, selected, g bool) kit.ListRow {
	if entry.kind == quickEntryFile {
		return quickRow(i, entry.file, selected, g)
	}
	shown, labelRunes, lead := entry.label, entry.labelRunes, 0
	if entry.glyph != "" && !g { // no icon column: the glyph leads the label
		lead = len([]rune(entry.glyph)) + 1
		shown, labelRunes = entry.glyph+" "+shown, labelRunes+lead
	}
	if entry.detail != "" {
		shown += "  " + entry.detail
	}
	var pos []int
	for _, p := range entry.pos { // a match in the shortcut is not shown as one
		if p += lead; p < len([]rune(shown)) {
			pos = append(pos, p)
		}
	}
	r := kit.ListRow{ID: quickRowPrefix + strconv.Itoa(i), Runs: quickResultRuns(shown, labelRunes, pos), Meta: entry.shortcut, Selected: selected, Active: true}
	if entry.flips {
		r.Meta = map[bool]string{true: "On", false: "Off"}[entry.on]
	}
	if g {
		r.Icon, r.Glyph = entry.icon, entry.glyph
		if entry.shortcut != "" && !entry.flips { // on a keycap, as the Shortcuts page shows it
			r.Meta, r.Trailing = "", append(r.Trailing, kit.Keys{Chords: strings.Split(entry.shortcut, quickChordGap)}.Layout())
		}
	}
	return r
}

func quickResultRuns(text string, labelRunes int, pos []int) []layout.Run {
	matched := make(map[int]bool, len(pos))
	for _, i := range pos {
		matched[i] = true
	}
	runes := []rune(text)
	var runs []layout.Run
	var current strings.Builder
	style := body
	flush := func() {
		if current.Len() > 0 {
			runs = append(runs, layout.Run{Text: current.String(), Style: style})
			current.Reset()
		}
	}
	for i, r := range runes {
		next := body
		if i >= labelRunes {
			next = subtle
		}
		if matched[i] {
			next = matchStyle()
		}
		if next != style {
			flush()
			style = next
		}
		current.WriteRune(r)
	}
	flush()
	return runs
}

// pickerWidth is the width of a finder-style panel (quick open, the
// language and symbol pickers): quickWidth columns, less in a narrow
// frame, and at most quickPoints in a window.
func pickerWidth(frameW int, g bool) layout.Size {
	w := layout.Fixed(min(quickWidth, max(frameW-8, 20)))
	if g {
		w = w.AtMost(quickPoints)
	}
	return w
}

// pickerAnchor is an invisible line under the title bar, centered, w
// wide, that a picker hangs from: the field stays put while the list
// grows and shrinks.
func pickerAnchor(id string, w layout.Size) layout.Node {
	return layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(0)}, Children: []layout.Node{
		layout.NewSpacer(),
		layout.Col{NodeBase: layout.NodeBase{ID: id, W: w, H: layout.Fixed(0)}},
		layout.NewSpacer(),
	}}
}

// quickRow is a hit as a kit row (the recipe's icon, inset and selection):
// the name and its folder as rich text, the matched letters accented.
func quickRow(i int, h quickHit, selected, g bool) kit.ListRow {
	dir, name := parentPath(h.label), baseName(h.label)
	nameStyle, dirStyle := body, subtle
	if h.ignored {
		nameStyle, dirStyle = ignoredStyle(), ignoredStyle()
	}
	hl := matchStyle()
	nameStart := len([]rune(h.label)) - len([]rune(name))
	runs := highlightRuns(name, nameStart, h.pos, nameStyle, hl)
	if filepath.IsAbs(dir) && len(h.pos) == 0 {
		dir = tildePath(dir)
	}
	if dir != "" {
		runs = append(runs, layout.Run{Text: "  ", Style: dirStyle})
		runs = append(runs, highlightRuns(dir, 0, h.pos, dirStyle, hl)...)
	}
	r := kit.ListRow{ID: quickRowPrefix + strconv.Itoa(i), Runs: runs, Selected: selected, Active: true}
	if h.ignored {
		r.TitleColor = layout.ColorDisabled
	}
	if g { // the file's icon in a window, as the tree's rows
		r.Icon = fileIcon(h.label)
	}
	return r
}

// highlightRuns splits text (which starts at rune offset off in the
// matched path) into runs, the matched runes in hl.
func highlightRuns(text string, off int, pos []int, st, hl layout.TextStyle) []layout.Run {
	var runs []layout.Run
	var cur strings.Builder
	curHL := false
	flush := func() {
		if cur.Len() > 0 {
			s := st
			if curHL {
				s = hl
			}
			runs = append(runs, layout.Run{Text: cur.String(), Style: s})
			cur.Reset()
		}
	}
	i := off
	for _, r := range text {
		_, on := slices.BinarySearch(pos, i)
		if on != curHL {
			flush()
			curHL = on
		}
		cur.WriteRune(r)
		i++
	}
	flush()
	return runs
}

// matchStyle marks matched characters: bold in the accent color.
func matchStyle() layout.TextStyle { return layout.TextStyle{Color: layout.ColorAccent, Bold: true} }
