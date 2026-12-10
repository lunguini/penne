package extension

import (
	"encoding/xml"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/config"
)

// An IntelliJ theme is a .theme.json (the interface's colors, by
// component key, and a dark flag) that names an editor color scheme, an
// .icls/.xml file of attributes (TEXT, DEFAULT_KEYWORD…) and colors. A
// theme plugin is a .jar holding both; a scheme can also come alone.

type intellijTheme struct {
	Name         string         `json:"name"`
	Dark         *bool          `json:"dark"`
	Author       string         `json:"author"`
	EditorScheme string         `json:"editorScheme"`
	Colors       map[string]any `json:"colors"`
	UI           map[string]any `json:"ui"`
}

type intellijScheme struct {
	Name   string `xml:"name,attr"`
	Parent string `xml:"parent_scheme,attr"`
	Colors []struct {
		Name  string `xml:"name,attr"`
		Value string `xml:"value,attr"`
	} `xml:"colors>option"`
	Attributes []struct {
		Name   string `xml:"name,attr"`
		Values []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:"value,attr"`
		} `xml:"value>option"`
	} `xml:"attributes>option"`
}

// intellijUI are, for each scheme role, the interface keys that stand for
// it, the best first.
var intellijUI = []struct {
	role string
	keys []string
}{
	{"Content", []string{"EditorPane.background", "*.background"}},
	{"Text", []string{"*.foreground", "Label.foreground"}},
	{"Chrome", []string{"Panel.background", "ToolWindow.background", "*.background"}},
	{"Canvas", []string{"MainWindow.background", "MainToolbar.background", "Panel.background"}},
	{"Field", []string{"TextField.background", "ComboBox.nonEditableBackground"}},
	{"Raised", []string{"Popup.background", "PopupMenu.background"}},
	{"TextSecondary", []string{"*.infoForeground", "Label.infoForeground", "Component.infoForeground"}},
	{"Accent", []string{"Link.activeForeground", "*.accentColor", "Component.focusColor", "Button.default.startBackground"}},
}

// intellijAttributes are the scheme's syntax roles by attribute, the best
// first.
var intellijAttributes = []struct {
	role  string
	names []string
}{
	{"Keyword", []string{"DEFAULT_KEYWORD"}},
	{"Type", []string{"DEFAULT_CLASS_NAME", "DEFAULT_INTERFACE_NAME"}},
	{"Function", []string{"DEFAULT_FUNCTION_DECLARATION", "DEFAULT_INSTANCE_METHOD"}},
	{"String", []string{"DEFAULT_STRING"}},
	{"Number", []string{"DEFAULT_NUMBER"}},
	{"Constant", []string{"DEFAULT_CONSTANT", "DEFAULT_STATIC_FIELD"}},
	{"Comment", []string{"DEFAULT_LINE_COMMENT", "DEFAULT_BLOCK_COMMENT"}},
	{"Operator", []string{"DEFAULT_OPERATION_SIGN"}},
	{"Tag", []string{"DEFAULT_TAG", "HTML_TAG_NAME", "XML_TAG_NAME"}},
	{"Attribute", []string{"DEFAULT_ATTRIBUTE", "HTML_ATTRIBUTE_NAME"}},
	{"Danger", []string{"ERRORS_ATTRIBUTES"}},
}

// ImportIntelliJ converts an IntelliJ theme: a .theme.json (with the
// scheme it names beside it), a scheme alone (.icls, .xml), or a theme
// plugin (.jar, .zip).
func ImportIntelliJ(file string) (Built, error) {
	name := strings.ToLower(filepath.Base(file))
	if strings.HasSuffix(name, ".jar") || strings.HasSuffix(name, ".zip") {
		a, err := openArchive(file)
		if err != nil {
			return Built{}, err
		}
		defer func() { _ = a.close() }()
		return intellijPlugin(a, filepath.Base(file))
	}
	b, err := readLimited(file)
	if err != nil {
		return Built{}, err
	}
	if !strings.HasSuffix(name, ".theme.json") {
		t, err := intellijFromScheme(nil, b, nil)
		if err != nil {
			return Built{}, err
		}
		return themePack(SourceIntelliJ, t.Label, "", []Theme{t}, nil)
	}
	// The scheme a loose theme names is looked for beside it.
	scheme := func(ref string) ([]byte, error) {
		return readLimited(filepath.Join(filepath.Dir(file), path.Base(ref)))
	}
	t, author, notes, err := intellijThemeFile(b, scheme)
	if err != nil {
		return Built{}, err
	}
	return themePack(SourceIntelliJ, t.Label, author, []Theme{t}, notes)
}

// intellijPlugin converts the themes in a plugin archive: each
// .theme.json with its scheme, else the schemes alone.
func intellijPlugin(a *archive, label string) (Built, error) {
	var themes []Theme
	var notes []string
	author := ""
	for name := range a.files {
		if !strings.HasSuffix(strings.ToLower(name), ".theme.json") {
			continue
		}
		b, err := a.file(name)
		if err != nil {
			return Built{}, err
		}
		scheme := func(ref string) ([]byte, error) {
			p, ok := entryName(strings.TrimPrefix(ref, "/"))
			if !ok {
				return nil, fmt.Errorf("%q is outside the plugin", ref)
			}
			return a.file(p)
		}
		t, by, n, err := intellijThemeFile(b, scheme)
		notes = append(notes, n...)
		if err != nil {
			notes = append(notes, path.Base(name)+" was skipped: "+err.Error()+".")
			continue
		}
		themes, author = append(themes, t), cmpOr(author, by)
	}
	if len(themes) == 0 {
		for name := range a.files {
			lower := strings.ToLower(name)
			scheme := strings.HasSuffix(lower, ".icls") || strings.HasSuffix(lower, ".xml") && !strings.HasPrefix(lower, "meta-inf/")
			if !scheme {
				continue
			}
			b, err := a.file(name)
			if err != nil {
				return Built{}, err
			}
			if t, err := intellijFromScheme(nil, b, nil); err == nil {
				themes = append(themes, t)
			}
		}
	}
	slices.SortFunc(themes, func(x, y Theme) int { return strings.Compare(x.Label, y.Label) })
	if len(themes) == 0 {
		return Built{}, ErrNothing
	}
	pack := strings.TrimSuffix(strings.TrimSuffix(label, ".jar"), ".zip")
	if len(themes) == 1 {
		pack = themes[0].Label
	}
	return themePack(SourceIntelliJ, pack, author, themes, notes)
}

// intellijThemeFile reads a .theme.json and the scheme it names (scheme
// reads it by its reference).
func intellijThemeFile(b []byte, scheme func(string) ([]byte, error)) (Theme, string, []string, error) {
	var th intellijTheme
	if err := config.DecodeJSONC(b, &th); err != nil {
		return Theme{}, "", nil, err
	}
	ui := map[string]string{}
	flattenUI("", th.UI, th.Colors, ui)
	var notes []string
	var schemeXML []byte
	if th.EditorScheme != "" {
		var err error
		if schemeXML, err = scheme(th.EditorScheme); err != nil {
			notes = append(notes, "Its editor scheme "+path.Base(th.EditorScheme)+" was not found, so code takes the interface's colors.")
			schemeXML = nil
		}
	}
	t, err := intellijFromScheme(ui, schemeXML, th.Dark)
	if err != nil {
		return Theme{}, "", notes, err
	}
	if th.Name != "" {
		t.Label = th.Name
	}
	return t, th.Author, notes, nil
}

// intellijFromScheme is a theme of interface colors ui (may be nil) and
// a scheme's XML (may be nil); dark is the theme's flag (nil: the
// scheme's parent tells, else the ground).
func intellijFromScheme(ui map[string]string, schemeXML []byte, dark *bool) (Theme, error) {
	f := found{}
	label := ""
	if schemeXML != nil {
		var sc intellijScheme
		if err := xml.Unmarshal(schemeXML, &sc); err != nil {
			return Theme{}, fmt.Errorf("not an IntelliJ color scheme: %w", err)
		}
		if sc.Name == "" && len(sc.Attributes) == 0 {
			return Theme{}, errors.New("not an IntelliJ color scheme")
		}
		label = strings.TrimPrefix(sc.Name, "_@user_")
		attr := map[string]map[string]string{}
		for _, a := range sc.Attributes {
			vals := map[string]string{}
			for _, v := range a.Values {
				vals[v.Name] = v.Value
			}
			attr[a.Name] = vals
		}
		fg, ok := intellijColor(attr["TEXT"]["FOREGROUND"])
		f.set("Text", fg, ok)
		bg, ok := intellijColor(attr["TEXT"]["BACKGROUND"])
		f.set("Content", bg, ok)
		for _, c := range sc.Colors {
			if c.Name == "LINE_NUMBERS_COLOR" {
				v, ok := intellijColor(c.Value)
				f.set("TextMuted", v, ok)
			}
		}
		for _, r := range intellijAttributes {
			for _, n := range r.names {
				key := "FOREGROUND"
				if r.role == "Danger" {
					key = "EFFECT_COLOR"
				}
				v, ok := intellijColor(attr[n][key])
				f.set(r.role, v, ok)
			}
		}
		if dark == nil && sc.Parent != "" {
			parent := strings.ToLower(sc.Parent)
			d := strings.Contains(parent, "dar"+"cula") || strings.Contains(parent, "dark") // IntelliJ's dark scheme is spelled so
			dark = &d
		}
	}
	for _, r := range intellijUI {
		for _, k := range r.keys {
			c, ok := parseColor(ui[k])
			f.set(r.role, c, ok)
		}
	}
	return f.finish(cmpOr(label, "IntelliJ theme"), dark)
}

// flattenUI writes a theme's nested ui table as dotted keys
// ("Panel.background"), named colors resolved through colors.
func flattenUI(prefix string, ui, colors map[string]any, out map[string]string) {
	for k, v := range ui {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		switch v := v.(type) {
		case map[string]any:
			flattenUI(key, v, colors, out)
		case string:
			if named, ok := colors[v].(string); ok {
				v = named
			}
			out[key] = v
		}
	}
}

// intellijColor reads a scheme's color: hex without "#", leading zeros
// left out ("0" is black).
func intellijColor(v string) (c color.NRGBA, ok bool) {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 8 {
		return c, false
	}
	if len(v) < 6 {
		v = strings.Repeat("0", 6-len(v)) + v
	}
	return parseColor(v)
}

// readLimited reads a single file within the size limit.
func readLimited(p string) ([]byte, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if st.Size() > maxFile {
		return nil, fmt.Errorf("%s is larger than %d MB", filepath.Base(p), maxFile>>20)
	}
	return os.ReadFile(p)
}
