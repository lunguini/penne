package lspinstall

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lunguini/penne/internal/config"
)

// Install is one installed version of a server: how to run it (its
// program and the arguments that go before the server's own).
type Install struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	Dir     string   `json:"dir"` // the version's folder
}

// manifest is a server's folder's record: the version in use, and a newer
// one installed beside it that has not yet started cleanly.
type manifest struct {
	Current *Install `json:"current,omitempty"`
	Pending *Install `json:"pending,omitempty"`
}

// Command is a program run during an install (npm, go install, tar).
type Command struct {
	Path string
	Args []string
	Dir  string
	Env  []string // added to the environment
}

// Errors an install can end with that the app explains.
var (
	ErrChecksum    = errors.New("the download's checksum does not match")
	ErrNeedsGo     = errors.New("needs Go installed (go.dev/dl)")
	ErrNeedsJava   = fmt.Errorf("needs Java %d or newer", JavaFeature)
	ErrUnsupported = errors.New("no build for this platform")
	ErrUnknown     = errors.New("no such server")
	ErrTooLarge    = errors.New("the download is larger than any server's")
)

// Manager installs servers into Dir, one folder per server
// (Dir/<name>/<version>, with Dir/<name>/manifest.json). Its fields are
// what it reaches outside with; tests replace them. Installs of different
// servers run at once; those of one server (or runtime) one at a time.
type Manager struct {
	Dir      string
	Platform string                                                       // Platform() unless set
	Fetch    func(ctx context.Context, url string) (io.ReadCloser, error) // GET
	Run      func(ctx context.Context, c Command) error                   // runs a program to its end
	Find     func(name string) (string, bool)                             // a program on PATH (node, go)
	JavaHome func(ctx context.Context) string                             // a Java JavaFeature+ home on the machine ("": none)
	Now      func() time.Time
	Table    map[string]Recipe // the recipes, runtimes ("node", "jdk") included (nil: Recipes and Penne's runtimes)
	MaxBytes int64             // the largest download (0: maxDownload)

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// NewManager is a Manager for dir that downloads over HTTPS and runs real
// programs; find looks for programs (lsp.FindExecutable).
func NewManager(dir string, find func(string) (string, bool)) *Manager {
	return &Manager{Dir: dir, Platform: Platform(), Fetch: newHTTPGet(downloadStall), Run: runCommand, Find: find, JavaHome: systemJavaHome, Now: time.Now}
}

// DefaultDir is where Penne keeps the servers it installs: its folder
// (config.Dir) on macOS, the user's cache folder elsewhere (they are
// downloads, not settings).
func DefaultDir() (string, error) {
	if runtime.GOOS == "darwin" {
		dir, err := config.Dir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "servers"), nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "penne", "servers"), nil
}

func (m *Manager) platform() string {
	if m.Platform != "" {
		return m.Platform
	}
	return Platform()
}

// lock serializes the work on one name.
func (m *Manager) lock(name string) func() {
	m.mu.Lock()
	if m.locks == nil {
		m.locks = map[string]*sync.Mutex{}
	}
	l := m.locks[name]
	if l == nil {
		l = &sync.Mutex{}
		m.locks[name] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// recipe is name's recipe, a server's or a runtime's.
func (m *Manager) recipe(name string) (Recipe, bool) {
	if m.Table != nil {
		r, ok := m.Table[name]
		return r, ok
	}
	if r, ok := Recipes[name]; ok {
		return r, true
	}
	switch name {
	case nodeRuntime.Name:
		return nodeRuntime, true
	case javaRuntime.Name:
		r := javaRuntime
		r.Bin = javaBins[0]
		if runtime.GOOS != "darwin" {
			r.Bin = javaBins[1]
		}
		return r, true
	}
	return Recipe{}, false
}

// Recipe is the recipe of server name, when it installs on this machine.
func (m *Manager) Recipe(name string) (Recipe, bool) {
	r, ok := m.recipe(name)
	if !ok || isRuntime(name) || !r.Supported(m.platform()) {
		return Recipe{}, false
	}
	return r, true
}

func (m *Manager) folder(name string) string { return filepath.Join(m.Dir, name) }

func (m *Manager) read(name string) manifest {
	var mf manifest
	data, err := os.ReadFile(filepath.Join(m.folder(name), "manifest.json"))
	if err == nil {
		_ = json.Unmarshal(data, &mf) // a broken record reads as none: the next install rewrites it
	}
	return mf
}

// write replaces the record whole (a rename), so a crash leaves the old one.
func (m *Manager) write(name string, mf manifest) error {
	data, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.folder(name), ".manifest-")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(m.folder(name), "manifest.json"))
}

