// Package config is Penne's settings: what they are, their defaults, and
// the file they live in. Every field's zero value is its default, so a
// missing or partial file is the defaults.
package config

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/lunguini/penne/internal/workspace"
)

// Settings is everything the user can set.
type Settings struct {
	Appearance Appearance `json:"appearance,omitzero"`
	Editor     Editor     `json:"editor,omitzero"`
	Terminal   Terminal   `json:"terminal,omitzero"`
	Agents     Agents     `json:"agents,omitzero"`
	Files      Files      `json:"files,omitzero"`
	Keymap     Keymap     `json:"keymap,omitzero"`
	// LanguageExtensions maps lowercase suffixes to grammar names. For example,
	// ".h": "c"; use "plain" to disable highlighting.
	LanguageExtensions map[string]string `json:"languageExtensions,omitempty"`
	// LanguageServers is the user's language-server table, by language
	// name ("go", "rust", …): the command to run and its arguments, and
	// the settings the server is configured with when it asks for them.
	// An entry replaces the built-in one for that language (lsp.Servers);
	// a language with no entry and no built-in server has none.
	LanguageServers map[string]LanguageServer `json:"languageServers,omitempty"`
	// LanguageServerChoices selects a built-in server option, by language
	// and stable option ID ("python": "pyright-langserver"). An absent choice
	// uses the fresh-setup default, with installed legacy servers kept.
	LanguageServerChoices map[string]string `json:"languageServerChoices,omitempty"`
	// Formatters is the server that formats a language's files where several
	// answer for them, by language: the folder that describes it
	// ("vue": "_eslint"). None is the language's own.
	Formatters map[string]string `json:"formatters,omitempty"`
	// ServersOff are servers (by program) the user turned off: they do not
	// run, installed or not.
	ServersOff []string `json:"serversOff,omitempty"`
	// NoServerDownloads turns Penne's own installs of language servers off:
	// a server must then be on PATH (or set in LanguageServers), and a
	// missing one's install command is offered instead.
	NoServerDownloads bool `json:"noServerDownloads,omitempty"`
	// RemovedServers are servers (by program, "gopls") the user removed
	// from Penne's installs: never downloaded again until installed by hand.
	RemovedServers []string `json:"removedServers,omitempty"`
	// DisabledExtensions are installed extension packs (by id) turned off:
	// kept, but their themes, snippets and language settings unused.
	DisabledExtensions []string `json:"disabledExtensions,omitempty"`
	// Templates are the user's live templates, by language name ("go",
	// "typescript", …), then abbreviation: the body completion inserts when
	// the abbreviation is chosen, in snippet syntax ($1, ${2:default}, $0
	// the caret at the end; a tab in it is one indent level). One replaces
	// the built-in template of its abbreviation.
	Templates map[string]map[string]string `json:"templates,omitempty"`
	// Linters is when each project linter runs.
	Linters Linters `json:"linters,omitzero"`
	// Welcomed is set once the first-launch welcome was dismissed: it
	// shows again only from View ▸ Show Welcome.
	Welcomed bool `json:"welcomed,omitempty"`
}

// Linters is when each project linter runs over the project: LintOnSave
// after a file of its languages is saved, LintAsked only when asked (the
// Problems window's Run Linters), "" never. They are off unless set: a
// whole-project run can take a while.
type Linters struct {
	GolangciLint string `json:"golangci-lint,omitempty"`
	ESLint       string `json:"eslint,omitempty"`
	Ruff         string `json:"ruff,omitempty"`
	ShellCheck   string `json:"shellcheck,omitempty"`
}

// When a linter runs (Linters).
const (
	LintOnSave = "save"
	LintAsked  = "asked"
)

