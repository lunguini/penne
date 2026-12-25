package lsp

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// VueServer is the official Vue language server's program, from the npm
// package VuePackage names. Penne speaks to version 3 on, which works
// beside a TypeScript server (beside.go).
const (
	VueServer  = "vue-language-server"
	vuePackage = "@vue/language-server"
	vuePlugin  = "@vue/typescript-plugin"
	vueMajor   = 3
)

// NodePackage is an npm package on disk.
type NodePackage struct{ Dir, Version string }

// Major is its version's first number (0: unknown).
func (p NodePackage) Major() int { return p.part(0) }

// Minor is its version's second number.
func (p NodePackage) Minor() int { return p.part(1) }

func (p NodePackage) part(i int) int {
	parts := strings.SplitN(p.Version, ".", 3)
	if i >= len(parts) {
		return 0
	}
	n, _ := strconv.Atoi(parts[i])
	return n
}

// VueUsable reports whether p, a Vue language server, is one Penne can run.
func (p NodePackage) VueUsable() bool { return p.Major() >= vueMajor }

// VueScript is the program of p, a Vue language server, for Node to run.
func (p NodePackage) VueScript() string {
	return filepath.Join(p.Dir, "bin", "vue-language-server.js")
}

// packageAt is the package in dir, its links followed (a linked package's
// own dependencies are beside where it really is).
func packageAt(dir string) (NodePackage, bool) {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return NodePackage{}, false
	}
	var about struct{ Version string }
	if json.Unmarshal(data, &about) != nil {
		return NodePackage{}, false
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return NodePackage{Dir: dir, Version: about.Version}, true
}

// ProjectPackage is the package named name a file in dir would import:
// node_modules of dir or a folder above it, up to and with root.
func ProjectPackage(dir, root, name string) (NodePackage, bool) {
	for {
		if p, ok := packageAt(filepath.Join(dir, "node_modules", filepath.FromSlash(name))); ok {
			return p, true
		}
		up := filepath.Dir(dir)
		if dir == root || up == dir {
			return NodePackage{}, false
		}
		dir = up
	}
}

// ProjectVue is the Vue language server a project has among its own
// packages, for a file in dir.
func ProjectVue(dir, root string) (NodePackage, bool) { return ProjectPackage(dir, root, vuePackage) }

// InstalledVue is the Vue language server package whose program is at path:
// the folder a link leads into, or the packages beside a script (npm's on
// Windows, pnpm's).
func InstalledVue(path string) (NodePackage, bool) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		if p, ok := packageAt(filepath.Dir(filepath.Dir(real))); ok && filepath.Base(p.Dir) == filepath.Base(vuePackage) {
			return p, true
		}
	}
	bin := filepath.Dir(path)
	name := filepath.FromSlash(vuePackage)
	for _, dir := range []string{filepath.Join(filepath.Dir(bin), name), filepath.Join(bin, "node_modules", name), filepath.Join(filepath.Dir(bin), "lib", "node_modules", name)} {
		if p, ok := packageAt(dir); ok {
			return p, true
		}
	}
	return NodePackage{}, false
}

// TypeScriptLib is the lib folder of the first TypeScript found from the
// folders dirs that has a tsserver, which version 7 no longer has ("" none):
// what the Vue server reads its options with.
func TypeScriptLib(dirs ...string) string {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if p, ok := ProjectPackage(dir, "", "typescript"); ok {
			lib := filepath.Join(p.Dir, "lib")
			if _, err := os.Stat(filepath.Join(lib, "tsserver.js")); err == nil {
				return lib
			}
		}
	}
	return ""
}

// WithVue is s, a TypeScript server, knowing .vue files: it loads the
// plugin that comes with p, a Vue language server.
func (s Server) WithVue(p NodePackage) Server {
	s.Init = maps.Clone(s.Init)
	if s.Init == nil {
		s.Init = map[string]any{}
	}
	s.Init["plugins"] = []any{map[string]any{"name": vuePlugin, "location": p.Dir, "languages": []any{"vue"}}}
	s.Extensions = []string{".vue"}
	return s
}
