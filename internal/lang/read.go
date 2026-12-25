package lang

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/lunguini/penne/internal/config"
)

//go:embed all:languages
var embedded embed.FS

// Builtin is the languages Penne comes with.
var Builtin = sync.OnceValue(func() *Set {
	folders, err := builtinFolders(shipped())
	if err != nil {
		panic(err) // the files are in the program: a test reads them all
	}
	s, err := assemble(folders, nil)
	if err != nil {
		panic(err)
	}
	return s
})

func shipped() fs.FS {
	fsys, err := fs.Sub(embedded, "languages")
	if err != nil {
		panic(err) // the name is a constant
	}
	return fsys
}

// The files of a language's folder.
const (
	configFile = "language.json"
	queryExt   = ".scm"
)

// folder is a language's files as read: the keys of its language.json, each
// as plain JSON, and its queries by name ("highlights").
type folder struct {
	keys    map[string]json.RawMessage
	lines   map[string]int // where each key is, for the user's
	queries map[string]string
}

// builtinFolders reads fsys's folders, whose files are taken to be right.
func builtinFolders(fsys fs.FS) (map[string]folder, error) {
	dirs, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	folders := make(map[string]folder, len(dirs))
	for _, d := range dirs {
		files, err := fs.ReadDir(fsys, d.Name())
		if err != nil {
			return nil, err
		}
		f := folder{queries: map[string]string{}}
		for _, file := range files {
			b, err := fs.ReadFile(fsys, path.Join(d.Name(), file.Name()))
			if err != nil {
				return nil, err
			}
			if q, ok := strings.CutSuffix(file.Name(), queryExt); ok {
				f.queries[q] = string(b)
			} else if err := config.DecodeJSONC(b, &f.keys); err != nil {
				return nil, fmt.Errorf("%s/%s: %w", d.Name(), file.Name(), err)
			}
		}
		folders[d.Name()] = f
	}
	return folders, nil
}

// itsOwn are the keys a language does not take from the one it extends:
// what names it and its files.
var itsOwn = []string{"name", "extends", "grammar", "aliases", "extensions", "filenames", "filenamePatterns", "languageId", "icon", "testFiles"}

// fields is where each key goes in a Language.
var fields = sync.OnceValue(func() map[string][]int {
	at := map[string][]int{}
	for _, f := range reflect.VisibleFields(reflect.TypeFor[Language]()) {
		if key := f.Tag.Get("json"); f.IsExported() && key != "" && key != "-" && len(f.Index) <= 2 {
			at[key] = f.Index
		}
	}
	return at
})

// assemble makes the languages of the built-in folders with the user's over
// them, key by key.
func assemble(builtin, user map[string]folder) (*Set, error) {
	s := &Set{langs: make(map[string]*Language, len(builtin)+len(user)), folders: [2]map[string]folder{builtin, user}}
	for _, layer := range s.folders {
		for id := range layer {
			if _, err := s.make(id, nil); err != nil {
				return nil, err
			}
		}
	}
	s.index()
	return s, nil
}

// make is the language id from its folders, made after what it extends;
// under are those being made.
func (s *Set) make(id string, under []string) (*Language, error) {
	if l := s.langs[id]; l != nil {
		return l, nil
	}
	inBuiltin, inUser := s.folders[0][id], s.folders[1][id]
	if slices.Contains(under, id) {
		return nil, fmt.Errorf("%s extends itself", id)
	}
	l := &Language{ID: id, User: inBuiltin.keys == nil && inBuiltin.queries == nil}
	extends := ""
	for _, f := range []folder{inBuiltin, inUser} {
		if raw, ok := f.keys["extends"]; ok {
			extends = textOf(raw, "")
		}
	}
	base := extends
	if base == "" && id != common {
		base = common
	}
	if base != "" {
		_, a := s.folders[0][base]
		_, b := s.folders[1][base]
		if !a && !b {
			return nil, fmt.Errorf("there is no language %q to extend", base)
		}
		from, err := s.make(base, append(under, id))
		if err != nil {
			return nil, err
		}
		*l = *from
		l.ID, l.User = id, inBuiltin.keys == nil && inBuiltin.queries == nil
		for _, key := range itsOwn {
			reflect.ValueOf(l).Elem().FieldByIndex(fields()[key]).SetZero()
		}
	}
	for _, f := range []folder{inBuiltin, inUser} {
		if err := l.take(f.keys); err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
	}
	if l.Name == "" {
		l.Name = strings.ToUpper(id[:1]) + id[1:]
	}
	l.settle()
	s.langs[id] = l
	return l, nil
}

// take puts keys over what l has. Pairs given without the ones around a
// selection are both.
func (l *Language) take(keys map[string]json.RawMessage) error {
	if _, ok := keys["autoClosingPairs"]; ok {
		l.SurroundingPairs = nil
	}
	for key, raw := range keys {
		at, ok := fields()[key]
		if !ok {
			return fmt.Errorf("unknown key %q", key)
		}
		field := reflect.ValueOf(l).Elem().FieldByIndex(at)
		field.SetZero() // what is there is the base's: not to be written into
		if err := json.Unmarshal(raw, field.Addr().Interface()); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}