// usable reports whether an install's program (and its script) is still
// there: a Node or Java it used may have been uninstalled since.
func usable(in *Install) bool {
	if in == nil || !isFile(in.Command) {
		return false
	}
	for _, a := range in.Args {
		if filepath.IsAbs(a) && strings.HasPrefix(a, in.Dir) && !exists(a) {
			return false
		}
	}
	return true
}

// Installed is the install of name to run: a pending update first (it is
// being tried), else the one in use.
func (m *Manager) Installed(name string) (Install, bool) {
	mf := m.read(name)
	if usable(mf.Pending) {
		return *mf.Pending, true
	}
	if usable(mf.Current) {
		return *mf.Current, true
	}
	return Install{}, false
}

// Current is the install of name in use (not a pending update).
func (m *Manager) Current(name string) (Install, bool) {
	mf := m.read(name)
	if usable(mf.Current) {
		return *mf.Current, true
	}
	return Install{}, false
}

// Outdated reports whether name is installed at another version than its
// recipe pins (and that version is not already waiting to start).
func (m *Manager) Outdated(name string) bool {
	r, ok := m.recipe(name)
	if !ok {
		return false
	}
	mf := m.read(name)
	if mf.Current == nil || mf.Current.Version == r.Version {
		return false
	}
	return mf.Pending == nil || mf.Pending.Version != r.Version
}

// Promote makes version, which started cleanly, the one in use, and
// removes the version it replaces.
func (m *Manager) Promote(name, version string) error {
	defer m.lock(name)()
	mf := m.read(name)
	if mf.Pending == nil || mf.Pending.Version != version {
		return nil // promoted or rejected already
	}
	old := mf.Current
	mf.Current, mf.Pending = mf.Pending, nil
	if err := m.write(name, mf); err != nil {
		return err
	}
	if old != nil && old.Dir != mf.Current.Dir {
		return os.RemoveAll(old.Dir)
	}
	return nil
}

// Reject drops version, which did not start, keeping the one in use.
func (m *Manager) Reject(name, version string) error {
	defer m.lock(name)()
	mf := m.read(name)
	if mf.Pending == nil || mf.Pending.Version != version {
		return nil
	}
	dir := mf.Pending.Dir
	mf.Pending = nil
	if err := m.write(name, mf); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// Remove deletes everything installed for name.
func (m *Manager) Remove(name string) error {
	defer m.lock(name)()
	return os.RemoveAll(m.folder(name))
}

// checkEvery is how often the installed servers are compared with the pins.
const checkEvery = 24 * time.Hour

// UpdateDue reports whether a day has passed since MarkChecked.
func (m *Manager) UpdateDue() bool {
	info, err := os.Stat(filepath.Join(m.Dir, ".checked"))
	return err != nil || m.Now().Sub(info.ModTime()) >= checkEvery
}

// MarkChecked records that the servers were just compared with the pins.
func (m *Manager) MarkChecked() error {
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(m.Dir, ".checked")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		return err
	}
	now := m.Now()
	return os.Chtimes(path, now, now)
}

