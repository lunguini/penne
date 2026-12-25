package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lint"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
)

// Keys of the settings in this file.
const (
	keyMode          = "appearance.mode"
	keyZmx           = "terminal.zmx"
	keyTermConfirm   = "terminal.closeConfirm"
	keyShellMarks    = "terminal.shellIntegration"
	keyTabWidth      = "editor.tabWidth"
	keyLineNumbers   = "editor.lineNumbers"
	keyFoldArrows    = "editor.foldArrows"
	keyLineHighlight = "editor.lineHighlight"
	keyCursor        = "editor.cursor"
	keyCursorBlink   = "editor.cursorBlink"
	keyTrimSpace     = "editor.trimTrailingWhitespace"
	keyFinalNewline  = "editor.finalNewline"
	keyAutoSave      = "editor.autoSave"
	keyDiskChanges   = "editor.diskChanges"
	keySuggest       = "editor.suggest"
	keySuggestAccept = "editor.suggestAccept"
	keyInlayHints    = "editor.inlayHints"
	keyBreadcrumbs   = "editor.breadcrumbs"
	keyStickyScroll  = "editor.stickyScroll"
	keyAutoClose     = "editor.autoClose"
	keySmartIndent   = "editor.smartIndent"
	keyIndentGuides  = "editor.indentGuides"
	keyTagRename     = "editor.tagRename"
	keyProjectStyle  = "editor.projectStyle"
	keyFormatOnSave  = "editor.formatOnSave" // and + ":" + a language: its own choice
	keyShowIgnored   = "files.showIgnored"
	keyGitColors     = "files.gitColors"
	keyFileIcons     = "files.icons"
	keyFollowOpened  = "files.followOpened"
	keyJoinFolders   = "files.joinFolders"
	keyLineBlame     = "files.lineBlame"
	keyHidePattern   = "files.hide"    // a pattern's Remove: key:index
	keyHideAdd       = "files.hideAdd" // the pattern to add
	addSuffix        = ".add"          // a field's Add button: key + suffix
	keyTermCursor    = "terminal.cursor"
	keyTermBlink     = "terminal.cursorBlink"
	keyBell          = "terminal.bell"
	keyStartIn       = "terminal.startIn"
	keyMarkdownFont  = "editor.markdownFont"
	keyPreviewRename = "editor.previewRename"
	keyUpdateImports = "files.updateImports"
	keyHoverDocs     = "editor.hoverDocs"
	keyNameMarks     = "editor.nameMarks"
	keySwatches      = "editor.swatches"
	keyLinterPrefix  = "linters." // + a linter's name
)

// The choices of the settings in this file, in order; the first of each
// is the default and saves nothing.
var (
	modeOptions          = []appearanceOption{{"Match System", ""}, {"Light", config.ModeLight}, {"Dark", config.ModeDark}}
	cursorOptions        = []appearanceOption{{"Bar", ""}, {"Block", config.CursorBlock}, {"Underline", config.CursorUnderline}}
	diskChangeOptions    = []appearanceOption{{"Ask", ""}, {"Follow the Disk", config.DiskChangesFollow}}
	autoSaveOptions      = []appearanceOption{{"Off", ""}, {"After a Delay", config.AutoSaveDelay}, {"On Focus Change", config.AutoSaveFocus}}
	bellOptions          = []appearanceOption{{"None", ""}, {"Flash", config.BellVisual}, {"Sound", config.BellSound}}
	fileIconOptions      = []appearanceOption{{"Color", ""}, {"Plain", config.IconsPlain}}
	startInOptions       = []appearanceOption{{"Project", ""}, {"File's Folder", config.StartFileFolder}, {"Home", config.StartHome}}
	suggestOptions       = []appearanceOption{{"As You Type", ""}, {"When Asked", config.SuggestAsked}}
	acceptOptions        = []appearanceOption{{"Tab or Enter", ""}, {"Tab", config.SuggestAcceptTab}}
	inlayOptions         = []appearanceOption{{"All", ""}, {"Types", config.InlayTypes}, {"Parameter Names", config.InlayParameters}, {"Off", config.InlayOff}}
	breadcrumbOptions    = []appearanceOption{{"Top", ""}, {"Bottom", config.BreadcrumbsBottom}, {"Off", config.BreadcrumbsOff}}
	foldArrowOptions     = []appearanceOption{{"Always", ""}, {"On Hover", config.FoldArrowsHover}}
	stickyOptions        = []appearanceOption{{"Up to 5 lines", ""}, {"Up to 3 lines", config.StickyThree}, {"Off", config.StickyOff}}
	mdFontOptions        = []appearanceOption{{"UI Font", ""}, {"Code Font", config.MarkdownFontCode}}
	renamePreviewOptions = []appearanceOption{{"Auto (multi-file)", ""}, {"Always", config.RenamePreviewAlways}, {"Never", config.RenamePreviewNever}}
	importOptions        = []appearanceOption{{"Ask", ""}, {"Always", config.UpdateImportsAlways}, {"Never", config.UpdateImportsNever}}
	lintOptions          = []appearanceOption{{"Off", ""}, {"On Save", config.LintOnSave}, {"When Asked", config.LintAsked}}
	tabWidthOptions      = []int{2, 4, 8}
)

