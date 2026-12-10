package config

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"

	"github.com/tailscale/hujson"
)

// DecodeJSONC reads JSON with comments (// and /* */), trailing commas
// and a byte order mark, as VS Code's files may be written, into v. b is
// left as it was.
func DecodeJSONC(b []byte, v any) error {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	plain, err := hujson.Standardize(slices.Clone(b)) // it works in place
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, v)
}

// Parse reads a settings file's content. Like VS Code's, it may have
// comments (// and /* */) and trailing commas.
func Parse(b []byte) (Settings, error) {
	var s Settings
	if err := DecodeJSONC(b, &s); err != nil {
		return Settings{}, err
	}
	return s, nil
}

// Equal reports whether a and b are the same settings, as the file
// writes them.
func Equal(a, b Settings) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(ja, jb)
}

// Clone is a copy of s that shares no map or list with it.
func Clone(s Settings) (Settings, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return Settings{}, err
	}
	var c Settings
	return c, json.Unmarshal(raw, &c)
}

// Merge is theirs with mine's changes from base on top: every key whose
// value mine changed (a value that is not an object: a number, a list, a
// string) takes mine's, a key mine dropped goes, and every other key is
// theirs. It is how a change made in Penne lands on a file edited
// meanwhile.
func Merge(base, mine, theirs Settings) (Settings, error) {
	b, err := asObject(base)
	if err != nil {
		return Settings{}, err
	}
	m, err := asObject(mine)
	if err != nil {
		return Settings{}, err
	}
	out, err := asObject(theirs)
	if err != nil {
		return Settings{}, err
	}
	for _, c := range diff(b, m, nil) {
		c.applyTo(out)
	}
	return fromObject(out)
}

// asObject is s as the file's JSON object.
func asObject(s Settings) (map[string]any, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	obj := map[string]any{}
	return obj, json.Unmarshal(raw, &obj)
}

// change is one key set to a value that is not an object, or removed.
type change struct {
	path   []string
	value  any
	remove bool
}

// diff is the changes from base to mine, key by key (a missing object is
// an empty one), sorted by path.
func diff(base, mine map[string]any, at []string) []change {
	var out []change
	for _, k := range sortedKeys(base, mine) {
		path := append(slices.Clip(at), k)
		bv, inBase := base[k]
		mv, inMine := mine[k]
		bObj, bIsObj := bv.(map[string]any)
		mObj, mIsObj := mv.(map[string]any)
		switch {
		case (bIsObj || !inBase) && (mIsObj || !inMine):
			out = append(out, diff(orEmpty(bObj), orEmpty(mObj), path)...)
		case !inMine:
			out = append(out, change{path: path, remove: true})
		case !inBase || !reflect.DeepEqual(bv, mv):
			out = append(out, change{path: path, value: mv})
		}
	}
	return out
}

func sortedKeys(a, b map[string]any) []string {
	keys := slices.Collect(maps.Keys(a))
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// applyTo makes the change in obj, creating the objects on its way.
func (c change) applyTo(obj map[string]any) {
	for _, k := range c.path[:len(c.path)-1] {
		sub, ok := obj[k].(map[string]any)
		if !ok {
			if c.remove {
				return
			}
			sub = map[string]any{}
			obj[k] = sub
		}
		obj = sub
	}
	last := c.path[len(c.path)-1]
	if c.remove {
		delete(obj, last)
	} else {
		obj[last] = c.value
	}
}
