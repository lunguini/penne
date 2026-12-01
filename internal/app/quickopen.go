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

	"github.com/lunguini/penne/internal/agent"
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
	quickRecentCommandLimit = 3
)

type quickMode uint8

const (
	quickGeneral quickMode = iota
	quickCommands
	quickFileSymbols    // @: the current file's definitions
	quickProjectSymbols // #: the project's
)

type quickEntryKind uint8

const (
	quickEntryFile quickEntryKind = iota
	quickEntryCommand
	quickEntrySetting
	quickEntryAction
	quickEntrySymbol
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

	hits    []quickHit // file results, kept separate to preserve Quick Open ranking
	entries []quickEntry
	message string
	rankedQ string // the query entries were ranked for
	cursor  int    // index into entries
	top     int    // first entry shown
}

type quickCandidate struct {
	path    string
	label   string
	ignored bool
	recent  bool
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
}

type quickCommand struct {
	id, label, section, shortcut, text string
}

type quickSetting struct {
	def  settingDef
	text string
}

type quickAction struct {
	id, label, detail, text string
}

type quickCatalog struct {
	commands       []quickCommand
	settings       []quickSetting
	actions        []quickAction
	recentCommands []string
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

func (s *State) openQuickMode(mode quickMode) {
	s.closeOverlay()
	q := &s.quick
	q.generation++
	q.open = true
	q.stale, q.pending = false, false
	q.query = flatui.TextField{}
	if mode == quickCommands {
		q.query.InsertText(">")
	}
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
	catalog := quickCatalog{recentCommands: slices.Clone(s.recentCommands)}
	for _, c := range commands {
		label := strings.TrimSuffix(c.label, "…")
		shortcut := s.chord(c.id)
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
		catalog.settings = append(catalog.settings, quickSetting{
			def:  def,
			text: quickDisplayText(def.name, section, def.also),
		})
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
			id: sess.ID, label: label, detail: detail,
			text: quickDisplayText(label, detail, ""),
		})
	}
	return catalog
}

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
		if c.id != id {
			continue
		}
		s.recentCommands = slices.DeleteFunc(s.recentCommands, func(old string) bool { return old == id })
		s.recentCommands = slices.Insert(s.recentCommands, 0, id)
		s.recentCommands = s.recentCommands[:min(len(s.recentCommands), 20)]
		return
	}
}

// quickCandidates lists every file in the scanned tree: recently opened
// ones first (most recent first), then the rest in tree order. Files under
// ignored folders that were never expanded are not known yet, so they are
// not listed.
func (s *State) quickCandidates() (candidates []quickCandidate) {
	seen := map[string]bool{}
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
			candidates = append(candidates, quickCandidate{path: path, label: label, ignored: ignored, recent: recent})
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
		for _, h := range fuzzy.Rank(query, sub, quickLimit-len(hits)) {
			hits = append(hits, quickHit{quickCandidate: candidates[idx[h.Index]], pos: h.Pos, score: h.Score})
		}
		if len(hits) >= quickLimit {
			break
		}
	}
	return hits
}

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
	var result quickRank
	if mode != quickCommands {
		result.hits = rankQuick(candidates, query)
	}
	if mode == quickCommands {
		result.entries = rankQuickCommands(catalog.commands, query, "Commands")
		return result
	}
	if query == "" {
		first := min(quickRecentFiles, len(result.hits))
		firstGroup := ""
		if first > 0 {
			firstGroup = "Files"
			for _, hit := range result.hits[:first] {
				if hit.recent {
					firstGroup = "Recent Files"
					break
				}
			}
			for _, hit := range result.hits[:first] {
				result.entries = append(result.entries, quickFileEntry(hit, firstGroup))
			}
		}
		recent, usedHistory := quickRecentCommands(catalog)
		group := "Suggested Commands"
		if usedHistory {
			group = "Recent Commands"
		}
		for _, c := range recent {
			result.entries = append(result.entries, quickCommandEntry(c, group, nil, 0))
		}
		restGroup := "Files"
		if firstGroup == "Files" {
			restGroup = "More Files"
		}
		for _, hit := range result.hits[first:] {
			result.entries = append(result.entries, quickFileEntry(hit, restGroup))
		}
		return result
	}

	commands := rankQuickCommands(catalog.commands, query, "Commands")
	settings := rankQuickSettings(catalog.settings, query)
	actions := rankQuickActions(catalog.actions, query)
	files := make([]quickEntry, 0, len(result.hits))
	for _, hit := range result.hits {
		files = append(files, quickFileEntry(hit, "Files"))
	}
	if quickPathQuery(query) {
		result.entries = append(result.entries, files...)
		result.entries = append(result.entries, commands...)
		result.entries = append(result.entries, settings...)
		result.entries = append(result.entries, actions...)
	} else {
		groups := [][]quickEntry{commands, settings, actions, files}
		sort.SliceStable(groups, func(i, j int) bool {
			return quickGroupScore(groups[i]) > quickGroupScore(groups[j])
		})
		for _, group := range groups {
			result.entries = append(result.entries, group...)
		}
	}
	return result
}

