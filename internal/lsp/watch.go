package lsp

import (
	"cmp"
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/workspace"
)

// Watched files (workspace/didChangeWatchedFiles): a server names the files
// it wants to hear of (client/registerCapability), open in an editor or
// not. The app's file watcher asks which those are (Service.Watches) and
// tells of the ones it saw change (FilesChanged), however many at once: the
// service gathers them into one notification.

// FileChange is a file that changed on disk.
type FileChange struct {
	Path string // absolute
	Kind FileChangeKind
}

// FileChangeKind is what happened to a file.
type FileChangeKind uint8

const (
	FileCreated FileChangeKind = iota + 1
	FileChanged
	FileDeleted
)

// Watches are the files one session of a server asked to hear of. They do
// not change: another registration makes others.
type Watches struct {
	// Since is when the session began: the server may have read a file that
	// changed later as it was before.
	Since time.Time
	list  []watch
}

type watch struct {
	id   string // its registration's
	base string // the folder glob is relative to ("": glob is of whole paths)
	glob *regexp.Regexp
	kind protocol.WatchKind
}

// Match reports whether the server asked for the file at path (absolute).
func (w *Watches) Match(path string) bool { return w.kinds(path) != 0 }

// kinds is which changes of path it asked for.
func (w *Watches) kinds(path string) protocol.WatchKind {
	if w == nil {
		return 0
	}
	var out protocol.WatchKind
	for _, x := range w.list {
		if x.kind&^out == 0 {
			continue
		}
		rel, in := filepath.ToSlash(path), true
		if x.base != "" {
			rel, in = workspace.Within(x.base, path)
			rel = filepath.ToSlash(rel)
		}
		if in && x.glob.MatchString(rel) {
			out |= x.kind
		}
	}
	return out
}

const allChanges = protocol.WatchKindCreate | protocol.WatchKindChange | protocol.WatchKindDelete

func watchCapabilities(cs *protocol.ClientCapabilities) {
	cs.Workspace.DidChangeWatchedFiles = &protocol.DidChangeWatchedFilesClientCapabilities{
		DynamicRegistration: boolPointer(true), RelativePatternSupport: boolPointer(true),
	}
}

// RegisterCapability takes the files a server wants to hear of. Anything else
// it registers is let be, though Penne said it takes none: it answers what it
// offered at the start alone, and several servers end when they are refused
// (Docker's, ESLint's).
func (c *client) RegisterCapability(_ context.Context, params *protocol.RegistrationParams) error {
	var list []watch
	for _, r := range params.Registrations {
		if r.Method == protocol.MethodWorkspaceDidChangeWatchedFiles {
			list = append(list, c.watchesOf(strings.Clone(r.ID), r.RegisterOptions)...)
		}
	}
	if len(list) > 0 && c.onWatch != nil {
		c.onWatch(func(old []watch) []watch { return append(slices.Clone(old), list...) })
	}
	return nil
}

// UnregisterCapability forgets a registration's files.
func (c *client) UnregisterCapability(_ context.Context, params *protocol.UnregistrationParams) error {
	if c.onWatch != nil {
		c.onWatch(func(old []watch) []watch {
			return slices.DeleteFunc(slices.Clone(old), func(w watch) bool {
				return slices.ContainsFunc(params.Unregisterations, func(u protocol.Unregistration) bool { return u.ID == w.id })
			})
		})
	}
	return nil
}

// watchesOf reads a registration's options. A pattern it cannot read is
// left out: its files are not told of.
func (c *client) watchesOf(id string, options protocol.LSPAny) []watch {
	var o struct {
		Watchers []struct {
			GlobPattern json.RawMessage     `json:"globPattern"`
			Kind        *protocol.WatchKind `json:"kind"`
		} `json:"watchers"`
	}
	if json.Unmarshal(options, &o) != nil {
		return nil
	}
	var out []watch
	for _, w := range o.Watchers {
		x := watch{id: id, base: c.folder.URI.FsPath(), kind: allChanges}
		if w.Kind != nil {
			x.kind = *w.Kind
		}
		var pattern string
		if json.Unmarshal(w.GlobPattern, &pattern) != nil { // relative to a folder it names
			var relative struct {
				BaseURI json.RawMessage `json:"baseUri"`
				Pattern string          `json:"pattern"`
			}
			if json.Unmarshal(w.GlobPattern, &relative) != nil {
				continue
			}
			var base string
			if json.Unmarshal(relative.BaseURI, &base) != nil {
				var folder struct {
					URI string `json:"uri"`
				}
				if json.Unmarshal(relative.BaseURI, &folder) != nil {
					continue
				}
				base = folder.URI
			}
			u, err := uri.Parse(base)
			if err != nil || !u.IsFile() {
				continue
			}
			x.base, pattern = u.FsPath(), relative.Pattern
		} else if filepath.IsAbs(filepath.FromSlash(pattern)) {
			x.base = ""
		}
		glob, err := globRegexp(pattern)
		if err != nil {
			continue
		}
		x.glob = glob
		out = append(out, x)
	}
	return out
}

