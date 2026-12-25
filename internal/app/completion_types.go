package app

import (
	"context"
	"image/color"

	"github.com/lunguini/penne/internal/buffer"
)

// The completion contract: what a source of suggestions (a language
// server, the words and symbols fallback, Markdown's own) gives the
// completion popup. Sources run off the loop on a snapshot; the popup
// filters, shows and applies their items.

// completionKind is what an item names, for its icon and ranking.
type completionKind uint8

const (
	kindText completionKind = iota // a word from the text, or unknown
	kindFunction
	kindMethod
	kindVariable
	kindField
	kindConstant
	kindType // a type, struct, class, interface or enum
	kindModule
	kindKeyword
	kindSnippet
	kindFile
	kindHeading // a Markdown heading, as a link's #anchor
	kindColor   // a color, or what has one: completionItem.swatch
)

// textEdit replaces [from, to) with text: byte columns into the buffer
// as the request saw it.
type textEdit struct {
	from, to buffer.Pos
	text     string
}

// completionItem is one suggestion. Choosing it applies edit (which
// replaces the word being typed: edit.to is the cursor when asked), then
// extra (an import, say), as one undo step.
type completionItem struct {
	label  string // shown in the list
	detail string // a short signature or type, after the label
	doc    string // documentation, for the side panel
	md     bool   // doc is Markdown (else plain text)
	kind   completionKind
	filter string // the text typed letters are matched against ("": label)
	sort   string // the source's order when matches tie ("": label)
	edit   textEdit
	extra  []textEdit
	stops  []tabStop // a snippet's tab stops in edit.text (snippet.go)

	swatch color.NRGBA // a kindColor's
	skip   int         // how much of what is typed (completion.start on) is before what it replaces: not matched
	again  bool        // chosen, more is asked for: it is the beginning of something (Tailwind's "hover:")

	preselect bool // the source says to select it (ranked first of its kind of match)
	server    bool // a language server's item
	template  bool // a live or postfix template: below the source's items unless its key is typed whole
	local     int  // where a word was seen: localScope, localFile, localElsewhere (completion_rank.go)
	// resolve fills in the detail, documentation and extra edits the source left out
	// (a server's completionItem/resolve), off the loop; nil: nothing to.
	resolve func(context.Context) (completionInfo, error)
}

// completionInfo is what resolving an item gives its side panel.
type completionInfo struct {
	detail, doc string
	md          bool
	extra       []textEdit // the item's further edits, when the list left them out (an import)
}

// completionRequest is what a source is asked: the file as a snapshot,
// the cursor, and why (manual: ⌃Space; else typing, trigger the
// character typed, 0 for a letter).
type completionRequest struct {
	text    buffer.Text
	version int32
	pos     buffer.Pos
	manual  bool
	trigger rune
}

// completionList is a source's answer. incomplete: typing on may give
// other items, so the popup asks again instead of only filtering.
type completionList struct {
	items      []completionItem
	incomplete bool
}

// completionSource answers a request off the loop; a source that has
// nothing for this file returns an empty list.
type completionSource func(ctx context.Context, req completionRequest) (completionList, error)
