package app

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
)

// The code actions a chord runs at once (IntelliJ's ⌥⌘L and ⌃⌥O): the
// server's answer to a request is applied as choosing it in the quick
// fixes would be, one undo step per file.

// organizeImports is the code-action kind of Optimize Imports.
const organizeImports = string(protocol.CodeActionKindSourceOrganizeImports)

// reformat asks the language server to format the whole file with the
// editor's tab size and spaces, and applies what it answers (IntelliJ's
// ⌥⌘L): one undo step, the carets where their text moved. With a selection
// it formats the lines of that alone (formatselection.go).
func (s *State) reformat(fx flatte.Effects[State]) {
	f := s.currentFile().openFile
	if f == nil || !f.ready() {
		return
	}
	svc := s.servingService(f)
	if svc == nil {
		s.notice = s.needsServer("Reformat")
		return
	}
	if ranges := selectedBlocks(s.currentFile().doc); len(ranges) > 0 {
		s.reformatLines(svc, f, ranges, fx)
		return
	}
	s.syncLanguageText(svc, f)
	version, pane := f.doc.Version(), s.pane
	query := s.formatQuery(f)
	service := svc.service
	text := f.doc.Text()
	flatte.Latest(fx, "edit.format", func(ctx context.Context) ([]editor.Replacement, error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		edits, err := service.Formatting(ctx, query)
		if err != nil {
			return nil, err
		}
		return formatEdits(ctx, text, edits)
	}, func(s *State, reps []editor.Replacement, err error) {
		if err != nil || s.files[f.path] != f || f.doc.Version() != version || s.pane != pane {
			if err != nil && s.files[f.path] == f {
				s.notice = "Reformat failed: " + err.Error()
			}
			return
		}
		if len(reps) == 0 {
			s.notice = "Already formatted"
			return
		}
		s.replaceInFile(f, reps, fx)
		s.ensureVisible()
	})
}

// optimizeImports asks for the file's source action of that kind and
// applies it (IntelliJ's ⌃⌥O).
func (s *State) optimizeImports(fx flatte.Effects[State]) {
	f := s.currentFile().openFile
	if f == nil || !f.ready() {
		return
	}
	svc := s.servingService(f)
	if svc == nil {
		s.notice = s.needsServer("Optimize Imports")
		return
	}
	s.syncLanguageText(svc, f)
	base, pane := s.askedOf(f, ""), s.pane
	version := base.version
	text := f.doc.Text()
	query := s.codeActionQuery(f, s.currentFile().doc)
	query.Range = lsp.Range{Start: lsp.TextPosition(text, buffer.Pos{}), End: lsp.TextPosition(text, buffer.Pos{Line: f.doc.Lines() - 1, Col: len(f.doc.Line(f.doc.Lines() - 1))})}
	query.Only = []string{organizeImports}
	service := svc.service
	flatte.Latest(fx, "edit.organizeImports", func(ctx context.Context) ([]lsp.CodeAction, error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		return service.CodeActions(ctx, query)
	}, func(s *State, actions []lsp.CodeAction, err error) {
		if err != nil || s.files[f.path] != f || f.doc.Version() != version || s.pane != pane {
			if err != nil && s.files[f.path] == f {
				s.notice = "Optimize Imports failed: " + err.Error()
			}
			return
		}
		for _, a := range actions {
			if a.Disabled == "" && (a.Kind == organizeImports || a.Kind == string(protocol.CodeActionKindSource)) {
				s.resolveAndApply(svc, a, base, fx)
				return
			}
		}
		s.notice = "Nothing to organize"
	})
}

// needsServer says why what cannot run in the current file: there is no
// language server for it, it is not installed or not running, or the file
// is older than the disk's.
func (s *State) needsServer(what string) string {
	if f := s.currentFile().openFile; f.stale() { // its server has the disk's text
		return baseName(f.path) + " changed on disk: choose its version first"
	}
	lang := s.currentFile().lang
	server, known := s.languageServerFor(lang)
	switch {
	case !known && (lang == "" || lang == syntax.PlainText):
		return what + " needs a language server, and there is none for this kind of file"
	case !known:
		return what + " needs a language server, and there is none for " + syntax.DisplayName(lang)
	case s.servers.missing[s.serverLang(lang)]:
		return what + " needs " + cmp.Or(server.Command, "a language server") + ", which is not installed: " + s.chord(mQuickFix) + " offers it"
	}
	return what + " needs the " + syntax.DisplayName(lang) + " language server, which is not running"
}

// commandName is command id's label in a sentence.
func commandName(id string) string { return strings.TrimSuffix(commandOf(id).label, "…") }

// serverCommands need a language server for the file.
var serverCommands = []string{mGoToImplementation, mGoToTypeDefinition, mNextUse, mPrevUse, mReformat, mOptimizeImports, mParameterInfo, mQuickDoc, mRename,
	mRefactorThis, mExtractFunction, mExtractVariable, mInline, mMoveRefactor, mChangeSignature, mCallHierarchy, mTypeHierarchy}

// whyNot says in a line why a refactoring or navigation command cannot run
// in the editor now ("": it can, or there is nothing to say). Its chord
// says it: the menu bar, which takes the chord of an item that is off
// without a word, gives such an item none.
func (s *State) whyNot(id string) string {
	switch {
	case s.activeOverlay() != overlayNone:
		return ""
	case id == mGoBack && !s.canEditMenu(id):
		return "No location to go back to"
	case id == mGoForward && !s.canEditMenu(id):
		return "No location to go forward to"
	case id == mReopenTab && len(s.closedTabs) == 0:
		return "No closed tab to reopen"
	case id == mCommitOutput && s.commit.failed == nil:
		return "No commit has failed"
	case s.focused() != PaneEditor:
		return ""
	}
	if _, a := s.typingArea(); a != nil {
		return ""
	}
	f := s.currentFile()
	if slices.Contains(serverCommands, id) || id == mGoToDefinition || id == mGoToDeclaration || id == mFindUsages || id == mGoToTest || id == mGenerate {
		if !f.ready() {
			return commandName(id) + " works in a file's code"
		}
		if slices.Contains(serverCommands, id) && !s.hasServer() {
			return s.needsServer(commandName(id))
		}
	}
	return ""
}

// hasServer reports whether the current file has a language server to
// ask: what the chords of Reformat and Optimize Imports need.
func (s *State) hasServer() bool {
	return s.servingService(s.currentFile().openFile) != nil
}
