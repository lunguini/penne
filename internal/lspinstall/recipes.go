// Package lspinstall installs language servers into a folder of Penne's
// own (managed installs): a server's release archive from where its project
// publishes it, checked against the SHA-256 pinned here; an npm package
// installed under the folder with a Node Penne finds (or one it downloads);
// or a Go module built with go install into the folder. Nothing is
// installed globally. Versions are pinned in Recipes; a newer pin installs
// beside the one in use and replaces it only once it has started cleanly
// (Manager.Promote).
package lspinstall

import (
	"path/filepath"
	"runtime"
	"slices"
	"sort"
)

// Format is how a downloaded asset is packed.
type Format string

const (
	Raw   Format = "raw"    // the program itself
	Gzip  Format = "gz"     // the program, gzipped
	Zip   Format = "zip"    // a zip archive
	TarGz Format = "tar.gz" // a gzipped tar archive
	TarXz Format = "tar.xz" // an xz tar archive (unpacked by the system's tar)
)

// Asset is one downloadable file: its URL, its SHA-256 (hex) and packing.
type Asset struct {
	URL    string
	SHA256 string
	Format Format
}

// Recipe is how one server is installed: by its program's name (the
// Command of lsp.Servers' entry), the version pinned, and exactly one of
// Assets (a release archive per platform), NPM (packages) or Go (a module).
type Recipe struct {
	Name    string           // the program and the folder it installs in
	Version string           // the pinned version
	Assets  map[string]Asset // by platform ("darwin/arm64"; "darwin": any architecture; "": any platform)
	Bin     string           // the program to run: a glob in the unpacked folder; NPM: the name in node_modules/.bin
	NPM     []string         // npm packages, name@version
	Go      string           // a Go module, path@version
	Java    bool             // the archive is Eclipse jdtls: run on a Java JavaFeature+ runtime
}

// Kind is a recipe's source, as Settings names it.
func (r Recipe) Kind() string {
	switch {
	case len(r.NPM) > 0:
		return "npm"
	case r.Go != "":
		return "go install"
	default:
		return "download"
	}
}

// Platform is this machine's platform key, as Recipe.Assets is keyed.
func Platform() string { return runtime.GOOS + "/" + runtime.GOARCH }

// asset is r's asset for platform, an exact match first.
func (r Recipe) asset(platform string) (Asset, bool) {
	if a, ok := r.Assets[platform]; ok {
		return a, true
	}
	if a, ok := r.Assets[filepath.Dir(platform)]; ok {
		return a, true
	}
	a, ok := r.Assets[""] // the same for every platform
	return a, ok
}

// Supported reports whether r installs on platform.
func (r Recipe) Supported(platform string) bool {
	if len(r.NPM) > 0 || r.Go != "" {
		return true
	}
	_, ok := r.asset(platform)
	return ok
}

