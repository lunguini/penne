// Package lang is what Penne knows of each language, read from a folder of
// files a language: language.json (its name, files, comments, brackets,
// indentation, server and templates) and the tree-sitter queries beside it
// (highlights.scm, folds.scm). The built-in folders are in languages/; the
// user's own, in the settings folder, go over them key by key (Read). A
// language's difference goes in its folder, never in a switch on its name;
// what stays in code is what a language does, not what it has.
package lang

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// Configuration is what VS Code's language-configuration.json says of a
// language, under its names. Those Penne has no use for are accepted, so
// that such a file can be pasted.
type Configuration struct {
	Comments struct {
		LineComment  Comment  `json:"lineComment"`
		BlockComment []string `json:"blockComment"`
	} `json:"comments"`
	// Brackets are what a line ends with to be followed by a deeper one, and
	// what goes back to the depth of its opener's line.
	Brackets []Pair `json:"brackets"`
	// AutoClosingPairs are closed as they are opened, SurroundingPairs (the
	// same ones unless given) wrap a selection.
	AutoClosingPairs []Pair `json:"autoClosingPairs"`
	SurroundingPairs []Pair `json:"surroundingPairs"`
	IndentationRules struct {
		// Increase is a line followed by a deeper one, besides one that ends
		// in a bracket.
		Increase Pattern       `json:"increaseIndentPattern"`
		Decrease UnusedPattern `json:"decreaseIndentPattern"`
		Next     UnusedPattern `json:"indentNextLinePattern"`
		Unindent UnusedPattern `json:"unIndentedLinePattern"`
	} `json:"indentationRules"`
	Folding struct {
		OffSide bool `json:"offSide"`
		Markers struct {
			Start Pattern `json:"start"`
			End   Pattern `json:"end"`
		} `json:"markers"`
	} `json:"folding"`
	WordPattern UnusedPattern `json:"wordPattern"`
	// Of VS Code's, not used.
	AutoCloseBefore       string `json:"autoCloseBefore"`
	ColorizedBracketPairs []Pair `json:"colorizedBracketPairs"`
	OnEnterRules          any    `json:"onEnterRules"`
}

// Language is all a language's folder says of it, with what it takes from
// the one it extends.
type Language struct {
	// ID is the folder's name: the grammar's, for a language that has one.
	ID string `json:"-"`
	// User reports a language only the user's folder has.
	User bool `json:"-"`

	Configuration

	Name string `json:"name"` // as people are shown it
	// Extends is the language whose every other key this one takes unless it
	// gives it: "typescript" for "tsx". One that begins with "_" is no
	// language, only what some share.
	Extends string `json:"extends"`
	// Grammar is the tree-sitter grammar that reads it, when it is not the
	// one named as the language.
	Grammar string `json:"grammar"`
	// Aliases are other names of it: a fence's in Markdown, a pack's.
	Aliases []string `json:"aliases"`
	// Extensions, Filenames and FilenamePatterns (* and ?) are its files,
	// besides those its grammar claims; case does not matter.
	Extensions       []Extension `json:"extensions"`
	Filenames        []string    `json:"filenames"`
	FilenamePatterns []Glob      `json:"filenamePatterns"`
	LanguageID       string      `json:"languageId"` // as language servers name it ("": ID)

	Indent  Level   `json:"indent"`
	Strings Strings `json:"strings"`
	// Tags: its text holds <tags>, one of which Surround With offers.
	Tags bool `json:"tags"`
	// Keywords are the words a line may end with: Enter after one starts a
	// new line, whatever is suggested.
	Keywords []string `json:"keywords"`

	Server        *Server       `json:"server"`
	ServerChoices ServerChoices `json:"serverChoices"`
	// AlsoServers are the folders whose server answers for its files too,
	// beside Server: "_eslint". What each adds and when it runs is said there
	// (Server.For, Server.When).
	AlsoServers []string `json:"alsoServers"`
	// Node: an open file of it means that the project runs on Node.js.
	Node bool `json:"node"`

	// Templates are its live templates by abbreviation, PostfixTemplates
	// what follows an expression and a dot, $EXPR being the expression, and
	// SurroundTemplates what goes around a selection ($EXPR), in this order.
	Templates         map[string]Body    `json:"templates"`
	PostfixTemplates  map[string]Body    `json:"postfixTemplates"`
	SurroundTemplates []SurroundTemplate `json:"surroundTemplates"`

	TestFiles []Glob `json:"testFiles"` // names of files that hold tests

	pairs  Pairs
	indent Indent
}

