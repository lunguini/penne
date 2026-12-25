// Package codestyle reads what a project says of how its files are
// written: .editorconfig, and a formatter's configuration where that is
// plain data (Prettier's). It reads the disk: call it off the loop.
package codestyle

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/lunguini/penne/internal/config"
)

// Kind is what a level of indentation is made of.
type Kind int

const (
	Unsaid Kind = iota
	Spaces
	Tabs
)

// Said is a yes or no a project may leave unsaid.
type Said int

const (
	No  Said = -1
	Yes Said = 1
)

// Or is whether s says yes, or, where it says nothing, what is set.
func (s Said) Or(set bool) bool { return s == Yes || s == 0 && set }

// Style is what a project says of a file; zero fields are unsaid.
type Style struct {
	Indent   Kind
	Size     int // the columns of one level
	TabWidth int
	// TrimTrailing and FinalNewline are what a save does to line ends and
	// the text's end.
	TrimTrailing, FinalNewline Said
}

const (
	maxWidth = 16      // of a level or a tab: wider is a mistake in the file
	maxFile  = 1 << 20 // the most of a configuration file that is read
)

// Reader reads styles, each configuration file once: make one per look, so
// that a changed file is seen by the next.
type Reader struct {
	editor  map[string]*editorConfig
	pretty  map[string]prettierConfig
	regexps map[string]*regexp.Regexp
}

func NewReader() *Reader {
	return &Reader{editor: map[string]*editorConfig{}, pretty: map[string]prettierConfig{}, regexps: map[string]*regexp.Regexp{}}
}

// For is the style of the file at the absolute path.
func (r *Reader) For(path string) Style {
	st := r.editorConfig(path)
	if st.Indent != Unsaid && (st.Indent == Tabs || st.Size > 0) || !prettierFormats(path) {
		return st
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if p := r.prettier(dir); p.found {
			if p.read {
				st = p.under(st)
			}
			return st // the nearest one is the file's, readable or not
		}
		if dir == filepath.Dir(dir) {
			return st
		}
	}
}

// read is the text of a configuration file, "" when there is none.
func read(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFile {
		return "", false
	}
	b, err := os.ReadFile(path)
	return strings.TrimPrefix(string(b), "\ufeff"), err == nil
}

// editorConfig is a parsed .editorconfig (https://spec.editorconfig.org).
type editorConfig struct {
	root     bool
	sections []section
}

type section struct {
	glob string
	keys [][2]string // in order, lower case
}

func parseEditorConfig(text string) *editorConfig {
	c := &editorConfig{}
	at := -1 // before the first section
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			if end := strings.LastIndexByte(line, ']'); end > 0 {
				c.sections = append(c.sections, section{glob: line[1:end]})
				at = len(c.sections) - 1
				continue
			}
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		// Every value read here is one word: what follows is a comment, as
		// older versions of the format allowed.
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.ToLower(strings.TrimSpace(value))
		if word := strings.Fields(value); len(word) > 0 {
			value = word[0]
		}
		if at < 0 {
			c.root = c.root || key == "root" && value == "true"
			continue
		}
		c.sections[at].keys = append(c.sections[at].keys, [2]string{key, value})
	}
	return c
}

// editorConfig is what the .editorconfig files above path say of it: a
// nearer file over a farther one, a later section over an earlier, up to
// the file that says it is the root.
func (r *Reader) editorConfig(path string) Style {
	type found struct {
		dir string
		c   *editorConfig
	}
	var files []found // the nearest first
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		c, ok := r.editor[dir]
		if !ok {
			if text, ok := read(filepath.Join(dir, ".editorconfig")); ok {
				c = parseEditorConfig(text)
			}
			r.editor[dir] = c
		}
		if c != nil {
			files = append(files, found{dir, c})
		}
		if c != nil && c.root || dir == filepath.Dir(dir) {
			break
		}
	}
	said := map[string]string{}
	for i := len(files) - 1; i >= 0; i-- {
		rel, err := filepath.Rel(files[i].dir, path)
		if err != nil {
			continue
		}
		for _, s := range files[i].c.sections {
			if !r.matches(s.glob, filepath.ToSlash(rel)) {
				continue
			}
			for _, kv := range s.keys {
				said[kv[0]] = kv[1]
			}
		}
	}
	return styleOf(said)
}