// LanguageServer is how a language's server is launched and configured.
type LanguageServer struct {
	Command  string         `json:"command"`
	Args     []string       `json:"args,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
}

// Keymap is the shortcuts: the preset they come from ("" : Penne's own)
// and, by command id, the chords changed on top of it ("" : none). A
// command's list replaces the preset's; an empty list unbinds it.
type Keymap struct {
	Preset   string              `json:"preset,omitempty"`
	Bindings map[string][]string `json:"bindings,omitempty"`
}

// Appearance is how the window looks.
type Appearance struct {
	// HideSelectionEdge leaves only the selection tint on list and tree rows.
	HideSelectionEdge bool `json:"hideSelectionEdge,omitempty"`

	// Translucency is how much of what is behind the window the sidebars
	// and header show, blurred (macOS): TranslucencyFaint, Subtle, Medium
	// or Strong, or "" (opaque; unknown values read as it).
	Translucency string `json:"translucency,omitempty"`
	// Translucent is the old switch, read as TranslucencyStrong when
	// Translucency is unset; Penne writes Translucency instead.
	Translucent bool `json:"translucent,omitempty"`
	// Density is the spacing and component sizes: DensityCompact,
	// DensityComfortable, or "" (regular; unknown values read as it).
	Density string `json:"density,omitempty"`
	// Theme is a built-in color theme by name (theme.ByName: "solarized",
	// "gruvbox", …; "" and unknown names are Flatte's own).
	Theme string `json:"theme,omitempty"`
	// FontSize is the interface text size in points and CodeFontSize the
	// editor's and terminals' (0: the design's own; kept within
	// MinFontSize..MaxFontSize).
	FontSize     float64 `json:"fontSize,omitempty"`
	CodeFontSize float64 `json:"codeFontSize,omitempty"`
	// Font and CodeFont are font families for the interface and for code
	// ("": the system's).
	Font     string `json:"font,omitempty"`
	CodeFont string `json:"codeFont,omitempty"`
	// TextSize is the old preset (TextSmall, TextLarge), read when FontSize
	// is unset; Penne writes FontSize instead.
	TextSize string `json:"textSize,omitempty"`
	// Mode is ModeLight or ModeDark, or "" to match the system.
	Mode string `json:"mode,omitempty"`
}

// The text sizes a person can choose, in points.
const (
	MinFontSize = 9
	MaxFontSize = 24
)

// TextPoints is the chosen interface text size in points, within range, or
// 0 for the design's own size; the old Small and Large presets (which sized
// code too) read as 12 and 15.
func (a Appearance) TextPoints() float64 {
	switch {
	case a.FontSize > 0:
		return fontPoints(a.FontSize)
	case a.TextSize == TextSmall:
		return 12
	case a.TextSize == TextLarge:
		return 15
	}
	return 0
}

// CodePoints is the chosen code text size in points, as TextPoints; with
// none chosen, the old presets still size code too.
func (a Appearance) CodePoints() float64 {
	if a.CodeFontSize > 0 {
		return fontPoints(a.CodeFontSize)
	}
	if a.FontSize == 0 {
		return a.TextPoints()
	}
	return 0
}

func fontPoints(pt float64) float64 { return min(max(pt, MinFontSize), MaxFontSize) }

// TranslucencyLevel is the chosen Translucency (lower case, trimmed), or
// TranslucencyStrong for a file with only the old Translucent switch on.
func (a Appearance) TranslucencyLevel() string {
	if v := strings.ToLower(strings.TrimSpace(a.Translucency)); v != "" || !a.Translucent {
		return v
	}
	return TranslucencyStrong
}

// Appearance values.
const (
	DensityCompact     = "compact"
	DensityComfortable = "comfortable"
	TextSmall          = "small"
	TextLarge          = "large"
	TranslucencyFaint  = "faint"
	TranslucencySubtle = "subtle"
	TranslucencyMedium = "medium"
	TranslucencyStrong = "strong"
)

// Editor is how the editor behaves.
type Editor struct {
	// SpacesForTab: Tab inserts spaces to the next tab stop, not a tab.
	SpacesForTab bool `json:"spacesForTab,omitempty"`
	// StepScroll: the trackpad scrolls whole lines, not smoothly.
	StepScroll bool `json:"stepScroll,omitempty"`
	// SoftWrap: long lines wrap at the pane's width.
	SoftWrap bool `json:"softWrap,omitempty"`
	// MarkdownSource: Markdown files open as plain source, not rendered
	// live as they are edited.
	MarkdownSource bool `json:"markdownSource,omitempty"`
	// MarkdownFont is MarkdownFontCode to set live Markdown's prose in the
	// code font, or "" for the UI font (a window).
	MarkdownFont string `json:"markdownFont,omitempty"`
	// TabWidth is the distance between tab stops (0: DefaultTabWidth; kept
	// within 1..MaxTabWidth).
	TabWidth int `json:"tabWidth,omitempty"`
	// HideLineNumbers drops the line numbers; NoLineHighlight leaves the
	// cursor's line unshaded.
	HideLineNumbers bool `json:"hideLineNumbers,omitempty"`
	NoLineHighlight bool `json:"noLineHighlight,omitempty"`
	// FoldArrows is when lines that fold show their arrows in the gutter: ""
	// always, or FoldArrowsHover while the pointer is over it.
	FoldArrows string `json:"foldArrows,omitempty"`
	// Cursor is CursorBlock or CursorUnderline, or "" for a bar;
	// SteadyCursor stops it blinking.
	Cursor       string `json:"cursor,omitempty"`
	SteadyCursor bool   `json:"steadyCursor,omitempty"`
	// TrimTrailingWhitespace and FinalNewline tidy a file as it is saved.
	TrimTrailingWhitespace bool `json:"trimTrailingWhitespace,omitempty"`
	FinalNewline           bool `json:"insertFinalNewline,omitempty"`
	// AutoSave is AutoSaveDelay or AutoSaveFocus, or "" for off.
	AutoSave string `json:"autoSave,omitempty"`
	// DiskChanges is what a tab without unsaved edits does when its file
	// changes on disk: "" asks, DiskChangesFollow shows the new version.
	DiskChanges string `json:"diskChanges,omitempty"`
	// Suggest is when suggestions open: "" as a word (or a source's
	// trigger character) is typed, or SuggestAsked only when asked
	// (Trigger Suggestion).
	Suggest string `json:"suggest,omitempty"`
	// SuggestAccept is the keys that accept a suggestion: "" for Tab or
	// Enter, or SuggestAcceptTab for Tab alone (Enter starts a new line).
	SuggestAccept string `json:"suggestAccept,omitempty"`
	// InlayHints is which of a language server's inlay hints the code
	// shows: "" all, InlayTypes or InlayParameters only, or InlayOff.
	InlayHints string `json:"inlayHints,omitempty"`
	// Breadcrumbs is where the bar of the file's path and the definitions
	// around the caret sits: "" above the code, BreadcrumbsBottom below it,
	// or BreadcrumbsOff.
	Breadcrumbs string `json:"breadcrumbs,omitempty"`
	// StickyScroll is how many enclosing definitions stay pinned at the top
	// of scrolled code: "" up to StickyMax lines, StickyThree, or StickyOff.
	StickyScroll string `json:"stickyScroll,omitempty"`
	// PreviewRename is RenamePreviewAlways, RenamePreviewNever, or "" to
	// preview only edits that touch another file.
	PreviewRename string `json:"previewRename,omitempty"`
	// NoAutoClose types an opening bracket, quote or tag alone, not with
	// its closer; NoSmartIndent keeps Enter and a paste from indenting by the
	// code around them; NoIndentGuides draws no vertical guides at each
	// indent level.
	NoAutoClose    bool `json:"noAutoClose,omitempty"`
	NoSmartIndent  bool `json:"noSmartIndent,omitempty"`
	NoIndentGuides bool `json:"noIndentGuides,omitempty"`
	// NoTagRename leaves an end tag as it is while its start tag's name is
	// typed.
	NoTagRename bool `json:"noTagRename,omitempty"`
	// NoProjectStyle indents (and tidies a save) by these settings alone,
	// not by what the file's lines and the project's .editorconfig say.
	NoProjectStyle bool `json:"noProjectStyle,omitempty"`
	// NoHoverDocs shows no type and documentation of the name the pointer
	// rests on; its problems still show.
	NoHoverDocs bool `json:"noHoverDocs,omitempty"`
	// NoNameMarks leaves the uses of the name at the caret unmarked.
	NoNameMarks bool `json:"noNameMarks,omitempty"`
	// NoSwatches shows no swatch before the colors written in a file.
	NoSwatches bool `json:"noSwatches,omitempty"`
	// FormatOnSave formats a file with its language server as it is saved
	// (and organizes a Go file's imports); FormatOnSaveLanguages is each
	// language's own choice of it, by the language's name.
	FormatOnSave bool `json:"formatOnSave,omitempty"`
	// FixOnSave has a linter's server (ESLint) fix what it can in a file as
	// it is saved.
	FixOnSave             bool            `json:"fixOnSave,omitempty"`
	FormatOnSaveLanguages map[string]bool `json:"formatOnSaveLanguages,omitempty"`
}

// StickyMax is the most lines of enclosing definitions sticky scroll pins
// unless the setting lowers it.
const StickyMax = 5

// StickyLines is the most lines sticky scroll pins (0: none).
func (e Editor) StickyLines() int {
	switch e.StickyScroll {
	case StickyOff:
		return 0
	case StickyThree:
		return 3
	}
	return StickyMax
}

// FormatsOnSave reports whether a file in language is formatted as it is
// saved: the language's own choice, else FormatOnSave.
func (e Editor) FormatsOnSave(language string) bool {
	if on, ok := e.FormatOnSaveLanguages[language]; ok {
		return on
	}
	return e.FormatOnSave
}

const (
	RenamePreviewAlways = "always"
	RenamePreviewNever  = "never"
)

// Terminal is how new terminals start.
type Terminal struct {
	// Shell is the program a terminal runs ("": $SHELL, else /bin/sh).
	Shell string `json:"shell,omitempty"`
	// NoZmx runs shells directly instead of in zmx sessions (which outlast
	// Penne and other terminals can attach to; used when zmx is installed).
	NoZmx bool `json:"noZmx,omitempty"`
	// Scrollback is how many lines a terminal keeps (0: DefaultScrollback).
	Scrollback int `json:"scrollback,omitempty"`
	// Font is the terminals' font family ("": the code font); FontSize
	// its size in points (0: the code size); LineSpacing a line's height
	// over the code's at that size (0: 1).
	Font        string  `json:"font,omitempty"`
	FontSize    float64 `json:"fontSize,omitempty"`
	LineSpacing float64 `json:"lineSpacing,omitempty"`
	// Cursor and SteadyCursor are as the editor's.
	Cursor       string `json:"cursor,omitempty"`
	SteadyCursor bool   `json:"steadyCursor,omitempty"`
	// Bell is what a terminal's bell does: BellVisual or BellSound, or ""
	// for nothing.
	Bell string `json:"bell,omitempty"`
	// StartIn is where a new terminal starts: StartFileFolder or StartHome,
	// or "" for the project's folder.
	StartIn string `json:"startIn,omitempty"`
	// NoCloseConfirm closes a terminal without asking first, its shell
	// history going with it.
	NoCloseConfirm bool `json:"noCloseConfirm,omitempty"`
	// NoShellIntegration starts shells without Penne's prompt marks.
	NoShellIntegration bool `json:"noShellIntegration,omitempty"`
}

// MaxLineSpacing is the most a terminal's lines are spaced.
const MaxLineSpacing = 2

// Points is the chosen terminal text size in points, within range, or 0
// for the code size.
func (t Terminal) Points() float64 {
	if t.FontSize > 0 {
		return fontPoints(t.FontSize)
	}
	return 0
}

// Spacing is the terminal's line spacing, 1 (the code's) to
// MaxLineSpacing.
func (t Terminal) Spacing() float64 {
	return min(max(t.LineSpacing, 1), MaxLineSpacing)
}

// Agents is how agent sessions start.
type Agents struct {
	// Worktree: a new agent session gets a git worktree of its own (a
	// branch beside the workspace), so sessions do not edit the same files.
	Worktree bool `json:"worktree,omitempty"`
	// Command is what a new agent session runs ("": DefaultAgentCommand).
	Command string `json:"command,omitempty"`
	// TerminalsOnDemand: an agent's terminal leaves the tabs when another
	// tab shows in front of it, and comes back when its session is opened
	// from the Agents pane. Its shell runs on.
	TerminalsOnDemand bool `json:"terminalsOnDemand,omitempty"`
}

// Defaults for fields left zero.
const (
	DefaultScrollback   = 10_000
	DefaultAgentCommand = "claude"
)

// ScrollbackLines is the terminal scrollback to use.
func (t Terminal) ScrollbackLines() int {
	if t.Scrollback > 0 {
		return t.Scrollback
	}
	return DefaultScrollback
}

// AgentCommand is the command a new agent session runs.
func (a Agents) AgentCommand() string {
	if a.Command != "" {
		return a.Command
	}
	return DefaultAgentCommand
}

// Dir is Penne's folder in the user's config directory
// (~/Library/Application Support/Penne on macOS): the settings, the state,
// the logs.
func Dir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Penne"), nil
}

// Path is the settings file: settings.json in Dir.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

// WriteFile writes a settings file's content b to path, atomically (a
// rename), creating its directory.
func WriteFile(path string, b []byte) error {
	return workspace.WriteAtomic(path, b, 0o600, 0o755)
}
