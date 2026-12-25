package app

import (
	"iter"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/workspace"
)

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

// quickFiles is what the files of the launcher and of the symbol index are
// listed from: snapshots taken on the loop, listed off it, as the list is as
// long as the project is large.
type quickFiles struct {
	sections []quickSection
	tree     treeFindSnapshot
	unread   map[string]bool     // the tree's folders not read yet
	index    map[string][]string // the file index's
	hide     []string
	recent   []string // the files opened lately that are not hidden
	open     map[string]bool
}

// quickSection is a tree of files: the workspace's (path rootID) or an added folder's.
type quickSection struct{ path, name string }

func (s *State) quickFiles() quickFiles {
	q := quickFiles{
		sections: []quickSection{{rootID, baseName(s.rootAbs())}}, tree: s.treeFindData, unread: s.pending, // replaced, not changed, by the next scan
		index: maps.Clone(s.index.files), hide: slices.Clone(s.settings.cfg.Files.Hide), open: map[string]bool{},
	}
	for _, f := range s.folders {
		q.sections = append(q.sections, quickSection{f.path, f.name})
	}
	for _, p := range s.recent {
		if !s.hiddenEntry(workspace.Entry{Path: p, Ignored: s.ignored[p]}) {
			q.recent = append(q.recent, p)
		}
	}
	for _, pane := range s.panes {
		for _, tab := range pane.tabs {
			if tab.terminal == nil && tab.path != "" && !isPage(tab.path) {
				q.open[tab.path] = true
			}
		}
	}
	return q
}

// sectionOf is the added folder p is in (nil: the workspace's file, or one
// of no tree).
func (q quickFiles) sectionOf(p string) *quickSection {
	for i, sec := range q.sections[1:] {
		if p == sec.path || strings.HasPrefix(p, sec.path+"/") {
			return &q.sections[i+1]
		}
	}
	return nil
}

// each is every file in the scanned tree: recently opened ones first (most
// recent first), then the rest in tree order, each tree's followed by the
// file index's of its folders not read yet. Files under ignored folders that
// were never expanded are not known yet, so they are not listed.
func (q quickFiles) each() iter.Seq[quickCandidate] {
	return func(yield func(quickCandidate) bool) {
		seen := map[string]bool{}
		add := func(p string, ignored, recent bool) bool {
			path, label := p, p
			if sec := q.sectionOf(p); sec != nil {
				label = sec.name + ": " + strings.TrimPrefix(p, sec.path+"/")
				path = filepath.Clean(p)
			} else if len(q.sections) > 1 && !filepath.IsAbs(p) {
				label = q.sections[0].name + ": " + p // every result names its folder once there are several
			}
			if seen[path] {
				return true
			}
			seen[path] = true
			return yield(quickCandidate{path: path, label: label, ignored: ignored, recent: recent, open: q.open[p]})
		}
		for _, p := range q.recent {
			if !add(p, q.tree.ignored[p], true) {
				return
			}
		}
		for i, sec := range q.sections {
			for p := range q.tree.files(i, len(q.sections)) {
				if !add(p, q.tree.ignored[p], false) {
					return
				}
			}
			for p := range unlistedFiles(sec.path, q.index[sec.path], q.hide, q.tree.dirs, q.unread) {
				if !add(p, false, false) {
					return
				}
			}
		}
	}
}

// first are the files an empty query shows, n of them: the project's, then
// gitignored ones. It lists no further than it has to.
func (q quickFiles) first(n int) []quickCandidate {
	var own, ignored []quickCandidate
	for c := range q.each() {
		switch {
		case !c.ignored:
			own = append(own, c)
		case len(ignored) < n:
			ignored = append(ignored, c)
		}
		if len(own) == n {
			return own
		}
	}
	return append(own, ignored...)
}