// Level is what one level of indentation is, where nothing nearer says.
type Level struct {
	TabsOnly bool `json:"tabsOnly"` // always a tab
	Spaces   int  `json:"spaces"`   // this many spaces where the settings say tabs
}

// Strings is how the language's strings read, for what is asked of a line
// alone.
type Strings struct {
	// Single: an apostrophe quotes a string, not a character.
	Single bool `json:"single"`
	// EndOnLine: a string in single or double quotes ends on its line, so
	// the line says whether a place in it is in one.
	EndOnLine bool `json:"endOnLine"`
	// Multiline are what opens a string that runs over lines.
	Multiline []string `json:"multiline"`
	// Backtick is Raw, Template or "": no string.
	Backtick string `json:"backtick"`
	// Preprocessor: a line that starts with # is one, whose <names> read as
	// strings. Regex: a / may start a regular expression.
	Preprocessor bool `json:"preprocessor"`
	Regex        bool `json:"regex"`
}

// What a backtick quotes (Strings.Backtick).
const (
	Raw      = "raw"
	Template = "template"
)

// Server is a language server, as a folder describes it.
type Server struct {
	Label    string         `json:"label"` // as Settings lists it ("": Command)
	Command  string         `json:"command"`
	Args     []string       `json:"args"`
	Settings map[string]any `json:"settings"`          // what it is told when it asks for its configuration
	Sections bool           `json:"sectionedSettings"` // it asks by section, the names Settings holds them under
	Init     map[string]any `json:"init"`              // its initializationOptions
	Install  string         `json:"install"`           // the command that installs it
	About    string         `json:"about"`             // what Settings adds about it
	// NeedsNode: it runs on Node.js. NeedsProject: it is of no use on a file
	// opened on its own.
	NeedsNode    bool `json:"needsNode"`
	NeedsProject bool `json:"needsProject"`
	// ProjectFirst: the one among the project's own packages runs before any
	// installed elsewhere, as it knows the version the project is written for.
	ProjectFirst bool `json:"projectFirst"`
	// AddCalls: it suggests a function by its name alone, and Penne adds the
	// parentheses. OrganizeImportsOnSave: a save that formats asks it to
	// organize the imports first.
	AddCalls              bool `json:"addCalls"`
	OrganizeImportsOnSave bool `json:"organizeImportsOnSave"`
	// MovesFiles: what must move for it to change the imports of it, so that
	// it is started when one does.
	MovesFiles Moves `json:"movesFiles"`

	For    []Feature `json:"for"`    // what it is asked for (none: all it offers)
	When   When      `json:"when"`   // when it runs beside another
	FixAll string    `json:"fixAll"` // the kind of its action that fixes all it can in a file
	Watch  []string  `json:"watch"`  // globs of the files it is told of without asking
}

// Moves is what a server follows when it moves in Files ("": nothing).
type Moves string

const (
	MovesFiles   Moves = "files"   // a file or a folder
	MovesFolders Moves = "folders" // a folder alone, the package it holds
)

// Feature is something a language server is asked for.
type Feature string

