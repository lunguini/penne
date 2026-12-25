package lsp

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
)

// gopls does not answer willRenameFiles. It moves a package when its name
// is renamed where a file declares it ("package store") to an import path of
// the module: the imports of it everywhere, its name and what is written
// with it. That moves the package's own files and leaves the folders in it,
// so a folder moved in Files is asked for package by package, and the edits
// of all of them are one change.

const (
	goplsName = "gopls"
	// maxGoPackages is how many packages a moved folder may have.
	maxGoPackages = 200
)

var (
	errGoFileMoved   = errors.New("gopls follows a folder that moves, not a single file")
	errGoOtherModule = errors.New("its packages would leave their module")
	errGoTooMany     = errors.New("the folder has too many packages")
	errGoplsMoves    = errors.New("this gopls does not move packages")
)

// goPackage is a package in a folder that moves: a file that declares it,
// and where its name is.
type goPackage struct {
	dir, file string
	at        Position
}

func (s *Service) moveGoPackages(ctx context.Context, m FileMove) (WorkspaceEdit, error) {
	if !m.Dir {
		if filepath.Ext(m.From) != ".go" || filepath.Dir(m.From) == filepath.Dir(m.To) {
			return WorkspaceEdit{}, ErrMovesUnsupported
		}
		return WorkspaceEdit{}, errGoFileMoved
	}
	module, ok := goModule(filepath.Dir(m.From))
	if !ok {
		return WorkspaceEdit{}, ErrMovesUnsupported
	}
	packages, err := s.goPackages(m.From)
	if err != nil {
		return WorkspaceEdit{}, err
	}
	if len(packages) == 0 {
		return WorkspaceEdit{}, ErrMovesUnsupported
	}
	if to, ok := goModule(filepath.Dir(m.To)); !ok || to != module {
		return WorkspaceEdit{}, errGoOtherModule
	}
	var answers []WorkspaceEdit
	var refused []error
	for _, p := range packages {
		edit, err := s.moveGoPackage(ctx, p, module, filepath.Join(m.To, strings.TrimPrefix(p.dir, m.From)))
		switch {
		case ctx.Err() != nil:
			return WorkspaceEdit{}, ctx.Err()
		case err != nil:
			refused = append(refused, moveError(p.dir, err))
		default:
			answers = append(answers, edit)
		}
	}
	return mergeEdits(answers), firstError(refused)
}

// moveGoPackage is the edits that make p the package of the folder to.
func (s *Service) moveGoPackage(ctx context.Context, p goPackage, module, to string) (WorkspaceEdit, error) {
	u := uri.File(p.file).String()
	c, err := s.whenSynced(ctx, u, s.docVersion(u))
	if err != nil {
		return WorkspaceEdit{}, err
	}
	at := protocol.TextDocumentPositionParams{TextDocument: c.identifier(u), Position: protocolPosition(p.at)}
	spot, err := callCopied[preparedRename](ctx, c, protocol.MethodTextDocumentPrepareRename, &protocol.PrepareRenameParams{TextDocumentPositionParams: at})
	if err != nil {
		return WorkspaceEdit{}, err
	}
	was, _ := inModule(module, p.dir)
	root, ok := strings.CutSuffix(spot.Placeholder, "/"+was)
	next, inside := inModule(module, to)
	if !ok || !inside || next == "" {
		return WorkspaceEdit{}, errGoplsMoves
	}
	result, err := callCopied[*protocol.WorkspaceEdit](ctx, c, protocol.MethodTextDocumentRename, &protocol.RenameParams{TextDocumentPositionParams: at, NewName: root + "/" + next})
	if err != nil || result == nil {
		return WorkspaceEdit{}, err
	}
	return textChanges(*result)
}

// goPackages are the packages in dir that others may import: no command, no
// tests alone, nothing the go command leaves out, no module of its own.
func (s *Service) goPackages(dir string) ([]goPackage, error) {
	var out []goPackage
	seen := map[string]bool{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir { // gone meanwhile, and d is nil
				return err
			}
			return nil //nolint:nilerr // what cannot be read has no package to ask about
		}
		name := d.Name()
		switch {
		case d.IsDir():
			if path != dir && (name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
		case filepath.Ext(name) == ".go" && !strings.HasSuffix(name, "_test.go") && !seen[filepath.Dir(path)]:
			p, declared := s.goPackageAt(path)
			if !declared {
				return nil
			}
			if seen[p.dir] = true; p.file != "" {
				out = append(out, p)
			}
			if len(out) > maxGoPackages {
				return errGoTooMany
			}
		}
		return nil
	})
	return out, err
}

// goPackageAt is the package the file at path declares, by its text on the
// server if it is open (file "": a command, which none imports).
func (s *Service) goPackageAt(path string) (p goPackage, ok bool) {
	var source any
	s.mu.Lock()
	if d, open := s.docs[uri.File(path).String()]; open {
		source = d.text.String()
	}
	s.mu.Unlock()
	files := token.NewFileSet()
	parsed, err := parser.ParseFile(files, path, source, parser.PackageClauseOnly)
	if err != nil || parsed.Name == nil {
		return p, false
	}
	p.dir = filepath.Dir(path)
	if parsed.Name.Name == "main" {
		return p, true
	}
	at := files.Position(parsed.Name.Pos())
	p.file, p.at = path, Position{Line: uint32(at.Line - 1), Character: uint32(at.Column - 1)}
	return p, true
}

// goModule is the folder of the module dir is in.
func goModule(dir string) (string, bool) {
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, true
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", false
		}
		dir = up
	}
}

// docVersion is the version of the document at u the service was last given.
func (s *Service) docVersion(u string) int32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.docs[u].version
}
