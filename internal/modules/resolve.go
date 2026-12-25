// Package modules follows JavaScript's and TypeScript's imports as the
// files on disk say them, with no language server: which file a path names
// (relative, a tsconfig's or jsconfig's paths, Vite's "@", a package), and
// where a name imported from it is declared. It runs off the app's loop.
package modules

import (
	"encoding/json"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/symbols"
)

// maxFile bounds the files read: larger ones are not code written by hand.
const maxFile = 2 << 20

// Resolver finds the files of one request; it keeps what it read. Root is
// the project's folder: no configuration above it counts.
type Resolver struct {
	Root string
	// Text is an open file's text, for the ones the disk is behind of; nil: none.
	Text func(file string) (string, bool)

	// Globals are the files that may declare components for the whole
	// project (Vue's GlobalComponents), or what its build imports by itself.
	Globals []string
	Stop    func() bool // the request was given up; nil: never

	configs  map[string]*tsConfig
	reading  map[string]bool // configurations being read: one may extend itself
	modules  map[string]*moduleRead
	declares map[string]map[string]symbols.Import // Globals', by file
}

// Extensions a path may leave out, in the order TypeScript and Vite try them.
var extensions = []string{".ts", ".tsx", ".mts", ".cts", ".d.ts", ".vue", ".js", ".jsx", ".mjs", ".cjs", ".svelte", ".json"}

// sources are what a path to a compiled file is written as.
var sources = map[string][]string{".js": {".ts", ".tsx", ".d.ts"}, ".jsx": {".tsx", ".d.ts"}, ".mjs": {".mts", ".d.mts"}, ".cjs": {".cts", ".d.cts"}}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// file is the file p names: itself, with an extension, or a folder's index.
func (r *Resolver) file(p string) (string, bool) {
	if ext := filepath.Ext(p); sources[ext] != nil {
		for _, as := range sources[ext] {
			if f := strings.TrimSuffix(p, ext) + as; isFile(f) {
				return f, true
			}
		}
	}
	if isFile(p) {
		return p, true
	}
	for _, base := range []string{p, filepath.Join(p, "index")} {
		for _, ext := range extensions {
			if f := base + ext; isFile(f) {
				return f, true
			}
		}
	}
	return "", false
}

// Resolve is the file spec names in the file from. A package is the file
// it says its types or its code are in.
func (r *Resolver) Resolve(from, spec string) (string, bool) {
	spec, _, _ = strings.Cut(spec, "?") // Vite's ?raw, ?url, …
	if spec == "" || strings.Contains(spec, "://") {
		return "", false
	}
	dir := filepath.Dir(from)
	if relative(spec) {
		return r.file(filepath.Join(dir, filepath.FromSlash(spec)))
	}
	if filepath.IsAbs(filepath.FromSlash(spec)) { // from the project's folder, as Vite serves it
		return r.file(filepath.Join(r.Root, filepath.FromSlash(spec)))
	}
	if f, ok := r.aliased(dir, spec); ok {
		return f, true
	}
	return r.packaged(dir, spec)
}

func relative(spec string) bool {
	return spec == "." || spec == ".." || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../")
}

// up calls at with dir and the folders above it, to top ("": the disk's),
// until it says true.
func up(dir, top string, at func(dir string) bool) {
	for {
		if at(dir) {
			return
		}
		above := filepath.Dir(dir)
		if dir == top || above == dir {
			return
		}
		dir = above
	}
}

// aliased is spec by the paths of the nearest tsconfig.json or
// jsconfig.json, its own before those of the projects it is split into;
// else by "@", which Vue's and Vite's templates make the src folder.
func (r *Resolver) aliased(dir, spec string) (file string, ok bool) {
	up(dir, r.Root, func(at string) bool {
		for _, name := range []string{"tsconfig.json", "jsconfig.json"} {
			if c := r.config(filepath.Join(at, name)); c != nil {
				for _, one := range append([]*tsConfig{c}, c.projects...) {
					if file, ok = r.byPaths(one, spec); ok {
						break
					}
				}
				return true
			}
		}
		return false
	})
	if ok {
		return file, true
	}
	rest, at := strings.CutPrefix(spec, "@/")
	if !at {
		return "", false
	}
	up(dir, r.Root, func(at string) bool {
		found, _ := filepath.Glob(filepath.Join(at, "v*.config.*")) // vite.config.ts, vue.config.js
		if !slices.ContainsFunc(found, func(f string) bool {
			base := filepath.Base(f)
			return strings.HasPrefix(base, "vite.config.") || strings.HasPrefix(base, "vue.config.")
		}) {
			return false
		}
		file, ok = r.file(filepath.Join(at, "src", filepath.FromSlash(rest)))
		return true
	})
	return file, ok
}

