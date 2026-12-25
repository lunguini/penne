package app

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/symbols"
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
	launcherWidest          = 110 // the launcher's in a wide frame, in columns
	launcherPoints          = 760 // and in points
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
	quickEntryLine      // go to a line in the current file
	quickEntryCalc      // an arithmetic result, copied on Enter
	quickEntryTheme     // a theme to switch to (Settings ▸ Theme's choices)
	quickEntryWorkspace // a workspace to open (the switcher's)
	quickEntryRevision  // a branch or commit to compare a file with (compare.go)
	quickEntryText      // find the query in the files' text (the Find window)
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
	compared        string           // choosing what to compare this file with (compare.go)
	query           flatui.TextField
	candidates      func() []quickCandidate // listed when first called, off the loop
	catalog         quickCatalog

	hits       []quickHit // file results, kept separate to preserve Quick Open ranking
	entries    []quickEntry
	message    string
	rankedQ    string        // the query entries were ranked for
	server     serverSymbols // the language servers' answer to '#' (quickopen_wsymbols.go)
	shown      int           // how many results the frame has room for (rows)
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
	name  string // what the row calls it (distinctName; "": the file's name)
	pos   []int  // matched rune indexes into label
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
	symbols  func() []quickSymbolSource // the project's definitions (nil: not indexed yet)
	launched []string                   // State.launched
	current  string                     // the current file, for ":" ("": none)
	lines    int                        // its lines
	cells    bool                       // in a terminal, which has no menus to show the ways around
}

type quickRank struct {
	hits    []quickHit
	entries []quickEntry
	message string
}

// rows is how many results show at once (0 shown: not said yet).
func (q *quickOpen) rows() int {
	n := quickRows
	if q.shown > 0 {
		n = q.shown
	}
	if q.findsText() { // its row stays under them
		n = max(n-1, 1)
	}
	return n
}

// findsText reports that the last entry is "Find '…' in Files", which
// stays in view under the others as they scroll.
func (q *quickOpen) findsText() bool {
	return len(q.entries) > 0 && q.entries[len(q.entries)-1].kind == quickEntryText
}

// quickRoom is how many results the launcher has room for in the frame, beside
// its field, its footer and the sections' captions.
func (s *State) quickRoom() int { return s.popoverRows(quickRows, 4) }

// quickSpan are the results drawn: those from the list's top, less at its end
// when a low window has no room for the captions between them too, and moved
// down so that the picked one is among them. The row that finds the query
// in files is drawn under them and not counted.
func (s *State) quickSpan(g bool) (top, end int) {
	q := &s.quick
	count := len(q.entries)
	if q.findsText() {
		count--
	}
	top = min(q.top, max(count-q.rows(), 0))
	end = min(top+q.rows(), count)
	if !g || s.line <= 0 {
		return top, end
	}
	size := s.design().Size
	room := float64(s.frameH)*s.line - TitleBarPoints - size.Control - 2*size.MenuInset
	if q.findsText() {
		room -= size.MenuRow
	}
	if q.footer(g) != "" { // two lines of it
		room -= 2*size.Control + 2*size.MenuInset
	}
	fits := func(from int) int {
		left := room
		for i := from; i < end; i++ {
			switch {
			case q.entries[i].group == "":
			case i == from:
				left -= size.Row
			case q.entries[i].group != q.entries[i-1].group:
				left -= size.Bar
			}
			if left -= size.MenuRow; left < 0 {
				return max(i, from+1)
			}
		}
		return end
	}
	picked := q.cursor >= top && q.cursor < end
	last := fits(top)
	for picked && last <= q.cursor {
		top++
		last = fits(top)
	}
	return top, last
}