// globRegexp is an LSP glob as a regular expression over a whole path: *
// and ? stay within a name, ** crosses folders, {a,b} is either, [a-z] and
// [!a-z] are one character.
func globRegexp(glob string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	depth := 0
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; {
		case strings.HasPrefix(glob[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(glob[i:], "**"):
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		case c == '{':
			b.WriteString("(?:")
			depth++
		case c == '}' && depth > 0:
			b.WriteString(")")
			depth--
		case c == ',' && depth > 0:
			b.WriteString("|")
		case c == '[' && strings.IndexByte(glob[i+1:], ']') > 0:
			end := i + 1 + strings.IndexByte(glob[i+1:], ']')
			set := glob[i+1 : end]
			b.WriteString("[")
			if set[0] == '!' {
				b.WriteString("^")
				set = set[1:]
			}
			b.WriteString(strings.NewReplacer(`\`, `\\`, "[", `\[`, "^", `\^`).Replace(set) + "]")
			i = end
		default:
			b.WriteString(regexp.QuoteMeta(glob[i : i+1]))
		}
	}
	return regexp.Compile(b.String() + "$")
}

// Watches is what the running server asked to hear of (nil: nothing, or
// none runs). A new session has others, whatever it asks for.
func (s *Service) Watches() *Watches {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.watches
}

// FilesChanged tells the server of changes to files on disk, of those it
// asked for. The slice is the service's from then on.
func (s *Service) FilesChanged(changes []FileChange) {
	if len(changes) == 0 {
		return
	}
	s.mu.Lock()
	s.changes = append(s.changes, changes)
	s.toldOf++
	s.mu.Unlock()
	s.wakeWorker()
}

// startWatches has the session c is for begin with no files watched.
func (s *Service) startWatches(c *client) {
	since := time.Now()
	s.mu.Lock()
	s.watches, s.changes, s.told = nil, nil, s.toldOf
	s.signalLocked()
	s.mu.Unlock()
	if len(s.watching) > 0 {
		asked := map[string]any{}
		var globs []any
		for _, g := range s.watching {
			globs = append(globs, map[string]any{"globPattern": g})
		}
		asked["watchers"] = globs
		if raw, err := json.Marshal(asked); err == nil {
			s.mu.Lock()
			s.watches = &Watches{Since: since, list: c.watchesOf("", raw)}
			s.mu.Unlock()
		}
	}
	c.onWatch = func(edit func([]watch) []watch) {
		s.mu.Lock()
		defer s.mu.Unlock()
		var old []watch
		if s.watches != nil {
			old = s.watches.list
		}
		s.watches = &Watches{Since: since, list: edit(old)}
	}
}

// flushFiles sends the changes gathered since the last flush as one
// notification, each file once. It reports whether there were any.
func (s *Service) flushFiles(ctx context.Context, c *client) (bool, error) {
	s.mu.Lock()
	batches, watches, told := s.changes, s.watches, s.toldOf
	s.changes = nil
	s.mu.Unlock()
	defer func() { // sent, or the session is over
		s.mu.Lock()
		if s.told < told {
			s.told = told
			s.signalLocked()
		}
		s.mu.Unlock()
	}()
	kinds := map[string]FileChangeKind{}
	for _, batch := range batches {
		for _, ch := range batch {
			switch was := kinds[ch.Path]; {
			case was == FileCreated && ch.Kind == FileChanged:
			case was == FileDeleted && ch.Kind == FileCreated:
				kinds[ch.Path] = FileChanged
			default:
				kinds[ch.Path] = ch.Kind
			}
		}
	}
	var events []protocol.FileEvent
	for path, kind := range kinds {
		asked, as := protocol.WatchKindChange, protocol.FileChangeTypeChanged
		switch kind {
		case FileCreated:
			asked, as = protocol.WatchKindCreate, protocol.FileChangeTypeCreated
		case FileDeleted:
			asked, as = protocol.WatchKindDelete, protocol.FileChangeTypeDeleted
		}
		if watches.kinds(path)&asked != 0 {
			events = append(events, protocol.FileEvent{URI: uri.File(path), Type: as})
		}
	}
	if len(events) == 0 {
		return false, nil
	}
	slices.SortFunc(events, func(a, b protocol.FileEvent) int { return cmp.Compare(a.URI, b.URI) })
	return true, c.server.DidChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{Changes: events})
}
