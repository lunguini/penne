package config

// Files is what the files pane shows.
type Files struct {
	// Hide are patterns of names to leave out, like "*.log" or "build/out"
	// (matched against a name or its path's last parts).
	Hide []string `json:"hide,omitempty"`
	// HideIgnored leaves out what gitignore rules exclude (shown dimmed
	// otherwise).
	HideIgnored bool `json:"hideIgnored,omitempty"`
	// NoGitColors keeps changed files' names in their usual color.
	NoGitColors bool `json:"noGitColors,omitempty"`
	// Icons is IconsPlain for file icons in one neutral color ("": a color
	// for each kind).
	Icons string `json:"icons,omitempty"`
	// NoFollow leaves the file tree where it is as files are opened.
	NoFollow bool `json:"noFollow,omitempty"`
	// NoJoinFolders gives every folder a row, one that holds only another
	// folder too.
	NoJoinFolders bool `json:"noJoinFolders,omitempty"`
	// LineBlame ends the caret's line with who last changed it, when and
	// why (git blame).
	LineBlame bool `json:"lineBlame,omitempty"`
	// UpdateImports is what becomes of the imports of a file or folder that
	// is renamed or moved: UpdateImportsAlways, UpdateImportsNever, or "" to
	// show those that change in other files first.
	UpdateImports string `json:"updateImports,omitempty"`
}

const (
	UpdateImportsAlways = "always"
	UpdateImportsNever  = "never"
)

// Values of the settings that are a choice.
const (
	ModeLight        = "light"
	ModeDark         = "dark"
	CursorBlock      = "block"
	CursorUnderline  = "underline"
	AutoSaveDelay    = "delay"
	AutoSaveFocus    = "focus"
	BellVisual       = "visual"
	BellSound        = "sound"
	StartFileFolder  = "file"
	StartHome        = "home"
	SuggestAsked     = "asked"
	SuggestAcceptTab = "tab"
	InlayTypes       = "types"
	InlayParameters  = "parameters"
	InlayOff         = "off"
	MarkdownFontCode = "code"
	IconsPlain       = "plain"

	DiskChangesFollow = "follow"
	BreadcrumbsBottom = "bottom"
	BreadcrumbsOff    = "off"
	StickyThree       = "3"
	StickyOff         = "off"
	FoldArrowsHover   = "hover"
)

// Tab widths.
const (
	DefaultTabWidth = 4
	MaxTabWidth     = 16
)

// Tabs is the distance between tab stops to use.
func (e Editor) Tabs() int {
	if e.TabWidth < 1 || e.TabWidth > MaxTabWidth {
		return DefaultTabWidth
	}
	return e.TabWidth
}