// choiceOf is choice key's control (choiceLabels): its options side by
// side, its value selected (none for a value only the file has), or a
// pop-up button where they do not fit. An open choice is drawn from its
// Select, keeping its highlight and menu state.
func (s *State) choiceOf(key string) layout.Node {
	st := &s.settings
	labels, selected, _ := s.choiceLabels(key)
	seg := kit.Segmented{ID: setPrefix + key, Options: labels, Selected: selected, Focused: s.settingsFocused(setPrefix + key)}
	if st.control == key && st.choice.IsOpen() {
		return st.choice.LayoutSegmented(seg)
	}
	var sel flatui.Select
	syncChoice(&sel, labels, selected)
	return sel.LayoutSegmented(seg)
}

// choiceLabels is choice key's options as its control shows them and the
// one set (-1: a value only the file has); ok is false for a key that is
// no choice. The control (choiceOf) and its keys and clicks (choiceEvent)
// read it.
func (s *State) choiceLabels(key string) (labels []string, selected int, ok bool) {
	c := &s.settings.cfg
	if lang, ok := strings.CutPrefix(key, keyServerChoice); ok {
		options := lsp.ServerOptions(lang)
		for _, o := range options {
			labels = append(labels, o.Label)
		}
		return labels, slices.IndexFunc(options, func(o lsp.ServerOption) bool { return o.ID == s.serverChoice(lang) }), len(options) > 0
	}
	if lang, ok := strings.CutPrefix(key, keyFormatter); ok {
		options := formatterOptions(lang)
		for _, o := range options {
			labels = append(labels, o.Label)
		}
		return labels, slices.IndexFunc(options, func(o lsp.ServerOption) bool { return o.ID == c.Formatters[lang] }), len(options) > 0
	}
	switch key {
	case keyTermSpacing:
		for _, o := range lineSpacingOptions {
			labels = append(labels, strconv.FormatFloat(o, 'f', 1, 64))
		}
		return labels, slices.Index(lineSpacingOptions, c.Terminal.Spacing()), true
	case keyScrollback:
		for _, o := range scrollbackOptions {
			labels = append(labels, groupDigits(o))
		}
		return labels, slices.Index(scrollbackOptions, c.Terminal.ScrollbackLines()), true
	case keyTabWidth:
		for _, o := range tabWidthOptions {
			labels = append(labels, strconv.Itoa(o))
		}
		return labels, slices.Index(tabWidthOptions, c.Editor.Tabs()), true
	}
	cur, opts := s.optionChoice(key)
	if cur == nil {
		return nil, 0, false
	}
	for _, o := range opts {
		labels = append(labels, o.label)
	}
	return labels, optionIndex(key, *cur, opts), true
}

// segmentedOf is a choice's control: its options' labels, selected the
// one at selected (-1: none).
func segmentedOf(id string, selected int, opts []appearanceOption) kit.Segmented {
	seg := kit.Segmented{ID: id, Selected: selected}
	for _, o := range opts {
		seg.Options = append(seg.Options, o.label)
	}
	return seg
}

