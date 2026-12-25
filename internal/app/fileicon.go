package app

import (
	"path"
	"slices"
	"strings"

	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lang"
)

// fileKind is what a file's name says it is: its icon and that icon's hue
// (layout.ColorDefault: the neutral one of configuration and plain text, so
// that code stands out).
type fileKind struct {
	icon layout.IconName
	hue  layout.TextColor
	code bool // source code, whose tests are told apart
}

// kindOf is a file's kind by its name: a well-known name first, then a
// name's beginning, then its extension, else the generic file. A test keeps
// its language's hue under a flask. Which extensions are Markdown is
// markdownExts', as for the preview. The tree, the tab strip, the launcher
// and every list of files ask it, so a file looks the same everywhere.
func kindOf(p string) fileKind {
	name := strings.ToLower(baseName(p))
	if k, ok := kindNames[name]; ok {
		return k
	}
	for _, k := range fileKinds {
		for _, prefix := range strings.Fields(k.prefixes) {
			if strings.HasPrefix(name, prefix) {
				return k.fileKind
			}
		}
	}
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return fileKind{icon: layout.IconFile}
	}
	k, ok := kindExtensions[name[i+1:]]
	switch stem := name[:i]; {
	case !ok && lang.Now().Claimed(p) != "": // of a language of the user's own
		return fileKind{icon: layout.IconCode, hue: layout.ColorSlate}
	case !ok:
		return fileKind{icon: layout.IconFile}
	case k.code && isTestName(stem):
		k.icon = layout.IconFlask
	case k.code && strings.HasSuffix(stem, ".config"): // vite.config.ts
		k.icon = layout.IconSliders
	}
	return k
}

// isTestName reports a source file's name, without its extension and in
// lower case, that its language's tools run as a test.
func isTestName(stem string) bool {
	return strings.HasPrefix(stem, "test_") || slices.ContainsFunc([]string{"_test", ".test", ".spec", "_spec"}, func(end string) bool {
		return strings.HasSuffix(stem, end)
	})
}

// fileIcon is a file's icon by its name.
func fileIcon(p string) layout.IconName { return kindOf(p).icon }

// fileIconColor is that icon's color, as set (Files, File icons).
func (s *State) fileIconColor(p string) layout.TextColor { return s.iconHue(kindOf(p).hue) }

// folderIconColor is a folder's icon's color, as set.
func (s *State) folderIconColor() layout.TextColor { return s.iconHue(layout.ColorSlate) }

func (s *State) iconHue(hue layout.TextColor) layout.TextColor {
	if s.settings.cfg.Files.Icons == config.IconsPlain {
		return layout.ColorDefault
	}
	return hue
}