func styleOf(said map[string]string) Style {
	var st Style
	switch said["indent_style"] {
	case "space":
		st.Indent = Spaces
	case "tab":
		st.Indent = Tabs
	}
	st.TabWidth, st.Size = width(said["tab_width"]), width(said["indent_size"])
	if said["indent_size"] == "tab" || st.Size == 0 && st.Indent == Spaces {
		st.Size = st.TabWidth
	}
	if st.TabWidth == 0 {
		st.TabWidth = st.Size
	}
	yes := func(key string) Said {
		switch said[key] {
		case "true":
			return Yes
		case "false":
			return No
		}
		return 0
	}
	st.TrimTrailing, st.FinalNewline = yes("trim_trailing_whitespace"), yes("insert_final_newline")
	return st
}

// width is a number of columns, 0 for anything else.
func width(v string) int {
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > maxWidth {
		return 0
	}
	return n
}

// matches reports whether a section's glob covers rel, the file's path from
// the .editorconfig's folder: by its name anywhere below when the glob has
// no slash, else from that folder.
func (r *Reader) matches(glob, rel string) bool {
	re, ok := r.regexps[glob]
	if !ok {
		pattern := globPattern(strings.TrimPrefix(glob, "/"))
		if !strings.Contains(glob, "/") {
			pattern = "(?:.*/)?" + pattern
		}
		re, _ = regexp.Compile("^" + pattern + "$") // nil: a broken glob covers nothing
		r.regexps[glob] = re
	}
	return re != nil && re.MatchString(rel)
}