// optionIndex is cur's option of choice key: -1 for a value only the file
// has, except Density's, which the window draws as Regular.
func optionIndex(key, cur string, opts []appearanceOption) int {
	if i := slices.IndexFunc(opts, func(o appearanceOption) bool { return o.value == cur }); i >= 0 || key != keyDensity {
		return i
	}
	return slices.IndexFunc(opts, func(o appearanceOption) bool { return o.value == "" })
}

// optionChoice is where choice key of this file keeps its value, and its
// options (nil for another key): the one table its control, its popup's
// keys and its clicks read.
func (s *State) optionChoice(key string) (*string, []appearanceOption) {
	c := &s.settings.cfg
	switch key {
	case keyMode:
		return &c.Appearance.Mode, modeOptions
	case keyDensity:
		return &c.Appearance.Density, densityOptions
	case keyCursor:
		return &c.Editor.Cursor, cursorOptions
	case keyAutoSave:
		return &c.Editor.AutoSave, autoSaveOptions
	case keyDiskChanges:
		return &c.Editor.DiskChanges, diskChangeOptions
	case keySuggest:
		return &c.Editor.Suggest, suggestOptions
	case keySuggestAccept:
		return &c.Editor.SuggestAccept, acceptOptions
	case keyInlayHints:
		return &c.Editor.InlayHints, inlayOptions
	case keyBreadcrumbs:
		return &c.Editor.Breadcrumbs, breadcrumbOptions
	case keyFoldArrows:
		return &c.Editor.FoldArrows, foldArrowOptions
	case keyStickyScroll:
		return &c.Editor.StickyScroll, stickyOptions
	case keyTermCursor:
		return &c.Terminal.Cursor, cursorOptions
	case keyBell:
		return &c.Terminal.Bell, bellOptions
	case keyFileIcons:
		return &c.Files.Icons, fileIconOptions
	case keyStartIn:
		return &c.Terminal.StartIn, startInOptions
	case keyMarkdownFont:
		return &c.Editor.MarkdownFont, mdFontOptions
	case keyPreviewRename:
		return &c.Editor.PreviewRename, renamePreviewOptions
	case keyUpdateImports:
		return &c.Files.UpdateImports, importOptions
	}
	if name, ok := strings.CutPrefix(key, keyLinterPrefix); ok && s.lintMode(name) != nil {
		return s.lintMode(name), lintOptions
	}
	return nil, nil
}

// optionValue is option (an index, as kit.Segmented IDs carry it) of
// opts; ok is false for none.
func optionValue(option string, opts []appearanceOption) (string, bool) {
	i, err := strconv.Atoi(option)
	if err != nil || i < 0 || i >= len(opts) {
		return "", false
	}
	return opts[i].value, true
}

func switchOf(key string, on bool) layout.Node {
	return layout.Toggle{NodeBase: layout.NodeBase{ID: setPrefix + key}, Kind: layout.ToggleSwitch, Checked: on}
}

