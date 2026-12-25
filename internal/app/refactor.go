package app

import (
	"slices"
	"strings"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/lsp"
)

// Refactorings are the language server's code actions of a refactor.*
// kind for the selection (or the caret), listed and applied as the quick
// fixes are (the same list, resolveAndApply): Refactor This (IntelliJ's
// ⌃T) lists them all under its caption; the Refactor menu's and the
// code's context menu's items ask for one kind and apply the one action
// the server offers at once, or list them when it offers several.

// actionAsk is what a code-action list asks for: the kinds (none: all),
// the list's caption, whether Penne's own fixes join, whether a lone
// action applies at once, and the word when there is nothing.
type actionAsk struct {
	only    []string
	caption string
	penne   bool
	apply   bool
	none    string
	// generate: Penne's own of what is not there yet join.
	generate bool
	// takes keeps, of a kind that holds others too, the actions meant (nil: all).
	takes func(lsp.CodeAction) bool
}

// quickFixAsk is Show Quick Fixes (⌥↩): everything the server offers here,
// Penne's own first.
var quickFixAsk = actionAsk{penne: true}

// generateAsk is Generate… (IntelliJ's ⌘N in the editor): what the server
// can write here, and Penne's own (a component's missing declaration, a test
// for a file without one).
var generateAsk = actionAsk{
	only: []string{
		string(protocol.CodeActionKindSource) + ".addTest",
		string(protocol.CodeActionKindRefactorRewrite) + ".fillStruct", string(protocol.CodeActionKindRefactorRewrite) + ".fillSwitch",
		string(protocol.CodeActionKindRefactorRewrite) + ".addTags", string(protocol.CodeActionKindRefactorRewrite) + ".removeTags",
		string(protocol.CodeActionKindRefactorRewrite) + ".property.generateAccessors",
		string(protocol.CodeActionKindQuickFix),
	},
	caption: "Generate", generate: true, none: "Nothing to generate here",
	takes: func(a lsp.CodeAction) bool { // of the fixes, those that write an interface's methods
		return !a.QuickFix() || strings.HasPrefix(a.Title, "Declare missing methods") || strings.HasPrefix(a.Title, "Implement ")
	},
}

// kinds keeps the actions of the kinds asked for (a server may answer
// with others): a kind, or one under it.
func (a actionAsk) kinds(actions []lsp.CodeAction) []lsp.CodeAction {
	if len(a.only) == 0 {
		return actions
	}
	return slices.DeleteFunc(actions, func(c lsp.CodeAction) bool {
		return a.takes != nil && !a.takes(c) || !slices.ContainsFunc(a.only, func(kind string) bool { return kindUnder(c.Kind, protocol.CodeActionKind(kind)) })
	})
}

const (
	mRefactorThis    = "refactor.this"
	mExtractFunction = "refactor.extractFunction"
	mExtractVariable = "refactor.extractVariable"
	mInline          = "refactor.inline"
	mMoveRefactor    = "refactor.move"
	mChangeSignature = "refactor.changeSignature"
)

// refactorAsks are the refactor commands' requests.
var refactorAsks = map[string]actionAsk{
	mRefactorThis: {only: []string{string(protocol.CodeActionKindRefactor)}, caption: "Refactor This", none: "No refactorings here"},
	mExtractFunction: {
		only:    []string{string(protocol.CodeActionKindRefactorExtract) + ".function", string(protocol.CodeActionKindRefactorExtract) + ".method"},
		caption: "Extract Function", apply: true, none: "Nothing to extract as a function here: select statements",
	},
	mExtractVariable: {
		// "-all" is gopls's, offered beside the plain one when the expression is there more than once.
		only: []string{string(protocol.CodeActionKindRefactorExtract) + ".variable", string(protocol.CodeActionKindRefactorExtract) + ".variable-all",
			string(protocol.CodeActionKindRefactorExtract) + ".constant", string(protocol.CodeActionKindRefactorExtract) + ".constant-all"},
		caption: "Extract Variable", apply: true, none: "Nothing to extract as a variable here: select an expression",
	},
	mInline:       {only: []string{string(protocol.CodeActionKindRefactorInline)}, caption: "Inline", apply: true, none: "Nothing to inline here"},
	mMoveRefactor: {only: []string{string(protocol.CodeActionKindRefactorMove)}, caption: "Move", apply: true, none: "Nothing to move here"},
	// No server changes a signature whole; gopls does these parts of it.
	mChangeSignature: {
		only: []string{string(protocol.CodeActionKindRefactorRewrite) + ".moveParamLeft", string(protocol.CodeActionKindRefactorRewrite) + ".moveParamRight",
			string(protocol.CodeActionKindRefactorRewrite) + ".removeUnusedParam"},
		caption: "Change Signature", apply: true, none: "The language server cannot change this signature. In Go, with the caret on a parameter, it moves or removes that one",
	},
}

// refactor runs a refactor command: the server's actions of its kind.
func (s *State) refactor(id string, fx flatte.Effects[State]) {
	if !s.hasServer() {
		s.notice = s.needsServer(commandName(id))
		return
	}
	if id == mExtractVariable || id == mExtractFunction {
		s.extract(id, fx)
		return
	}
	s.askActions(refactorAsks[id], fx)
}

// refactorItems are the Refactor menu's items, and the code's context
// menu's Refactor submenu.
func (s *State) refactorItems() []flatte.MenuItem {
	item := func(id string) flatte.MenuItem {
		it := s.commandItem(id)
		it.Disabled = !s.canEditMenu(id)
		if s.whyNot(id) != "" {
			it.Keys = nil // the chord says it
		}
		return it
	}
	sep := flatte.MenuItem{Separator: true}
	return []flatte.MenuItem{
		item(mRefactorThis), sep, item(mRename), item(mSurround), sep,
		item(mExtractFunction), item(mExtractVariable), item(mInline), item(mMoveRefactor), item(mChangeSignature),
	}
}
