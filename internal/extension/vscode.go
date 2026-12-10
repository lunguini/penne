package extension

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/lunguini/penne/internal/syntax"
)

// A VS Code extension (.vsix) is a zip whose extension/package.json lists
// what it contributes. Penne takes the declarative parts: color themes,
// snippets, language configuration, TextMate grammars and icon themes;
// an extension's code (its main or browser entry) never runs.

// vsixRoot is where a .vsix keeps the extension.
const vsixRoot = "extension"

type vscodePackage struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Version     string `json:"version"`
	Publisher   string `json:"publisher"`
	Description string `json:"description"`
	Main        string `json:"main"`
	Browser     string `json:"browser"`
	Contributes struct {
		Themes []struct {
			ID, Label, Path string
			UITheme         string `json:"uiTheme"`
		} `json:"themes"`
		Snippets []struct {
			Language, Path string
		} `json:"snippets"`
		Languages []struct {
			ID            string   `json:"id"`
			Extensions    []string `json:"extensions"`
			Configuration string   `json:"configuration"`
		} `json:"languages"`
		Grammars []struct {
			Language  string `json:"language"`
			ScopeName string `json:"scopeName"`
			Path      string `json:"path"`
		} `json:"grammars"`
		IconThemes []struct {
			ID, Label, Path string
		} `json:"iconThemes"`
	} `json:"contributes"`
}

// ImportVSIX converts the VS Code extension at file; source says where it
// came from (SourceVSCode for a file, SourceOpenVSX for a download).
func ImportVSIX(file, source string) (Built, error) {
	a, err := openArchive(file)
	if err != nil {
		return Built{}, err
	}
	defer func() { _ = a.close() }()
	return importVSIX(a, source)
}

func importVSIX(a *archive, source string) (Built, error) {
	raw, err := a.file(vsixRoot + "/package.json")
	if err != nil {
		return Built{}, fmt.Errorf("not a VS Code extension: %w", err)
	}
	var pkg vscodePackage
	if err := decodeJSONC(raw, &pkg); err != nil {
		return Built{}, fmt.Errorf("package.json: %w", err)
	}
	if pkg.Name == "" || pkg.Publisher == "" {
		return Built{}, fmt.Errorf("package.json names no extension and publisher")
	}
	b := Built{Manifest: Manifest{
		ID: slug(pkg.Publisher) + "." + slug(pkg.Name), Name: cmpOr(pkg.DisplayName, pkg.Name),
		Version: pkg.Version, Publisher: pkg.Publisher, Description: pkg.Description, Source: source,
	}, Files: map[string][]byte{}}
	note := func(format string, args ...any) { b.Notes = append(b.Notes, fmt.Sprintf(format, args...)) }
	skip := func(format string, args ...any) { b.Skipped = append(b.Skipped, fmt.Sprintf(format, args...)) }
	c := pkg.Contributes
	for _, t := range c.Themes {
		th, err := vscodeTheme(a, t.Path, cmpOr(t.Label, t.ID), t.UITheme)
		if err != nil {
			skip("The theme %s was skipped: %v.", cmpOr(t.Label, t.ID, t.Path), err)
			continue
		}
		b.Contributes.Themes = append(b.Contributes.Themes, th)
	}
	for _, sn := range c.Snippets {
		if err := vscodeSnippets(a, sn.Language, sn.Path, &b.Contributes); err != nil {
			skip("The snippets in %s were skipped: %v.", sn.Path, err)
		}
	}
	for _, l := range c.Languages {
		lang, err := vscodeLanguage(a, l.ID, l.Extensions, l.Configuration)
		if err != nil {
			skip("The language settings for %s were skipped: %v.", l.ID, err)
			continue
		}
		b.Contributes.Languages = append(b.Contributes.Languages, lang)
	}
	for _, g := range c.Grammars {
		if err := keepAsset(a, &b, g.Path); err != nil {
			skip("The grammar %s was skipped: %v.", cmpOr(g.ScopeName, g.Path), err)
			continue
		}
		p, _ := resolve(vsixRoot, g.Path)
		b.Contributes.Grammars = append(b.Contributes.Grammars, Grammar{Language: penneLanguage(g.Language), ScopeName: g.ScopeName, Path: assetPath(p)})
	}
	if len(b.Contributes.Grammars) > 0 {
		note("Its grammars are kept but not used yet: Penne highlights with its own.")
	}
	for _, it := range c.IconThemes {
		if err := vscodeIconTheme(a, &b, it.Path); err != nil {
			skip("The icon theme %s was skipped: %v.", cmpOr(it.Label, it.ID), err)
			continue
		}
		p, _ := resolve(vsixRoot, it.Path)
		b.Contributes.IconThemes = append(b.Contributes.IconThemes, IconTheme{ID: it.ID, Label: cmpOr(it.Label, it.ID), Path: assetPath(p)})
	}
	if len(b.Contributes.IconThemes) > 0 {
		note("Its icon themes are kept but not drawn yet.")
	}
	if b.empty() {
		return Built{}, ErrNothing
	}
	return b, nil
}