// moreSettings are the settings of this file, as settingDefs: lead go
// before the page's others (the top of their groups), rest after.
func (s *State) moreSettings() (lead, rest []settingDef) {
	st := &s.settings
	a, e, tm, fc := &st.cfg.Appearance, &st.cfg.Editor, &st.cfg.Terminal, &st.cfg.Files
	lead = []settingDef{
		{key: keyMode, group: "appearance", section: "Window", name: "Appearance", also: "light dark match system window",
			control: func() layout.Node { return s.choiceOf(keyMode) }, changed: a.Mode != "", reset: func() { a.Mode = "" }},
	}
	tabs := func() layout.Node { return s.choiceOf(keyTabWidth) }
	rest = []settingDef{
		{key: keyTabWidth, group: "editor", section: "Editing", name: "Tab width", about: "How many columns a tab takes, and Insert spaces for Tab inserts, where .editorconfig does not say.",
			control: tabs, changed: e.Tabs() != config.DefaultTabWidth, reset: func() { e.TabWidth = 0; s.tabsChanged() }},
		{key: keyProjectStyle, group: "editor", section: "Editing", name: "Indent as the file and .editorconfig say", also: "tabs spaces indentation size detect prettier", about: "A level is what the file's own lines have, else what its project says; Tab width and Insert spaces for Tab are for the rest. A save trims and ends a file as .editorconfig says.",
			control: func() layout.Node { return switchOf(keyProjectStyle, !e.NoProjectStyle) }, changed: e.NoProjectStyle, reset: func() { e.NoProjectStyle = false; s.tabsChanged() }},
		{key: keyMarkdownFont, group: "editor", section: "Font", name: "Markdown font", about: "The type live Markdown's text is set in: the interface's proportional font, or the code font (window). Code stays in the code font.",
			control: func() layout.Node { return s.choiceOf(keyMarkdownFont) }, changed: e.MarkdownFont != "", reset: func() { e.MarkdownFont = ""; s.wrapChanged() }},
		{key: keyLineNumbers, group: "editor", section: "Display", name: "Line numbers", about: "Each line's number in the gutter beside the code.",
			control: func() layout.Node { return switchOf(keyLineNumbers, !e.HideLineNumbers) }, changed: e.HideLineNumbers, reset: func() { e.HideLineNumbers = false }},
		{key: keyFoldArrows, group: "editor", section: "Display", name: "Fold arrows", also: "collapse expand code folding chevron", about: "The gutter's arrows beside code that folds. A folded part always shows its own.",
			control: func() layout.Node { return s.choiceOf(keyFoldArrows) }, changed: e.FoldArrows != "", reset: func() { e.FoldArrows = "" }},
		{key: keyLineHighlight, group: "editor", section: "Display", name: "Highlight current line", about: "Shade the line the cursor is on.",
			control: func() layout.Node { return switchOf(keyLineHighlight, !e.NoLineHighlight) }, changed: e.NoLineHighlight, reset: func() { e.NoLineHighlight = false }},
		{key: keyCursor, group: "editor", section: "Display", name: "Cursor style", about: "The text cursor's shape.",
			control: func() layout.Node { return s.choiceOf(keyCursor) }, changed: e.Cursor != "", reset: func() { e.Cursor = "" }},
		{key: keyCursorBlink, group: "editor", section: "Display", name: "Blinking cursor", about: "The text cursor blinks (window).",
			control: func() layout.Node { return switchOf(keyCursorBlink, !e.SteadyCursor) }, changed: e.SteadyCursor, reset: func() { e.SteadyCursor = false }},
		{key: keyIndentGuides, group: "editor", section: "Display", name: "Indent guides", about: "Thin vertical lines at each indent level of code; the block the caret is in has the stronger one. Off for large files and with Soft wrap.",
			control: func() layout.Node { return switchOf(keyIndentGuides, !e.NoIndentGuides) }, changed: e.NoIndentGuides, reset: func() { e.NoIndentGuides = false }},
		{key: keyAutoClose, group: "editor", section: "Editing", name: "Close brackets, quotes and tags", about: "Typing ( [ { or a quote adds its closer after the caret; typing the closer goes over it, and Backspace between an empty pair takes both. The > of a start tag adds its end tag, and </ ends the open one.",
			control: func() layout.Node { return switchOf(keyAutoClose, !e.NoAutoClose) }, changed: e.NoAutoClose, reset: func() { e.NoAutoClose = false }},
		{key: keyTagRename, group: "editor", section: "Editing", name: "Change an end tag with its start tag", also: "rename html jsx vue simultaneous linked", about: "Typing in a start tag's name writes the same in its end tag.",
			control: func() layout.Node { return switchOf(keyTagRename, !e.NoTagRename) }, changed: e.NoTagRename, reset: func() { e.NoTagRename = false }},
		{key: keySmartIndent, group: "editor", section: "Editing", name: "Indent by the code", about: "Enter indents after an opening bracket or tag (or a colon, in Python), a closing bracket goes back to its opener's indent, and pasted code takes the indent of where it lands.",
			control: func() layout.Node { return switchOf(keySmartIndent, !e.NoSmartIndent) }, changed: e.NoSmartIndent, reset: func() { e.NoSmartIndent = false }},
		{key: keyInlayHints, group: "editor", section: "Display", name: "Inlay hints", about: "What the language server notes in the code without it being part of it: variables' types, arguments' parameter names.",
			control: func() layout.Node { return s.choiceOf(keyInlayHints) }, changed: e.InlayHints != "", reset: func() { e.InlayHints = "" }},
		{key: keyNameMarks, group: "editor", section: "Display", name: "Mark the name at the caret", also: "highlight usages occurrences", about: "Where the file uses it, as its language server says.",
			control: func() layout.Node { return switchOf(keyNameMarks, !e.NoNameMarks) }, changed: e.NoNameMarks, reset: func() { e.NoNameMarks = false }},
		{key: keySwatches, group: "editor", section: "Display", name: "Color swatches", also: "css picker decorators", about: "Before each color a style names. A click on one writes it another way.",
			control: func() layout.Node { return switchOf(keySwatches, !e.NoSwatches) }, changed: e.NoSwatches, reset: func() { e.NoSwatches = false }},
		{key: keyHoverDocs, group: "editor", section: "Display", name: "Documentation on hover", also: "tooltip quick info type", about: "Resting the pointer on a name shows its type and documentation. Its problems show either way.",
			control: func() layout.Node { return switchOf(keyHoverDocs, !e.NoHoverDocs) }, changed: e.NoHoverDocs, reset: func() { e.NoHoverDocs = false }},
		{key: keyBreadcrumbs, group: "editor", section: "Display", name: "Breadcrumbs", about: "A bar with the file's folders and name and the definitions around the caret; each part lists its siblings to jump to.",
			control: func() layout.Node { return s.choiceOf(keyBreadcrumbs) }, changed: e.Breadcrumbs != "", reset: func() { e.Breadcrumbs = "" }},
		{key: keyStickyScroll, group: "editor", section: "Display", name: "Sticky scroll", about: "The headers of the functions and types around the top of scrolled code stay pinned there; click one to go to it. Off for large files and live Markdown.",
			control: func() layout.Node { return s.choiceOf(keyStickyScroll) }, changed: e.StickyScroll != "", reset: func() { e.StickyScroll = "" }},
		{key: keyPreviewRename, group: "editor", section: "Refactoring", name: "Preview rename changes", about: "Review edits before applying: automatically for changes in other files, always, or never. One that leaves the old name in some files always shows.",
			control: func() layout.Node { return s.choiceOf(keyPreviewRename) }, changed: e.PreviewRename != "", reset: func() { e.PreviewRename = "" }},
		{key: keyTrimSpace, group: "editor", section: "Saving", name: "Trim trailing whitespace", about: "Remove spaces and tabs at the ends of lines when a file is saved, but not as you type. .editorconfig goes first.",
			control: func() layout.Node { return switchOf(keyTrimSpace, e.TrimTrailingWhitespace) }, changed: e.TrimTrailingWhitespace, reset: func() { e.TrimTrailingWhitespace = false }},
		{key: keyFinalNewline, group: "editor", section: "Saving", name: "Insert final newline", about: "End a file with a line break when it is saved, but not as you type. .editorconfig goes first.",
			control: func() layout.Node { return switchOf(keyFinalNewline, e.FinalNewline) }, changed: e.FinalNewline, reset: func() { e.FinalNewline = false }},
		{key: keyFormatOnSave, group: "editor", section: "Saving", name: "Format on save", about: "Format a file with its language server just before it is written (and organize a Go file's imports). Saved as it is when the server is slow or cannot. Each language can differ (Languages).",
			control: func() layout.Node { return switchOf(keyFormatOnSave, e.FormatOnSave) }, changed: e.FormatOnSave, reset: func() { e.FormatOnSave = false }},
		{key: keyAutoSave, group: "editor", section: "Saving", name: "Auto save", about: "Save edited files a second after typing stops, or when the editor or window loses focus.",
			control: func() layout.Node { return s.choiceOf(keyAutoSave) }, changed: e.AutoSave != "", reset: func() { e.AutoSave = ""; s.stopAutoSave() }},
		{key: keyDiskChanges, group: "editor", section: "Saving", name: "When a file changes on disk", about: "Ask which version to show, or follow the disk (Undo brings the earlier version back). A file with unsaved edits always asks.", also: "reload external changes agent",
			control: func() layout.Node { return s.choiceOf(keyDiskChanges) }, changed: e.DiskChanges != "", reset: func() { e.DiskChanges = "" }},
		{key: keySuggest, group: "editor", section: "Suggestions", name: "Show suggestions", about: "Open the list of completions as you type a word, or only when asked (" + s.chord(mSuggest) + ").",
			control: func() layout.Node { return s.choiceOf(keySuggest) }, changed: e.Suggest != "", reset: func() { e.Suggest = "" }},
		{key: keySuggestAccept, group: "editor", section: "Suggestions", name: "Accept a suggestion with", about: "Tab or Enter, or Tab alone (Enter then starts a new line).",
			control: func() layout.Node { return s.choiceOf(keySuggestAccept) }, changed: e.SuggestAccept != "", reset: func() { e.SuggestAccept = "" }},
		{key: keyFileIcons, group: "files", section: "Shown", name: "File icons", also: "colour color kind tree tabs", about: "A color for each kind of file, or one for all.",
			control: func() layout.Node { return s.choiceOf(keyFileIcons) }, changed: fc.Icons != "", reset: func() { fc.Icons = "" }},
		{key: keyFollowOpened, group: "files", section: "Shown", name: "Follow the open file", also: "autoscroll reveal select opened tree", about: "Files goes to the file shown in the editor.",
			control: func() layout.Node { return switchOf(keyFollowOpened, !fc.NoFollow) }, changed: fc.NoFollow, reset: func() { fc.NoFollow = false }},
		{key: keyJoinFolders, group: "files", section: "Shown", name: "Join single folders", also: "compact middle packages tree", about: "Folders that hold only one folder share a row: api/v1/handlers.",
			control: func() layout.Node { return switchOf(keyJoinFolders, !fc.NoJoinFolders) }, changed: fc.NoJoinFolders, reset: func() { fc.NoJoinFolders = false; s.rebuildTree() }},
		{key: keyShowIgnored, group: "files", section: "Shown", name: "Show gitignored files", about: "Files and folders gitignore rules exclude, dimmed.",
			control: func() layout.Node { return switchOf(keyShowIgnored, !fc.HideIgnored) }, changed: fc.HideIgnored, reset: func() { fc.HideIgnored = false; s.rebuildTree() }},
	}
	for _, l := range lint.Linters {
		key, mode := keyLinterPrefix+l.Name, s.lintMode(l.Name)
		rest = append(rest, settingDef{key: key, group: "languages", section: "Linters", name: l.Name,
			about:   "Run " + l.Name + " over the project and list what it finds in Problems and the code: after a " + strings.Join(l.Languages, ", ") + " file is saved, or when asked. Install it with " + l.Install + ".",
			also:    "lint problems " + strings.Join(l.Languages, " "),
			control: func() layout.Node { return s.choiceOf(key) }, changed: *mode != "", reset: func() { *mode = "" }})
	}
	for i, p := range fc.Hide {
		remove := layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + keyHidePattern + ":" + strconv.Itoa(i)}, Label: "Remove"}
		rest = append(rest, settingDef{key: keyHidePattern + ":" + strconv.Itoa(i), group: "files", section: "Hidden",
			name: "Hide " + p, about: "Names matching it, or paths ending in it.", control: func() layout.Node { return remove }})
	}
	add := s.settings.hideAdd.Layout(setPrefix+keyHideAdd, st.field == keyHideAdd && s.focused() == PaneEditor)
	add.Placeholder, add.W = "*.log", layout.Fixed(16)
	rest = append(rest,
		settingDef{key: keyHideAdd, group: "files", section: "Hidden", name: "Hide files and folders",
			about:   "A name pattern, like *.log or .DS_Store, or a path's end, like build/out.",
			control: func() layout.Node { return settingInputAction(add, keyHideAdd, addSuffix, "Add") }},
		settingDef{key: keyUpdateImports, group: "files", section: "Refactoring", name: "Update imports when files move", about: "A file or folder renamed or moved in Files: show the imports that change and ask, change them at once, or leave them.", also: "rename refactor path",
			control: func() layout.Node { return s.choiceOf(keyUpdateImports) }, changed: fc.UpdateImports != "", reset: func() { fc.UpdateImports = "" }},
		settingDef{key: keyGitColors, group: "files", section: "Git", name: "Git status colors", about: "Changed files' names in their change's color. Off: the letter after a name still says it.",
			control: func() layout.Node { return switchOf(keyGitColors, !fc.NoGitColors) }, changed: fc.NoGitColors, reset: func() { fc.NoGitColors = false }},
		settingDef{key: keyLineBlame, group: "files", section: "Git", name: "Current line blame", about: "The caret's line ends with who changed it last, when, and the commit's subject.",
			control: func() layout.Node { return switchOf(keyLineBlame, fc.LineBlame) }, changed: fc.LineBlame, reset: func() { fc.LineBlame = false }},
		settingDef{key: keyTermCursor, group: "terminal", section: "Cursor", name: "Cursor style", about: "The terminal cursor's shape.",
			control: func() layout.Node { return s.choiceOf(keyTermCursor) }, changed: tm.Cursor != "", reset: func() { tm.Cursor = "" }},
		settingDef{key: keyTermBlink, group: "terminal", section: "Cursor", name: "Blinking cursor", about: "The terminal cursor blinks (window).",
			control: func() layout.Node { return switchOf(keyTermBlink, !tm.SteadyCursor) }, changed: tm.SteadyCursor, reset: func() { tm.SteadyCursor = false }},
		settingDef{key: keyStartIn, group: "terminal", section: "Shell", name: "Start in", about: "The folder Terminal ▸ New Terminal starts in: the project's, the shown file's, or your home folder.",
			control: func() layout.Node { return s.choiceOf(keyStartIn) }, changed: tm.StartIn != "", reset: func() { tm.StartIn = "" }},
		settingDef{key: keyZmx, group: "terminal", section: "Shell", name: "Keep shells running with zmx",
			about:   "Each terminal is a zmx session: it outlasts Penne, comes back on relaunch, and any terminal can attach to it (zmx attach). New terminals only; needs zmx installed.",
			control: func() layout.Node { return switchOf(keyZmx, !tm.NoZmx) }, changed: tm.NoZmx, reset: func() { tm.NoZmx = false }},
		settingDef{key: keyTermConfirm, group: "terminal", section: "Shell", name: "Ask before closing a terminal",
			about:   "Closing a terminal by hand deletes its shell history; ask first. Quitting Penne keeps terminals either way.",
			control: func() layout.Node { return switchOf(keyTermConfirm, !tm.NoCloseConfirm) }, changed: tm.NoCloseConfirm, reset: func() { tm.NoCloseConfirm = false }},
		settingDef{key: keyShellMarks, group: "terminal", section: "Shell", name: "Shell integration",
			about:   "zsh, bash and fish mark each prompt and command's status, for going between commands and selecting a command's output. Your own startup files still run, unchanged. New terminals only.",
			control: func() layout.Node { return switchOf(keyShellMarks, !tm.NoShellIntegration) }, changed: tm.NoShellIntegration, reset: func() { tm.NoShellIntegration = false }},
		settingDef{key: keyBell, group: "terminal", section: "Shell", name: "Bell", about: "What a program's bell does: nothing, flash its terminal, or play the alert sound.",
			control: func() layout.Node { return s.choiceOf(keyBell) }, changed: tm.Bell != "", reset: func() { tm.Bell = "" }},
	)
	return lead, append(rest, s.shortcutSettings()...)
}

