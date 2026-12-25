package lsp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/workspace"
)

// Files the user makes, moves and removes in the editor. A server says
// which it cares for (workspace.fileOperations): it is asked for the edits
// that keep imports right before a move (WillMove, which gopls answers by
// its package rename: gomoves.go), and told once a file was made, moved or
// removed (FilesDone). Files that change by themselves are watch.go's.

// ErrMovesUnsupported is WillMove of a server that has nothing to say about
// moving that file.
var ErrMovesUnsupported = errors.New("language server does not follow moved files")

// FileMove is a file or folder and where it goes, absolute paths.
type FileMove struct {
	From, To string
	Dir      bool
}

// FileOperation is what the user did to a file: made, moved or removed it.
type FileOperation struct {
	Kind FileChangeKind // FileCreated, FileDeleted, or FileChanged: moved
	FileMove
}

// ShownFile is a file to open on a server for a question, when no editor
// has it open: TypeScript knows only the projects of open files.
type ShownFile struct{ Path, Language string }

// opFilter is the files a server asked an operation for.
type opFilter []struct {
	glob        *regexp.Regexp
	files, dirs bool
}

func (f opFilter) match(path string, dir bool) bool {
	for _, p := range f {
		if (dir && p.dirs || !dir && p.files) && p.glob.MatchString(filepath.ToSlash(path)) {
			return true
		}
	}
	return false
}

// fileOperations is which operations a server wants to hear of.
type fileOperations struct {
	name                                        string // the server's own
	extensions                                  []string
	movesFiles                                  bool // it is gopls, which must hear that the client moves files
	willRename, didRename, didCreate, didDelete opFilter
}

func fileOperationCapabilities(cs *protocol.ClientCapabilities) {
	yes := boolPointer(true)
	cs.Workspace.FileOperations = &protocol.FileOperationClientCapabilities{
		DynamicRegistration: boolPointer(false), WillRename: yes, DidRename: yes, DidCreate: yes, DidDelete: yes,
	}
}

func (o *fileOperations) readFileOperations(cs protocol.ServerCapabilities) {
	if cs.Workspace == nil || cs.Workspace.FileOperations == nil {
		return
	}
	ops := cs.Workspace.FileOperations
	o.willRename, o.didRename = filterOf(ops.WillRename), filterOf(ops.DidRename)
	o.didCreate, o.didDelete = filterOf(ops.DidCreate), filterOf(ops.DidDelete)
	if len(o.willRename) == 0 {
		return
	}
	for _, ext := range o.extensions { // a plugin's files, which the server answers for but does not name
		if glob, err := globRegexp("**/*" + ext); err == nil {
			o.willRename = append(o.willRename, opFilter{{glob: glob, files: true}}...)
		}
	}
}

func filterOf(options protocol.FileOperationRegistrationOptions) (out opFilter) {
	for _, f := range options.Filters {
		if scheme := optional(f.Scheme); scheme != "" && scheme != "file" {
			continue
		}
		glob, err := globRegexp(f.Pattern.Glob)
		if o := f.Pattern.Options; err == nil && o != nil && o.IgnoreCase != nil && *o.IgnoreCase {
			glob, err = regexp.Compile("(?i)" + glob.String())
		}
		if err != nil {
			continue
		}
		kind := f.Pattern.Matches
		out = append(out, opFilter{{glob: glob, files: kind != protocol.FileOperationPatternKindFolder, dirs: kind != protocol.FileOperationPatternKindFile}}...)
	}
	return out
}

// Follows reports whether the running server has something to say about m;
// known is false while none runs, or it is starting.
func (s *Service) Follows(m FileMove) (follows, known bool) {
	c, err := s.running()
	switch {
	case err != nil:
		return false, false
	case c.name == goplsName:
		return m.Dir, true
	}
	return c.willRename.match(m.From, m.Dir), true
}