// Installable lists the recipes' names that have a build for this machine.
func (m *Manager) Installable() []string {
	var out []string
	names := Names()
	if m.Table != nil {
		names = names[:0:0]
		for n := range m.Table {
			names = append(names, n)
		}
	}
	for _, n := range names {
		if _, ok := m.Recipe(n); ok {
			out = append(out, n)
		}
	}
	return out
}

// Install installs name's pinned version and reports it: the version in
// use when it is that one already; otherwise the new version, which is in
// use at once when nothing was, else pending until Promote (or Reject).
// progress, when set, hears the bytes of a download as they come.
func (m *Manager) Install(ctx context.Context, name string, progress func(done, total int64)) (Install, error) {
	r, ok := m.recipe(name)
	if !ok || isRuntime(name) {
		return Install{}, fmt.Errorf("%s: %w", name, ErrUnknown)
	}
	return m.install(ctx, r, progress)
}

func (m *Manager) install(ctx context.Context, r Recipe, progress func(done, total int64)) (Install, error) {
	if !r.Supported(m.platform()) {
		return Install{}, ErrUnsupported
	}
	// What it runs on comes first, without the server's lock held.
	var node, java string
	var err error
	switch {
	case len(r.NPM) > 0:
		if node, err = m.node(ctx, progress); err != nil {
			return Install{}, fmt.Errorf("Node: %w", err)
		}
	case r.Go != "":
		if _, ok := m.Find("go"); !ok {
			return Install{}, ErrNeedsGo
		}
	case r.Java:
		if java = m.java(ctx); java == "" {
			return Install{}, ErrNeedsJava
		}
	}
	defer m.lock(r.Name)()
	mf := m.read(r.Name)
	for _, in := range []*Install{mf.Current, mf.Pending} {
		if in != nil && in.Version == r.Version && usable(in) {
			return *in, nil
		}
	}
	folder := m.folder(r.Name)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return Install{}, err
	}
	clearPartials(folder)
	work, err := os.MkdirTemp(folder, ".partial-")
	if err != nil {
		return Install{}, err
	}
	defer os.RemoveAll(work) // a failed or finished install leaves no download behind
	unpacked := filepath.Join(work, "unpacked")
	if err := os.Mkdir(unpacked, 0o755); err != nil {
		return Install{}, err
	}
	switch {
	case len(r.NPM) > 0:
		err = m.npmInstall(ctx, node, unpacked, r.NPM)
	case r.Go != "":
		err = m.goInstall(ctx, unpacked, r.Go)
	default:
		a, _ := r.asset(m.platform())
		err = m.unpackAsset(ctx, a, work, unpacked, r.Name, progress)
	}
	if err != nil {
		return Install{}, err
	}
	dir := filepath.Join(folder, versionFolder(r.Version))
	if mf.Current != nil && mf.Current.Dir == dir {
		dir += "-" + filepath.Base(work) // reinstalling a broken copy of the version in use
	}
	_ = os.RemoveAll(dir)
	if err := os.Rename(unpacked, dir); err != nil {
		return Install{}, err
	}
	in := Install{Name: r.Name, Version: r.Version, Dir: dir}
	if err := launch(&in, r, node, java); err != nil {
		_ = os.RemoveAll(dir)
		return Install{}, err
	}
	if usable(mf.Current) && mf.Current.Version != r.Version {
		if mf.Pending != nil && mf.Pending.Dir != dir {
			_ = os.RemoveAll(mf.Pending.Dir)
		}
		mf.Pending = &in
	} else {
		if mf.Current != nil && mf.Current.Dir != dir {
			_ = os.RemoveAll(mf.Current.Dir)
		}
		mf.Current, mf.Pending = &in, nil
	}
	if err := m.write(r.Name, mf); err != nil {
		_ = os.RemoveAll(dir)
		return Install{}, err
	}
	return in, nil
}

// versionFolder is a version as a folder name.
func versionFolder(v string) string { return strings.NewReplacer("/", "_", "+", "_").Replace(v) }