// assetPath is an archive entry's place in the pack: under assets/, as
// it was under extension/, so a kept file's relative references still
// resolve.
func assetPath(entry string) string {
	return "assets/" + strings.TrimPrefix(entry, vsixRoot+"/")
}

// keepAsset copies the entry rel (relative to the extension) into b.
func keepAsset(a *archive, b *Built, rel string) error {
	p, ok := resolve(vsixRoot, rel)
	if !ok {
		return fmt.Errorf("%q is outside the extension", rel)
	}
	data, err := a.file(p)
	if err != nil {
		return err
	}
	b.Files[assetPath(p)] = data
	return nil
}

// vscodeThemeFile is a color theme file: workbench colors, token colors
// (inline, or a .tmTheme's path), and a theme it builds on.
type vscodeThemeFile struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Include     string            `json:"include"`
	Colors      map[string]string `json:"colors"`
	TokenColors json.RawMessage   `json:"tokenColors"`
}

// vscodeTheme converts the theme at rel; uiTheme is package.json's base
// ("vs-dark", "vs", "hc-black", "hc-light").
func vscodeTheme(a *archive, rel, label, uiTheme string) (Theme, error) {
	colors, rules, kind, err := readVSCodeTheme(a, vsixRoot, rel, 0)
	if err != nil {
		return Theme{}, err
	}
	f := workbenchColors(colors)
	tokenColors(f, rules)
	var dark *bool
	switch cmpOr(kind, uiTheme) {
	case "dark", "vs-dark", "hc-black", "hc":
		dark = new(true)
	case "light", "vs", "hc-light":
		dark = new(false)
	}
	return f.finish(label, dark)
}

// readVSCodeTheme reads the theme file rel under dir with what it
// includes first: its colors over theirs, its rules after theirs.
func readVSCodeTheme(a *archive, dir, rel string, depth int) (map[string]string, []tokenRule, string, error) {
	if depth > 8 {
		return nil, nil, "", fmt.Errorf("themes include each other too deeply")
	}
	p, ok := resolve(dir, rel)
	if !ok {
		return nil, nil, "", fmt.Errorf("%q is outside the extension", rel)
	}
	raw, err := a.file(p)
	if err != nil {
		return nil, nil, "", err
	}
	if strings.HasSuffix(strings.ToLower(p), ".tmtheme") {
		t, _, err := tmTheme(raw, "")
		if err != nil {
			return nil, nil, "", err
		}
		return map[string]string{"editor.background": t.Colors["Content"], "editor.foreground": t.Colors["Text"]}, tmRules(raw), "", nil
	}
	var tf vscodeThemeFile
	if err := decodeJSONC(raw, &tf); err != nil {
		return nil, nil, "", fmt.Errorf("%s: %w", path.Base(p), err)
	}
	colors, rules, kind := map[string]string{}, []tokenRule(nil), tf.Type
	if tf.Include != "" {
		c, r, k, err := readVSCodeTheme(a, path.Dir(p), tf.Include, depth+1)
		if err != nil {
			return nil, nil, "", err
		}
		colors, rules, kind = c, r, cmpOr(kind, k)
	}
	for k, v := range tf.Colors {
		colors[k] = v
	}
	own, err := vscodeTokenRules(a, path.Dir(p), tf.TokenColors)
	if err != nil {
		return nil, nil, "", err
	}
	return colors, append(rules, own...), kind, nil
}