// byPaths is spec by c's paths (the exact one, then the longest that fits)
// and its baseUrl.
func (r *Resolver) byPaths(c *tsConfig, spec string) (string, bool) {
	best, star, length := "", "", -1
	for pattern := range c.paths {
		before, after, wild := strings.Cut(pattern, "*")
		switch {
		case !wild && pattern == spec:
			best, star, length = pattern, "", len(spec)+1
		case wild && len(before) > length && len(spec) >= len(before)+len(after) && strings.HasPrefix(spec, before) && strings.HasSuffix(spec, after):
			best, star, length = pattern, spec[len(before):len(spec)-len(after)], len(before)
		}
	}
	for _, to := range c.paths[best] {
		p := filepath.FromSlash(strings.Replace(to, "*", star, 1))
		if !filepath.IsAbs(p) {
			p = filepath.Join(c.pathsDir, p)
		}
		if f, ok := r.file(p); ok {
			return f, true
		}
	}
	if c.baseURL != "" {
		return r.file(filepath.Join(c.baseURL, filepath.FromSlash(spec)))
	}
	return "", false
}

// tsConfig is what of a tsconfig.json says where modules are, with what it
// extends taken in.
type tsConfig struct {
	paths    map[string][]string
	pathsDir string // what paths are relative to
	baseURL  string
	projects []*tsConfig // those it references
}

// config reads the configuration at p; nil when there is none there.
func (r *Resolver) config(p string) *tsConfig {
	if c, ok := r.configs[p]; ok {
		return c
	}
	if r.configs == nil {
		r.configs, r.reading = map[string]*tsConfig{}, map[string]bool{}
	}
	if r.reading[p] {
		return nil
	}
	r.reading[p] = true
	defer delete(r.reading, p)
	c := r.readConfig(p)
	r.configs[p] = c
	return c
}

func (r *Resolver) readConfig(p string) *tsConfig {
	data, err := readFile(p)
	if err != nil {
		return nil
	}
	var raw struct {
		Extends         json.RawMessage
		CompilerOptions struct {
			BaseURL string `json:"baseUrl"`
			Paths   map[string][]string
		}
		References []struct{ Path string }
	}
	c := &tsConfig{}
	if config.DecodeJSONC(data, &raw) != nil {
		return c // it is there, and says nothing
	}
	dir := filepath.Dir(p)
	var extends []string
	if json.Unmarshal(raw.Extends, &extends) != nil {
		var one string
		if json.Unmarshal(raw.Extends, &one) == nil && one != "" {
			extends = []string{one}
		}
	}
	for _, e := range extends { // a later one goes over an earlier
		if base := r.extended(dir, e); base != nil {
			if base.paths != nil {
				c.paths, c.pathsDir = base.paths, base.pathsDir
			}
			if base.baseURL != "" {
				c.baseURL = base.baseURL
			}
		}
	}
	here := func(p string) string {
		p = filepath.FromSlash(strings.ReplaceAll(p, "${configDir}", dir))
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(dir, p)
	}
	if raw.CompilerOptions.BaseURL != "" {
		c.baseURL = here(raw.CompilerOptions.BaseURL)
	}
	if raw.CompilerOptions.Paths != nil {
		c.paths, c.pathsDir = raw.CompilerOptions.Paths, dir
		if c.baseURL != "" {
			c.pathsDir = c.baseURL
		}
		for _, to := range c.paths {
			for i := range to {
				to[i] = strings.ReplaceAll(to[i], "${configDir}", dir)
			}
		}
	}
	for _, ref := range raw.References {
		at := here(ref.Path)
		if filepath.Ext(at) != ".json" {
			at = filepath.Join(at, "tsconfig.json")
		}
		if one := r.config(at); one != nil {
			c.projects = append(c.projects, one)
		}
	}
	return c
}