// globPattern is an EditorConfig glob as a regular expression: * (not over
// a slash), ** (over them), ?, [seq], [!seq], {a,b} and {1..3}.
func globPattern(glob string) string {
	var b strings.Builder
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; c {
		case '\\':
			if i+1 < len(glob) {
				i++
				b.WriteString(regexp.QuoteMeta(glob[i : i+1]))
			}
		case '*':
			switch {
			case strings.HasPrefix(glob[i:], "**/"): // no folder too
				b.WriteString("(?:.*/)?")
				i += 2
			case strings.HasPrefix(glob[i:], "**"):
				b.WriteString(".*")
				i++
			default:
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			end := strings.IndexByte(glob[i:], ']')
			if end < 2 || strings.Contains(glob[i:i+end], "/") {
				b.WriteString(`\[`)
				continue
			}
			set, not := glob[i+1:i+end], ""
			if rest, ok := strings.CutPrefix(set, "!"); ok && rest != "" {
				set, not = rest, "^"
			}
			b.WriteString("[" + not + strings.NewReplacer(`\`, `\\`, "[", `\[`, "^", `\^`).Replace(set) + "]")
			i += end
		case '{':
			end := closingBrace(glob[i:])
			parts := splitBraces(glob[i+1 : i+max(end, 1)])
			switch {
			case end < 0:
				b.WriteString(`\{`)
				continue
			case len(parts) == 1:
				if numbers := numberRange(parts[0]); numbers != "" {
					b.WriteString(numbers)
				} else { // {one} stands for itself
					b.WriteString(`\{` + globPattern(parts[0]) + `\}`)
				}
			default:
				for k, p := range parts {
					parts[k] = globPattern(p)
				}
				b.WriteString("(?:" + strings.Join(parts, "|") + ")")
			}
			i += end
		default:
			b.WriteString(regexp.QuoteMeta(glob[i : i+1]))
		}
	}
	return b.String()
}

// closingBrace is where the brace s starts with closes, -1 when it does not.
func closingBrace(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// splitBraces are the alternatives of what braces hold.
func splitBraces(s string) []string {
	var out []string
	depth, from := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				out, from = append(out, s[from:i]), i+1
			}
		}
	}
	return append(out, s[min(from, len(s)):])
}

// maxRange is the most numbers a {1..n} is read as.
const maxRange = 1000

// numberRange is {1..3}'s inside as alternatives, "" when it is no range.
func numberRange(s string) string {
	a, b, ok := strings.Cut(s, "..")
	from, err1 := strconv.Atoi(a)
	to, err2 := strconv.Atoi(b)
	if !ok || err1 != nil || err2 != nil {
		return ""
	}
	from, to = min(from, to), max(from, to)
	if to-from < 0 || to-from > maxRange {
		return ""
	}
	var parts []string
	for n := from; n <= to; n++ {
		parts = append(parts, strconv.Itoa(n))
	}
	return "(?:" + strings.Join(parts, "|") + ")"
}

// prettierConfig is Prettier's configuration in one folder: found when
// there is one, read when it is plain data.
type prettierConfig struct {
	found, read bool
	tabs        *bool
	width       int
}

// under fills in what st leaves unsaid, Prettier's defaults (two spaces)
// included.
func (p prettierConfig) under(st Style) Style {
	if st.Indent == Unsaid {
		st.Indent = Spaces
		if p.tabs != nil && *p.tabs {
			st.Indent = Tabs
		}
	}
	size := p.width
	if size == 0 {
		size = 2
	}
	if st.Size == 0 {
		st.Size = size
	}
	if st.TabWidth == 0 {
		st.TabWidth = size
	}
	return st
}

// prettierCode are Prettier's configuration files that are a program or a
// format not read here.
var prettierCode = []string{
	".prettierrc.js", ".prettierrc.cjs", ".prettierrc.mjs", ".prettierrc.ts", ".prettierrc.cts", ".prettierrc.mts", ".prettierrc.toml",
	"prettier.config.js", "prettier.config.cjs", "prettier.config.mjs", "prettier.config.ts", "prettier.config.cts", "prettier.config.mts",
}

func (r *Reader) prettier(dir string) prettierConfig {
	if p, ok := r.pretty[dir]; ok {
		return p
	}
	p := readPrettier(dir)
	r.pretty[dir] = p
	return p
}

func readPrettier(dir string) prettierConfig {
	if text, ok := read(filepath.Join(dir, "package.json")); ok && strings.Contains(text, `"prettier"`) {
		var pkg struct {
			Prettier json.RawMessage `json:"prettier"`
		}
		if json.Unmarshal([]byte(text), &pkg) == nil && len(pkg.Prettier) > 0 {
			return prettierJSON(pkg.Prettier) // a string names a shared one: found, not read
		}
	}
	for _, name := range []string{".prettierrc", ".prettierrc.json", ".prettierrc.yaml", ".prettierrc.yml", ".prettierrc.json5"} {
		text, ok := read(filepath.Join(dir, name))
		if !ok {
			continue
		}
		if start := strings.TrimSpace(text); strings.HasPrefix(start, "{") || strings.HasPrefix(start, "/") { // a comment first, maybe
			return prettierJSON([]byte(text))
		}
		return prettierYAML(text)
	}
	for _, name := range prettierCode {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return prettierConfig{found: true}
		}
	}
	return prettierConfig{}
}

func prettierJSON(b []byte) prettierConfig {
	p := prettierConfig{found: true}
	var c struct {
		UseTabs  *bool `json:"useTabs"`
		TabWidth int   `json:"tabWidth"`
	}
	if config.DecodeJSONC(b, &c) != nil {
		return p
	}
	p.read, p.tabs = true, c.UseTabs
	if c.TabWidth >= 1 && c.TabWidth <= maxWidth {
		p.width = c.TabWidth
	}
	return p
}

// prettierYAML reads the two keys at the top level of a YAML file: "key:
// value" lines, which is how Prettier's documentation writes one.
func prettierYAML(text string) prettierConfig {
	p := prettierConfig{found: true, read: true}
	for line := range strings.SplitSeq(text, "\n") {
		key, value, _ := strings.Cut(line, ":")
		value, _, _ = strings.Cut(value, " #")
		switch value = strings.TrimSpace(value); strings.TrimRight(key, " ") {
		case "useTabs":
			tabs := value == "true"
			p.tabs = &tabs
		case "tabWidth":
			p.width = width(value)
		}
	}
	return p
}

// prettierFormats reports a file Prettier writes, itself or with the
// plugins its projects have.
func prettierFormats(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte", ".astro", ".html", ".htm",
		".css", ".scss", ".less", ".json", ".json5", ".jsonc", ".graphql", ".gql", ".md", ".mdx", ".yaml", ".yml", ".hbs":
		return true
	}
	return false
}