// clearPartials removes what an install cut short (a crash, a quit) left.
func clearPartials(folder string) {
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".partial-") || strings.HasPrefix(e.Name(), ".manifest-") {
			_ = os.RemoveAll(filepath.Join(folder, e.Name()))
		}
	}
}

// launch fills in how the install in in.Dir runs.
func launch(in *Install, r Recipe, node, java string) error {
	switch {
	case len(r.NPM) > 0:
		// The package's script run by the Node it was installed with: its
		// #!/usr/bin/env node would need a node on PATH.
		script, err := filepath.EvalSymlinks(filepath.Join(in.Dir, "node_modules", ".bin", r.Bin))
		if err != nil {
			return fmt.Errorf("%s is not in the installed packages", r.Bin)
		}
		if real, err := filepath.EvalSymlinks(in.Dir); err == nil {
			if rel, err := filepath.Rel(real, script); err == nil && !strings.HasPrefix(rel, "..") {
				script = filepath.Join(in.Dir, rel) // under in.Dir as written (/var, not /private/var)
			}
		}
		in.Command, in.Args = node, []string{script}
	case r.Java:
		jar, err := glob(in.Dir, r.Bin)
		if err != nil {
			return err
		}
		in.Command, in.Args = java, jdtlsArgs(in.Dir, jar)
	default:
		bin, err := glob(in.Dir, r.Bin)
		if err != nil {
			return err
		}
		in.Command = bin
	}
	return nil
}

