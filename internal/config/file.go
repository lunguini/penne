package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
)

// Parse reads a settings file's content. Like VS Code's, it may have
// comments (// and /* */) and trailing commas; comments reports whether
// it has comments, which Save would not keep.
func Parse(b []byte) (s Settings, comments bool, err error) {
	plain, comments, err := stripJSONC(b)
	if err != nil {
		return Settings{}, false, err
	}
	if err := json.Unmarshal(plain, &s); err != nil {
		return Settings{}, false, err
	}
	return s, comments, nil
}

var errOpenComment = errors.New("a /* comment is not closed")

// stripJSONC is b as plain JSON: its comments blanked (line breaks kept,
// so a syntax error's place is still right) and its trailing commas
// dropped; comments reports whether it had any.
func stripJSONC(b []byte) (out []byte, comments bool, err error) {
	out = make([]byte, 0, len(b))
	comma := -1 // the index in out of a comma that may be trailing
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == '"':
			comma = -1
			j := i + 1
			for ; j < len(b) && b[j] != '"'; j++ {
				if b[j] == '\\' {
					j++
				}
			}
			end := min(j+1, len(b))
			out = append(out, b[i:end]...)
			i = end - 1
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			comments = true
			for i < len(b) && b[i] != '\n' {
				out = append(out, ' ')
				i++
			}
			i-- // the line break is the loop's
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			comments = true
			end := bytes.Index(b[i+2:], []byte("*/"))
			if end < 0 {
				return nil, false, errOpenComment
			}
			for _, r := range b[i : i+2+end+2] {
				if r == '\n' {
					out = append(out, '\n')
				} else {
					out = append(out, ' ')
				}
			}
			i += 2 + end + 1
		case c == ',':
			comma = len(out)
			out = append(out, c)
		case c == '}' || c == ']':
			if comma >= 0 {
				out[comma] = ' '
			}
			comma = -1
			out = append(out, c)
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			out = append(out, c)
		default:
			comma = -1
			out = append(out, c)
		}
	}
	return out, comments, nil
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
	applyChanges(b, m, out)
	raw, err := json.Marshal(out)
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	return s, json.Unmarshal(raw, &s)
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

// applyChanges sets in out every change from base to mine, key by key
// (a missing object is an empty one), and reports whether there was one.
func applyChanges(base, mine, out map[string]any) bool {
	changed := false
	keys := map[string]bool{}
	for k := range base {
		keys[k] = true
	}
	for k := range mine {
		keys[k] = true
	}
	for k := range keys {
		bv, inBase := base[k]
		mv, inMine := mine[k]
		bObj, bIsObj := bv.(map[string]any)
		mObj, mIsObj := mv.(map[string]any)
		switch {
		case (bIsObj || !inBase) && (mIsObj || !inMine):
			sub, ok := out[k].(map[string]any)
			if !ok {
				sub = map[string]any{}
			}
			if !applyChanges(orEmpty(bObj), orEmpty(mObj), sub) {
				continue // out's own, whatever it is
			}
			changed = true
			if len(sub) == 0 {
				delete(out, k)
			} else {
				out[k] = sub
			}
		case !inMine:
			changed = true
			delete(out, k)
		case !inBase || !reflect.DeepEqual(bv, mv):
			changed = true
			out[k] = mv
		}
	}
	return changed
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
