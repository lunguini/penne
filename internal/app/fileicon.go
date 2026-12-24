package app

import (
	"path"
	"strings"

	"github.com/lunguini/flatte/flatui/layout"
)

// fileIcon is a file's icon by its name: a well-known name first, then a
// name's beginning, then its extension, else the generic file. Which
// extensions are Markdown is markdownExts', as for the preview. The tree,
// the tab strip and the launcher all ask it, so a file looks the same
// everywhere. The icons are monochrome: colour stays for status.
func fileIcon(p string) layout.IconName {
	name := strings.ToLower(baseName(p))
	if icon, ok := iconNames[name]; ok {
		return icon
	}
	for _, k := range fileKinds {
		for _, prefix := range strings.Fields(k.prefixes) {
			if strings.HasPrefix(name, prefix) {
				return k.icon
			}
		}
	}
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		if icon, ok := iconExtensions[name[i+1:]]; ok {
			return icon
		}
	}
	return layout.IconFile
}

// fileKinds are the file kinds with their own icon, in lower case:
// whole names whose icon is not their extension's, name beginnings that
// name a file whatever follows (README.md, LICENSE-MIT, Dockerfile.dev;
// checked in this order), and extensions without the dot.
var fileKinds = []struct {
	icon                  layout.IconName
	names, prefixes, exts string
}{
	{icon: layout.IconBook, prefixes: "readme"},
	{icon: layout.IconCertificate, names: "go.sum go.work.sum package-lock.json pnpm-lock.yaml composer.lock gemfile.lock",
		prefixes: "license licence copying notice", exts: "lock"},
	{icon: layout.IconContainers, names: "docker-compose.yml docker-compose.yaml compose.yml compose.yaml .dockerignore",
		prefixes: "dockerfile containerfile", exts: "dockerfile"},
	{icon: layout.IconHammer, names: "gnumakefile justfile cmakelists.txt build.gradle build.gradle.kts pom.xml",
		prefixes: "makefile", exts: "mk mak"},
	// .env.* by its beginning, the rc files by name (the JSON ones too, as syntax names them).
	{icon: layout.IconSliders, names: ".editorconfig .env .npmrc .babelrc .eslintrc .jsfmtrc .jshintrc .prettierrc .swcrc .yarnrc", prefixes: ".env.",
		exts: "yaml yml toml ini cfg conf properties env tf tfvars hcl nomad"},
	{icon: layout.IconGit, names: ".gitignore .gitattributes .gitmodules .gitkeep .mailmap .git-blame-ignore-revs"},
	{icon: layout.IconMarkdown, exts: strings.Join(markdownExts, " ")}, // isMarkdown's rule
	{icon: layout.IconGo, names: "go.mod go.work", exts: "go"},
	{icon: layout.IconJavaScript, names: "package.json", exts: "js mjs cjs jsx"},
	{icon: layout.IconTypeScript, names: "tsconfig.json", exts: "ts tsx mts cts"},
	{icon: layout.IconPython, names: "pyproject.toml requirements.txt pipfile", exts: "py pyi pyw"},
	{icon: layout.IconRust, names: "cargo.toml", exts: "rs"},
	{icon: layout.IconBraces, exts: "json jsonc json5 ndjson tmlanguage sublime-settings sublime-commands code-workspace code-snippets xml plist xsl xslt rng qrc tld csv tsv proto"},
	{icon: layout.IconImage, exts: "png jpg jpeg gif svg webp ico bmp tif tiff heic avif"},
	{icon: layout.IconTerminal, names: ".envrc", exts: "sh bash zsh fish ps1 bat cmd"},
	{icon: layout.IconText, exts: "txt text log rst"},
}

// isProse reports a file written for people to read, by its kind: Markdown,
// plain text, a README.
func isProse(p string) bool {
	switch fileIcon(p) {
	case layout.IconMarkdown, layout.IconText:
		return true
	case layout.IconBook: // a README, unless it is code (readme.go)
		ext := strings.TrimPrefix(path.Ext(strings.ToLower(p)), ".")
		return ext == "" || iconExtensions[ext] == layout.IconMarkdown || iconExtensions[ext] == layout.IconText
	}
	return false
}

// iconNames and iconExtensions index fileKinds' names and extensions.
var iconNames, iconExtensions = indexFileKinds()

func indexFileKinds() (names, exts map[string]layout.IconName) {
	names, exts = map[string]layout.IconName{}, map[string]layout.IconName{}
	for _, k := range fileKinds {
		for _, n := range strings.Fields(k.names) {
			names[n] = k.icon
		}
		for _, e := range strings.Fields(k.exts) {
			exts[e] = k.icon
		}
	}
	return names, exts
}
