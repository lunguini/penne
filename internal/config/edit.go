package config

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/tailscale/hujson"
)

// Edit is a settings file's content src with mine's changes from base
// made in it, as Merge makes them, and nothing else touched: its
// comments, trailing commas, keys' order and layout, and keys Penne does
// not know, stay. A changed value is replaced where it is; a new key goes
// last in its object (made if missing), laid out as its neighbors; a key
// set back to its default goes, and so does an object it leaves empty.
// An empty src is written whole.
func Edit(src []byte, base, mine Settings) ([]byte, error) {
	if t := bytes.TrimSpace(src); len(t) == 0 || string(t) == "{}" {
		merged, err := Merge(base, mine, Settings{})
		if err != nil {
			return nil, err
		}
		b, err := json.MarshalIndent(merged, "", "  ")
		return append(b, '\n'), err
	}
	b, err := asObject(base)
	if err != nil {
		return nil, err
	}
	m, err := asObject(mine)
	if err != nil {
		return nil, err
	}
	changes := diff(b, m, nil)
	if len(changes) == 0 {
		return src, nil
	}
	root, err := hujson.Parse(src)
	if err != nil {
		return nil, err
	}
	unit := indentUnit(root)
	for _, c := range changes {
		if err := c.edit(&root, unit); err != nil {
			return nil, err
		}
	}
	return root.Pack(), nil
}

// edit makes the change in the file's root.
func (c change) edit(root *hujson.Value, unit string) error {
	if c.remove {
		if root.Find(pointer(c.path)) == nil {
			return nil
		}
		if err := removeMember(root, c.path); err != nil {
			return err
		}
		// An object left empty goes too, unless it holds a comment.
		for p := c.path[:len(c.path)-1]; len(p) > 0; p = p[:len(p)-1] {
			obj, ok := root.Find(pointer(p)).Value.(*hujson.Object)
			if !ok || len(obj.Members) > 0 || !obj.AfterExtra.IsStandard() {
				break
			}
			if err := removeMember(root, p); err != nil {
				return err
			}
		}
		return nil
	}
	cur, indent := root, ""
	for i, k := range c.path {
		obj, ok := cur.Value.(*hujson.Object)
		if !ok { // not an object (null, say): it becomes one with the change
			value, err := layOut(nest(c.path[i:], c.value), indent, unit, false)
			if err != nil {
				return err
			}
			if i == 0 { // the whole file (null): a patch cannot replace the root
				v, err := hujson.Parse(value)
				if err != nil {
					return err
				}
				v.BeforeExtra, v.AfterExtra = root.BeforeExtra, root.AfterExtra
				*root = v
				return nil
			}
			return root.Patch(patchOp("replace", pointer(c.path[:i]), value))
		}
		inner, inline := memberIndent(obj, indent, unit)
		at := memberAt(obj, k)
		if at < 0 { // a new key, last, with the rest of the path in it
			value, err := layOut(nest(c.path[i+1:], c.value), inner, unit, inline)
			if err != nil {
				return err
			}
			trailing := len(obj.Members) > 0 && obj.Members[len(obj.Members)-1].Value.AfterExtra != nil
			if err := root.Patch(patchOp("add", pointer(c.path[:i+1]), value)); err != nil {
				return err
			}
			obj = root.Find(pointer(c.path[:i])).Value.(*hujson.Object)
			placeLast(obj, indent, inner, inline, trailing)
			return nil
		}
		if i == len(c.path)-1 {
			value, err := layOut(c.value, inner, unit, inline)
			if err != nil {
				return err
			}
			return root.Patch(patchOp("replace", pointer(c.path), value))
		}
		cur, indent = &obj.Members[at].Value, inner
	}
	return nil
}

// removeMember removes the member at path, its object's trailing comma
// kept.
func removeMember(root *hujson.Value, path []string) error {
	obj, _ := root.Find(pointer(path[:len(path)-1])).Value.(*hujson.Object)
	trailing := obj != nil && len(obj.Members) > 1 && obj.Members[len(obj.Members)-1].Value.AfterExtra != nil
	if err := root.Patch(patchOp("remove", pointer(path), nil)); err != nil {
		return err
	}
	if trailing && obj.Members[len(obj.Members)-1].Value.AfterExtra == nil {
		obj.Members[len(obj.Members)-1].Value.AfterExtra = hujson.Extra{}
	}
	return nil
}

// nest is value under the keys of path, outermost first.
func nest(path []string, value any) any {
	for i := len(path) - 1; i >= 0; i-- {
		value = map[string]any{path[i]: value}
	}
	return value
}

// layOut is v as JSON for a member at indent: over lines indented by unit,
// or on one line (inline).
func layOut(v any, indent, unit string, inline bool) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if !inline {
		enc.SetIndent(indent, unit)
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := bytes.TrimRight(buf.Bytes(), "\n")
	if inline {
		return hujson.Format(b) // a space after each comma and colon
	}
	return b, nil
}

// memberIndent is the indent of obj's members (obj is at indent), and
// whether they are on one line with it.
func memberIndent(obj *hujson.Object, indent, unit string) (string, bool) {
	if len(obj.Members) == 0 {
		return indent + unit, false
	}
	before := string(obj.Members[0].Name.BeforeExtra)
	nl := strings.LastIndexByte(before, '\n')
	if nl < 0 {
		return "", true
	}
	return before[nl+1:], false
}

// indentUnit is one level of the file's indent: its first member's, or
// two spaces.
func indentUnit(root hujson.Value) string {
	if obj, ok := root.Value.(*hujson.Object); ok {
		if in, inline := memberIndent(obj, "", "  "); !inline && in != "" && strings.Trim(in, " \t") == "" {
			return in
		}
	}
	return "  "
}

// placeLast lays out the member just added last to obj (at indent):
// on a line of its own at inner, or after a space (inline), with a
// trailing comma when the last member had one.
func placeLast(obj *hujson.Object, indent, inner string, inline, trailing bool) {
	m := &obj.Members[len(obj.Members)-1]
	before := strings.TrimRight(string(m.Name.BeforeExtra), " \t\n") // a comment moved there stays
	if inline {
		m.Name.BeforeExtra = hujson.Extra(before + " ")
	} else {
		m.Name.BeforeExtra = hujson.Extra(before + "\n" + inner)
		if !strings.Contains(string(obj.AfterExtra), "\n") {
			obj.AfterExtra = hujson.Extra(strings.TrimRight(string(obj.AfterExtra), " \t") + "\n" + indent)
		}
	}
	m.Value.BeforeExtra = hujson.Extra(" ")
	if trailing {
		m.Value.AfterExtra = hujson.Extra{}
	}
}

func memberAt(obj *hujson.Object, name string) int {
	for i, m := range obj.Members {
		if lit, ok := m.Name.Value.(hujson.Literal); ok && lit.String() == name {
			return i
		}
	}
	return -1
}

// pointer is path as a JSON pointer.
func pointer(path []string) string {
	var b strings.Builder
	for _, k := range path {
		b.WriteByte('/')
		b.WriteString(strings.NewReplacer("~", "~0", "/", "~1").Replace(k))
	}
	return b.String()
}

// patchOp is a JSON Patch of one operation; value is HuJSON, kept as it
// is laid out.
func patchOp(op, path string, value []byte) []byte {
	p, _ := json.Marshal(path)
	b := []byte(`[{"op": "` + op + `", "path": ` + string(p))
	if value != nil {
		b = append(append(append(b, `, "value": `...), value...), '}')
	} else {
		b = append(b, '}')
	}
	return append(b, ']')
}
