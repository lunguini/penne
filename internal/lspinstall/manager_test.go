package lspinstall

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/testwait"
)

// entry is a file in a test archive ("" body with link: a symlink).
type entry struct {
	name, body, link string
	mode             int64
}

func tarGz(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	w := tar.NewWriter(z)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if e.link != "" {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.link, 0
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), z.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipOf(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name}
		mode := os.FileMode(e.mode)
		if mode == 0 {
			mode = 0o644
		}
		body := e.body
		if e.link != "" {
			mode, body = mode|os.ModeSymlink, e.link
		}
		h.SetMode(mode)
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// fakeNet serves bodies by URL; cut makes a URL's body fail half way.
type fakeNet struct {
	mu     sync.Mutex
	bodies map[string][]byte
	cut    map[string]bool
	got    []string
}

func (n *fakeNet) fetch(_ context.Context, url string) (io.ReadCloser, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.got = append(n.got, url)
	b, ok := n.bodies[url]
	if !ok {
		return nil, errors.New("404 " + url)
	}
	if n.cut[url] {
		return io.NopCloser(io.MultiReader(bytes.NewReader(b[:len(b)/2]), errReader{})), nil
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// testManager is a Manager over a temporary folder, the network n and a
// table of recipes; programs are found in found, and Run records commands.
func testManager(t *testing.T, n *fakeNet, table map[string]Recipe, found map[string]string) (*Manager, *[]Command) {
	t.Helper()
	var ran []Command
	var mu sync.Mutex
	m := &Manager{
		Dir: t.TempDir(), Platform: "darwin/arm64", Fetch: n.fetch, Table: table,
		Find:     func(name string) (string, bool) { p, ok := found[name]; return p, ok },
		JavaHome: func(context.Context) string { return "" },
		Now:      time.Now,
		Run: func(_ context.Context, c Command) error {
			mu.Lock()
			ran = append(ran, c)
			mu.Unlock()
			return fakeRun(c)
		},
	}
	return m, &ran
}

// fakeRun does what npm install and go install leave behind.
func fakeRun(c Command) error {
	switch {
	case slices0(c.Args) == "install" && strings.HasSuffix(c.Path, "go"):
		dir := strings.TrimPrefix(c.Env[0], "GOBIN=")
		name := filepath.Base(strings.Split(c.Args[1], "@")[0])
		return os.WriteFile(filepath.Join(dir, name), []byte("bin"), 0o755)
	case strings.Contains(strings.Join(c.Args, " "), "install --prefix"):
		i := indexOf(c.Args, "--prefix")
		prefix := c.Args[i+1]
		pkg := strings.Split(c.Args[len(c.Args)-1], "@")[0]
		script := filepath.Join(prefix, "node_modules", pkg, "bin", "server.js")
		if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(script, []byte("js"), 0o644); err != nil {
			return err
		}
		bin := filepath.Join(prefix, "node_modules", ".bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			return err
		}
		return os.Symlink(filepath.Join("..", pkg, "bin", "server.js"), filepath.Join(bin, pkg))
	}
	return errors.New("unexpected command " + c.Path)
}

func slices0(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

func indexOf(args []string, s string) int {
	for i, a := range args {
		if a == s {
			return i
		}
	}
	return -1
}

// leftovers lists what is in name's folder besides versions and the record.
func leftovers(t *testing.T, m *Manager, name string) []string {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(m.Dir, name))
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out
}

func archiveRecipe(version string, body []byte) Recipe {
	return Recipe{Name: "srv", Version: version, Bin: "srv-*/bin/srv", Assets: map[string]Asset{
		"darwin": {URL: "https://example.test/srv-" + version + ".tar.gz", SHA256: sum(body), Format: TarGz},
	}}
}

func srvArchive(t *testing.T, version string) []byte {
	return tarGz(t,
		entry{name: "srv-" + version + "/bin/srv", body: "#!/bin/sh\n", mode: 0o755},
		entry{name: "srv-" + version + "/lib/current", link: "../bin/srv"},
	)
}

func TestInstallsAReleaseArchive(t *testing.T) {
	t.Parallel()
	body := srvArchive(t, "1")
	n := &fakeNet{bodies: map[string][]byte{"https://example.test/srv-1.tar.gz": body}}
	m, _ := testManager(t, n, map[string]Recipe{"srv": archiveRecipe("1", body)}, nil)
	var seen int64
	in, err := m.Install(context.Background(), "srv", func(done, _ int64) { seen = done })
	if err != nil {
		t.Fatal(err)
	}
	if seen != int64(len(body)) {
		t.Fatalf("progress heard %d of %d bytes", seen, len(body))
	}
	if in.Version != "1" || filepath.Base(in.Command) != "srv" || !strings.HasPrefix(in.Command, m.Dir) {
		t.Fatalf("install = %+v", in)
	}
	info, err := os.Stat(in.Command)
	if err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("the program is not executable: %v %v", info, err)
	}
	if target, err := os.Readlink(filepath.Join(in.Dir, "srv-1", "lib", "current")); err != nil || target != "../bin/srv" {
		t.Fatalf("link = %q, %v", target, err)
	}
	if got, ok := m.Installed("srv"); !ok || got.Command != in.Command {
		t.Fatalf("Installed = %+v, %v", got, ok)
	}
	if left := leftovers(t, m, "srv"); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	// Installing it again downloads nothing.
	if _, err := m.Install(context.Background(), "srv", nil); err != nil || len(n.got) != 1 {
		t.Fatalf("reinstall: %v, fetched %v", err, n.got)
	}
}

func TestChecksumMismatchInstallsNothing(t *testing.T) {
	t.Parallel()
	body := srvArchive(t, "1")
	r := archiveRecipe("1", body)
	a := r.Assets["darwin"]
	a.SHA256 = strings.Repeat("0", 64)
	r.Assets["darwin"] = a
	n := &fakeNet{bodies: map[string][]byte{a.URL: body}}
	m, _ := testManager(t, n, map[string]Recipe{"srv": r}, nil)
	_, err := m.Install(context.Background(), "srv", nil)
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("err = %v", err)
	}
	if _, ok := m.Installed("srv"); ok {
		t.Fatal("a download that failed its checksum is installed")
	}
	entries, _ := os.ReadDir(filepath.Join(m.Dir, "srv"))
	if len(entries) != 0 {
		t.Fatalf("left behind: %v", entries)
	}
}

func TestACutDownloadLeavesNothing(t *testing.T) {
	t.Parallel()
	body := srvArchive(t, "1")
	r := archiveRecipe("1", body)
	url := r.Assets["darwin"].URL
	n := &fakeNet{bodies: map[string][]byte{url: body}, cut: map[string]bool{url: true}}
	m, _ := testManager(t, n, map[string]Recipe{"srv": r}, nil)
	if _, err := m.Install(context.Background(), "srv", nil); err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("err = %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(m.Dir, "srv"))
	if len(entries) != 0 {
		t.Fatalf("left behind: %v", entries)
	}
	// What a crash leaves (a partial folder) goes at the next install.
	if err := os.MkdirAll(filepath.Join(m.Dir, "srv", ".partial-crashed", "unpacked"), 0o755); err != nil {
		t.Fatal(err)
	}
	n.cut[url] = false
	if _, err := m.Install(context.Background(), "srv", nil); err != nil {
		t.Fatal(err)
	}
	if left := leftovers(t, m, "srv"); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// A download past MaxBytes stops there, its checksum unread, and
// installs nothing.
func TestAnOversizedDownloadStops(t *testing.T) {
	t.Parallel()
	body := srvArchive(t, "1")
	r := archiveRecipe("1", body)
	n := &fakeNet{bodies: map[string][]byte{r.Assets["darwin"].URL: body}}
	m, _ := testManager(t, n, map[string]Recipe{"srv": r}, nil)
	m.MaxBytes = int64(len(body) - 1)
	if _, err := m.Install(context.Background(), "srv", nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
	if left := leftovers(t, m, "srv"); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// A server that stops sending mid-download fails it after the stall
// time instead of hanging the install.
func TestAStalledDownloadFails(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		<-release
	}))
	defer srv.Close()
	defer close(release)
	body, err := newHTTPGet(50*time.Millisecond)(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	done := make(chan error, 1)
	go func() { _, err := io.ReadAll(body); done <- err }()
	if err := testwait.Recv(t, done, "the stalled download to fail"); err == nil {
		t.Fatal("a stalled body read to its end")
	}
}

// A newer pin installs beside the version in use, which stays until the
// new one has started (Promote) or is dropped (Reject).
func TestUpdateKeepsThePreviousUntilTheNewStarts(t *testing.T) {
	t.Parallel()
	v1, v2 := srvArchive(t, "1"), srvArchive(t, "2")
	n := &fakeNet{bodies: map[string][]byte{"https://example.test/srv-1.tar.gz": v1, "https://example.test/srv-2.tar.gz": v2}}
	table := map[string]Recipe{"srv": archiveRecipe("1", v1)}
	m, _ := testManager(t, n, table, nil)
	ctx := context.Background()
	old, err := m.Install(ctx, "srv", nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Outdated("srv") {
		t.Fatal("outdated at its pin")
	}
	table["srv"] = archiveRecipe("2", v2)
	if !m.Outdated("srv") {
		t.Fatal("not outdated after the pin moved")
	}
	next, err := m.Install(ctx, "srv", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Installed("srv"); got.Version != "2" {
		t.Fatalf("the update is not what runs next: %+v", got)
	}
	if got, _ := m.Current("srv"); got.Version != "1" || !exists(old.Command) {
		t.Fatalf("the previous version went before the new one started: %+v", got)
	}
	if m.Outdated("srv") {
		t.Fatal("outdated while its update waits to start")
	}

	// It did not start: the previous one runs again, the new one is gone.
	if err := m.Reject("srv", "2"); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Installed("srv"); got.Version != "1" || exists(next.Dir) {
		t.Fatalf("after reject: %+v, new folder kept %v", got, exists(next.Dir))
	}

	// Tried again, it starts: it replaces the previous one.
	next, err = m.Install(ctx, "srv", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Promote("srv", "2"); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Current("srv"); got.Version != "2" || exists(old.Dir) || !exists(next.Command) {
		t.Fatalf("after promote: %+v, old folder kept %v", got, exists(old.Dir))
	}
}

func nodeTable(t *testing.T) (map[string]Recipe, []byte) {
	node := tarGz(t,
		entry{name: "node-v9/bin/node", body: "node", mode: 0o755},
		entry{name: "node-v9/lib/node_modules/npm/bin/npm-cli.js", body: "npm"},
	)
	return map[string]Recipe{
		"pyls": {Name: "pyls", Version: "1.0", Bin: "pyls", NPM: []string{"pyls@1.0"}},
		"node": {Name: "node", Version: "9", Bin: "node-v*/bin/node", Assets: map[string]Asset{
			"darwin/arm64": {URL: "https://example.test/node.tar.gz", SHA256: sum(node), Format: TarGz},
		}},
	}, node
}

// With no Node on the machine, Penne downloads its own and runs npm with it.
func TestNPMServerWithoutNodeDownloadsNode(t *testing.T) {
	t.Parallel()
	table, node := nodeTable(t)
	n := &fakeNet{bodies: map[string][]byte{"https://example.test/node.tar.gz": node}}
	m, ran := testManager(t, n, table, nil)
	in, err := m.Install(context.Background(), "pyls", nil)
	if err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(m.Dir, "node")
	if len(*ran) != 1 || !strings.HasPrefix((*ran)[0].Path, managed) || !strings.HasSuffix((*ran)[0].Args[0], "npm-cli.js") {
		t.Fatalf("npm ran as %+v", *ran)
	}
	if !strings.HasPrefix(in.Command, managed) || len(in.Args) != 1 || !strings.HasSuffix(in.Args[0], filepath.Join("pyls", "bin", "server.js")) {
		t.Fatalf("install = %+v", in)
	}
	if !strings.Contains(strings.Join((*ran)[0].Env, " "), "PATH="+filepath.Dir(in.Command)) {
		t.Fatalf("npm's PATH lacks the node: %v", (*ran)[0].Env)
	}
}

func TestNPMServerUsesTheMachinesNode(t *testing.T) {
	t.Parallel()
	table, _ := nodeTable(t)
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(bin, "node")
	if err := os.WriteFile(node, []byte("node"), 0o755); err != nil {
		t.Fatal(err)
	}
	n := &fakeNet{}
	m, ran := testManager(t, n, table, map[string]string{"node": node, "npm": filepath.Join(bin, "npm")})
	in, err := m.Install(context.Background(), "pyls", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.got) != 0 || in.Command != node || (*ran)[0].Path != filepath.Join(bin, "npm") {
		t.Fatalf("fetched %v, install %+v, ran %+v", n.got, in, *ran)
	}
}

func TestGoServerNeedsGo(t *testing.T) {
	t.Parallel()
	table := map[string]Recipe{"gopls": {Name: "gopls", Version: "1", Go: "golang.org/x/tools/gopls@v1", Bin: "gopls"}}
	m, _ := testManager(t, &fakeNet{}, table, nil)
	if _, err := m.Install(context.Background(), "gopls", nil); !errors.Is(err, ErrNeedsGo) {
		t.Fatalf("err = %v", err)
	}
	m, ran := testManager(t, &fakeNet{}, table, map[string]string{"go": "/usr/local/go/bin/go"})
	in, err := m.Install(context.Background(), "gopls", nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(in.Command) != "gopls" || (*ran)[0].Args[1] != "golang.org/x/tools/gopls@v1" {
		t.Fatalf("install %+v ran %+v", in, *ran)
	}
}

// jdtls runs on Java 25+: without one it says so; once Penne has
// downloaded a JDK it runs on that.
func TestJavaServerNeedsJava(t *testing.T) {
	t.Parallel()
	server := tarGz(t, entry{name: "plugins/org.eclipse.equinox.launcher_1.7.0.jar", body: "jar"}, entry{name: "config_mac_arm/config.ini", body: "x"})
	jdk := tarGz(t, entry{name: "jdk-25/Contents/Home/bin/java", body: "java", mode: 0o755})
	table := map[string]Recipe{
		"jdtls": {Name: "jdtls", Version: "1", Java: true, Bin: "plugins/org.eclipse.equinox.launcher_*.jar", Assets: map[string]Asset{
			"": {URL: "https://example.test/jdtls.tar.gz", SHA256: sum(server), Format: TarGz}}},
		"jdk": {Name: "jdk", Version: "25.0.1", Bin: "jdk-*/Contents/Home/bin/java", Assets: map[string]Asset{
			"darwin/arm64": {URL: "https://example.test/jdk.tar.gz", SHA256: sum(jdk), Format: TarGz}}},
	}
	n := &fakeNet{bodies: map[string][]byte{"https://example.test/jdtls.tar.gz": server, "https://example.test/jdk.tar.gz": jdk}}
	m, _ := testManager(t, n, table, nil)
	ctx := context.Background()
	if _, err := m.Install(ctx, "jdtls", nil); !errors.Is(err, ErrNeedsJava) || m.java(ctx) != "" {
		t.Fatalf("err = %v", err)
	}
	if _, err := m.Install(ctx, "jdk", nil); !errors.Is(err, ErrUnknown) {
		t.Fatalf("a runtime installs as a server: %v", err)
	}
	if err := m.InstallJava(ctx, nil); err != nil {
		t.Fatal(err)
	}
	in, err := m.Install(ctx, "jdtls", nil)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(in.Args, " ")
	if !strings.HasPrefix(in.Command, filepath.Join(m.Dir, "jdk")) || !strings.Contains(args, "-jar "+filepath.Join(in.Dir, "plugins")) || !strings.Contains(args, "-configuration "+in.Dir) {
		t.Fatalf("install = %+v", in)
	}
}

func TestArchivesStayInTheirFolder(t *testing.T) {
	t.Parallel()
	for name, archive := range map[string][]byte{
		"zip entry": zipOf(t, entry{name: "../escape", body: "x"}),
		"zip link":  zipOf(t, entry{name: "a/link", link: "../../escape"}),
	} {
		file := filepath.Join(t.TempDir(), "a.zip")
		if err := os.WriteFile(file, archive, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := unzip(file, t.TempDir()); err == nil {
			t.Errorf("%s: unpacked outside its folder", name)
		}
	}
	file := filepath.Join(t.TempDir(), "a.tar.gz")
	if err := os.WriteFile(file, tarGz(t, entry{name: "../escape", body: "x"}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := untarGz(file, t.TempDir()); err == nil {
		t.Error("tar: unpacked outside its folder")
	}
	// A zip's modes and links are kept.
	file = filepath.Join(t.TempDir(), "b.zip")
	if err := os.WriteFile(file, zipOf(t, entry{name: "x/bin/run", body: "x", mode: 0o755}, entry{name: "x/run", link: "bin/run"}), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := unzip(file, dest); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dest, "x", "run")); err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("run = %v, %v", info, err)
	}
}

func TestUpdatesAreCheckedAtMostDaily(t *testing.T) {
	t.Parallel()
	m, _ := testManager(t, &fakeNet{}, nil, nil)
	now := time.Now()
	m.Now = func() time.Time { return now }
	if !m.UpdateDue() {
		t.Fatal("never checked, yet not due")
	}
	if err := m.MarkChecked(); err != nil {
		t.Fatal(err)
	}
	if m.UpdateDue() {
		t.Fatal("due right after a check")
	}
	now = now.Add(checkEvery)
	if !m.UpdateDue() {
		t.Fatal("not due a day later")
	}
}

// brought are the servers Penne does not install: they come with their
// language's own tools, are built by them, or are of no use without them;
// Intelephense's licence is between it and who uses it.
var brought = []string{"csharp-ls", "dart", "expert", "haskell-language-server-wrapper", "intelephense", "metals", "phpactor", "ruby-lsp", "sourcekit-lsp", "sqls"}

// Every other built-in server has a recipe, and every pinned download a
// checksum.
func TestEveryServerHasAPinnedRecipe(t *testing.T) {
	t.Parallel()
	for _, name := range lsp.ServerNames() {
		if _, ok := Recipes[name]; ok == slices.Contains(brought, name) {
			t.Errorf("%s: a recipe is %v", name, ok)
		}
		if lsp.ServerNamed(name).Install == "" {
			t.Errorf("%s: nothing says how it is installed", name)
		}
	}
	for name, recipe := range Recipes {
		if got, want := lsp.ServerRequiresNode(name), len(recipe.NPM) > 0; got != want {
			t.Errorf("%s Node requirement = %v, npm recipe = %v", name, got, want)
		}
	}
	hexSum := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, r := range append([]Recipe{nodeRuntime, javaRuntime}, mapValues(Recipes)...) {
		if r.Version == "" || (r.Bin == "" && r.Name != javaRuntime.Name) {
			t.Errorf("%s: no version or program", r.Name)
		}
		for p, a := range r.Assets {
			if !strings.HasPrefix(a.URL, "https://") || !hexSum.MatchString(a.SHA256) || a.Format == "" {
				t.Errorf("%s %s: %+v", r.Name, p, a)
			}
		}
		if !r.Supported("darwin/arm64") {
			t.Errorf("%s: nothing for Apple silicon", r.Name)
		}
	}
	for _, platform := range []string{"darwin/arm64", "darwin/amd64", "linux/arm64", "linux/amd64", "windows/arm64", "windows/amd64"} {
		for _, name := range []string{"ty", "tombi"} {
			if !Recipes[name].Supported(platform) {
				t.Errorf("%s: no recipe for %s", name, platform)
			}
		}
	}
}

func mapValues(m map[string]Recipe) []Recipe {
	out := make([]Recipe, 0, len(m))
	for _, r := range m {
		out = append(out, r)
	}
	return out
}