// What a server can be asked for: what it finds wrong, the suggestions, the
// words about a name, and so on. Definition goes with the other places a name
// leads to, References with the hierarchies.
const (
	Diagnostics    Feature = "diagnostics"
	Completion     Feature = "completion"
	Hover          Feature = "hover"
	SignatureHelp  Feature = "signatureHelp"
	CodeActions    Feature = "codeActions"
	Formatting     Feature = "formatting"
	Definition     Feature = "definition"
	References     Feature = "references"
	Rename         Feature = "rename"
	Symbols        Feature = "symbols"
	Highlights     Feature = "highlights"
	Links          Feature = "links"
	Colors         Feature = "colors"
	SemanticTokens Feature = "semanticTokens"
	InlayHints     Feature = "inlayHints"
)

// Features are all there are.
var Features = []Feature{Diagnostics, Completion, Hover, SignatureHelp, CodeActions, Formatting, Definition, References,
	Rename, Symbols, Highlights, Links, Colors, SemanticTokens, InlayHints}

// When is what a project must have for a server to run beside another: one
// of Files in the folder of the file or one above it, and one of Packages
// among the packages installed there (node_modules). Both, where both are
// given: a server that runs a project's own code does so only once its
// packages were installed.
type When struct {
	Files    []Glob   `json:"files"`
	Packages []string `json:"packages"`
}

// Any reports whether w asks for anything.
func (w When) Any() bool { return len(w.Files)+len(w.Packages) > 0 }

// ServerChoices are the servers a person can choose instead of Server.
type ServerChoices struct {
	About  string         `json:"about"`
	Others []ServerChoice `json:"others"`
}

// ServerChoice is one of them; ID is what the settings keep. Without a
// Server it is to run none.
type ServerChoice struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Legacy bool    `json:"legacy"` // an old default, kept for who has it installed
	Server *Server `json:"server"`
}

// SurroundTemplate is a choice of Surround With.
type SurroundTemplate struct {
	Label string `json:"label"`
	Body  Body   `json:"body"`
}

// Pairs is what a language does with brackets and quotes as they are typed:
// the pairs closed as the opener is typed, and those typing the opener over
// a selection wraps it in.
type Pairs struct{ Auto, Surround []Pair }

// Pairs are l's. They are not the caller's to change.
func (l *Language) Pairs() Pairs { return l.pairs }

// Indentation is how l's lines open a level.
func (l *Language) Indentation() Indent { return l.indent }

// BlockComment is the block comment, when there is one.
func (c *Configuration) BlockComment() (open, close string, ok bool) {
	if b := c.Comments.BlockComment; len(b) == 2 && b[0] != "" && b[1] != "" {
		return b[0], b[1], true
	}
	return "", "", false
}

// Indent is how a language's lines open a level: what Enter at the end of
// such a line indents, and which closers typed on a line of their own go
// back to their opener's.
type Indent struct {
	openers, closers string
	increase         *regexp.Regexp
}

// Any reports whether any line opens one: none does in prose.
func (in Indent) Any() bool { return in.openers != "" || in.increase != nil }

// Opens reports whether code, a line without its comment and the space at
// its end, opens a level.
func (in Indent) Opens(code string) bool {
	if code == "" {
		return false
	}
	last, _ := utf8.DecodeLastRuneInString(code)
	return strings.ContainsRune(in.openers, last) || in.increase != nil && in.increase.MatchString(code)
}

// Dedent reports whether typing r on a line of its own goes back to its
// opener's indentation.
func (in Indent) Dedent(r rune) bool { return strings.ContainsRune(in.closers, r) }

// settle works out what is asked of l often.
func (l *Language) settle() {
	l.pairs = Pairs{Auto: slices.Clip(slices.DeleteFunc(slices.Clone(l.AutoClosingPairs), Pair.empty))}
	around := l.SurroundingPairs
	if around == nil {
		around = l.pairs.Auto
	}
	for _, p := range around {
		if !p.empty() {
			l.pairs.Surround = append(l.pairs.Surround, Pair{Open: p.Open, Close: p.Close})
		}
	}
	l.pairs.Surround = slices.Clip(l.pairs.Surround)
	l.indent = Indent{increase: l.IndentationRules.Increase.Regexp()}
	for _, b := range l.Brackets {
		if utf8.RuneCountInString(b.Open) == 1 && utf8.RuneCountInString(b.Close) == 1 {
			l.indent.openers += b.Open
			l.indent.closers += b.Close
		}
	}
}

