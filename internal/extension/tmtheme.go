package extension

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// A TextMate or Sublime Text .tmTheme is a property list: a name, and a
// settings array whose first entry without a scope colors the editor
// (background, foreground, caret, selection, lineHighlight) and whose
// others color scopes.

// importTmTheme converts a .tmTheme file.
func importTmTheme(name string, b []byte) (Built, error) {
	t, author, err := tmTheme(b, strings.TrimSuffix(name, ".tmTheme"))
	if err != nil {
		return Built{}, err
	}
	return themePack(SourceTextMate, t.Label, author, []Theme{t}, nil)
}

// tmTheme reads a .tmTheme's colors; label is its name when it has none.
func tmTheme(b []byte, label string) (Theme, string, error) {
	v, err := parsePlist(b)
	if err != nil {
		return Theme{}, "", err
	}
	root, ok := v.(map[string]any)
	if !ok {
		return Theme{}, "", errors.New("not a TextMate theme: no dictionary")
	}
	if n, _ := root["name"].(string); strings.TrimSpace(n) != "" {
		label = strings.TrimSpace(n)
	}
	author, _ := root["author"].(string)
	items, _ := root["settings"].([]any)
	f := found{}
	var rules []tokenRule
	for _, it := range items {
		d, _ := it.(map[string]any)
		set, _ := d["settings"].(map[string]any)
		str := func(k string) string { s, _ := set[k].(string); return s }
		scope, _ := d["scope"].(string)
		if strings.TrimSpace(scope) == "" {
			bg, okBg := parseColor(str("background"))
			f.set("Content", bg, okBg)
			fg, okFg := parseColor(str("foreground"))
			f.set("Text", fg, okFg)
			continue
		}
		rules = append(rules, tokenRule{scopes: strings.Split(scope, ","), fg: str("foreground")})
	}
	tokenColors(f, rules)
	t, err := f.finish(label, nil)
	return t, author, err
}

// parsePlist reads an XML property list into Go values: a dict is a
// map[string]any, an array []any, string, integer, real and date text,
// true and false bool.
func parsePlist(b []byte) (any, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	for {
		tok, err := d.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, errors.New("not a property list")
			}
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local != "plist" {
			return plistValue(d, se, 0)
		}
	}
}

func plistValue(d *xml.Decoder, se xml.StartElement, depth int) (any, error) {
	if depth > 64 {
		return nil, errors.New("property list nested too deeply")
	}
	switch se.Name.Local {
	case "dict":
		m := map[string]any{}
		key := ""
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "key" {
					var k string
					if err := d.DecodeElement(&k, &t); err != nil {
						return nil, err
					}
					key = strings.TrimSpace(k)
					continue
				}
				v, err := plistValue(d, t, depth+1)
				if err != nil {
					return nil, err
				}
				m[key] = v
			case xml.EndElement:
				return m, nil
			}
		}
	case "array":
		var out []any
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				v, err := plistValue(d, t, depth+1)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			case xml.EndElement:
				return out, nil
			}
		}
	case "true", "false":
		if err := d.Skip(); err != nil {
			return nil, err
		}
		return se.Name.Local == "true", nil
	default: // string, integer, real, date, data
		var s string
		if err := d.DecodeElement(&s, &se); err != nil {
			return nil, fmt.Errorf("property list %s: %w", se.Name.Local, err)
		}
		return s, nil
	}
}