// extended is the configuration e, as one in dir extends it: a path, or a
// package's.
func (r *Resolver) extended(dir, e string) *tsConfig {
	try := func(p string) *tsConfig {
		for _, at := range []string{p, p + ".json", filepath.Join(p, "tsconfig.json")} {
			if isFile(at) {
				return r.config(at)
			}
		}
		return nil
	}
	p := filepath.FromSlash(e)
	switch {
	case relative(e):
		return try(filepath.Join(dir, p))
	case filepath.IsAbs(p):
		return try(p)
	}
	var c *tsConfig
	up(dir, "", func(at string) bool {
		c = try(filepath.Join(at, "node_modules", p))
		return c != nil
	})
	return c
}

func readFile(p string) ([]byte, error) {
	if info, err := os.Stat(p); err != nil || info.Size() > maxFile || !info.Mode().IsRegular() {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(p)
}

// manifest is what of a package.json says where its files are.
type manifest struct {
	Name, Main, Module, Types, Typings, Source string
	Exports                                    json.RawMessage
}

func readManifest(dir string) (manifest, bool) {
	var m manifest
	data, err := readFile(filepath.Join(dir, "package.json"))
	if err != nil || json.Unmarshal(data, &m) != nil {
		return manifest{}, err == nil // it may say a field another way: the folder is still a package's
	}
	return m, true
}

// packaged is spec, a package or a file in one, of the node_modules above
// dir.
func (r *Resolver) packaged(dir, spec string) (file string, ok bool) {
	parts := strings.SplitN(spec, "/", 3)
	name, sub := parts[0], ""
	if strings.HasPrefix(spec, "@") {
		if len(parts) < 2 {
			return "", false
		}
		name = parts[0] + "/" + parts[1]
	}
	sub = strings.TrimPrefix(strings.TrimPrefix(spec, name), "/")
	up(dir, "", func(at string) bool {
		home := filepath.Join(at, "node_modules", filepath.FromSlash(name))
		if info, err := os.Stat(home); err != nil || !info.IsDir() {
			return false
		}
		if real, err := filepath.EvalSymlinks(home); err == nil { // pnpm's, and a workspace's own packages
			home = real
		}
		file, ok = r.inPackage(home, sub)
		return true
	})
	return file, ok
}

// inPackage is the file sub names ("" the package itself) in the package at
// home, its types before its code.
func (r *Resolver) inPackage(home, sub string) (string, bool) {
	m, _ := readManifest(home)
	key := "."
	if sub != "" {
		key = "./" + sub
	}
	for _, to := range exported(m.Exports, key) {
		if f, ok := r.file(filepath.Join(home, filepath.FromSlash(to))); ok {
			return f, true
		}
	}
	if sub != "" {
		return r.file(filepath.Join(home, filepath.FromSlash(sub)))
	}
	for _, to := range []string{m.Types, m.Typings, m.Module, m.Main} {
		if to != "" {
			if f, ok := r.file(filepath.Join(home, filepath.FromSlash(to))); ok {
				return f, true
			}
		}
	}
	return r.file(filepath.Join(home, "index"))
}

// exported are the files a package's exports give for key, its types first.
func exported(raw json.RawMessage, key string) []string {
	if len(raw) == 0 {
		return nil
	}
	var table map[string]json.RawMessage
	star := ""
	if json.Unmarshal(raw, &table) == nil && slices.ContainsFunc(slices.Collect(maps.Keys(table)), func(k string) bool { return strings.HasPrefix(k, ".") }) {
		found, length := json.RawMessage(nil), -1
		for pattern, value := range table {
			before, after, wild := strings.Cut(pattern, "*")
			switch {
			case !wild && pattern == key:
				found, star, length = value, "", len(key)+1
			case wild && len(before) > length && len(key) >= len(before)+len(after) && strings.HasPrefix(key, before) && strings.HasSuffix(key, after):
				found, star, length = value, key[len(before):len(key)-len(after)], len(before)
			}
		}
		raw = found
	} else if key != "." {
		return nil
	}
	var out []string
	for _, to := range targets(raw) {
		out = append(out, path.Clean(strings.ReplaceAll(to, "*", star)))
	}
	return out
}

// targets are the files an export names under its conditions, types first.
func targets(raw json.RawMessage) []string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		if one == "" {
			return nil
		}
		return []string{one}
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		var out []string
		for _, item := range list {
			out = append(out, targets(item)...)
		}
		return out
	}
	var by map[string]json.RawMessage
	if json.Unmarshal(raw, &by) != nil {
		return nil
	}
	var out []string
	for _, condition := range []string{"types", "import", "module", "browser", "default", "node", "require"} {
		if value, ok := by[condition]; ok {
			out = append(out, targets(value)...)
		}
	}
	return out
}
