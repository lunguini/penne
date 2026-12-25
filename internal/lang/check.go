package lang

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"maps"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/tailscale/hujson"
)

// A Problem is what is wrong in a language's file, and where: Line counts
// from 1, 0 where the file as a whole is meant.
type Problem struct {
	File string
	Line int
	Text string
}

func (p Problem) String() string {
	if p.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", p.File, p.Line, p.Text)
	}
	return p.File + ": " + p.Text
}

// Folders are the user's own, as read: what is wrong in them is left out.
type Folders struct{ byID map[string]folder }

// maxFile is the most a file of a language's folder holds: those Penne has
// are under 10 KB.
const maxFile = 1 << 20

// Read reads a folder of languages, each a folder of files named as Penne's,
// and says what is wrong with them. A Problem's File is under fsys.
func Read(fsys fs.FS) (Folders, []Problem) {
	out := Folders{map[string]folder{}}
	dirs, err := fs.ReadDir(fsys, ".")
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, []Problem{{File: ".", Text: err.Error()}}
	}
	var wrong []Problem
	for _, d := range dirs {
		id := d.Name()
		if info, err := fs.Stat(fsys, id); err != nil || !info.IsDir() || id[0] == '.' {
			continue // not a language's; a link to a folder is one
		}
		if id == plain || strings.ContainsFunc(id, func(r rune) bool { return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789_-+#", r) }) {
			wrong = append(wrong, Problem{File: id, Text: "a language's folder is named in small letters, digits, _ and -"})
			continue
		}
		f, bad := readFolder(fsys, id)
		wrong = append(wrong, bad...)
		if len(f.keys)+len(f.queries) > 0 {
			out.byID[id] = f
		}
	}
	return out, wrong
}

func readFolder(fsys fs.FS, id string) (folder, []Problem) {
	f := folder{queries: map[string]string{}}
	files, err := fs.ReadDir(fsys, id)
	if err != nil {
		return f, []Problem{{File: id, Text: err.Error()}}
	}
	var wrong []Problem
	for _, file := range files {
		name := path.Join(id, file.Name())
		kind, query := strings.CutSuffix(file.Name(), queryExt)
		switch {
		case !query && path.Ext(name) != path.Ext(configFile):
			continue // a note, a backup
		case !query && file.Name() != configFile, query && !slices.Contains(QueryKinds, kind):
			wrong = append(wrong, Problem{File: name, Text: "Penne reads " + configFile + ", " + strings.Join(QueryKinds, queryExt+" and ") + queryExt + " here"})
			continue
		}
		info, err := fs.Stat(fsys, name)
		if err == nil && (!info.Mode().IsRegular() || info.Size() > maxFile) {
			err = errors.New("this is not a file of a language, or far too large for one")
		}
		var b []byte
		if err == nil {
			b, err = fs.ReadFile(fsys, name)
		}
		switch {
		case err != nil:
			wrong = append(wrong, Problem{File: name, Text: err.Error()})
		case query:
			f.queries[kind] = string(b)
		default:
			var bad []Problem
			f.keys, f.lines, bad = parse(name, b)
			wrong = append(wrong, bad...)
		}
	}
	return f, wrong
}

// QueryKinds are the queries a language's folder may have.
var QueryKinds = []string{"highlights", "folds"}

// IDs are the languages with a folder, sorted.
func (f Folders) IDs() []string { return slices.Sorted(maps.Keys(f.byID)) }

// Query is the text of id's file for a kind of query, and whether it has one.
func (f Folders) Query(id, kind string) (string, bool) {
	q, ok := f.byID[id].queries[kind]
	return q, ok
}

// DropQuery leaves a query out, for what is wrong with it (from line, 0 for
// all of it).
func (f Folders) DropQuery(id, kind string, line int, text string) Problem {
	delete(f.byID[id].queries, kind)
	return Problem{File: path.Join(id, kind+queryExt), Line: line, Text: text}
}

// DropKey leaves a key out, for what is wrong with it.
func (f Folders) DropKey(id, key, text string) Problem {
	d := f.byID[id]
	delete(d.keys, key)
	return Problem{File: path.Join(id, configFile), Line: d.lines[key], Text: text}
}

