package modules

import (
	"path/filepath"
	"strings"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/syntax"
)

// maxSteps bounds how many files a name is followed through: a package's
// index gives on those of all its folders.
const maxSteps = 200

// Place is a name's in a file: where it is declared, or the file's start.
type Place struct {
	File string
	At   buffer.Pos
}

// moduleRead is a file as it was read for this request.
type moduleRead struct {
	symbols.Module
	lang   string
	ok     bool
	text   string
	lines  []string
	nested syntax.Structure

	tags    []syntax.Tag
	tagged  bool // tags are read
	events  symbols.Events
	evented bool // events are

	members map[buffer.Pos]bool // what its functions give back (GivenBack; nil: not read)
}

func (r *Resolver) module(file string) *moduleRead {
	if m := r.modules[file]; m != nil {
		return m
	}
	if r.modules == nil {
		r.modules = map[string]*moduleRead{}
	}
	m := &moduleRead{}
	m.lang, _ = syntax.Language(file)
	r.modules[file] = m
	if !symbols.Script(m.lang) {
		return m
	}
	if m.text, m.ok = r.text(file); m.ok {
		m.lines = strings.Split(m.text, "\n")
		m.nested = syntax.NestedIn(m.lang, m.lines)
		m.Module = symbols.ReadModule(m.lang, m.text, m.scanned())
	}
	return m
}

// scanned is the file as symbols' questions take it, its lines and nested
// ranges, read once here.
func (m *moduleRead) scanned() symbols.Lines {
	return symbols.Lines{Lines: m.lines, Nested: m.nested}
}

// Line is line i of file, one read here ("" for another).
func (r *Resolver) Line(file string, i int) string {
	if m := r.module(file); i < len(m.lines) {
		return m.lines[i]
	}
	return ""
}

// text is file's, as it is open or else on disk.
func (r *Resolver) text(file string) (string, bool) {
	if r.Text != nil {
		if text, ok := r.Text(file); ok {
			return text, true
		}
	}
	data, err := readFile(file)
	return strings.ReplaceAll(string(data), "\r\n", "\n"), err == nil
}

// Import is where i, an import of the file from, is declared: through the
// files that only give the name on, to the one that declares it. A default
// export with no name is its file's, a component's its script. ok is false
// when that is not certain.
func (r *Resolver) Import(from string, i symbols.Import) (Place, bool) {
	file, ok := r.Resolve(from, i.Path)
	if !ok {
		return Place{}, false
	}
	return r.Export(file, i.Name)
}

// Export is where the name file exports is declared ("*": the file).
func (r *Resolver) Export(file, name string) (Place, bool) {
	type step struct{ file, name string }
	seen := map[step]bool{}
	var follow func(file, name string) (Place, bool)
	local := func(file string, m *moduleRead, name string) (Place, bool) {
		if at, ok := m.Declared[name]; ok {
			return Place{File: file, At: at}, true
		}
		if i, ok := m.Import(name); ok {
			if to, ok := r.Resolve(file, i.Path); ok {
				return follow(to, i.Name)
			}
		}
		return Place{}, false
	}
	follow = func(file, name string) (Place, bool) {
		if name == "*" {
			return Place{File: file}, true
		}
		if at := (step{file, name}); seen[at] || len(seen) >= maxSteps {
			return Place{}, false
		} else {
			seen[at] = true
		}
		m := r.module(file)
		if !m.ok {
			return Place{File: file}, name == "default" // a picture's or a stylesheet's default is the file
		}
		for _, e := range m.Exports {
			if e.Name != name {
				continue
			}
			if e.From == "" {
				return local(file, m, e.Local)
			}
			if to, ok := r.Resolve(file, e.From); ok {
				return follow(to, e.Local)
			}
			return Place{}, false
		}
		if name == "default" {
			return Place{File: file, At: buffer.Pos{Line: m.Script.Line}}, component(file) // a component exports itself
		}
		for _, e := range m.Exports {
			if e.Name != "*" {
				continue
			}
			if to, ok := r.Resolve(file, e.From); ok {
				if p, ok := follow(to, name); ok {
					return p, true
				}
			}
		}
		return Place{}, false
	}
	return follow(file, name)
}

func component(file string) bool {
	switch filepath.Ext(file) {
	case ".vue", ".svelte", ".astro":
		return true
	}
	return false
}
