package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/lspinstall"
)

// fakeDownloads is a server manager over a temporary folder whose
// downloads come from memory: gopls as a release archive at each version
// pinned, held back while gate is set.
type fakeDownloads struct {
	m       *lspinstall.Manager
	mu      sync.Mutex
	bodies  map[string][]byte
	gate    chan struct{} // set: each download waits for it to close
	fetched int
	got     []string
	ran     []lspinstall.Command
}

func goplsArchive(t *testing.T, version string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	w := tar.NewWriter(z)
	body := "#!/bin/sh\n"
	if err := w.WriteHeader(&tar.Header{Name: "gopls-" + version + "/gopls", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(w.Close(), z.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// pin makes version gopls's pinned one (its archive served, unless bad:
// then the archive's checksum is wrong).
func (f *fakeDownloads) pin(t *testing.T, version string, bad bool) {
	t.Helper()
	body := goplsArchive(t, version)
	h := sha256.Sum256(body)
	sum := hex.EncodeToString(h[:])
	if bad {
		sum = strings.Repeat("0", 64)
	}
	url := "https://example.test/gopls-" + version + ".tar.gz"
	f.mu.Lock()
	f.bodies[url] = body
	f.mu.Unlock()
	f.m.Table["gopls"] = lspinstall.Recipe{Name: "gopls", Version: version, Bin: "gopls-*/gopls", Assets: map[string]lspinstall.Asset{
		"": {URL: url, SHA256: sum, Format: lspinstall.TarGz},
	}}
}

func (f *fakeDownloads) fetch(ctx context.Context, url string) (io.ReadCloser, error) {
	f.mu.Lock()
	gate, body, ok := f.gate, f.bodies[url], f.bodies[url] != nil
	f.fetched++
	f.got = append(f.got, url)
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if !ok {
		return nil, errors.New("404")
	}
	return io.NopCloser(bytes.NewReader(body)), nil
}

func newFakeDownloads(t *testing.T) *fakeDownloads {
	t.Helper()
	f := &fakeDownloads{bodies: map[string][]byte{}}
	f.m = &lspinstall.Manager{
		Dir: t.TempDir(), Fetch: f.fetch, Table: map[string]lspinstall.Recipe{},
		Run: func(_ context.Context, command lspinstall.Command) error {
			f.mu.Lock()
			f.ran = append(f.ran, command)
			f.mu.Unlock()
			return errors.New("no programs in tests")
		},
		Find:     func(string) (string, bool) { return "", false },
		JavaHome: func(context.Context) string { return "" },
		Now:      time.Now,
	}
	f.pin(t, "1", false)
	return f
}

func addFakeNodeRecipe(f *fakeDownloads) string {
	url := "https://example.test/node-runtime.tar.gz"
	f.m.Table["node"] = lspinstall.Recipe{Name: "node", Version: "26.15.0", Bin: "node", Assets: map[string]lspinstall.Asset{
		"": {URL: url, SHA256: strings.Repeat("0", 64), Format: lspinstall.TarGz},
	}}
	return url
}

func oldManagedInstall(t *testing.T, m *lspinstall.Manager, name, version string) {
	t.Helper()
	dir := filepath.Join(m.Dir, name, version)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	in := lspinstall.Install{Name: name, Version: version, Command: filepath.Join(dir, "node"), Dir: dir}
	data, err := json.Marshal(map[string]any{"current": in})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.Dir, name, "manifest.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeDownloads) calls() ([]string, []lspinstall.Command) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got), slices.Clone(f.ran)
}

// withDownloads runs the built-in Go server (gopls, not on PATH) from
// Penne's own installs in f, as the fake server.
func withDownloads(f *fakeDownloads, fake *lsptest.Server) testOption {
	return func(d *deps) {
		d.lspServer = builtinLanguageServer
		d.lspFind = func(string) (string, bool) { return "", false }
		d.lspInstalls = f.m
		d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
			return fake.Start(command, args, root)
		}
	}
}

func TestGoOnlyProjectDoesNotUpdateOrDownloadNode(t *testing.T) {
	t.Parallel()
	f := newFakeDownloads(t)
	nodeURL := addFakeNodeRecipe(f)
	f.m.Table["pyright-langserver"] = lspinstall.Recipe{Name: "pyright-langserver", Version: "2", Bin: "pyright-langserver", NPM: []string{"pyright@2"}}
	oldManagedInstall(t, f.m, "pyright-langserver", "1")
	fake := lsptest.New()
	root := restoreRoot(t, map[string]string{"main.go": "package main\nfunc main() {}\n"})
	d := launch(t, root, withDownloads(f, fake))
	openAll(t, d, "main.go")
	waitFor(t, d, "gopls for the Go file", func(s *State) bool { return len(s.servers.services) == 1 })
	d.Settle()
	got, ran := f.calls()
	for _, url := range got {
		if url == nodeURL {
			t.Fatal("Go-only project fetched the managed Node runtime")
		}
	}
	for _, command := range ran {
		if strings.Contains(strings.ToLower(command.Path), "npm") {
			t.Fatalf("Go-only project ran npm: %+v", command)
		}
	}
	for _, svc := range d.State().servers.services {
		if svc.server != "gopls" {
			t.Fatalf("Go-only project started %q", svc.server)
		}
	}
}

func TestOpeningTypeScriptFileFetchesNodeForItsServer(t *testing.T) {
	t.Parallel()
	f := newFakeDownloads(t)
	nodeURL := addFakeNodeRecipe(f)
	f.m.Table["typescript-language-server"] = lspinstall.Recipe{Name: "typescript-language-server", Version: "6.2.0", Bin: "typescript-language-server", NPM: []string{"typescript-language-server@6.2.0", "typescript@6.0.3"}}
	root := restoreRoot(t, map[string]string{"main.ts": "export const value: number = 1;\n"})
	d := launch(t, root, withDownloads(f, lsptest.New()))
	openAll(t, d, "main.ts")
	waitFor(t, d, "the TypeScript server install failure", func(s *State) bool { return s.installs.failed["typescript-language-server"] != nil })
	got, _ := f.calls()
	if !slices.Contains(got, nodeURL) {
		t.Fatalf("opening .ts did not fetch Node: %v", got)
	}
}

func TestPackageJSONEnablesJSONNodeServerInstall(t *testing.T) {
	t.Parallel()
	f := newFakeDownloads(t)
	nodeURL := addFakeNodeRecipe(f)
	f.m.Table["vscode-json-language-server"] = lspinstall.Recipe{Name: "vscode-json-language-server", Version: "4.11.0", Bin: "vscode-json-language-server", NPM: []string{"vscode-langservers-extracted@4.11.0"}}
	root := restoreRoot(t, map[string]string{
		"package.json": `{"name":"sample"}`,
		"config.json":  `{"value":1}`,
	})
	d := launch(t, root, withDownloads(f, lsptest.New()))
	openAll(t, d, "config.json")
	waitFor(t, d, "the JSON server install failure", func(s *State) bool { return s.installs.failed["vscode-json-language-server"] != nil })
	got, _ := f.calls()
	if !slices.Contains(got, nodeURL) {
		t.Fatalf("package.json did not enable the Node server: %v", got)
	}
}

func TestYAMLServerSettingsExplainMissingNode(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.deps.lspInstalls = lspinstall.NewManager(t.TempDir(), func(string) (string, bool) { return "", false })
	s.installs.list = map[string]serverInfo{"yaml-language-server": {}}
	about, actions := s.serverRow("yaml-language-server")
	if !strings.Contains(about, "Requires Node.js (missing)") || !strings.Contains(about, "YAML has no schema completion without this server") || !slices.Contains(actions, "Install") {
		t.Fatalf("YAML server status = %q, actions %v", about, actions)
	}
}

// A Go file with no gopls anywhere downloads it: the status bar says so
// while it comes, then the server starts from Penne's folder.
func TestAMissingServerIsDownloaded(t *testing.T) {
	t.Parallel()
	f := newFakeDownloads(t)
	f.gate = make(chan struct{})
	fake := lsptest.New()
	d := launch(t, languageFixture(t), withDownloads(f, fake))
	openAll(t, d, "main.go")
	s := d.State()
	if s.installs.running["gopls"] == nil || len(s.servers.services) != 0 || s.servers.missing["go"] {
		t.Fatalf("running=%v services=%d missing=%v", s.installs.running, len(s.servers.services), s.servers.missing)
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Installing gopls…") {
		t.Fatalf("the status bar does not say it installs:\n%s", frame)
	}
	close(f.gate)
	waitFor(t, d, "the downloaded server", func(s *State) bool { return len(s.servers.services) == 1 })
	fake.WaitFor(t, "textDocument/didOpen", 1)
	svc := s.servingService(s.currentFile().openFile)
	if svc == nil || svc.managed == nil || !strings.HasPrefix(svc.managed.Command, f.m.Dir) {
		t.Fatalf("service = %+v", svc)
	}
	if !strings.Contains(s.notice, "gopls 1 installed") || strings.Contains(frameText(d.Frame()), "Installing") {
		t.Fatalf("notice %q, frame:\n%s", s.notice, frameText(d.Frame()))
	}
}

// A failed install says why, with a Retry; Retry installs it.
func TestAFailedInstallOffersRetry(t *testing.T) {
	t.Parallel()
	f := newFakeDownloads(t)
	f.pin(t, "1", true) // its checksum does not match
	fake := lsptest.New()
	d := launch(t, languageFixture(t), withDownloads(f, fake))
	openAll(t, d, "main.go")
	waitFor(t, d, "the failure", func(s *State) bool { return s.installs.failed["gopls"] != nil })
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "gopls was not installed: the download's checksum does not match") || !strings.Contains(frame, "Retry") {
		t.Fatalf("no failure with a retry:\n%s", frame)
	}
	// Other events do not try again by themselves.
	d.Send(key(flatte.KeyDown))
	d.Settle()
	if f.fetched != 1 {
		t.Fatalf("fetched %d times", f.fetched)
	}
	f.pin(t, "1", false)
	clickText(t, d, "Retry", 0, 0, flatte.MouseLeft, 1)
	waitFor(t, d, "the server after a retry", func(s *State) bool { return len(s.servers.services) == 1 })
	if d.State().installs.failed["gopls"] != nil || strings.Contains(frameText(d.Frame()), "Retry") {
		t.Fatal("the failure stayed after a retry that worked")
	}
}

// The user's own server for a language wins: nothing is downloaded for it.
func TestUsersServerIsNeverDownloaded(t *testing.T) {
	t.Parallel()
	f := newFakeDownloads(t)
	d := launch(t, languageFixture(t), withDownloads(f, lsptest.New()))
	s := d.State()
	s.settings.cfg.LanguageServers = map[string]config.LanguageServer{"go": {Command: "my-gopls"}}
	openAll(t, d, "main.go")
	if len(s.installs.running) != 0 || !s.servers.missing["go"] || !strings.Contains(s.notice, "my-gopls") {
		t.Fatalf("running=%v missing=%v notice=%q", s.installs.running, s.servers.missing, s.notice)
	}
}

// With downloads off it is today's behaviour: the server is missing and a
// quick fix offers the download.
func TestDownloadsOffOfferTheDownload(t *testing.T) {
	t.Parallel()
	f := newFakeDownloads(t)
	_, start := fakeStart(t)
	d := launch(t, languageFixture(t), start, withDownloads(f, lsptest.New()))
	s := d.State()
	s.settings.cfg.NoServerDownloads = true
	openMain(t, d)
	if len(s.installs.running) != 0 || !s.servers.missing["go"] {
		t.Fatalf("running=%v missing=%v", s.installs.running, s.servers.missing)
	}
	askFixes(t, d)
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Download gopls 1 into Penne") || !strings.Contains(frame, "Install gopls: go install") {
		t.Fatalf("no download offered:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the downloaded server", func(s *State) bool { return len(s.servers.services) == 1 })
}

// An update starts in place of the version in use; once it is up it
// replaces it. One that cannot start is dropped, and the version before
// it runs again.
func TestAnUpdateReplacesTheOldOnlyOnceItStarts(t *testing.T) {
	t.Parallel()
	for _, starts := range []bool{true, false} {
		f := newFakeDownloads(t)
		ctx := context.Background()
		if _, err := f.m.Install(ctx, "gopls", nil); err != nil {
			t.Fatal(err)
		}
		f.pin(t, "2", false)
		if _, err := f.m.Install(ctx, "gopls", nil); err != nil {
			t.Fatal(err)
		}
		fake := lsptest.New()
		d := launch(t, languageFixture(t), withDownloads(f, fake), func(d *deps) {
			d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
				if !starts && strings.Contains(command, "gopls-2") {
					return nil, os.ErrNotExist
				}
				return fake.Start(command, args, root)
			}
		})
		openAll(t, d, "main.go")
		want := "2"
		if !starts {
			want = "1"
		}
		waitFor(t, d, "the version in use", func(s *State) bool {
			cur, _ := f.m.Current("gopls")
			in, _ := f.m.Installed("gopls")
			return cur.Version == want && in.Version == want && len(s.servers.services) == 1
		})
		fake.WaitFor(t, "textDocument/didOpen", 1)
		svc := d.State().servingService(d.State().currentFile().openFile)
		if svc.managed.Version != want {
			t.Fatalf("starts=%v: serving %+v", starts, svc.managed)
		}
	}
}

// Settings ▸ Languages lists the servers: one not installed has Install,
// which downloads it; then it says so and has Remove, which deletes it.
func TestLanguageSettingsInstallAndRemove(t *testing.T) {
	t.Parallel()
	f := newFakeDownloads(t)
	d := launch(t, languageFixture(t), withDownloads(f, lsptest.New()))
	s := d.State()
	s.openSettings(flatte.Effects[State]{})
	d.Settle()
	clickText(t, d, "Languages", 0, 0, flatte.MouseLeft, 1)
	waitFor(t, d, "the servers' list", func(s *State) bool { return s.installs.list != nil })
	clickText(t, d, "Search settings", 0, 0, flatte.MouseLeft, 1)
	typeText(d, "gopls")
	d.Settle()
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Penne downloads 1") {
		t.Fatalf("gopls's row does not say it downloads:\n%s", frame)
	}
	clickTarget(t, d, setPrefix+keyServer+":gopls:install")
	waitFor(t, d, "the install", func(s *State) bool { return s.installs.list["gopls"].managed == "1" })
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Installed by Penne:") {
		t.Fatalf("the row does not say it is installed:\n%s", frame)
	}
	clickTarget(t, d, setPrefix+keyServer+":gopls:remove")
	waitFor(t, d, "the removal", func(s *State) bool { return s.installs.list["gopls"].managed == "" })
	if _, ok := f.m.Installed("gopls"); ok || !slices.Equal(s.settings.cfg.RemovedServers, []string{"gopls"}) {
		t.Fatalf("the install is still there, or its removal not kept: %v", s.settings.cfg.RemovedServers)
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Removed; Penne will") {
		t.Fatalf("the row does not say it was removed:\n%s", frame)
	}
	// Downloads off: the switch saves the setting.
	clickText(t, d, "gopls", 0, 0, flatte.MouseLeft, 1) // the search field
	for range len("gopls") {
		d.Send(key(flatte.KeyBackspace))
	}
	typeText(d, "download language")
	d.Settle()
	clickTarget(t, d, setPrefix+keyDownloads)
	if !s.settings.cfg.NoServerDownloads {
		t.Fatal("the switch did not turn downloads off")
	}
}

// A server removed in Settings (kept in the settings file) is not
// downloaded again when a file needs it; it is missing, as without
// downloads, until installed by hand.
func TestARemovedServerStaysRemoved(t *testing.T) {
	t.Parallel()
	f := newFakeDownloads(t)
	d := launch(t, languageFixture(t), withDownloads(f, lsptest.New()))
	s := d.State()
	s.settings.cfg.RemovedServers = []string{"gopls"}
	openAll(t, d, "main.go")
	d.Settle()
	if len(s.installs.running) != 0 || f.fetched != 0 || !s.servers.missing["go"] {
		t.Fatalf("running=%v fetched=%d missing=%v", s.installs.running, f.fetched, s.servers.missing)
	}
	s.retryServer("gopls", flatte.Effects[State]{}) // Install, as the row's button does
	if len(s.settings.cfg.RemovedServers) != 0 {
		t.Fatalf("installing kept it removed: %v", s.settings.cfg.RemovedServers)
	}
}