// With is the built-in languages with the user's folders over them, key by
// key. An "extends" that leads nowhere, or back, is left out, and said.
func (f Folders) With() (*Set, []Problem) {
	builtin := Builtin().folders[0]
	var wrong []Problem
	extends := func(id string) string {
		for _, layer := range []map[string]folder{f.byID, builtin} {
			if raw, ok := layer[id].keys["extends"]; ok {
				return textOf(raw, "")
			}
		}
		return ""
	}
	for _, id := range f.IDs() {
		if _, ok := f.byID[id].keys["extends"]; !ok {
			continue
		}
		seen := []string{id}
		for at := extends(id); at != ""; at = extends(at) {
			_, a := f.byID[at]
			_, b := builtin[at]
			if !a && !b {
				wrong = append(wrong, f.DropKey(id, "extends", fmt.Sprintf("there is no language %q to extend", at)))
				break
			}
			if slices.Contains(seen, at) {
				wrong = append(wrong, f.DropKey(id, "extends", "this language extends itself"))
				break
			}
			seen = append(seen, at)
		}
	}
	server := func(id string) bool {
		_, a := f.byID[id].keys["server"]
		_, b := builtin[id].keys["server"]
		return a || b
	}
	for _, id := range f.IDs() {
		var also []string
		_ = json.Unmarshal(f.byID[id].keys["alsoServers"], &also)
		for _, a := range also {
			if !server(a) {
				wrong = append(wrong, f.DropKey(id, "alsoServers", fmt.Sprintf("there is no folder %q with a server", a)))
				break
			}
		}
	}
	for _, id := range f.IDs() {
		if raw, ok := f.byID[id].keys["server"]; ok {
			whole := f.wholeServer(id, raw, builtin, extends)
			if whole == nil {
				wrong = append(wrong, f.DropKey(id, "server", "a server needs a command"))
				continue
			}
			f.byID[id].keys["server"] = whole
		}
	}
	s, err := assemble(builtin, f.byID)
	if err != nil { // what Read lets through fits
		return Builtin(), append(wrong, Problem{File: ".", Text: err.Error()})
	}
	s.rev = f.revision()
	return s, wrong
}

// wholeServer is raw, the server a user's folder gives language id: as it
// is when it has a command, else over the one id has without it, that of
// Penne or of what it extends (nil: there is none).
func (f Folders) wholeServer(id string, raw json.RawMessage, builtin map[string]folder, extends func(string) string) json.RawMessage {
	var own map[string]any
	if json.Unmarshal(raw, &own) != nil || own == nil {
		return raw // null: none
	}
	if command, _ := own["command"].(string); command != "" {
		return raw
	}
	under := builtin[id].keys["server"]
	for at := extends(id); under == nil && at != ""; at = extends(at) {
		if theirs, ok := f.byID[at].keys["server"]; ok {
			under = f.wholeServer(at, theirs, builtin, extends)
		} else {
			under = builtin[at].keys["server"]
		}
	}
	var base map[string]any
	if json.Unmarshal(under, &base) != nil || base == nil {
		return nil
	}
	overlay(base, own)
	whole, err := json.Marshal(base)
	if err != nil {
		return nil
	}
	return whole
}

// overlay puts what over has on base, object by object.
func overlay(base, over map[string]any) {
	for key, v := range over {
		into, a := base[key].(map[string]any)
		from, b := v.(map[string]any)
		if a && b {
			overlay(into, from)
			continue
		}
		base[key] = v
	}
}

// revision tells apart what the folders say of how text is read into a tree
// and out of it: their queries, and the grammars they name.
func (f Folders) revision() string {
	h, any := fnv.New64a(), false
	for _, id := range f.IDs() {
		d := f.byID[id]
		for _, kind := range slices.Sorted(maps.Keys(d.queries)) {
			any = true
			fmt.Fprintf(h, "%q %q %q\n", id, kind, d.queries[kind])
		}
		if g, ok := d.keys["grammar"]; ok {
			any = true
			fmt.Fprintf(h, "%q %s\n", id, g)
		}
	}
	if !any {
		return ""
	}
	return strconv.FormatUint(h.Sum64(), 36)
}

// parse reads a language.json that may be wrong: its keys that are right,
// the line each is on, and what is wrong with the others. It says so of a
// key no language has, too.
func parse(file string, b []byte) (keys map[string]json.RawMessage, lines map[string]int, wrong []Problem) {
	b = []byte(strings.TrimPrefix(string(b), "\xef\xbb\xbf"))
	root, err := hujson.Parse(b)
	if err != nil {
		p := Problem{File: file, Text: strings.TrimPrefix(err.Error(), "hujson: ")}
		var column int
		if n, _ := fmt.Sscanf(p.Text, "line %d, column %d:", &p.Line, &column); n == 2 {
			_, p.Text, _ = strings.Cut(p.Text, ": ")
		}
		return nil, nil, []Problem{p}
	}
	c := checker{file: file, src: string(b)}
	obj, ok := root.Value.(*hujson.Object)
	if !ok {
		c.say(root, "a language is an object, in { and }")
		return nil, nil, c.wrong
	}
	keys, lines = map[string]json.RawMessage{}, map[string]int{}
	for _, m := range obj.Members {
		key := m.Name.Value.(hujson.Literal).String()
		at, known := fields()[key]
		before := len(c.wrong)
		switch _, twice := lines[key]; {
		case twice:
			c.say(m.Name, fmt.Sprintf("%q is given twice", key))
		case !known:
			c.unknown(m.Name, key, slices.Collect(maps.Keys(fields())))
		default:
			c.check(m.Value, reflect.TypeFor[Language]().FieldByIndex(at).Type)
		}
		if len(c.wrong) == before {
			keys[key], lines[key] = plainJSON(m.Value), c.line(m.Name)
		}
	}
	return keys, lines, c.wrong
}

