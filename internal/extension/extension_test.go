package extension

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte/theme"
)

// zipDir zips the files under dir (slash paths relative to it) into a
// new file, adding extra entries as given (name → content).
func zipDir(t *testing.T, dir string, extra map[string]string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "fixture.vsix")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		w, err := z.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range extra {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return out
}

func fixtureVSIX(t *testing.T) string {
	t.Helper()
	return zipDir(t, filepath.Join("testdata", "vsix"), nil)
}

func TestImportVSIXThemeSnippetsLanguage(t *testing.T) {
	t.Parallel()
	b, err := Import(fixtureVSIX(t))
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != "lunguini-fixtures.harbor" || b.Name != "Harbor Theme & Tools" || b.Version != "1.4.2" || b.Source != SourceVSCode {
		t.Fatalf("manifest = %+v", b.Manifest)
	}
	// The theme: the include's colors under its own, tokens matched by
	// TextMate's longest-prefix rule, unknown keys ignored.
	if len(b.Contributes.Themes) != 1 {
		t.Fatalf("themes = %+v (the missing file is skipped with a note)", b.Contributes.Themes)
	}
	th := b.Contributes.Themes[0]
	want := map[string]string{
		"Content": "#1e2533", "Chrome": "#161c27", "Text": "#d8dee9", "TextMuted": "#4c566a",
		"Accent": "#88c0d0", "Danger": "#bf616a", "Warning": "#ebcb8b", "Success": "#a3be8c",
		"Keyword": "#b48ead", "String": "#a3be8c", "Comment": "#616e88", "Operator": "#81a1c1",
		"Number": "#d08770", "Function": "#88c0d0", "Type": "#8fbcbb", "Attribute": "#8fbcbb", "Tag": "#81a1c1",
	}
	for role, hex := range want {
		if th.Colors[role] != hex {
			t.Errorf("%s = %q, want %q", role, th.Colors[role], hex)
		}
	}
	if !th.Dark || th.Label != "Harbor Night" {
		t.Errorf("theme = %q dark %v", th.Label, th.Dark)
	}
	// A translucent widget background is flattened onto the editor's.
	if raised := th.Colors["Raised"]; len(raised) != 7 || raised == "#252d3d" {
		t.Errorf("Raised = %q, want the wash over the ground", raised)
	}
	if !slices.ContainsFunc(b.Notes, func(n string) bool { return strings.Contains(n, "Harbor Missing") }) {
		t.Errorf("notes %q do not name the skipped theme", b.Notes)
	}
	if !slices.ContainsFunc(b.Notes, func(n string) bool { return strings.Contains(n, "code does not run") }) {
		t.Errorf("notes %q do not say the code is not run", b.Notes)
	}

	// Snippets: each prefix of each, under Penne's language, bodies joined.
	gos := b.Contributes.Snippets["go"]
	if gos["tt"].Body != gos["tabletest"].Body || !strings.HasPrefix(gos["tt"].Body, "for _, ${1:tc} := range ${2:cases} {\n\tt.Run(") {
		t.Errorf("go snippets = %+v", gos)
	}
	if gos["pf"].Body != `fmt.Printf("${1:%v}\n", ${2:x})$0` || gos["tt"].Description != "A table-driven test loop" || gos["pf"].Description != "Print" {
		t.Errorf("pf = %+v, tt = %+v", gos["pf"], gos["tt"])
	}
	if _, ok := gos["nothing"]; ok {
		t.Error("an empty body is kept")
	}

	// Language configuration, both pair spellings, patterns as string or object.
	if len(b.Contributes.Languages) != 1 {
		t.Fatalf("languages = %+v", b.Contributes.Languages)
	}
	l := b.Contributes.Languages[0]
	if l.ID != "harbor" || l.LineComment != "--" || l.BlockComment != [2]string{"{-", "-}"} || !slices.Equal(l.Extensions, []string{".hbr"}) {
		t.Errorf("language = %+v", l)
	}
	if len(l.Brackets) != 3 || len(l.AutoClosingPairs) != 3 || l.AutoClosingPairs[0] != [2]string{"{", "}"} || l.SurroundingPairs[1] != [2]string{"<", ">"} {
		t.Errorf("pairs = %+v / %+v / %+v", l.Brackets, l.AutoClosingPairs, l.SurroundingPairs)
	}
	if l.WordPattern == "" || l.IncreaseIndent != `^.*\{[^}]*$` || l.DecreaseIndent != `^\s*\}` {
		t.Errorf("patterns = %q %q %q", l.WordPattern, l.IncreaseIndent, l.DecreaseIndent)
	}

	// Grammars and icon themes are kept with their files.
	if len(b.Contributes.Grammars) != 1 || b.Contributes.Grammars[0].Path != "assets/syntaxes/harbor.tmLanguage.json" {
		t.Errorf("grammars = %+v", b.Contributes.Grammars)
	}
	for _, p := range []string{"assets/syntaxes/harbor.tmLanguage.json", "assets/icons/harbor-icon-theme.json", "assets/icons/files/file.svg", "assets/icons/files/harbor.png"} {
		if _, ok := b.Files[p]; !ok {
			t.Errorf("%s not kept (files %v)", p, slices.Sorted(maps.Keys(b.Files)))
		}
	}
	if !slices.ContainsFunc(b.Notes, func(n string) bool { return strings.Contains(n, "font glyphs") }) {
		t.Errorf("notes %q do not say font glyphs are left out", b.Notes)
	}
}

