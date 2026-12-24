package app

import (
	"context"
	"slices"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/symbols"
)

// Inline, as gopls does it, puts a variable's value where the caret is and
// leaves the variable: with no use left the code does not compile. So
// before the edit is applied the server is asked where the variable is
// declared and used; when the caret's is its one use, its declaration goes
// in the same undo step. A server that removes it itself is left to it.

// inlineTidy is what goes with an inlining: the edits that remove the
// variable's declaration, or (left) its name when it stays without a use.
type inlineTidy struct {
	edits []lsp.TextEdit
	left  string
}

// inlineRemoves asks what else inlining the name at at does to the file u
// (its text, at the version q names), whose edits are edits. It runs off
// the loop.
func inlineRemoves(ctx context.Context, svc *languageService, q lsp.PositionQuery, lang string, text buffer.Text, edits []lsp.TextEdit) inlineTidy {
	defs, err := svc.service.Definition(ctx, q)
	if err != nil || len(defs) != 1 || defs[0].URI != q.URI {
		return inlineTidy{}
	}
	def := defs[0].Range.Start
	refs, err := svc.service.References(ctx, lsp.ReferenceQuery{PositionQuery: q})
	if err != nil {
		return inlineTidy{}
	}
	uses := slices.DeleteFunc(refs, func(l lsp.Location) bool { return l.URI == q.URI && l.Range.Start == def })
	if len(uses) != 1 || uses[0].URI != q.URI || uses[0].Range.Start.Line != q.At.Line {
		return inlineTidy{} // used elsewhere too, or the caret is not on its one use
	}
	at := lsp.TextPos(text, def)
	line := text.Line(at.Line)
	name := line[at.Col:wordEnd(line, at.Col)]
	source := text.String()
	if span, ok := symbols.SoleDeclaration(lang, source, at); ok {
		r := lsp.Range{Start: lsp.TextPosition(text, span.From), End: lsp.TextPosition(text, span.To)}
		if slices.ContainsFunc(edits, func(e lsp.TextEdit) bool { return e.Range.Start.Line < r.End.Line && e.Range.End.Line >= r.Start.Line }) {
			return inlineTidy{} // the server sees to it
		}
		return inlineTidy{edits: []lsp.TextEdit{{Range: r}}}
	}
	if symbols.DeclaresVariable(lang, source, at) {
		return inlineTidy{left: name}
	}
	return inlineTidy{}
}

// applyInline applies a, an inlining at the caret of origin at version,
// with what inlineRemoves adds to it; then done hears.
func (s *State) applyInline(svc *languageService, a lsp.CodeAction, origin *openFile, version uint64, fx flatte.Effects[State], done func(*State, bool, string)) {
	base := editBase{file: origin, version: version, label: a.Title}
	caret := s.viewForFile(origin).Cursor()
	if len(a.Edit.Files) != 1 || s.uriPath(a.Edit.Files[0].URI) != origin.path || origin.doc.Version() != version {
		s.applyWorkspaceEdit(*a.Edit, base, fx, done)
		return
	}
	s.syncLanguageText(svc, origin)
	text, lang := origin.doc.Text(), origin.lang
	edits := a.Edit.Files[0].Edits
	q := lsp.PositionQuery{URI: s.fileURI(origin.path), Version: origin.lspVersion, At: lsp.TextPosition(text, caret)}
	flatte.Go(fx, "refactor.inline", func(ctx context.Context) (inlineTidy, error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		return inlineRemoves(ctx, svc, q, lang, text, edits), nil
	}, func(s *State, tidy inlineTidy, _ error) {
		edit := *a.Edit
		edit.Files = slices.Clone(edit.Files)
		edit.Files[0].Edits = append(slices.Clone(edits), tidy.edits...)
		s.applyWorkspaceEdit(edit, base, fx, func(s *State, applied bool, reason string) {
			if applied && tidy.left != "" {
				s.notice = tidy.left + " has no use left: remove it where it is declared"
			}
			done(s, applied, reason)
		})
	})
}

// isInlining reports a server's action that inlines.
func isInlining(kind string) bool { return kindUnder(kind, protocol.CodeActionKindRefactorInline) }