// vscodeTokenRules reads tokenColors: rules inline, or a .tmTheme's path.
func vscodeTokenRules(a *archive, dir string, raw json.RawMessage) ([]tokenRule, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var rel string
	if json.Unmarshal(raw, &rel) == nil {
		p, ok := resolve(dir, rel)
		if !ok {
			return nil, fmt.Errorf("%q is outside the extension", rel)
		}
		b, err := a.file(p)
		if err != nil {
			return nil, err
		}
		return tmRules(b), nil
	}
	var items []struct {
		Scope    json.RawMessage `json:"scope"`
		Settings struct {
			Foreground string `json:"foreground"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("tokenColors: %w", err)
	}
	rules := make([]tokenRule, 0, len(items))
	for _, it := range items {
		rules = append(rules, tokenRule{scopes: stringOrList(it.Scope, ","), fg: it.Settings.Foreground})
	}
	return rules, nil
}

// tmRules are a .tmTheme's scope rules (none when it does not read).
func tmRules(b []byte) []tokenRule {
	v, err := parsePlist(b)
	if err != nil {
		return nil
	}
	root, _ := v.(map[string]any)
	items, _ := root["settings"].([]any)
	var rules []tokenRule
	for _, it := range items {
		d, _ := it.(map[string]any)
		scope, _ := d["scope"].(string)
		set, _ := d["settings"].(map[string]any)
		fg, _ := set["foreground"].(string)
		if strings.TrimSpace(scope) != "" {
			rules = append(rules, tokenRule{scopes: strings.Split(scope, ","), fg: fg})
		}
	}
	return rules
}

// workbenchRoles are, for each scheme role, the VS Code workbench colors
// that stand for it, the best first.
var workbenchRoles = []struct {
	role     string
	keys     []string
	colorful bool // the first with a hue wins (an accent)
}{
	{"Content", []string{"editor.background"}, false},
	{"Text", []string{"editor.foreground", "foreground"}, false},
	{"Chrome", []string{"sideBar.background", "activityBar.background", "panel.background", "editorGroupHeader.tabsBackground"}, false},
	{"Canvas", []string{"titleBar.activeBackground", "editorGroupHeader.tabsBackground", "sideBar.background"}, false},
	{"Field", []string{"input.background", "dropdown.background"}, false},
	{"Raised", []string{"editorWidget.background", "menu.background", "editorSuggestWidget.background", "quickInput.background"}, false},
	{"TextSecondary", []string{"descriptionForeground", "sideBar.foreground", "tab.inactiveForeground"}, false},
	{"TextMuted", []string{"editorLineNumber.foreground"}, false},
	{"Accent", []string{"textLink.foreground", "button.background", "focusBorder", "activityBarBadge.background", "progressBar.background", "tab.activeBorder"}, true},
	{"Info", []string{"editorInfo.foreground", "notificationsInfoIcon.foreground"}, false},
	{"Success", []string{"gitDecoration.addedResourceForeground", "terminal.ansiGreen"}, false},
	{"Warning", []string{"editorWarning.foreground", "list.warningForeground", "terminal.ansiYellow"}, false},
	{"Danger", []string{"editorError.foreground", "errorForeground", "list.errorForeground", "terminal.ansiRed"}, false},
}

// workbenchColors reads the scheme roles from a theme's colors; keys it
// does not know are ignored.
func workbenchColors(colors map[string]string) found {
	f := found{}
	for _, r := range workbenchRoles {
		vals := make([]string, 0, len(r.keys))
		for _, k := range r.keys {
			vals = append(vals, colors[k])
		}
		if r.colorful {
			c, ok := firstColorful(vals...)
			f.set(r.role, c, ok)
			continue
		}
		for _, v := range vals {
			c, ok := parseColor(v)
			f.set(r.role, c, ok)
		}
	}
	return f
}

// vscodeSnippets reads a snippets file into c's snippets for lang (or
// each snippet's own scope when the contribution names no language).
func vscodeSnippets(a *archive, lang, rel string, c *Contributes) error {
	p, ok := resolve(vsixRoot, rel)
	if !ok {
		return fmt.Errorf("%q is outside the extension", rel)
	}
	raw, err := a.file(p)
	if err != nil {
		return err
	}
	var file map[string]struct {
		Prefix      json.RawMessage `json:"prefix"`
		Body        json.RawMessage `json:"body"`
		Description string          `json:"description"`
		Scope       string          `json:"scope"`
	}
	if err := decodeJSONC(raw, &file); err != nil {
		return err
	}
	for _, name := range sortedKeys(file) {
		sn := file[name]
		body := strings.Join(stringOrList(sn.Body, ""), "\n")
		if strings.TrimSpace(body) == "" {
			continue
		}
		langs := []string{lang}
		if lang == "" {
			langs = strings.Split(sn.Scope, ",")
		}
		for _, l := range langs {
			l = penneLanguage(l)
			if l == "" {
				continue
			}
			for _, prefix := range stringOrList(sn.Prefix, "") {
				if prefix = strings.TrimSpace(prefix); prefix == "" {
					continue
				}
				if c.Snippets == nil {
					c.Snippets = map[string]map[string]Snippet{}
				}
				if c.Snippets[l] == nil {
					c.Snippets[l] = map[string]Snippet{}
				}
				c.Snippets[l][prefix] = Snippet{Body: body, Description: cmpOr(sn.Description, name)}
			}
		}
	}
	return nil
}

// vscodeLanguage reads a language's configuration file (rel, may be "").
func vscodeLanguage(a *archive, id string, exts []string, rel string) (Language, error) {
	l := Language{ID: penneLanguage(id), Extensions: exts}
	if l.ID == "" {
		return l, fmt.Errorf("no language id")
	}
	if rel == "" {
		if len(exts) == 0 {
			return l, fmt.Errorf("no configuration")
		}
		return l, nil
	}
	p, ok := resolve(vsixRoot, rel)
	if !ok {
		return l, fmt.Errorf("%q is outside the extension", rel)
	}
	raw, err := a.file(p)
	if err != nil {
		return l, err
	}
	var cfg struct {
		Comments struct {
			LineComment  json.RawMessage `json:"lineComment"`
			BlockComment []string        `json:"blockComment"`
		} `json:"comments"`
		Brackets         [][]string        `json:"brackets"`
		AutoClosingPairs []json.RawMessage `json:"autoClosingPairs"`
		SurroundingPairs []json.RawMessage `json:"surroundingPairs"`
		WordPattern      json.RawMessage   `json:"wordPattern"`
		Indentation      struct {
			Increase json.RawMessage `json:"increaseIndentPattern"`
			Decrease json.RawMessage `json:"decreaseIndentPattern"`
		} `json:"indentationRules"`
	}
	if err := decodeJSONC(raw, &cfg); err != nil {
		return l, err
	}
	l.LineComment = patternOf(cfg.Comments.LineComment, "comment")
	if bc := cfg.Comments.BlockComment; len(bc) == 2 && bc[0] != "" && bc[1] != "" {
		l.BlockComment = [2]string{bc[0], bc[1]}
	}
	for _, br := range cfg.Brackets {
		if len(br) == 2 {
			l.Brackets = append(l.Brackets, [2]string{br[0], br[1]})
		}
	}
	l.AutoClosingPairs = pairsOf(cfg.AutoClosingPairs)
	l.SurroundingPairs = pairsOf(cfg.SurroundingPairs)
	l.WordPattern = patternOf(cfg.WordPattern, "pattern")
	l.IncreaseIndent = patternOf(cfg.Indentation.Increase, "pattern")
	l.DecreaseIndent = patternOf(cfg.Indentation.Decrease, "pattern")
	return l, nil
}

// pairsOf reads pairs written ["(", ")"] or {"open": "(", "close": ")"}.
func pairsOf(raws []json.RawMessage) [][2]string {
	var out [][2]string
	for _, raw := range raws {
		var list []string
		if json.Unmarshal(raw, &list) == nil {
			if len(list) == 2 {
				out = append(out, [2]string{list[0], list[1]})
			}
			continue
		}
		var obj struct{ Open, Close string }
		if json.Unmarshal(raw, &obj) == nil && obj.Open != "" && obj.Close != "" {
			out = append(out, [2]string{obj.Open, obj.Close})
		}
	}
	return out
}

// patternOf reads a value written as a string or as an object holding it
// under key ({"pattern": "…"}, {"comment": "//"}).
func patternOf(raw json.RawMessage, key string) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		_ = json.Unmarshal(obj[key], &s)
	}
	return s
}

// vscodeIconTheme keeps an icon theme's definition and the pictures it
// names (SVG and PNG); font glyphs are left out, as Penne cannot draw
// them.
func vscodeIconTheme(a *archive, b *Built, rel string) error {
	p, ok := resolve(vsixRoot, rel)
	if !ok {
		return fmt.Errorf("%q is outside the extension", rel)
	}
	raw, err := a.file(p)
	if err != nil {
		return err
	}
	var def struct {
		IconDefinitions map[string]struct {
			IconPath      string `json:"iconPath"`
			FontCharacter string `json:"fontCharacter"`
		} `json:"iconDefinitions"`
	}
	if err := decodeJSONC(raw, &def); err != nil {
		return err
	}
	b.Files[assetPath(p)] = raw
	fonts := false
	for _, id := range sortedKeys(def.IconDefinitions) {
		d := def.IconDefinitions[id]
		if d.FontCharacter != "" {
			fonts = true
		}
		ext := strings.ToLower(path.Ext(d.IconPath))
		if d.IconPath == "" || ext != ".svg" && ext != ".png" {
			continue
		}
		icon, ok := resolve(path.Dir(p), d.IconPath)
		if !ok {
			return fmt.Errorf("icon %q is outside the extension", d.IconPath)
		}
		data, err := a.file(icon)
		if err != nil {
			return err
		}
		b.Files[assetPath(icon)] = data
	}
	if fonts {
		b.Notes = append(b.Notes, "Icons drawn from a font are left out.")
	}
	return nil
}

// vscodeLanguages are VS Code language ids that Penne names otherwise.
var vscodeLanguages = map[string]string{
	"shellscript": "bash", "typescriptreact": "tsx", "javascriptreact": "jsx", "makefile": "make",
	"plaintext": "", "csharp": "c_sharp", "objective-c": "objc", "dockercompose": "yaml", "jsonc": "json",
}

// penneLanguage is a VS Code language id as Penne names the language: its
// grammar's name when Penne has one, else the id itself (lower case).
func penneLanguage(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if v, ok := vscodeLanguages[id]; ok {
		id = v
	}
	if id == "" {
		return ""
	}
	if canonical, ok := syntax.ResolveLanguage(id); ok {
		return canonical
	}
	return id
}

// decodeJSONC reads JSON with comments and trailing commas, as VS Code's
// files are written, into v.
func decodeJSONC(b []byte, v any) error {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	plain, err := hujson.Standardize(slices.Clone(b))
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, v)
}

// stringOrList reads a string or a list of strings; a string is split at
// sep when sep is set.
func stringOrList(raw json.RawMessage, sep string) []string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if sep == "" {
			return []string{s}
		}
		return strings.Split(s, sep)
	}
	var list []string
	_ = json.Unmarshal(raw, &list)
	return list
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// cmpOr is the first of vs that is not blank.
func cmpOr(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