// Set is every language, as built in and as the user's folder changes them.
// It does not change once made.
type Set struct {
	langs   map[string]*Language
	names   []string // of the languages, sorted
	aliases map[string]string
	files   claims // Penne's and the user's
	own     claims // the user's alone
	tests   map[string][]string
	servers map[string]Program
	folders [2]map[string]folder // built in, then the user's
	rev     string               // of the user's queries
}

// current is one for the program, as the grammars are and as the settings
// folder is: every window shows files by the same languages, and whoever
// highlights, indexes or reviews off the loop asks by a language's name
// alone. Only the read of the user's folders sets it.
var current atomic.Pointer[Set]

// Now is the languages as they are now: the built-in ones until Use.
func Now() *Set {
	if s := current.Load(); s != nil {
		return s
	}
	return Builtin()
}

// Use makes s the languages, for the whole program.
func Use(s *Set) { current.Store(s) }

// For is the language called id (Now's).
func For(id string) *Language { return Now().For(id) }

// For is the language called id; one without a folder has what every
// language has, and "" is plain text.
func (s *Set) For(id string) *Language {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		id = plain
	}
	if l := s.langs[id]; l != nil {
		return l
	}
	return s.langs[common]
}

// Names are the languages with a folder, sorted.
func (s *Set) Names() []string { return s.names }

// Program is where a language server is described, by its command.
type Program struct {
	Folders   []string // sorted: languages, and those that only say how it runs beside theirs ("_eslint")
	Languages []string // those it answers for, sorted: as their own, or beside it
}

// Programs are the language servers by their commands, those a person can
// choose too. They are not the caller's to change.
func (s *Set) Programs() map[string]Program { return s.servers }