// all lists every file once, when first called: off the loop.
func (q quickFiles) all() func() []quickCandidate {
	return sync.OnceValue(func() []quickCandidate { return slices.Collect(q.each()) })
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

func quickPathQuery(query string) bool {
	return strings.ContainsAny(query, "/\\") || strings.HasPrefix(query, ".") || strings.HasPrefix(query, "~") || strings.Contains(filepath.Base(query), ".")
}

func rankQuickEntries(candidates []quickCandidate, catalog quickCatalog, input string, places bool) quickRank {
	if places {
		result := quickRank{hits: rankQuick(candidates, input)}
		var revisions []quickAction // what else a file can be compared with
		for _, a := range catalog.actions {
			if a.kind == quickEntryRevision {
				revisions = append(revisions, a)
			}
		}
		if input == "" {
			result.entries = withRevisions(quickEmptyEntries(result.hits, quickCatalog{}), revisions)
			return result
		}
		groups := rankQuickActions(revisions, input, nil)
		files := make([]quickEntry, 0, len(result.hits))
		for _, hit := range result.hits {
			files = append(files, quickFileEntry(hit, "Files"))
		}
		groups = append([][]quickEntry{files}, groups...)
		sort.SliceStable(groups, func(i, j int) bool { return quickGroupScore(groups[i]) > quickGroupScore(groups[j]) })
		for _, group := range groups {
			result.entries = append(result.entries, group...)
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
		groups = append(groups, firstOf(rankQuickSymbols(catalog.symbols(), query, true), quickGroupLimit))
	}
	if quickPathQuery(query) {
		groups = append([][]quickEntry{files}, groups...)
	} else {
		groups = append(groups, files)
		sort.SliceStable(groups, func(i, j int) bool {
			return quickGroupScore(groups[i]) > quickGroupScore(groups[j])
		})
		filesFirst(groups, query)
	}
	for _, group := range groups {
		result.entries = append(result.entries, group...)
	}
	result.entries = append(result.entries, quickTextEntry(catalog, query)...)
	return result
}

// withRevisions puts the first revisions of each group before the files
// that are neither open nor recent.
func withRevisions(files []quickEntry, revisions []quickAction) []quickEntry {
	var list []quickEntry
	n := map[string]int{}
	for _, a := range revisions {
		if n[a.group]++; n[a.group] <= quickGroupLimit {
			list = append(list, quickActionEntry(a, nil, 0))
		}
	}
	at := slices.IndexFunc(files, func(e quickEntry) bool { return e.group == "More files" })
	if at < 0 {
		at = len(files)
	}
	return slices.Insert(files, at, list...)
}

// quickTextEntry is the launcher's way on to the files' text, its last row
// whatever else it found: "Find 'query' in Files" (none in the light
// editor, which has no such search).
func quickTextEntry(catalog quickCatalog, query string) []quickEntry {
	query = strings.TrimSpace(query)
	if query == "" || !slices.ContainsFunc(catalog.commands, func(c quickCommand) bool { return c.id == mFindInFiles }) {
		return nil
	}
	label := "Find “" + query + "” in Files"
	return []quickEntry{{kind: quickEntryText, key: "text", label: label, labelRunes: len([]rune(label)), result: query, icon: layout.IconSearch}}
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
	names := make([]string, len(entries)) // of the files open or left lately, as their tabs say them
	for i, entry := range entries {
		names[i] = entry.file.label
	}
	for i, name := range distinctNames(names) {
		entries[i].file.name = name
	}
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

// filesFirst puts the files before the symbols, whichever scored more, when
// a file's name matches: ⌘P goes to a file. A symbol of just that name
// stays first, unless a file has it too.
func filesFirst(groups [][]quickEntry, query string) {
	files := slices.IndexFunc(groups, func(g []quickEntry) bool { return len(g) > 0 && g[0].kind == quickEntryFile })
	symbols := slices.IndexFunc(groups, func(g []quickEntry) bool { return len(g) > 0 && g[0].kind == quickEntrySymbol })
	if files < 0 || symbols < 0 || symbols > files {
		return
	}
	file, symbol := groups[files][0], groups[symbols][0]
	name := baseName(file.label)
	inName := slices.ContainsFunc(file.pos, func(i int) bool { return i >= len([]rune(file.label))-len([]rune(name)) })
	stem, _, _ := strings.Cut(name, ".")
	if !inName || strings.EqualFold(strings.TrimSpace(symbol.label), query) && !strings.EqualFold(stem, query) {
		return
	}
	group := groups[files]
	copy(groups[symbols+1:files+1], groups[symbols:files])
	groups[symbols] = group
}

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
	suggested := []string{mNewTerm, mNewAgent, mSettings}
	if catalog.cells {
		suggested = append(suggested, mGoToLine, mRecentFiles, mGoBack)
	}
	for _, id := range suggested {
		if e, ok := byKey[quickCommandKey(id)]; ok {
			e.group = "Suggested commands"
			out = append(out, e)
		}
	}
	return out
}

// rankWords ranks texts for query, each hit's score lifted by how often
// and lately its key was used, best first. Commands, settings and places
// to go are phrases, not names: scattered letters are no match
// (fuzzy.Words).
func rankWords(texts, keys []string, query string, launched []string) []fuzzy.Hit {
	var at []int
	var sub []string
	for i, text := range texts {
		if fuzzy.Words(query, text) {
			at, sub = append(at, i), append(sub, text)
		}
	}
	hits := fuzzy.Rank(query, sub, quickLimit)
	for i := range hits {
		hits[i].Index = at[hits[i].Index]
	}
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
	for _, hit := range rankWords(texts, keys, query, launched) {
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
	for _, hit := range rankWords(texts, keys, query, launched) {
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
	for _, hit := range rankWords(texts, keys, query, launched) {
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
	case quickEntryWorkspace:
		return "workspace:" + action.id
	case quickEntryRevision:
		return "revision:" + action.id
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