// moreSettingClick handles a press on one of this file's controls (key,
// and a choice's option); it reports whether a setting changed.
func (s *State) moreSettingClick(key, option string, fx flatte.Effects[State]) bool {
	st := &s.settings
	c := &st.cfg
	if dst, opts := s.optionChoice(key); dst != nil {
		v, ok := optionValue(option, opts)
		if !ok {
			return false
		}
		*dst = v
		if key == keyAutoSave && v != config.AutoSaveDelay {
			s.stopAutoSave()
		}
		if key == keyMarkdownFont { // a live tab wraps, or not, by it
			s.wrapChanged()
		}
		return true
	}
	switch key {
	case keyFormatOnSave: // a language's own choice (the key's option)
		s.flipFormatLanguage(option)
	case keyTabWidth:
		i, err := strconv.Atoi(option)
		if err != nil || i < 0 || i >= len(tabWidthOptions) {
			return false
		}
		c.Editor.TabWidth = tabWidthOptions[i]
		if c.Editor.TabWidth == config.DefaultTabWidth {
			c.Editor.TabWidth = 0
		}
		s.tabsChanged()
	case keyHidePattern:
		i, err := strconv.Atoi(option)
		if err != nil || i < 0 || i >= len(c.Files.Hide) {
			return false
		}
		c.Files.Hide = slices.Delete(slices.Clone(c.Files.Hide), i, i+1)
		s.rebuildTree()
	case keyHideAdd + addSuffix:
		if st.field != keyHideAdd {
			s.commitField(fx) // another field's text first
		}
		st.field = keyHideAdd
		s.commitField(fx) // adds it, and saves
		return false
	case keyServer + "s":
		st.allServers = true
		return false
	case keyServer:
		s.serverAction(option, fx)
		return false
	case keyLanguagesFolder:
		s.languageFolderAction(option, fx)
		return false
	case keyExtEnable, keyExtRemove, keyExtFile, keyExtQuery + addSuffix, keyExtGet, keyExtNotes:
		return s.extensionClick(key, option, fx)
	default:
		return s.keymapClick(key, option, fx)
	}
	return true
}