// Names lists the recipes' names, sorted.
func Names() []string {
	names := make([]string, 0, len(Recipes))
	for n := range Recipes {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func gh(repo, tag, file, sum string, f Format) Asset {
	return Asset{URL: "https://github.com/" + repo + "/releases/download/" + tag + "/" + file, SHA256: sum, Format: f}
}

// Recipes are the pinned installs, by program name. Release assets are
// checked against the SHA-256 their project publishes (GitHub's asset
// digests, Eclipse's and JetBrains' .sha256 files); npm checks its
// packages' integrity itself and the Go module proxy's checksum database
// checks gopls.
var Recipes = map[string]Recipe{
	"gopls": {Name: "gopls", Version: "0.24.0", Go: "golang.org/x/tools/gopls@v0.24.0", Bin: "gopls"},
	"rust-analyzer": {Name: "rust-analyzer", Version: "2026-12-07", Bin: "rust-analyzer", Assets: map[string]Asset{
		"darwin/arm64": gh("rust-lang/rust-analyzer", "2026-12-07", "rust-analyzer-aarch64-apple-darwin.gz", "47d30cff7d3437433e55f182fa60f44a5a71ae7133c177617140a59202adf2ae", Gzip),
		"darwin/amd64": gh("rust-lang/rust-analyzer", "2026-12-07", "rust-analyzer-x86_64-apple-darwin.gz", "18a5a622ff6f14b01660d82636b5ea8fd65347099c0dddd10cf6876589c043da", Gzip),
		"linux/arm64":  gh("rust-lang/rust-analyzer", "2026-12-07", "rust-analyzer-aarch64-unknown-linux-gnu.gz", "11f90183ce911c8f9485dd9edfefe56e8cba51fd5e92fef58b06f7c0ddaac174", Gzip),
		"linux/amd64":  gh("rust-lang/rust-analyzer", "2026-12-07", "rust-analyzer-x86_64-unknown-linux-gnu.gz", "d31e5f520870877b137d24ea24bc6764d4bc901758b95d84bbd2c5292da8bb9f", Gzip),
	}},
	"marksman": {Name: "marksman", Version: "2026-02-08", Bin: "marksman", Assets: map[string]Asset{
		"darwin":      gh("artempyanykh/marksman", "2026-02-08", "marksman-macos", "6a801c17b5ac0dba69787c5282b3b3bd416e66c96253fae098d311c6bbd1833b", Raw),
		"linux/arm64": gh("artempyanykh/marksman", "2026-02-08", "marksman-linux-arm64", "db8e124527f7f8048e3e6c91821b9c52ef173d92c01e47d221bf1337afd962fb", Raw),
		"linux/amd64": gh("artempyanykh/marksman", "2026-02-08", "marksman-linux-x64", "be5098e8213219269c47fc0d916a66fa31ce0602ec967475c722260aabf26087", Raw),
	}},
	"zls": {Name: "zls", Version: "0.17.0", Bin: "zls", Assets: map[string]Asset{
		"darwin/arm64": gh("zigtools/zls", "0.17.0", "zls-aarch64-macos.tar.xz", "2e451358b4f7e2d4b1fccb65db177dbb321c5a98e95f67e09aa72d6ecfb39d20", TarXz),
		"darwin/amd64": gh("zigtools/zls", "0.17.0", "zls-x86_64-macos.tar.xz", "0801481ebf0027620db6729968c069401c7b80f376d35f9f91f480d72c393523", TarXz),
		"linux/arm64":  gh("zigtools/zls", "0.17.0", "zls-aarch64-linux.tar.xz", "0d314f3cab30da770328e1b8c84ab89bb308e56dbc26a85ac82429ff02b44873", TarXz),
		"linux/amd64":  gh("zigtools/zls", "0.17.0", "zls-x86_64-linux.tar.xz", "dfa4514e1868803fdf2ae56832c88b9d400094d70ea6bb136b57bcc91af10258", TarXz),
	}},
	"lua-language-server": {Name: "lua-language-server", Version: "3.19.2", Bin: "bin/lua-language-server", Assets: map[string]Asset{
		"darwin/arm64": gh("LuaLS/lua-language-server", "3.19.2", "lua-language-server-3.19.2-darwin-arm64.tar.gz", "79149584320a23bd5fcd5bc31f47a1975acd8a4560a0e89036bb1016fa61687f", TarGz),
		"darwin/amd64": gh("LuaLS/lua-language-server", "3.19.2", "lua-language-server-3.19.2-darwin-x64.tar.gz", "6f2174ece5ec63bcd9d5b22b2c902445c1cd9045fafe48c62602448ebf4c09cc", TarGz),
		"linux/arm64":  gh("LuaLS/lua-language-server", "3.19.2", "lua-language-server-3.19.2-linux-arm64.tar.gz", "17b8e401a874440adeb649e5024c364f2bb9d15156c74a40e56d1ae9a1b2e4f2", TarGz),
		"linux/amd64":  gh("LuaLS/lua-language-server", "3.19.2", "lua-language-server-3.19.2-linux-x64.tar.gz", "93ad326b10f6c00911dd8c450fa098332dbd8f9f45d1052f5636a2d54479b947", TarGz),
	}},
	"clangd": {Name: "clangd", Version: "23.1.0", Bin: "clangd_*/bin/clangd", Assets: map[string]Asset{
		"darwin":      gh("clangd/clangd", "23.1.0", "clangd-mac-23.1.0.zip", "1082e6638223b785ca2daf0939f13afcd0bb95c84ee9a4bbaff4745365159253", Zip),
		"linux/amd64": gh("clangd/clangd", "23.1.0", "clangd-linux-23.1.0.zip", "e53b1a96196095faedb7642cf64964f7fb9ad4a0c1f00dd2c172a3d9dcbafdfd", Zip),
	}},
	"jdtls": {Name: "jdtls", Version: "1.64.0", Java: true, Bin: "plugins/org.eclipse.equinox.launcher_*.jar", Assets: map[string]Asset{
		"": {URL: "https://download.eclipse.org/jdtls/milestones/1.64.0/jdt-language-server-1.64.0-202612071418.tar.gz",
			SHA256: "3621cbc4649c676873676bfde8bcf07bf3ed08da19e04bd98ab8aff5debdf6fd", Format: TarGz},
	}},
	"kotlin-lsp": {Name: "kotlin-lsp", Version: "271.3588.0", Bin: "kotlin-server-*/bin/intellij-server", Assets: map[string]Asset{
		"darwin/arm64": jetbrains("kotlin-server-271.3588.0-aarch64.sit", "db72f02b4a70936133d66ffbe7540bbed1da3740ab4822dc6684edd04e51b296", Zip),
		"darwin/amd64": jetbrains("kotlin-server-271.3588.0.sit", "75685e727b7bb0adcc9d17d9a955d108e4bf6e6c19a6ec838d97315da50cb85a", Zip),
		"linux/arm64":  jetbrains("kotlin-server-271.3588.0-aarch64.tar.gz", "a31835754904fb6286a974bb415edbde971a19fb81646fd431601f57cf33ff52", TarGz),
		"linux/amd64":  jetbrains("kotlin-server-271.3588.0.tar.gz", "0232cf959ff59e138c7ce2e8665018ca4622cad1088d63aa727e5b4f6ce73717", TarGz),
	}},
	"ty": {Name: "ty", Version: "1.3.0", Bin: "ty-*/ty*", Assets: map[string]Asset{
		"darwin/arm64":  {URL: "https://releases.astral.sh/github/ty/releases/download/1.3.0/ty-aarch64-apple-darwin.tar.gz", SHA256: "19aa0440f0c143d710f49f9eaed76c2c595c91022f56f8322ef4906bea30dee1", Format: TarGz},
		"darwin/amd64":  {URL: "https://releases.astral.sh/github/ty/releases/download/1.3.0/ty-x86_64-apple-darwin.tar.gz", SHA256: "57155186abc5128c9f026dc754a25a7960b3d4aaa3486d2dbe030c84e4d1f5d0", Format: TarGz},
		"linux/arm64":   {URL: "https://releases.astral.sh/github/ty/releases/download/1.3.0/ty-aarch64-unknown-linux-gnu.tar.gz", SHA256: "e15c9a54dedf86faae94a324f1149489f7c7ee96a5ebd6d2f88a5ed1056ab0cc", Format: TarGz},
		"linux/amd64":   {URL: "https://releases.astral.sh/github/ty/releases/download/1.3.0/ty-x86_64-unknown-linux-gnu.tar.gz", SHA256: "34f62e8e200cbfd73b360b5ac499b6607afc3295e0edb451578f22161f5ef26e", Format: TarGz},
		"windows/arm64": {URL: "https://releases.astral.sh/github/ty/releases/download/1.3.0/ty-aarch64-pc-windows-msvc.zip", SHA256: "b55e8716fe9850e591c8441d93bb5cb80a4162659fe6ecbfe44fedf8ff1f77c8", Format: Zip},
		"windows/amd64": {URL: "https://releases.astral.sh/github/ty/releases/download/1.3.0/ty-x86_64-pc-windows-msvc.zip", SHA256: "510d563c43348b9166f7ffd2db83910855f14867b5db00ef91a2ae5867cd862f", Format: Zip},
	}},
	"tombi": {Name: "tombi", Version: "1.12.0", Bin: "tombi-cli-*/tombi*", Assets: map[string]Asset{
		"darwin/arm64":  gh("tombi-toml/tombi", "v1.12.0", "tombi-cli-1.12.0-aarch64-apple-darwin.tar.gz", "84b81a11b2ad176496d8e244aab65cc92643ca873d500d8e6a83052250e0c15a", TarGz),
		"darwin/amd64":  gh("tombi-toml/tombi", "v1.12.0", "tombi-cli-1.12.0-x86_64-apple-darwin.tar.gz", "52c17958abb5a445fd9d06544d4c0c617e927c753cd010b7feb55609003d6a17", TarGz),
		"linux/arm64":   gh("tombi-toml/tombi", "v1.12.0", "tombi-cli-1.12.0-aarch64-unknown-linux-musl.tar.gz", "cddbe3a4cf0ca32e1ad92041d5db28f27feb4403c784aca53e25bae5245179b3", TarGz),
		"linux/amd64":   gh("tombi-toml/tombi", "v1.12.0", "tombi-cli-1.12.0-x86_64-unknown-linux-musl.tar.gz", "54dc0e8041b5e0cf4e8ad51687789a88c251cc478f299899bf0d2a2a7dc9b474", TarGz),
		"windows/arm64": gh("tombi-toml/tombi", "v1.12.0", "tombi-cli-1.12.0-aarch64-pc-windows-msvc.zip", "d200e19b775397fe9b76099051292e8d88edc21b5674f19f91c834d34e638233", Zip),
		"windows/amd64": gh("tombi-toml/tombi", "v1.12.0", "tombi-cli-1.12.0-x86_64-pc-windows-msvc.zip", "9e58fccae8a9af1d293ab905cc12cfa3a019c6ba6cdd70af8ac8ec6ccc3ea2a3", Zip),
	}},
	"terraform-ls": {Name: "terraform-ls", Version: "0.39.1", Bin: "terraform-ls*", Assets: map[string]Asset{
		"darwin/arm64":  hashicorp("darwin_arm64", "07748aa989fc3b9f6e4538ff83bc2e607ebc20c7587ce6556ae555d631e70b1b"),
		"darwin/amd64":  hashicorp("darwin_amd64", "25814afdbec9163de4ad8db58960195b9fc65ddc5405a5df7163bbdbd08b5325"),
		"linux/arm64":   hashicorp("linux_arm64", "a72a6d9f72580cfc30cc06d3c973fd5f55790f62e3ddb195998435070d9af36d"),
		"linux/amd64":   hashicorp("linux_amd64", "fe2a158e4a1a8ec8047dae9e06c439b468412aa579929ba28b2e1258cedef9c0"),
		"windows/arm64": hashicorp("windows_arm64", "0b6fe711414f29eeaaa09509fcb073e1f3269705e2de87a8b8ce7e77bc43fb6c"),
		"windows/amd64": hashicorp("windows_amd64", "bb8523b2e109c2ad719dbf6245c4be035386e322cb44e8f01c74b1caa4680efb"),
	}},
	"buf": {Name: "buf", Version: "1.76.0", Bin: "buf", Assets: map[string]Asset{
		"darwin/arm64": gh("bufbuild/buf", "v1.76.0", "buf-Darwin-arm64", "e911a56bc976944429e4435e754a7bcd2431354e797be622eeed891611f2664c", Raw),
		"darwin/amd64": gh("bufbuild/buf", "v1.76.0", "buf-Darwin-x86_64", "53ebb24b13a1d9073c1b0880d4becf506409188d5a7292c1b093c5fc51e2c4a6", Raw),
		"linux/arm64":  gh("bufbuild/buf", "v1.76.0", "buf-Linux-aarch64", "fdb1d5ab6aedbc5b87974e6266ac45c34335fc68675682809871185d0df8ed49", Raw),
		"linux/amd64":  gh("bufbuild/buf", "v1.76.0", "buf-Linux-x86_64", "a5207dc47826c273d84ce310b803e802c44d5de7d00e999ab3f240905696a0b8", Raw),
	}},
	"expert": {Name: "expert", Version: "0.2.7", Bin: "expert", Assets: map[string]Asset{
		"darwin/arm64": gh("expert-lsp/expert", "v0.2.7", "expert_darwin_arm64", "2fad5251f0f9c429c6833a541b495cb2bc592abb73c6f85c92871f9175271085", Raw),
		"darwin/amd64": gh("expert-lsp/expert", "v0.2.7", "expert_darwin_amd64", "57404a84ee1f2b15e665e81ada9f78b1de2107cd337618380227cb76d84a9a44", Raw),
		"linux/arm64":  gh("expert-lsp/expert", "v0.2.7", "expert_linux_arm64", "e44b4ba88e6aea1c044c3fbee095cecf0219f579b5b5f82f4dc5ee341c77d462", Raw),
		"linux/amd64":  gh("expert-lsp/expert", "v0.2.7", "expert_linux_amd64", "67e0af6ceea6209055538db24b936c6e8dc18b21cc81756ac403bbd5c8708d70", Raw),
	}},
	"vscode-html-language-server":   npm("vscode-html-language-server", "4.10.0", "vscode-langservers-extracted@4.10.0"),
	"vscode-css-language-server":    npm("vscode-css-language-server", "4.10.0", "vscode-langservers-extracted@4.10.0"),
	"vscode-eslint-language-server": npm("vscode-eslint-language-server", "4.10.0", "vscode-langservers-extracted@4.10.0"),
	"tailwindcss-language-server":   npm("tailwindcss-language-server", "0.16.0", "@tailwindcss/language-server@0.16.0"),
	"svelteserver":                  npm("svelteserver", "0.19.3", "svelte-language-server@0.19.3"),
	"astro-ls":                      npm("astro-ls", "2.17.5", "@astrojs/language-server@2.17.5", "typescript@6.0.3"),
	"docker-langserver":             npm("docker-langserver", "0.15.0", "dockerfile-language-server-nodejs@0.15.0"),
	"graphql-lsp":                   npm("graphql-lsp", "5.0.0", "graphql-language-service-cli@5.0.0", "graphql@16.15.0"),
	"pyright-langserver":            npm("pyright-langserver", "1.1.414", "pyright@1.1.414"),
	"typescript-language-server":    npm("typescript-language-server", "6.1.0", "typescript-language-server@6.1.0", "typescript@6.0.3"),
	"vue-language-server":           npm("vue-language-server", "3.4.4", "@vue/language-server@3.4.4", "typescript@6.0.3"),
	"vscode-json-language-server":   npm("vscode-json-language-server", "4.10.0", "vscode-langservers-extracted@4.10.0"),
	"yaml-language-server":          npm("yaml-language-server", "2.0.0", "yaml-language-server@2.0.0"),
	"bash-language-server":          npm("bash-language-server", "5.8.1", "bash-language-server@5.8.1"),
}

func jetbrains(file, sum string, f Format) Asset {
	return Asset{URL: "https://download.jetbrains.com/language-server/kotlin-server/271.3588.0/" + file, SHA256: sum, Format: f}
}

func hashicorp(platform, sum string) Asset {
	return Asset{URL: "https://releases.hashicorp.com/terraform-ls/0.39.1/terraform-ls_0.39.1_" + platform + ".zip", SHA256: sum, Format: Zip}
}

func npm(bin, version string, packages ...string) Recipe {
	return Recipe{Name: bin, Version: version, Bin: bin, NPM: packages}
}

// Runtimes Penne downloads when the machine has none: Node for the npm
// servers, a Temurin JDK 25 for jdtls. They install like servers, under their
// own names.
var (
	nodeRuntime = Recipe{Name: "node", Version: "26.15.0", Bin: "node-v*/bin/node", Assets: map[string]Asset{
		"darwin/arm64": {URL: "https://nodejs.org/dist/v26.15.0/node-v26.15.0-darwin-arm64.tar.gz", SHA256: "6de622de10ad1bd66a25d6d5d9cef09aafc9b9985a79e83dfa0d52f0c93be406", Format: TarGz},
		"darwin/amd64": {URL: "https://nodejs.org/dist/v26.15.0/node-v26.15.0-darwin-x64.tar.gz", SHA256: "4cb7bb2d4757f21159359588d340a77df31c6055af4948e0891de910474f7f06", Format: TarGz},
		"linux/arm64":  {URL: "https://nodejs.org/dist/v26.15.0/node-v26.15.0-linux-arm64.tar.gz", SHA256: "7fee839b2ac4e5f1ed4cf56c2e484b317e9ca8e06b7829fa10ba465a98251e67", Format: TarGz},
		"linux/amd64":  {URL: "https://nodejs.org/dist/v26.15.0/node-v26.15.0-linux-x64.tar.gz", SHA256: "a531f5c08156828506cb0db029ef0ed4c4411482a2961763bcb1408ff2dbc0c0", Format: TarGz},
	}}
	javaRuntime = Recipe{Name: "jdk", Version: "25.0.5.1+2", Assets: map[string]Asset{
		"darwin/arm64": temurin("aarch64_mac", "248353ea41be39d5d2c1c67c7ce0ae4d1668966aacd0c5308464bc1be42f677b"),
		"darwin/amd64": temurin("x64_mac", "b4b96fb7b9babd1b4faab1238e1835d0d7dd77b0690d220643c749a9ac00db36"),
		"linux/arm64":  temurin("aarch64_linux", "c37879e0d08eeb1baa69fcbb7758cd455b7b1c0ceab1e2a136ccb1713c530984"),
		"linux/amd64":  temurin("x64_linux", "760f91b22c3efc9bd1b64ff950598231be82928cc807e30691a0e7a2995a62c0"),
	}}
)

// JavaFeature is the Java jdtls needs at least: its bundles require
// JavaSE 25 (1.64.0).
const JavaFeature = 25

func temurin(platform, sum string) Asset {
	return gh("adoptium/temurin25-binaries", "jdk-25.0.5.1%2B2", "OpenJDK25U-jdk_"+platform+"_hotspot_25.0.5.1_2.tar.gz", sum, TarGz)
}

// javaBins is where a JDK's java is in its folder, macOS's bundle first.
var javaBins = []string{"jdk-*/Contents/Home/bin/java", "jdk-*/bin/java"}

// runtimeNames are the runtimes' folder names, which no server may take.
var runtimeNames = []string{nodeRuntime.Name, javaRuntime.Name}

func isRuntime(name string) bool { return slices.Contains(runtimeNames, name) }
