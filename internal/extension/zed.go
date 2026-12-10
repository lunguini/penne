package extension

import (
	"errors"
	"fmt"
	"strings"

	"github.com/lunguini/penne/internal/config"
)

// A Zed theme file is a family: a name, an author, and themes each with
// an appearance and a style of dotted keys ("editor.background") and a
// syntax table of highlight names to colors.

type zedFamily struct {
	Name   string `json:"name"`
	Author string `json:"author"`
	Themes []struct {
		Name       string         `json:"name"`
		Appearance string         `json:"appearance"`
		Style      map[string]any `json:"style"`
	} `json:"themes"`
}

// zedRoles are, for each scheme role, the Zed style keys that stand for
// it, the best first.
var zedRoles = []struct {
	role string
	keys []string
}{
	{"Content", []string{"editor.background", "background"}},
	{"Text", []string{"editor.foreground", "text"}},
	{"Chrome", []string{"panel.background", "surface.background", "title_bar.background"}},
	{"Canvas", []string{"background", "title_bar.background"}},
	{"Field", []string{"element.background", "editor.background"}},
	{"Raised", []string{"elevated_surface.background", "surface.background"}},
	{"TextSecondary", []string{"text.muted"}},
	{"TextMuted", []string{"editor.line_number", "text.placeholder"}},
	{"Accent", []string{"text.accent", "border.focused", "icon.accent"}},
	{"Info", []string{"info"}},
	{"Success", []string{"success", "created"}},
	{"Warning", []string{"warning", "modified"}},
	{"Danger", []string{"error", "deleted"}},
}

// zedSyntax are the scheme's syntax roles by Zed highlight name.
var zedSyntax = []struct{ role, name string }{
	{"Keyword", "keyword"}, {"Type", "type"}, {"Function", "function"}, {"String", "string"},
	{"Number", "number"}, {"Constant", "constant"}, {"Constant", "boolean"}, {"Comment", "comment"},
	{"Operator", "operator"}, {"Tag", "tag"}, {"Attribute", "attribute"},
}

// importZed converts a Zed theme family file.
func importZed(name string, b []byte) (Built, error) {
	var fam zedFamily
	if err := config.DecodeJSONC(b, &fam); err != nil {
		return Built{}, fmt.Errorf("%s: %w", name, err)
	}
	if len(fam.Themes) == 0 {
		return Built{}, errors.New(name + " is not a Zed theme: it has no themes")
	}
	var themes []Theme
	var notes []string
	for _, zt := range fam.Themes {
		f := found{}
		str := func(k string) string { s, _ := zt.Style[k].(string); return s }
		for _, r := range zedRoles {
			for _, k := range r.keys {
				c, ok := parseColor(str(k))
				f.set(r.role, c, ok)
			}
		}
		syn, _ := zt.Style["syntax"].(map[string]any)
		for _, s := range zedSyntax {
			entry, _ := syn[s.name].(map[string]any)
			v, _ := entry["color"].(string)
			c, ok := parseColor(v)
			f.set(s.role, c, ok)
		}
		var dark *bool
		switch strings.ToLower(zt.Appearance) {
		case "dark":
			dark = new(true)
		case "light":
			dark = new(false)
		}
		t, err := f.finish(cmpOr(zt.Name, fam.Name), dark)
		if err != nil {
			notes = append(notes, "The theme "+zt.Name+" was skipped: "+err.Error()+".")
			continue
		}
		themes = append(themes, t)
	}
	return themePack(SourceZed, cmpOr(fam.Name, strings.TrimSuffix(name, ".json")), fam.Author, themes, notes)
}