// AnswersFor reports whether a plugin makes the server answer for path,
// beyond its language's own files (Server.Extensions).
func (s *Service) AnswersFor(path string) bool {
	return slices.Contains(s.extensions, filepath.Ext(path))
}

// WillMove asks the server, before m, for the edits that keep what refers to
// the moved files right; their places are in the files as they are, under
// the names they have before the move. ErrMovesUnsupported: it has nothing
// to do with it. shown is opened on the server for the question if it is not
// open. It waits until ctx is done, which needs a deadline, for a server that
// is starting, reads the project or is behind the files on disk. An edit that
// comes with an error is what could be found.
func (s *Service) WillMove(ctx context.Context, m FileMove, shown ShownFile) (WorkspaceEdit, error) {
	c, err := s.whenRunning(ctx)
	if err != nil {
		return WorkspaceEdit{}, err
	}
	if c.name == goplsName {
		return s.moveGoPackages(ctx, m)
	}
	if !c.willRename.match(m.From, m.Dir) {
		return WorkspaceEdit{}, ErrMovesUnsupported
	}
	if shown.Path != "" {
		back, version := s.lend(shown)
		defer back()
		if c, err = s.whenSynced(ctx, uri.File(shown.Path).String(), version); err != nil {
			return WorkspaceEdit{}, err
		}
	}
	for asked := time.Now(); ; {
		result, err := callCopied[*protocol.WorkspaceEdit](ctx, c, protocol.MethodWorkspaceWillRenameFiles, &protocol.RenameFilesParams{Files: []protocol.FileRename{m.wire()}})
		if err != nil {
			return WorkspaceEdit{}, err
		}
		var edit WorkspaceEdit
		if result != nil {
			if edit, err = textChanges(*result); err != nil {
				return edit, err
			}
		}
		var again error
		there, gone := s.onDisk(edit)
		if gone != "" {
			again = errors.New("the language server still names " + filepath.Base(gone) + ", which is gone")
			if time.Since(asked) >= behindFor { // it may never hear of it
				return there, again
			}
		} else if loads, doing := s.loading(); len(edit.Files) == 0 && loads {
			// Nothing to change, or a project not read yet, which
			// rust-analyzer answers in the same way.
			again = context.DeadlineExceeded
			if doing != "" {
				again = errors.New("the language server is still at work: " + doing)
			}
		}
		if again == nil {
			return edit, nil
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return WorkspaceEdit{}, again
			}
			return WorkspaceEdit{}, ctx.Err()
		case <-time.After(loadingAgain):
		}
	}
}

const (
	// restsAfter is how long a server that started does nothing before it is
	// taken to have read the project: its works come one after another.
	restsAfter = 500 * time.Millisecond
	// loadingAgain is how soon a server that reads it is asked again.
	loadingAgain = 200 * time.Millisecond
	// behindFor is how long one that names files which are gone has to hear of it.
	behindFor = time.Second
)

// onDisk is e without the files that are neither open nor on disk, and one of
// those ("": none): a server that watches the files itself hears late, or
// never, of one moved just before.
func (s *Service) onDisk(e WorkspaceEdit) (there WorkspaceEdit, gone string) {
	there = e
	there.Files = slices.DeleteFunc(slices.Clone(e.Files), func(f FileEdit) bool {
		s.mu.Lock()
		_, open := s.docs[f.URI]
		s.mu.Unlock()
		path := uri.URI(f.URI).FsPath()
		if _, err := os.Lstat(path); open || !errors.Is(err, fs.ErrNotExist) {
			return false
		}
		gone = path
		return true
	})
	return there, gone
}

// loading reports whether the server has not rested since it started, and
// what it does (says.go).
func (s *Service) loading() (loads bool, doing string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restLocked()
	if len(s.works) > 0 {
		doing = s.works[0].Title
	}
	return !s.rested, doing
}

// restLocked notes a rest of the server as it ends, or is asked about.
func (s *Service) restLocked() {
	if len(s.works) == 0 && time.Since(s.idleSince) >= s.restsAfter {
		s.rested = true
	}
}