func TestImportedThemesMeetTheFloors(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"zed/harbor.json", "intellij/Harbor.theme.json", "textmate/Harbor.tmTheme"} {
		b, err := Import(filepath.Join("testdata", file))
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, th := range b.Contributes.Themes {
			ft := th.Flatte()
			p := ft.Palette(th.Dark)
			if r := theme.Contrast(p.Syntax.Comment, p.Content); r < 3 {
				t.Errorf("%s %s: comment contrast %.2f, not lifted", file, th.Label, r)
			}
			if r := theme.Contrast(p.Text, p.Content); r < 4.5 {
				t.Errorf("%s %s: text contrast %.2f", file, th.Label, r)
			}
			if len(th.Problems) > 0 {
				t.Logf("%s %s: still below the floors: %v", file, th.Label, th.Problems)
			}
		}
	}
}

func TestImportZed(t *testing.T) {
	t.Parallel()
	b, err := Import(filepath.Join("testdata", "zed", "harbor.json"))
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != "zed.harbor-zed" || b.Publisher != "Lunguini fixtures" || len(b.Contributes.Themes) != 2 {
		t.Fatalf("pack = %+v", b.Manifest)
	}
	dark, light := b.Contributes.Themes[0], b.Contributes.Themes[1]
	if !dark.Dark || light.Dark {
		t.Errorf("appearances: %v %v", dark.Dark, light.Dark)
	}
	for role, hex := range map[string]string{"Content": "#1b2230", "Canvas": "#11151c", "Chrome": "#161c27", "Raised": "#232a38",
		"Accent": "#88c0d0", "Keyword": "#b48ead", "Comment": "#616e88", "Constant": "#d08770", "Danger": "#bf616a"} {
		if dark.Colors[role] != hex {
			t.Errorf("%s = %q, want %q", role, dark.Colors[role], hex)
		}
	}
	if light.Colors["Keyword"] != "#5e3a8c" || light.Colors["Chrome"] == "" {
		t.Errorf("light = %+v (missing roles derived)", light.Colors)
	}
}