// fileKinds are the file kinds with their own icon, in lower case:
// whole names whose icon is not their extension's, name beginnings that
// name a file whatever follows (README.md, LICENSE-MIT, Dockerfile.dev;
// checked in this order), and extensions without the dot.
var fileKinds = []struct {
	fileKind
	names, prefixes, exts string
}{
	{fileKind: fileKind{icon: layout.IconBook, hue: layout.ColorBlue}, prefixes: "readme"},
	{fileKind: fileKind{icon: layout.IconCertificate}, prefixes: "license licence copying notice"},
	{fileKind: fileKind{icon: layout.IconLock}, names: "go.sum go.work.sum package-lock.json pnpm-lock.yaml composer.lock gemfile.lock npm-shrinkwrap.json bun.lockb", exts: "lock"},
	{fileKind: fileKind{icon: layout.IconContainers, hue: layout.ColorBlue}, names: "docker-compose.yml docker-compose.yaml compose.yml compose.yaml .dockerignore",
		prefixes: "dockerfile containerfile", exts: "dockerfile"},
	{fileKind: fileKind{icon: layout.IconHammer}, names: "gnumakefile justfile cmakelists.txt build.gradle build.gradle.kts pom.xml",
		prefixes: "makefile", exts: "mk mak"},
	{fileKind: fileKind{icon: layout.IconTerminal, hue: layout.ColorGreen}, names: ".envrc", exts: "sh bash zsh fish ps1 bat cmd"},
	{fileKind: fileKind{icon: layout.IconKey, hue: layout.ColorYellow}, names: ".env", prefixes: ".env.", exts: "env pem key crt cer"},
	// The rc files, whatever they are written in.
	{fileKind: fileKind{icon: layout.IconSliders}, names: ".editorconfig .npmrc .jsfmtrc .jshintrc .swcrc .yarnrc .browserslistrc .nvmrc",
		prefixes: ".eslintrc .prettierrc .babelrc .stylelintrc", exts: "yaml yml toml ini cfg conf properties tf tfvars hcl nomad"},
	{fileKind: fileKind{icon: layout.IconGit, hue: layout.ColorOrange}, names: ".gitignore .gitattributes .gitmodules .gitkeep .mailmap .git-blame-ignore-revs"},
	{fileKind: fileKind{icon: layout.IconMarkdown, hue: layout.ColorBlue}, exts: strings.Join(markdownExts, " ")}, // isMarkdown's rule
	{fileKind: fileKind{icon: layout.IconGo, hue: layout.ColorCyan, code: true}, names: "go.mod go.work", exts: "go"},
	{fileKind: fileKind{icon: layout.IconJavaScript, hue: layout.ColorYellow, code: true}, names: "package.json", exts: "js mjs cjs"},
	{fileKind: fileKind{icon: layout.IconTypeScript, hue: layout.ColorBlue, code: true}, names: "tsconfig.json", exts: "ts mts cts"},
	{fileKind: fileKind{icon: layout.IconReact, hue: layout.ColorCyan, code: true}, exts: "jsx tsx"},
	{fileKind: fileKind{icon: layout.IconVue, hue: layout.ColorGreen, code: true}, exts: "vue"},
	{fileKind: fileKind{icon: layout.IconSvelte, hue: layout.ColorOrange, code: true}, exts: "svelte"},
	{fileKind: fileKind{icon: layout.IconAstro, hue: layout.ColorPurple, code: true}, exts: "astro"},
	{fileKind: fileKind{icon: layout.IconCode, hue: layout.ColorOrange}, exts: "html htm xhtml"},
	{fileKind: fileKind{icon: layout.IconHash, hue: layout.ColorBlue}, exts: "css pcss postcss"},
	{fileKind: fileKind{icon: layout.IconHash, hue: layout.ColorPink}, exts: "scss sass less styl"},
	{fileKind: fileKind{icon: layout.IconDatabase, hue: layout.ColorPink}, exts: "sql db sqlite sqlite3 prisma"},
	{fileKind: fileKind{icon: layout.IconPython, hue: layout.ColorBlue, code: true}, names: "pyproject.toml requirements.txt pipfile", exts: "py pyi pyw"},
	{fileKind: fileKind{icon: layout.IconRust, hue: layout.ColorOrange, code: true}, names: "cargo.toml", exts: "rs"},
	{fileKind: fileKind{icon: layout.IconCup, hue: layout.ColorOrange, code: true}, exts: "java jar class"},
	{fileKind: fileKind{icon: layout.IconKotlin, hue: layout.ColorPurple, code: true}, exts: "kt kts"},
	{fileKind: fileKind{icon: layout.IconC, hue: layout.ColorBlue, code: true}, exts: "c h m"},
	{fileKind: fileKind{icon: layout.IconCPP, hue: layout.ColorBlue, code: true}, exts: "cc cpp cxx c++ hh hpp hxx mm"},
	{fileKind: fileKind{icon: layout.IconCSharp, hue: layout.ColorPurple, code: true}, exts: "cs"},
	{fileKind: fileKind{icon: layout.IconGem, hue: layout.ColorRed, code: true}, names: "gemfile rakefile", exts: "rb erb gemspec"},
	{fileKind: fileKind{icon: layout.IconPHP, hue: layout.ColorPurple, code: true}, exts: "php"},
	{fileKind: fileKind{icon: layout.IconSwift, hue: layout.ColorOrange, code: true}, exts: "swift"},
	{fileKind: fileKind{icon: layout.IconCode, hue: layout.ColorSlate, code: true}, exts: "lua zig dart ex exs erl hs ml clj scala groovy r jl pl nim v sol wat asm s graphql gql"},
	{fileKind: fileKind{icon: layout.IconBraces, hue: layout.ColorYellow}, exts: "json jsonc json5 ndjson tmlanguage sublime-settings sublime-commands code-workspace code-snippets xml plist xsl xslt rng qrc tld csv tsv proto"},
	{fileKind: fileKind{icon: layout.IconImage, hue: layout.ColorPurple}, exts: "png jpg jpeg gif svg webp ico bmp tif tiff heic avif"},
	{fileKind: fileKind{icon: layout.IconFont, hue: layout.ColorRed}, exts: "ttf otf woff woff2 eot"},
	{fileKind: fileKind{icon: layout.IconText}, exts: "txt text log rst"},
}

// isProse reports a file written for people to read, by its kind: Markdown,
// plain text, a README.
func isProse(p string) bool {
	switch fileIcon(p) {
	case layout.IconMarkdown, layout.IconText:
		return true
	case layout.IconBook: // a README, unless it is code (readme.go)
		ext := strings.TrimPrefix(path.Ext(strings.ToLower(p)), ".")
		return ext == "" || kindExtensions[ext].icon == layout.IconMarkdown || kindExtensions[ext].icon == layout.IconText
	}
	return false
}

// kindNames and kindExtensions index fileKinds' names and extensions.
var kindNames, kindExtensions = indexFileKinds()

func indexFileKinds() (names, exts map[string]fileKind) {
	names, exts = map[string]fileKind{}, map[string]fileKind{}
	for _, k := range fileKinds {
		for _, n := range strings.Fields(k.names) {
			names[n] = k.fileKind
		}
		for _, e := range strings.Fields(k.exts) {
			exts[e] = k.fileKind
		}
	}
	return names, exts
}