// glob is the one file pattern names in dir.
func glob(dir, pattern string) (string, error) {
	matches, _ := filepath.Glob(filepath.Join(dir, pattern))
	for _, p := range matches {
		if isFile(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s is not in the download", pattern)
}

// jdtlsArgs launch Eclipse jdtls's equinox launcher with the configuration
// of this platform; the server's own arguments (its -data folder) follow.
func jdtlsArgs(dir, jar string) []string {
	config := map[string]string{"darwin/arm64": "config_mac_arm", "darwin/amd64": "config_mac", "linux/arm64": "config_linux_arm", "linux/amd64": "config_linux", "windows/amd64": "config_win"}[Platform()]
	if config == "" || !exists(filepath.Join(dir, config)) {
		config = "config_" + map[string]string{"darwin": "mac", "linux": "linux", "windows": "win"}[runtime.GOOS]
	}
	return []string{
		"-Declipse.application=org.eclipse.jdt.ls.core.id1",
		"-Dosgi.bundles.defaultStartLevel=4",
		"-Declipse.product=org.eclipse.jdt.ls.core.product",
		"-Xms256m",
		"--add-modules=ALL-SYSTEM",
		"--add-opens", "java.base/java.util=ALL-UNNAMED",
		"--add-opens", "java.base/java.lang=ALL-UNNAMED",
		"-jar", jar,
		"-configuration", filepath.Join(dir, config),
	}
}

// unpackAsset downloads a into work, checks its SHA-256 and unpacks it into
// dest.
func (m *Manager) unpackAsset(ctx context.Context, a Asset, work, dest, name string, progress func(done, total int64)) error {
	file := filepath.Join(work, "download")
	if err := m.download(ctx, a, file, progress); err != nil {
		return err
	}
	switch a.Format {
	case Raw, Gzip:
		return unpackSingle(file, filepath.Join(dest, name), a.Format == Gzip)
	case Zip:
		return unzip(file, dest)
	case TarGz:
		return untarGz(file, dest)
	case TarXz:
		return m.Run(ctx, Command{Path: "tar", Args: []string{"-xJf", file, "-C", dest}})
	}
	return fmt.Errorf("unknown format %q", a.Format)
}

// maxDownload is the largest download: the biggest server with its own
// runtime (kotlin-lsp) is about 365 MB.
const maxDownload = 1 << 30

// download writes a's bytes to file, hashing them as they come; one past
// MaxBytes stops there (ErrTooLarge).
func (m *Manager) download(ctx context.Context, a Asset, file string, progress func(done, total int64)) error {
	body, err := m.Fetch(ctx, a.URL)
	if err != nil {
		return err
	}
	defer body.Close()
	limit := cmp.Or(m.MaxBytes, maxDownload)
	out, err := os.Create(file)
	if err != nil {
		return err
	}
	h := sha256.New()
	var total int64 = -1
	if s, ok := body.(interface{ Size() int64 }); ok {
		total = s.Size()
	}
	w := io.MultiWriter(out, h)
	if progress != nil {
		w = &progressWriter{w: w, total: total, report: progress}
	}
	if total > limit {
		err = ErrTooLarge
	} else if n, cerr := io.Copy(w, io.LimitReader(body, limit+1)); cerr != nil {
		err = cerr
	} else if n > limit {
		err = ErrTooLarge
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, a.SHA256) {
		return fmt.Errorf("%w: %s", ErrChecksum, a.URL)
	}
	return nil
}

type progressWriter struct {
	w      io.Writer
	done   int64
	total  int64
	report func(done, total int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.done += int64(n)
	p.report(p.done, p.total)
	return n, err
}

// node is a Node to run npm servers with: the machine's, else Penne's own,
// downloaded the first time.
func (m *Manager) node(ctx context.Context, progress func(done, total int64)) (string, error) {
	if path, ok := m.Find("node"); ok {
		return path, nil
	}
	r, _ := m.recipe(nodeRuntime.Name)
	in, err := m.install(ctx, r, progress)
	if err != nil {
		return "", err
	}
	return in.Command, nil
}

// npmCLI is npm's script beside a Node install (node's bin/../lib).
func npmCLI(node string) string {
	real, err := filepath.EvalSymlinks(node)
	if err != nil {
		real = node
	}
	for _, base := range []string{filepath.Dir(filepath.Dir(real)), filepath.Dir(filepath.Dir(node))} {
		cli := filepath.Join(base, "lib", "node_modules", "npm", "bin", "npm-cli.js")
		if exists(cli) {
			return cli
		}
	}
	return ""
}

// npmInstall installs packages under prefix with node's npm.
func (m *Manager) npmInstall(ctx context.Context, node, prefix string, packages []string) error {
	args := append([]string{"install", "--prefix", prefix, "--no-audit", "--no-fund", "--no-save", "--loglevel=error"}, packages...)
	path := filepath.Dir(node) + string(os.PathListSeparator) + os.Getenv("PATH") // install scripts find this node
	if cli := npmCLI(node); cli != "" {
		return m.Run(ctx, Command{Path: node, Args: append([]string{cli}, args...), Dir: prefix, Env: []string{"PATH=" + path}})
	}
	npm, ok := m.Find("npm")
	if !ok {
		return errors.New("npm was not found beside " + node)
	}
	return m.Run(ctx, Command{Path: npm, Args: args, Dir: prefix, Env: []string{"PATH=" + path}})
}

// goInstall builds module into dir.
func (m *Manager) goInstall(ctx context.Context, dir, module string) error {
	gobin, ok := m.Find("go")
	if !ok {
		return ErrNeedsGo
	}
	return m.Run(ctx, Command{Path: gobin, Args: []string{"install", module}, Dir: dir, Env: []string{"GOBIN=" + dir, "GOFLAGS=-mod=mod"}})
}

// java is a Java JavaFeature+ to run jdtls with: the machine's, else Penne's own
// when InstallJava has downloaded it.
func (m *Manager) java(ctx context.Context) string {
	if home := m.JavaHome(ctx); home != "" {
		if bin := filepath.Join(home, "bin", "java"); isFile(bin) {
			return bin
		}
	}
	if in, ok := m.Current(javaRuntime.Name); ok && javaFeatureOf(in.Version) >= JavaFeature {
		return in.Command // not a JDK an older pin downloaded
	}
	return ""
}

// InstallJava downloads a Temurin JDK 25 into the folder, for jdtls.
func (m *Manager) InstallJava(ctx context.Context, progress func(done, total int64)) error {
	r, _ := m.recipe(javaRuntime.Name)
	_, err := m.install(ctx, r, progress)
	return err
}

// systemJavaHome asks macOS for a JDK JavaFeature or newer, else reads JAVA_HOME.
func systemJavaHome(ctx context.Context) string {
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/libexec/java_home", "-v", strconv.Itoa(JavaFeature)+"+").Output()
		if err == nil {
			return strings.TrimSpace(string(out))
		}
	}
	if home := os.Getenv("JAVA_HOME"); home != "" && javaVersion(home) >= JavaFeature {
		return home
	}
	return ""
}

// javaFeatureOf is a version's leading number ("25.0.5.1+2": 25, "21+35":
// 21; 0 for none).
func javaFeatureOf(v string) int {
	n := 0
	for _, c := range v {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// javaVersion is a JDK's feature version, from its release file (0: none).
func javaVersion(home string) int {
	data, err := os.ReadFile(filepath.Join(home, "release"))
	if err != nil {
		return 0
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "JAVA_VERSION="); ok {
			return javaFeatureOf(strings.TrimPrefix(strings.Trim(v, "\""), "1.")) // "1.8.0_292": 8
		}
	}
	return 0
}

// downloadStall is how long a download may go without a byte before it
// fails: a whole-request timeout would cut a big download on a slow link.
const downloadStall = time.Minute

// newHTTPGet is a GET whose body knows its length, failing when the
// server takes stall to answer or sends nothing for stall.
func newHTTPGet(stall time.Duration) func(ctx context.Context, url string) (io.ReadCloser, error) {
	client := &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: stall}).DialContext,
		TLSHandshakeTimeout:   stall,
		ResponseHeaderTimeout: stall,
		ForceAttemptHTTP2:     true,
	}}
	return func(ctx context.Context, url string) (io.ReadCloser, error) {
		ctx, cancel := context.WithCancelCause(ctx)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
		if err != nil {
			cancel(nil)
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			cancel(nil)
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			cancel(nil)
			return nil, fmt.Errorf("%s: %s", url, resp.Status)
		}
		errStalled := fmt.Errorf("%s: nothing came for %v", url, stall)
		timer := time.AfterFunc(stall, func() { cancel(errStalled) })
		return sizedBody{ReadCloser: &stallBody{ReadCloser: resp.Body, timer: timer, stall: stall, ctx: ctx, cancel: cancel}, size: resp.ContentLength}, nil
	}
}

// stallBody is a response body whose request is cancelled when no byte
// comes for stall.
type stallBody struct {
	io.ReadCloser
	timer  *time.Timer
	stall  time.Duration
	ctx    context.Context
	cancel context.CancelCauseFunc
}

func (b *stallBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.timer.Reset(b.stall)
	}
	if err != nil && !errors.Is(err, io.EOF) && context.Cause(b.ctx) != nil {
		err = context.Cause(b.ctx)
	}
	return n, err
}

func (b *stallBody) Close() error {
	b.timer.Stop()
	b.cancel(nil)
	return b.ReadCloser.Close()
}

type sizedBody struct {
	io.ReadCloser
	size int64
}

func (b sizedBody) Size() int64 { return b.size }

// runCommand runs c, its output kept for the error when it fails.
func runCommand(ctx context.Context, c Command) error {
	cmd := exec.CommandContext(ctx, c.Path, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = append(os.Environ(), c.Env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w: %s", filepath.Base(c.Path), strings.Join(c.Args[:min(len(c.Args), 1)], " "), err, lastLine(out.String()))
	}
	return nil
}

// lastLine is the last non-empty line of a program's output.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