func quickGroupScore(entries []quickEntry) int {
	if len(entries) == 0 {
		return -1
	}
	return entries[0].score
}

func quickRecentCommands(catalog quickCatalog) ([]quickCommand, bool) {
	byID := make(map[string]quickCommand, len(catalog.commands))
	for _, c := range catalog.commands {
		byID[c.id] = c
	}
	var out []quickCommand
	seen := make(map[string]bool)
	for _, id := range catalog.recentCommands {
		if id == mGoToFile || id == mCommandPalette || id == mQuit || seen[id] {
			continue
		}
		if c, ok := byID[id]; ok {
			out = append(out, c)
			seen[id] = true
			if len(out) == quickRecentCommandLimit {
				break
			}
		}
	}
	if len(out) > 0 {
		return out, true
	}
	for _, id := range []string{mNewTerm, mNewAgent, mSettings} {
		if c, ok := byID[id]; ok {
			out = append(out, c)
		}
	}
	return out, false
}

func rankQuickCommands(commands []quickCommand, query, group string) []quickEntry {
	texts := make([]string, len(commands))
	for i, c := range commands {
		texts[i] = c.text
	}
	var entries []quickEntry
	for _, hit := range fuzzy.Rank(query, texts, quickLimit) {
		entries = append(entries, quickCommandEntry(commands[hit.Index], group, hit.Pos, hit.Score))
	}
	return entries
}

func rankQuickSettings(settings []quickSetting, query string) []quickEntry {
	texts := make([]string, len(settings))
	for i, setting := range settings {
		texts[i] = setting.text
	}
	var entries []quickEntry
	for _, hit := range fuzzy.Rank(query, texts, quickLimit) {
		setting := settings[hit.Index].def
		entries = append(entries, quickEntry{
			kind: quickEntrySetting, group: "Settings", key: "setting:" + setting.key,
			settingKey: setting.key, settingGroup: setting.group, label: setting.name,
			detail: groupTitle(setting.group) + " · " + setting.section, // also is search words, not shown
			text:   settings[hit.Index].text, labelRunes: len([]rune(setting.name)), pos: hit.Pos, score: hit.Score,
		})
	}
	return entries
}

func rankQuickActions(actions []quickAction, query string) []quickEntry {
	texts := make([]string, len(actions))
	for i, action := range actions {
		texts[i] = action.text
	}
	var entries []quickEntry
	for _, hit := range fuzzy.Rank(query, texts, quickLimit) {
		action := actions[hit.Index]
		entries = append(entries, quickEntry{
			kind: quickEntryAction, group: "Actions", key: "action:" + action.id,
			actionID: action.id, label: action.label, detail: action.detail,
			text: action.text, labelRunes: len([]rune(action.label)), pos: hit.Pos, score: hit.Score,
		})
	}
	return entries
}

func quickFileEntry(hit quickHit, group string) quickEntry {
	return quickEntry{kind: quickEntryFile, group: group, key: "file:" + hit.path, file: hit, label: hit.label, pos: hit.pos, score: hit.score}
}

