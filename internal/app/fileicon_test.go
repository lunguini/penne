package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// TestMarkdownIconIsThePreviewRule keeps one rule for which files are
// Markdown: those a tab can show rendered are those with its icon.
func TestMarkdownIconIsThePreviewRule(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"md", "MD", "markdown", "mdown", "mkd", "mdx", "txt", "rst", "html", "markdown~"} {
		path := "docs/notes." + ext
		if icon := fileIcon(path) == layout.IconMarkdown; icon != isMarkdown(path) {
			t.Errorf("%s: Markdown icon %v, previewable %v", path, icon, isMarkdown(path))
		}
	}
}

func TestFileIconByNameAndExtension(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]layout.IconName{
		"README.md":                layout.IconBook,
		"docs/readme":              layout.IconBook,
		"README.rst":               layout.IconBook,
		"notes.md":                 layout.IconMarkdown,
		"docs/Guide.MARKDOWN":      layout.IconMarkdown,
		"notes.mdown":              layout.IconMarkdown,
		"notes.mkd":                layout.IconMarkdown,
		"page.mdx":                 layout.IconFile, // JSX in Markdown: not previewable, so not Markdown
		"cmd/main.go":              layout.IconGo,
		"go.mod":                   layout.IconGo,
		"go.work":                  layout.IconGo,
		"go.sum":                   layout.IconLock,
		"web/app.js":               layout.IconJavaScript,
		"web/App.jsx":              layout.IconReact,
		"package.json":             layout.IconJavaScript,
		"web/index.ts":             layout.IconTypeScript,
		"web/View.tsx":             layout.IconReact,
		"tsconfig.json":            layout.IconTypeScript,
		"tool.py":                  layout.IconPython,
		"pyproject.toml":           layout.IconPython,
		"src/lib.rs":               layout.IconRust,
		"Cargo.toml":               layout.IconRust,
		"data.json":                layout.IconBraces,
		"feed.xml":                 layout.IconBraces,
		"rows.csv":                 layout.IconBraces,
		".golangci.yml":            layout.IconSliders,
		"config.yaml":              layout.IconSliders,
		"settings.toml":            layout.IconSliders,
		"setup.ini":                layout.IconSliders,
		".editorconfig":            layout.IconSliders,
		".env":                     layout.IconKey,
		".env.production":          layout.IconKey,
		".npmrc":                   layout.IconSliders,
		".eslintrc":                layout.IconSliders,
		".prettierrc":              layout.IconSliders,
		"main.tf":                  layout.IconSliders,
		"vars.tfvars":              layout.IconSliders,
		".envrc":                   layout.IconTerminal,
		"logo.PNG":                 layout.IconImage,
		"art/icon.svg":             layout.IconImage,
		"Info.plist":               layout.IconBraces,
		"styles.xsl":               layout.IconBraces,
		"Penne.sublime-settings":   layout.IconBraces,
		"build.sh":                 layout.IconTerminal,
		"install.ps1":              layout.IconTerminal,
		"Dockerfile":               layout.IconContainers,
		"web.Dockerfile":           layout.IconContainers,
		"Dockerfile.dev":           layout.IconContainers,
		"dockerfile":               layout.IconContainers,
		"Containerfile.build":      layout.IconContainers,
		"docker-compose.yml":       layout.IconContainers,
		".dockerignore":            layout.IconContainers,
		"Makefile":                 layout.IconHammer,
		"GNUmakefile":              layout.IconHammer,
		"rules.mk":                 layout.IconHammer,
		"justfile":                 layout.IconHammer,
		"LICENSE":                  layout.IconCertificate,
		"LICENSE.md":               layout.IconCertificate,
		"COPYING":                  layout.IconCertificate,
		"package-lock.json":        layout.IconLock,
		"yarn.lock":                layout.IconLock,
		"Cargo.lock":               layout.IconLock,
		".gitignore":               layout.IconGit,
		"sub/.gitattributes":       layout.IconGit,
		".gitmodules":              layout.IconGit,
		"notes.txt":                layout.IconText,
		"server.log":               layout.IconText,
		"src/App.vue":              layout.IconVue,
		"Card.svelte":              layout.IconSvelte,
		"index.astro":              layout.IconAstro,
		"index.html":               layout.IconCode,
		"base.css":                 layout.IconHash,
		"main.scss":                layout.IconHash,
		"001_init.sql":             layout.IconDatabase,
		"Main.java":                layout.IconCup,
		"Main.kt":                  layout.IconKotlin,
		"build.gradle.kts":         layout.IconHammer,
		"main.c":                   layout.IconC,
		"main.cpp":                 layout.IconCPP,
		"Program.cs":               layout.IconCSharp,
		"app.rb":                   layout.IconGem,
		"index.php":                layout.IconPHP,
		"App.swift":                layout.IconSwift,
		"Inter.woff2":              layout.IconFont,
		"init.lua":                 layout.IconCode,
		"vite.config.ts":           layout.IconSliders,
		".eslintrc.cjs":            layout.IconSliders,
		"invoice_test.go":          layout.IconFlask,
		"Table.spec.ts":            layout.IconFlask,
		"test_api.py":              layout.IconFlask,
		"test_data.json":           layout.IconBraces,
		"archive.xyz":              layout.IconFile,
		"Procfile":                 layout.IconFile,
		"":                         layout.IconFile,
		"a.dir/no-extension":       layout.IconFile,
		"/abs/path/to/README.md":   layout.IconBook,
		`C:\work\proj\main.go`:     layout.IconGo,
		"weird.name.with.dots.yml": layout.IconSliders,
	} {
		if got := fileIcon(path); got != want {
			t.Errorf("fileIcon(%q) = %d, want %d", path, got, want)
		}
	}
}

// The tree, the tab strip and the launcher all draw a file's own icon.
func TestTreeTabsAndLauncherShowFileIcons(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, name := range []string{"README.md", "go.mod", "lib.rs", "notes.xyz"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := testScannedState(t, root, "lib.rs")
	icons := func() map[layout.IconName]int {
		m := windowMetrics
		sc := layout.LayoutScene(View(s, flatte.RenderContext{Width: 140, Height: 40, Graphical: true}).Root, 140*m.Column, 40*m.Line, m)
		n := map[layout.IconName]int{}
		for _, op := range sc.Ops {
			if op, ok := op.(layout.IconOp); ok {
				n[op.Name]++
			}
		}
		return n
	}
	got := icons()
	// The tree has one of each; lib.rs is also the open tab.
	for name, want := range map[layout.IconName]int{layout.IconBook: 1, layout.IconGo: 1, layout.IconRust: 2, layout.IconFile: 1} {
		if got[name] != want {
			t.Errorf("icon %d drawn %d times, want %d (all: %v)", name, got[name], want, got)
		}
	}
	s.openQuick()
	if after := icons(); after[layout.IconBook] < 2 || after[layout.IconGo] < 2 {
		t.Errorf("launcher rows lack their files' icons: %v", after)
	}
}

// A new file's row takes the icon of the name being typed.
func TestNewFileRowIconFollowsTheTypedName(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root)
	pick(t, d, treeRowPrefix+"a.txt", "New File…")
	typeText(d, "main.go")
	s := d.State()
	row, ok := s.treeEditNode(0, true, true).(layout.Row)
	if !ok {
		t.Fatalf("edit row = %T", s.treeEditNode(0, true, true))
	}
	names := icons(row)
	if !slices.Contains(names, layout.IconGo) || slices.Contains(names, layout.IconFile) {
		t.Fatalf("new file row icons = %v, want IconGo", names)
	}
}