// Servers are the folders with a language server, sorted.
func (s *Set) Servers() []string {
	var out []string
	for id, l := range s.langs {
		if l.Server != nil || len(l.ServerChoices.Others) > 0 {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// indexServers fills Programs.
func (s *Set) indexServers() {
	s.servers = map[string]Program{}
	for _, id := range s.Servers() {
		l := s.langs[id]
		all := []*Server{l.Server}
		for _, c := range l.ServerChoices.Others {
			all = append(all, c.Server)
		}
		for _, d := range all {
			if d == nil || d.Command == "" || slices.Contains(s.servers[d.Command].Folders, id) {
				continue
			}
			p := s.servers[d.Command]
			p.Folders = append(p.Folders, id)
			s.servers[d.Command] = p
		}
	}
	for name, p := range s.servers {
		for _, id := range s.names {
			if slices.Contains(p.Folders, id) || slices.ContainsFunc(s.langs[id].AlsoServers, func(also string) bool { return slices.Contains(p.Folders, also) }) {
				p.Languages = append(p.Languages, id)
			}
		}
		s.servers[name] = p
	}
}

// Has reports whether id has a folder.
func (s *Set) Has(id string) bool { return !shared(id) && s.langs[id] != nil }

// Named is the language with the name or alias name, "" for none.
func (s *Set) Named(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if s.Has(name) {
		return name
	}
	return s.aliases[name]
}

// Revision tells the user's queries apart as they change: what was made from
// a query is good while it is the same.
func (s *Set) Revision() string { return s.rev }

// Family is the language whose templates id's go with: the one at the end
// of what it extends.
func (s *Set) Family(id string) string {
	for {
		l := s.langs[id]
		if l == nil || l.Extends == "" || shared(l.Extends) {
			return id
		}
		id = l.Extends
	}
}

// Folders that are no language: what one without a word of its own has, and
// plain text.
const (
	common = "_default"
	plain  = "plain"
)

// shared reports whether a folder's name says that it is no language, only
// what some share.
func shared(id string) bool { return strings.HasPrefix(id, "_") }

// claims are the files languages say are theirs.
type claims struct {
	names    map[string]string
	patterns []claim
	suffixes map[string]string
}

type claim struct {
	glob Glob
	lang string
}

func (c *claims) add(l *Language) {
	for _, n := range l.Filenames {
		c.names[strings.ToLower(n)] = l.ID
	}
	for _, g := range l.FilenamePatterns {
		c.patterns = append(c.patterns, claim{Glob(strings.ToLower(string(g))), l.ID})
	}
	for _, e := range l.Extensions {
		c.suffixes[strings.ToLower(string(e))] = l.ID
	}
}

// named is the language of the file called base (in lower case) by its
// whole name, then by a pattern, the last first.
func (c *claims) named(base string) string {
	if l, ok := c.names[base]; ok {
		return l
	}
	for _, p := range slices.Backward(c.patterns) {
		if p.glob.Match(base) {
			return p.lang
		}
	}
	return ""
}

// suffixed is the language of the longest of base's endings one claims, and
// that ending.
func (c *claims) suffixed(base string) (lang, ext string) {
	for i := range len(base) {
		if base[i] == '.' {
			if l, ok := c.suffixes[base[i:]]; ok {
				return l, base[i:]
			}
		}
	}
	return "", ""
}

func baseName(path string) string {
	return strings.ToLower(path[strings.LastIndexAny(path, `/\`)+1:])
}

// Claimed is the language the user's folder gives the file at path, which
// goes before any other answer ("": none).
func (s *Set) Claimed(path string) string {
	base := baseName(path)
	if l := s.own.named(base); l != "" {
		return l
	}
	l, _ := s.own.suffixed(base)
	return l
}

// NamedFile is the language of the file at path by its whole name or a
// pattern, "" for none.
func (s *Set) NamedFile(path string) string { return s.files.named(baseName(path)) }

// Suffixed is the language of the file at path by its ending, and that
// ending in lower case.
func (s *Set) Suffixed(path string) (lang, ext string) { return s.files.suffixed(baseName(path)) }

// Tests are the names of files with the extension ext that hold tests.
func (s *Set) Tests(ext string) []string { return s.tests[ext] }

// index fills what is looked up by something else than a language's name.
func (s *Set) index() {
	made := func() claims { return claims{names: map[string]string{}, suffixes: map[string]string{}} }
	s.aliases, s.files, s.own, s.tests = map[string]string{}, made(), made(), map[string][]string{}
	s.names = slices.DeleteFunc(slices.Sorted(maps.Keys(s.langs)), shared)
	s.indexServers()
	add := func(l *Language) {
		for _, a := range l.Aliases {
			s.aliases[strings.ToLower(a)] = l.ID
		}
		s.files.add(l)
	}
	mine := func(id string) bool { _, ok := s.folders[1][id]; return ok }
	for _, id := range s.names {
		if !mine(id) {
			add(s.langs[id])
		}
	}
	for _, id := range s.names { // the user's after, to win
		if mine(id) {
			add(s.langs[id])
			s.own.add(s.claimedBy(id))
		}
	}
	for _, id := range s.names {
		for _, g := range s.langs[id].TestFiles {
			if i := strings.LastIndexByte(string(g), '.'); i >= 0 {
				s.tests[string(g[i:])] = append(s.tests[string(g[i:])], string(g))
			}
		}
	}
}

// claimedBy is the files the user's own folder gives id, not those of the
// built-in one under it.
func (s *Set) claimedBy(id string) *Language {
	l, keys, out := s.langs[id], s.folders[1][id].keys, &Language{ID: id}
	if _, ok := keys["extensions"]; ok {
		out.Extensions = l.Extensions
	}
	if _, ok := keys["filenames"]; ok {
		out.Filenames = l.Filenames
	}
	if _, ok := keys["filenamePatterns"]; ok {
		out.FilenamePatterns = l.FilenamePatterns
	}
	return out
}