// formatSettings are the Languages group's Format on save rows, one switch
// for each language a built-in server serves.
func (s *State) formatSettings() (rows []settingDef) {
	e := &s.settings.cfg.Editor
	for _, lang := range lsp.Languages() {
		key := keyFormatOnSave + ":" + lang
		_, own := e.FormatOnSaveLanguages[lang]
		rows = append(rows, settingDef{key: key, group: "languages", section: "Format on save", name: syntax.DisplayName(lang),
			about:   "Format " + syntax.DisplayName(lang) + " files with their language server when they are saved: on or off whatever Editor ▸ Format on save says.",
			also:    "format save " + lang,
			control: func() layout.Node { return switchOf(key, e.FormatsOnSave(lang)) },
			changed: own, reset: func() { delete(e.FormatOnSaveLanguages, lang) }})
	}
	return rows
}

// flipFormatLanguage turns Format on save on or off for language alone; a
// choice that is the setting's own is no choice, so it is dropped.
func (s *State) flipFormatLanguage(language string) {
	e := &s.settings.cfg.Editor
	if _, known := lsp.ConfigFor(language); !known {
		return
	}
	want := !e.FormatsOnSave(language)
	if want == e.FormatOnSave {
		delete(e.FormatOnSaveLanguages, language)
		return
	}
	if e.FormatOnSaveLanguages == nil {
		e.FormatOnSaveLanguages = map[string]bool{}
	}
	e.FormatOnSaveLanguages[language] = want
}

// addHidePattern hides what pattern p matches in the files pane; it
// reports whether p was added (a new pattern path.Match can read).
func (s *State) addHidePattern(p string) bool {
	p = strings.Trim(strings.TrimSpace(p), "/")
	fc := &s.settings.cfg.Files
	if !validPattern(p) {
		if p != "" {
			s.notice = "Not a pattern: " + p
		}
		return false
	}
	if slices.Contains(fc.Hide, p) {
		return false
	}
	fc.Hide = append(slices.Clone(fc.Hide), p)
	s.rebuildTree()
	return true
}