func quickCommandEntry(command quickCommand, group string, pos []int, score int) quickEntry {
	return quickEntry{
		kind: quickEntryCommand, group: group, key: "command:" + command.id,
		commandID: command.id, label: command.label, detail: command.section,
		shortcut: command.shortcut, text: command.text,
		labelRunes: len([]rune(command.label)), pos: pos, score: score,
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
		sources := s.projectQuickSymbolSources()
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
	if q.cursor < q.top {
		q.top = q.cursor
	} else if q.cursor >= q.top+quickRows {
		q.top = q.cursor - quickRows + 1
	}
}

// freshQuick makes results match the query before an action when Enter
// arrives before the background ranking lands.
func (s *State) freshQuick(fx flatte.Effects[State]) bool {
	q := &s.quick
	if q.rankedQ == q.query.Value && !q.stale {
		return true
	}
	if q.symbolMode() != quickGeneral {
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

// move steps the cursor, clamped, keeping it in the shown window.
func (q *quickOpen) move(n int) {
	if len(q.entries) == 0 {
		return
	}
	q.cursor = min(max(q.cursor+n, 0), len(q.entries)-1)
	switch {
	case q.cursor < q.top:
		q.top = q.cursor
	case q.cursor >= q.top+quickRows:
		q.top = q.cursor - quickRows + 1
	}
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
		s.closeQuick()
		s.openAgentAction(entry.actionID, fx)
	case quickEntrySymbol:
		s.acceptQuickSymbol(entry, fx, alternate)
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
	case m.Button == flatte.MouseWheelUp:
		q.top = max(q.top-wheelLines, 0)
		q.rememberPendingSelection()
	case m.Button == flatte.MouseWheelDown:
		q.top = max(min(q.top+wheelLines, len(q.entries)-quickRows), 0)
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
// as a centered layer above the frame.
func (s *State) quickPanel(frameW int, g bool) layout.Node {
	q := &s.quick
	in := q.query.Layout(idQuickOpenQuery, true)
	in.Placeholder = "Search project"
	if q.places != nil {
		in.Placeholder = "Which file?"
	}
	in.W = layout.Grow(1)

	var rows []layout.Node
	end := min(q.top+quickRows, len(q.entries))
	group := ""
	for i := q.top; i < end; i++ {
		entry := q.entries[i]
		if entry.group != group {
			rows = append(rows, quickGroupHeader(entry.group))
			group = entry.group
		}
		rows = append(rows, quickEntryRow(i, entry, i == q.cursor, g))
	}
	if len(q.entries) == 0 {
		message := q.message
		if message == "" {
			message = "No matching results"
			if q.places != nil {
				message = "No matching files"
			}
		}
		rows = append(rows, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1}, Text: message, Style: subtle})
	}
	// kit.Popover: its border band is the inset in a window, so the field
	// and rows add none there; a terminal keeps a cell inside the border.
	field := layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{in}}
	if g {
		field.NodeBase = layout.NodeBase{H: layout.ControlSize(), NoPadding: true}
	}
	return kit.Popover{
		ID: idQuickOpen, Anchor: idQuickAnchor, Width: pickerWidth(frameW, g),
		Children: []layout.Node{
			field,
			&layout.Spacer{NodeBase: layout.NodeBase{H: layout.Points(4)}}, // a line in a terminal
			layout.Col{Children: rows},
		},
	}.Layout()
}

func quickGroupHeader(title string) layout.Node {
	return layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1}, Text: title,
		Style: layout.TextStyle{Role: layout.TextSubtle, Bold: true}}
}

func quickEntryRow(i int, entry quickEntry, selected, g bool) layout.Node {
	if entry.kind == quickEntryFile {
		return quickRow(i, entry.file, selected, g)
	}
	runs := quickResultRuns(entry.text, entry.labelRunes, entry.pos)
	return kit.ListRow{ID: quickRowPrefix + strconv.Itoa(i), Runs: runs, Selected: selected, Active: true}.Layout()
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

// pickerAnchor is an invisible line under the title bar, centered, that a
// picker hangs from: the field stays put while the list grows and shrinks.
func pickerAnchor(id string, frameW int, g bool) layout.Node {
	return layout.Row{NodeBase: layout.NodeBase{H: layout.Fixed(0)}, Children: []layout.Node{
		layout.NewSpacer(),
		layout.Col{NodeBase: layout.NodeBase{ID: id, W: pickerWidth(frameW, g), H: layout.Fixed(0)}},
		layout.NewSpacer(),
	}}
}

// quickRow is a hit as a kit row (the recipe's icon, inset and selection):
// the name and its folder as rich text, the matched letters accented.
func quickRow(i int, h quickHit, selected, g bool) layout.Node {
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
	return r.Layout()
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