func plainJSON(v hujson.Value) json.RawMessage {
	v = v.Clone()
	v.Standardize()
	return json.RawMessage(strings.TrimSpace(v.String()))
}

// held is a value that says what is wrong with it.
type held interface{ wrong() error }

// checker holds a file's values to the types they are read into.
type checker struct {
	file, src string
	wrong     []Problem
}

func (c *checker) line(v hujson.Value) int { return 1 + strings.Count(c.src[:v.StartOffset], "\n") }

func (c *checker) say(v hujson.Value, text string) {
	c.wrong = append(c.wrong, Problem{File: c.file, Line: c.line(v), Text: text})
}

// unknown says that key is none of known, and which it is likely to be.
func (c *checker) unknown(v hujson.Value, key string, known []string) {
	text := fmt.Sprintf("there is no key %q", key)
	near, best := "", 3
	for _, k := range slices.Sorted(slices.Values(known)) {
		if d := distance(strings.ToLower(key), strings.ToLower(k)); d < best {
			near, best = k, d
		}
	}
	if near != "" {
		text += fmt.Sprintf(". Did you mean %q?", near)
	}
	c.say(v, text)
}

// check says what of v does not fit t. null fits: it takes away what the
// language had.
func (c *checker) check(v hujson.Value, t reflect.Type) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if lit, ok := v.Value.(hujson.Literal); ok && lit.Kind() == 'n' {
		return
	}
	into := reflect.New(t)
	if _, ok := into.Interface().(held); ok {
		_ = json.Unmarshal(plainJSON(v), into.Interface()) // what does not fit reads as none, which is wrong
		if err := into.Interface().(held).wrong(); err != nil {
			c.say(v, err.Error())
		}
		return
	}
	switch t.Kind() {
	case reflect.Struct:
		obj, ok := v.Value.(*hujson.Object)
		if !ok {
			c.say(v, "this is written { … }")
			return
		}
		known := map[string]reflect.Type{}
		for _, f := range reflect.VisibleFields(t) {
			known[f.Tag.Get("json")] = f.Type
		}
		for _, m := range obj.Members {
			key := m.Name.Value.(hujson.Literal).String()
			if ft, ok := known[key]; ok {
				c.check(m.Value, ft)
			} else {
				c.unknown(m.Name, key, slices.Collect(maps.Keys(known)))
			}
		}
	case reflect.Map:
		obj, ok := v.Value.(*hujson.Object)
		if !ok {
			c.say(v, "this is written { … }")
			return
		}
		for _, m := range obj.Members {
			if t.Elem() == reflect.TypeFor[Body]() {
				if key := m.Name.Value.(hujson.Literal).String(); ValidTemplate(key, "x") != nil {
					c.say(m.Name, fmt.Sprintf("the abbreviation %q is not a word", key))
				}
			}
			c.check(m.Value, t.Elem())
		}
	case reflect.Slice:
		list, ok := v.Value.(*hujson.Array)
		if !ok {
			c.say(v, "this is a list, in [ and ]")
			return
		}
		for _, e := range list.Elements {
			c.check(e, t.Elem())
		}
	case reflect.Interface:
	default:
		if err := json.Unmarshal(plainJSON(v), into.Interface()); err != nil {
			c.say(v, map[reflect.Kind]string{reflect.String: `this is a text, in ""`, reflect.Bool: "this is true or false", reflect.Int: "this is a whole number"}[t.Kind()])
		}
	}
}

// distance is how many letters a and b differ by, once in a while enough to
// know a misspelt key.
func distance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diagonal := row[0]
		row[0] = i + 1
		for j := range len(b) {
			d := diagonal
			if a[i] != b[j] {
				d = min(diagonal, row[j], row[j+1]) + 1
			}
			diagonal, row[j+1] = row[j+1], d
		}
	}
	return row[len(b)]
}