func TestImportIntelliJ(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, n := range []string{"Harbor.theme.json", "Harbor.xml"} {
		b, err := os.ReadFile(filepath.Join("testdata", "intellij", n))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name string, b Built) {
		t.Helper()
		if len(b.Contributes.Themes) != 1 {
			t.Fatalf("%s: themes = %+v notes %v", name, b.Contributes.Themes, b.Notes)
		}
		th := b.Contributes.Themes[0]
		for role, hex := range map[string]string{"Content": "#1b2230", "Text": "#d8dee9", "Chrome": "#161c27", "Raised": "#232a38",
			"Accent": "#88c0d0", "TextSecondary": "#a0a8b7", "TextMuted": "#4c566a", "Keyword": "#b48ead", "String": "#a3be8c",
			"Comment": "#616e88", "Function": "#88c0d0", "Type": "#8fbcbb", "Danger": "#bf616a"} {
			if th.Colors[role] != hex {
				t.Errorf("%s: %s = %q, want %q", name, role, th.Colors[role], hex)
			}
		}
		if !th.Dark || th.Label != "Harbor IJ" {
			t.Errorf("%s: %q dark %v", name, th.Label, th.Dark)
		}
	}
	b, err := Import(filepath.Join(dir, "Harbor.theme.json"))
	if err != nil {
		t.Fatal(err)
	}
	check("theme.json", b)
	if b.ID != "intellij.harbor-ij" {
		t.Errorf("id = %q", b.ID)
	}
	// A plugin jar: the theme names its scheme by a resource path.
	jar := zipDir(t, t.TempDir(), map[string]string{
		"META-INF/plugin.xml":   "<idea-plugin/>",
		"Harbor.theme.json":     readString(t, "testdata/intellij/Harbor.theme.json"),
		"themes/Harbor.xml":     readString(t, "testdata/intellij/Harbor.xml"),
		"themes/unrelated.json": "{}",
	})
	jarPath := strings.TrimSuffix(jar, ".vsix") + ".jar"
	if err := os.Rename(jar, jarPath); err != nil {
		t.Fatal(err)
	}
	b, err = Import(jarPath)
	if err != nil {
		t.Fatal(err)
	}
	check("jar", b)
	// A scheme alone.
	b, err = Import(filepath.Join(dir, "Harbor.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if th := b.Contributes.Themes[0]; th.Colors["Keyword"] != "#b48ead" || !th.Dark {
		t.Errorf("scheme alone = %+v", th)
	}
}

func readString(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestImportTmTheme(t *testing.T) {
	t.Parallel()
	b, err := Import(filepath.Join("testdata", "textmate", "Harbor.tmTheme"))
	if err != nil {
		t.Fatal(err)
	}
	th := b.Contributes.Themes[0]
	if b.ID != "textmate.harbor-paper" || th.Label != "Harbor Paper" || th.Dark {
		t.Fatalf("pack %q theme %q dark %v", b.ID, th.Label, th.Dark)
	}
	for role, hex := range map[string]string{"Content": "#fbf8f1", "Text": "#3b3a36", "Keyword": "#8c3b87", "String": "#4f7a28",
		"Function": "#2a5db0", "Number": "#b35c1e", "Comment": "#e8e4da"} {
		if th.Colors[role] != hex {
			t.Errorf("%s = %q, want %q", role, th.Colors[role], hex)
		}
	}
	// The faint comment is lifted to read on the ground, as seeded accents are.
	p := th.Flatte().Light
	if r := theme.Contrast(p.Syntax.Comment, p.Content); r < 3 {
		t.Errorf("comment contrast %.2f after conform", r)
	}
}

func TestMaliciousArchivesAreRefused(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"../evil.txt", "extension/../../evil.txt", "/abs/evil.txt", `extension\..\evil.txt`, "C:/evil.txt"} {
		file := zipDir(t, filepath.Join("testdata", "vsix"), map[string]string{name: "x"})
		if _, err := Import(file); err == nil || !strings.Contains(err.Error(), "outside the archive") {
			t.Errorf("%q: err = %v", name, err)
		}
	}
	// A manifest that points outside the extension is skipped, not read.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "extension"), 0o755); err != nil {
		t.Fatal(err)
	}
	pkg := `{"name":"x","publisher":"p","contributes":{"themes":[{"label":"Out","path":"../../../etc/passwd"}],"grammars":[{"scopeName":"s","path":"/etc/hosts"}]}}`
	if err := os.WriteFile(filepath.Join(dir, "extension", "package.json"), []byte(pkg), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(zipDir(t, dir, nil)); !errors.Is(err, ErrNothing) {
		t.Errorf("err = %v, want nothing imported", err)
	}
	// Writing a pack never leaves its folder.
	if _, err := Install(t.TempDir(), Built{Manifest: Manifest{ID: "p.x", Contributes: Contributes{Grammars: []Grammar{{ScopeName: "s"}}}},
		Files: map[string][]byte{"../escape.json": []byte("{}")}}); err == nil {
		t.Error("an asset outside the pack was written")
	}
	if _, err := Install(t.TempDir(), Built{Manifest: Manifest{ID: "../x"}}); err == nil {
		t.Error("an id outside the folder was accepted")
	}
}

func TestInstallLoadRemove(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "extensions")
	b, err := Import(fixtureVSIX(t))
	if err != nil {
		t.Fatal(err)
	}
	p, err := Install(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.Dir, "assets", "icons", "files", "file.svg")); err != nil {
		t.Errorf("asset not written: %v", err)
	}
	// A reinstall replaces it in place; leftovers are gone.
	b.Version = "1.5.0"
	if _, err := Install(dir, b); err != nil {
		t.Fatal(err)
	}
	// A broken folder is reported and skipped, the rest load.
	if err := os.MkdirAll(filepath.Join(dir, "broken"), 0o755); err != nil {
		t.Fatal(err)
	}
	packs, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "broken") {
		t.Errorf("err = %v, want the broken folder named", err)
	}
	if len(packs) != 1 || packs[0].Version != "1.5.0" || packs[0].ThemeKey(packs[0].Contributes.Themes[0]) != "lunguini-fixtures.harbor/harbor-night" {
		t.Fatalf("packs = %+v", packs)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("leftover %s", e.Name())
		}
	}
	if err := Remove(dir, packs[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := Remove(dir, ".."); err == nil {
		t.Error("removed outside the folder")
	}
	packs, _ = Load(dir)
	if len(packs) != 0 {
		t.Errorf("packs after remove = %+v", packs)
	}
	if packs, err := Load(filepath.Join(dir, "none")); packs != nil || err != nil {
		t.Errorf("missing dir = %v %v", packs, err)
	}
}

func TestImportRefusesWhatItCannotRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, body := range map[string]string{"notes.txt": "x", "bad.json": `{"themes": []}`, "bad.tmTheme": "not xml", "bad.icls": "<nope/>"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Import(p); err == nil {
			t.Errorf("%s imported", name)
		}
	}
	// A VS Code extension of code alone gives nothing.
	codeOnly := t.TempDir()
	if err := os.MkdirAll(filepath.Join(codeOnly, "extension"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codeOnly, "extension", "package.json"), []byte(`{"name":"x","publisher":"p","main":"./a.js"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(zipDir(t, codeOnly, nil)); !errors.Is(err, ErrNothing) {
		t.Errorf("err = %v", err)
	}
}

// openVSXServer serves the recorded search and the fixture's download.
func openVSXServer(t *testing.T, vsix []byte, sum string) *httptest.Server {
	t.Helper()
	search, err := os.ReadFile(filepath.Join("testdata", "openvsx", "search.json"))
	if err != nil {
		t.Fatal(err)
	}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/-/search":
			if r.URL.Query().Get("query") != "harbor" || r.URL.Query().Get("size") != "20" {
				http.Error(w, "bad query", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(strings.ReplaceAll(string(search), "{{BASE}}", srv.URL)))
		case strings.HasSuffix(r.URL.Path, "harbor-1.4.2.vsix"):
			_, _ = w.Write(vsix)
		case strings.HasSuffix(r.URL.Path, "harbor-1.4.2.sha256"):
			_, _ = w.Write([]byte(sum + "  lunguini-fixtures.harbor-1.4.2.vsix\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOpenVSXSearchAndDownload(t *testing.T) {
	t.Parallel()
	vsix, err := os.ReadFile(fixtureVSIX(t))
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(vsix)
	srv := openVSXServer(t, vsix, hex.EncodeToString(h[:]))
	o := OpenVSX{Base: srv.URL}
	got, err := o.Search(context.Background(), "harbor", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Title() != "Harbor Theme & Tools" || got[0].ID() != "lunguini-fixtures.harbor" || got[0].Version != "1.4.2" {
		t.Fatalf("listings = %+v", got)
	}
	file, err := o.Download(context.Background(), got[0], t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := ImportVSIX(file, SourceOpenVSX)
	if err != nil || b.Source != SourceOpenVSX || len(b.Contributes.Themes) != 1 {
		t.Fatalf("import: %+v %v", b.Manifest, err)
	}
	// A download that does not match the registry's checksum is refused
	// and removed.
	bad := openVSXServer(t, vsix, strings.Repeat("0", 64))
	got, _ = OpenVSX{Base: bad.URL}.Search(context.Background(), "harbor", 20)
	dir := t.TempDir()
	if _, err := (OpenVSX{Base: bad.URL}).Download(context.Background(), got[0], dir); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("err = %v", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("left %v", left)
	}
	// A listing whose checksum is missing on the server is refused.
	if _, err := o.Download(context.Background(), got[1], t.TempDir()); err == nil {
		t.Error("a download with no checksum was accepted")
	}
}