// filesOnly reports the launcher as a list of files to choose one from.
func (q *quickOpen) filesOnly() bool { return q.places != nil || q.compared != "" }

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
	q.open, q.shown = true, s.quickRoom()
	q.stale, q.pending = false, false
	q.query = flatui.TextField{}
	q.query.InsertText(quickPrefixes[mode])
	files := s.quickFiles()
	q.candidates = files.all()
	q.catalog = s.quickCatalog()
	q.cursor, q.top = 0, 0
	result := rankQuickEntries(files.first(quickLimit), // nothing is typed yet
		q.catalog, q.query.Value, q.filesOnly())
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
	catalog := quickCatalog{launched: slices.Clone(s.launched), cells: !s.inWindow()}
	if f := s.currentFile(); f.ready() && !isPage(f.path) {
		catalog.current, catalog.lines = f.path, f.doc.Lines()
	}
	if s.projectSymbols.ready && s.projectSymbols.root == s.root {
		catalog.symbols = s.projectQuickSymbolSources()
	}
	for _, c := range commands {
		if !s.commandHere(c.id) {
			continue
		}
		label := strings.TrimSuffix(c.label, "…")
		shortcut := s.chord(c.id)
		if tap := s.tapChord(c.id); tap != "" { // ⇧⇧ beside ⌘P, on keycaps of its own
			shortcut = strings.TrimPrefix(shortcut+quickChordGap+tap, quickChordGap)
		}
		section := menuOf(c.id)
		catalog.commands = append(catalog.commands, quickCommand{
			id: c.id, label: label, section: section, shortcut: shortcut,
			text: quickDisplayText(label, section, quickDisplayText(shortcut, c.also, "")),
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
			detail += " · " + s.tildePath(tm.dir)
		}
		if s.terminalHidden(tm) {
			detail += " · hidden"
		}
		catalog.actions = append(catalog.actions, quickAction{
			kind: quickEntryTerminal, group: "Terminals", id: strconv.Itoa(tm.id), label: tm.name(), detail: detail,
			text: quickDisplayText(tm.name(), detail, ""), icon: layout.IconTerminal,
		})
	}
	current, _ := s.settingChoice(keyTheme)
	if !s.settings.knownTheme(current) {
		current = "" // an unknown name is Flatte's own
	}
	for i, o := range s.settings.themeChoices() {
		detail := "Switch theme"
		if o.value == current {
			detail = "Current theme"
		}
		catalog.actions = append(catalog.actions, quickAction{
			kind: quickEntryTheme, group: "Themes", id: strconv.Itoa(i), label: o.label, detail: detail,
			text: quickDisplayText(o.label, detail, ""), icon: layout.IconSliders,
		})
	}
	for _, info := range s.switcherChoices() {
		detail := "Workspace · " + s.workspaceDetail(info)
		if !s.noFolder && info.ID == s.workspaceID() {
			detail = "Current workspace · " + s.workspaceDetail(info)
		}
		catalog.actions = append(catalog.actions, quickAction{
			kind: quickEntryWorkspace, group: "Workspaces", id: info.ID, label: info.Title(), detail: detail,
			text: quickDisplayText(info.Title(), detail, ""), icon: workspaceIcon(info),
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

// recentFileBonus lifts a recently opened file over others that match a
// query about as well.
const recentFileBonus = 12

// symbolMode is the launcher's symbol mode, or quickGeneral when it is not
// searching symbols (picking a place to open is never a symbol search).
func (q *quickOpen) symbolMode() quickMode {
	if mode, _ := parseQuickQuery(q.query.Value); !q.filesOnly() && (mode == quickFileSymbols || mode == quickProjectSymbols) {
		return mode
	}
	return quickGeneral
}

// rerank ranks for the current query off the loop, the selection back
// at the top; a newer query supersedes it.
func (s *State) rerank(fx flatte.Effects[State]) {
	s.quick.pending = false
	s.rankLater(fx)
}

// rankLater ranks for the current query off the loop; a newer query
// supersedes it. A pending selection (refreshQuickTree's) is kept.
func (s *State) rankLater(fx flatte.Effects[State]) {
	q := &s.quick
	q.generation++
	q.stale = true
	generation, query := q.generation, q.query.Value
	rank, message, final := s.quickRanker(fx)
	if rank == nil { // nothing to rank yet, or ever
		q.hits, q.entries, q.message = nil, nil, message
		if final {
			q.rankedQ, q.stale, q.pending, q.acceptWhenReady = query, false, false, false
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
			q.ranked(result, query)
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
	input, places := q.query.Value, q.filesOnly()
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
		own, server := s.projectQuickSymbolSources(), s.serverSymbolSources(needle, fx)
		catalog := q.catalog
		return func() quickRank {
			return quickRank{entries: append(rankQuickSymbols(mergeServerSymbols(own(), server), needle, true), quickTextEntry(catalog, needle)...)}
		}, "", false
	}
	candidates, catalog := q.candidates, q.catalog
	return func() quickRank { return rankQuickEntries(candidates(), catalog, input, places) }, "", false
}

func (s *State) refreshQuickTree(fx flatte.Effects[State]) {
	q := &s.quick
	if !q.open || q.filesOnly() {
		return
	}
	q.candidates = s.quickFiles().all()
	s.rerankKept(fx)
}

// rerankKept ranks again what is searched, keeping the selection on its
// entry.
func (s *State) rerankKept(fx flatte.Effects[State]) {
	q := &s.quick
	selected := ""
	oldCursor, oldTop := q.cursor, q.top
	if q.cursor >= 0 && q.cursor < len(q.entries) {
		selected = q.entries[q.cursor].key
	}
	if q.pending {
		selected = q.pendingKey
		oldCursor, oldTop = q.pendingCursor, q.pendingTop
	}
	if q.symbolMode() != quickGeneral {
		s.rerank(fx)
		return
	}
	q.pending = true
	q.pendingKey, q.pendingCursor, q.pendingTop = selected, oldCursor, oldTop
	s.rankLater(fx)
}

// ranked takes a ranking of query: the selection at the top, or where a
// pending one (refreshQuickTree's) was.
func (q *quickOpen) ranked(result quickRank, query string) {
	if q.pending {
		setQuickResults(q, result, query, q.pendingKey, q.pendingCursor, q.pendingTop)
	} else {
		q.hits, q.entries, q.message, q.rankedQ = result.hits, result.entries, result.message, query
		q.cursor, q.top = 0, 0
	}
	q.stale, q.pending = false, false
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
	q.top = min(max(top, 0), max(len(result.entries)-q.rows(), 0))
	q.reveal(q.cursor, q.rows())
}

// freshQuick makes results match the query before an action when Enter
// arrives before the background ranking lands.
func (s *State) freshQuick(fx flatte.Effects[State]) bool {
	q := &s.quick
	if q.rankedQ == q.query.Value && !q.stale {
		return true
	}
	// Symbols can be many: they rank off the loop, and Enter waits for them.
	if q.symbolMode() != quickGeneral || !q.filesOnly() && q.catalog.symbols != nil && q.query.Value != "" {
		q.acceptWhenReady = true
		s.rerank(fx)
		return false
	}
	q.ranked(rankQuickEntries(q.candidates(), q.catalog, q.query.Value, q.filesOnly()), q.query.Value)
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
	case k.Key == flatte.KeyTab && (k.Mod == 0 || k.Mod == flatte.ModShift):
		s.moveQuick(q.sectionStep(k.Mod == flatte.ModShift))
	case primaryLetter(k, 'p'):
		s.moveQuick(1) // ⌘P again steps down, as in other editors
	default:
		if n, ok := listStep(k, q.rows()); ok {
			s.moveQuick(n)
			return
		}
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
	q.reveal(q.cursor, q.rows())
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
		compared := q.compared
		s.closeQuick()
		if compared != "" {
			s.compareFiles(path, compared, fx)
			return
		}
		if chosen {
			s.openAt(at, fx)
			return
		}
		if filepath.IsAbs(path) {
			path = nameIn(s.root, path)
		}
		s.openQuickFile(path, alternate, fx)
	case quickEntryRevision:
		compared := q.compared
		s.closeQuick()
		s.openDiff(compared, entry.actionID, false, fx)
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
	case quickEntryWorkspace:
		s.rememberLaunched(entry.key)
		s.closeQuick()
		for _, info := range s.switcherChoices() {
			if info.ID == entry.actionID {
				s.openWorkspace(info, fx)
			}
		}
	case quickEntryTheme:
		s.rememberLaunched(entry.key)
		s.closeQuick()
		if i, err := strconv.Atoi(entry.actionID); err == nil && s.chooseSetting(keyTheme, i) {
			s.saveSettings(fx)
		}
	case quickEntryLine:
		path := q.catalog.current
		s.closeQuick()
		if f := s.files[path]; f != nil && f.ready() {
			// Go Back returns to where the caret was.
			line := min(entry.line, f.doc.Lines())
			col := compilerColumn(f.lang, f.doc.Line(line-1), entry.col) + 1
			s.openAt(place{path: path, line: line, col: col}, fx)
			s.focus.Select(int(PaneEditor))
		}
	case quickEntryCalc:
		s.closeQuick()
		fx.SetClipboard(entry.result)
		s.notice = "Copied " + entry.result
	case quickEntryText:
		s.closeQuick()
		s.openFindFor(false, entry.result, "", fx)
	case quickEntrySymbol:
		s.acceptQuickSymbol(entry, fx, alternate)
	}
}

// compilerColumn is the byte of line at column col (from 1) as lang's
// compiler counts: Go in bytes, others in characters, a tab as one.
func compilerColumn(lang, line string, col int) int {
	at := 0
	for i := 1; i < col && at < len(line); i++ {
		_, n := utf8.DecodeRuneInString(line[at:])
		if at += n; lang == "go" {
			i += n - 1
		}
	}
	return at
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
	s.follow(path)
}

func (s *State) openSetting(def settingDef, fx flatte.Effects[State]) {
	st := &s.settings
	s.commitField(fx)
	s.closeFontPicker()
	s.cancelFieldPaste(&st.query)
	st.group, st.scroll, st.field = def.group, glide{}, ""
	st.recording, st.control = "", ""
	st.query = flatui.TextField{}
	st.query.InsertText(strings.Join([]string{def.name, def.section, groupTitle(def.group)}, " "))
	s.openSettings(fx)
}

func (s *State) openAgentAction(id string, fx flatte.Effects[State]) {
	s.setTool(toolAgents, true)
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
	case q.wheel(m, len(q.entries), q.rows()):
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
	} else if q.compared != "" {
		in.Placeholder = "Compare " + baseName(q.compared) + " with"
	}
	in.W = layout.Grow(1)

	top, end := s.quickSpan(g)
	rows := make([]kit.ListRow, 0, max(end-top, 0)+1)
	var others []string // the files drawn, to tell those of one name apart
	for i := top; i < end; i++ {
		if q.entries[i].kind == quickEntryFile {
			others = append(others, q.entries[i].file.label)
		}
	}
	add := func(i int) {
		row := s.quickEntryRow(i, q.entries[i], i == q.cursor, g)
		row.Group = q.entries[i].group
		if q.entries[i].kind == quickEntryFile {
			row.KeepEnd = keepDiffering(q.entries[i].file.label, others)
		}
		rows = append(rows, row)
	}
	for i := top; i < end; i++ {
		add(i)
	}
	if q.findsText() {
		add(len(q.entries) - 1)
	}
	empty := q.message
	if empty == "" {
		empty = "No matching results"
		if q.places != nil {
			empty = "No matching files"
		}
	}
	pop := kit.Popover{ID: idQuickOpen, Anchor: idQuickAnchor, Width: launcherWidth(frameW, g), Field: in, Rows: rows, Empty: empty, Footer: q.footer(g)}
	if g { // the title bar's search field opens into it: one surface, the query where the field was
		pop.Anchor, pop.Over, pop.FieldIcon = idGoToFile, true, layout.IconSearch
	}
	return pop.Layout()
}

// footer is the launcher's hint: the prefixes before anything is typed,
// then what Enter (and ⌘Enter, Tab) do on the selected row.
// A terminal has no ⌘ to send.
func (q *quickOpen) footer(cmd bool) string {
	if q.filesOnly() {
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
		hint = "↩ open"
		if cmd {
			hint += "     ⌘↩ open to the side"
		}
	case quickEntrySymbol:
		hint = "↩ go to definition"
		if entry.projectSymbol && cmd {
			hint += "     ⌘↩ open to the side"
		}
	case quickEntryCommand:
		hint = "↩ run"
	case quickEntrySetting:
		hint = "↩ show in Settings"
		if entry.flips {
			hint = "↩ turn " + map[bool]string{true: "off", false: "on"}[entry.on]
			if cmd {
				hint += "     ⌘↩ show in Settings"
			}
		}
	case quickEntryAction:
		hint = "↩ " + strings.ToLower(strings.Fields(entry.label)[0]) + " session"
	case quickEntryTerminal:
		hint = "↩ show terminal"
	case quickEntryBranch:
		hint = "↩ switch to branch"
	case quickEntryTheme:
		hint = "↩ switch theme"
	case quickEntryWorkspace:
		hint = "↩ open workspace"
	case quickEntryLine:
		hint = "↩ go to line"
	case quickEntryCalc:
		hint = "↩ copy result"
	case quickEntryText:
		hint = "↩ open Find in Files"
	}
	if q.entries[0].group != q.entries[len(q.entries)-1].group {
		hint += "     ⇥ next section"
	}
	return hint
}

func (s *State) quickEntryRow(i int, entry quickEntry, selected, g bool) kit.ListRow {
	if entry.kind == quickEntryFile {
		return s.quickRow(i, entry.file, selected, g)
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

// launcherWidth is the launcher's width: a picker's, or half the frame when
// that is more, up to a line as long as is read at a glance: its rows are
// names with their paths.
func launcherWidth(frameW int, g bool) layout.Size {
	return panelWidth(frameW, g, min(max(quickWidth, frameW/2), launcherWidest), max(quickPoints, launcherPoints))
}

// pickerWidth is the width of a finder-style panel (quick open, the
// language and symbol pickers): quickWidth columns, less in a narrow
// frame, and at most quickPoints in a window.
func pickerWidth(frameW int, g bool) layout.Size {
	return panelWidth(frameW, g, quickWidth, quickPoints)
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
func (s *State) quickRow(i int, h quickHit, selected, g bool) kit.ListRow {
	dir, name := parentPath(h.label), baseName(h.label)
	nameStyle, dirStyle := body, subtle
	if h.ignored {
		nameStyle, dirStyle = ignoredStyle(), ignoredStyle()
	}
	hl := matchStyle()
	nameStart := len([]rune(h.label)) - len([]rune(name))
	runs := highlightRuns(name, nameStart, h.pos, nameStyle, hl)
	if h.name != "" && h.name != name {
		// Its folder leads, as plain text; the name's own runs keep their matched letters accented.
		runs = append([]layout.Run{{Text: strings.TrimSuffix(h.name, name), Style: nameStyle}}, runs...)
		dir = strings.TrimSuffix(strings.TrimSuffix(dir, strings.TrimSuffix(h.name, "/"+name)), "/") // the rest of it
	}
	if filepath.IsAbs(dir) && len(h.pos) == 0 {
		dir = s.tildePath(dir)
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
		r.Icon, r.IconColor = fileIcon(h.label), s.fileIconColor(h.label)
	}
	return r
}

// keepDiffering is how many bytes at the end of path's folder a row too
// narrow for it keeps: from the folder that sets it apart from the other
// paths of its name, or its last one.
func keepDiffering(path string, others []string) int {
	dir, name := parentPath(path), baseName(path)
	if dir == "" {
		return 0
	}
	parts, same := strings.Split(dir, "/"), 0
	for _, other := range others {
		if other == path || baseName(other) != name {
			continue
		}
		folders := strings.Split(parentPath(other), "/")
		n := 0
		for n < len(parts)-1 && n < len(folders) && parts[len(parts)-1-n] == folders[len(folders)-1-n] {
			n++
		}
		same = max(same, n)
	}
	keep := strings.Join(parts[len(parts)-1-same:], "/")
	if len(keep) < len(dir) {
		return len(keep) + 1 // and the slash before it
	}
	return len(keep)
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