func (m FileMove) wire() protocol.FileRename {
	return protocol.FileRename{OldURI: uri.File(m.From).String(), NewURI: uri.File(m.To).String()}
}

// lentVersion is that of a document lent to a server.
const lentVersion = 1

// lend opens f on the server until back is called, unless it is open or an
// editor opens it meanwhile, and is the version to wait for.
func (s *Service) lend(f ShownFile) (back func(), version int32) {
	u := uri.File(f.Path).String()
	data, err := os.ReadFile(f.Path)
	s.mu.Lock()
	defer s.mu.Unlock()
	if d, open := s.docs[u]; open || err != nil {
		return func() {}, d.version
	}
	s.docs[u] = document{uri: u, language: f.Language, text: buffer.FromString(string(data)), version: lentVersion, reopen: s.reopens[u], lent: true}
	s.wakeWorker()
	return func() {
		s.mu.Lock()
		lent := s.docs[u].lent
		s.mu.Unlock()
		if lent {
			s.Close(u)
		}
	}, lentVersion
}

// textChanges is an edit's changes to texts: the files it moves itself are
// the caller's to move.
func textChanges(e protocol.WorkspaceEdit) (WorkspaceEdit, error) {
	if len(e.DocumentChanges) > 0 {
		e.DocumentChanges = slices.DeleteFunc(slices.Clone(e.DocumentChanges), func(change protocol.DocumentChange) bool {
			_, text := change.(*protocol.TextDocumentEdit)
			return !text
		})
		if len(e.DocumentChanges) == 0 {
			return WorkspaceEdit{}, nil
		}
	}
	return workspaceEdit(e)
}

// MergeEdits is one edit of what several servers would change, the first's
// first: what two of them change is changed once.
func MergeEdits(answers []WorkspaceEdit) WorkspaceEdit { return mergeEdits(answers) }

// FilesDone tells the server of what the user did to files, of those
// operations it asked for, after the documents it has.
func (s *Service) FilesDone(ops ...FileOperation) {
	s.mu.Lock()
	s.operations = append(s.operations, ops...)
	s.mu.Unlock()
	s.wakeWorker()
}

// flushOperations sends the operations done since the last flush.
func (s *Service) flushOperations(ctx context.Context, c *client) error {
	s.mu.Lock()
	ops := s.operations
	s.operations = nil
	s.mu.Unlock()
	for _, op := range ops {
		var err error
		switch op.Kind {
		case FileCreated:
			if c.didCreate.match(op.To, op.Dir) {
				err = c.server.DidCreateFiles(ctx, &protocol.CreateFilesParams{Files: []protocol.FileCreate{{URI: uri.File(op.To).String()}}})
			}
		case FileDeleted:
			if c.didDelete.match(op.From, op.Dir) {
				err = c.server.DidDeleteFiles(ctx, &protocol.DeleteFilesParams{Files: []protocol.FileDelete{{URI: uri.File(op.From).String()}}})
			}
		case FileChanged:
			if c.didRename.match(op.From, op.Dir) {
				err = c.server.DidRenameFiles(ctx, &protocol.RenameFilesParams{Files: []protocol.FileRename{op.wire()}})
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// moveError is err with the package it is about.
func moveError(dir string, err error) error {
	return fmt.Errorf("%s: %w", filepath.Base(dir), err)
}

// FirstError is the first of errs, sorted by their words so that it is the
// same each time (nil: none).
func FirstError(errs []error) error {
	if len(errs) == 0 {
		return nil
	}
	return slices.MinFunc(errs, func(a, b error) int { return cmp.Compare(a.Error(), b.Error()) })
}

// inModule is dir from the folder top, "" for top itself, with slashes.
func inModule(top, dir string) (string, bool) {
	rel, ok := workspace.Within(top, dir)
	if rel == "." {
		rel = ""
	}
	return filepath.ToSlash(rel), ok
}
