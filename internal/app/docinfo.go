package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/markdown"
)

// Parameter info (⌘P in IntelliJ's keymap) and Quick Documentation (F1)
// ask the language server what is at the caret and show the answer there,
// until the next key, click or caret move; the chord again closes it.
const (
	idInfo        = "info"
	idInfoCaret   = "info.caret"
	idInfoScroll  = "info.scroll"
	idInfoContent = "info.content"
	idInfoDoc     = "info.doc:"
	infoColumns   = 72 // the panel's width, at most
	infoMin       = 28 // and at least
)

type docInfoKind uint8

const (
	docSignature docInfoKind = iota + 1
	docDocumentation
)

// name is what the panel's caption and the notices call the request.
func (k docInfoKind) name() string {
	if k == docSignature {
		return "Parameter info"
	}
	return "Quick documentation"
}

// docInfo is the answer shown at the caret, with what it was asked about:
// another caret, file or pane shows nothing.
type docInfo struct {
	kind    docInfoKind
	open    bool
	pending bool
	quiet   bool // not asked for by the user (askInfo)
	seq     uint64
	pane    int
	path    string
	caret   buffer.Pos
	docAnswer
	scroll glide // the answer scrolled past, when it does not fit
}

// docAnswer is what the server answered: the call's signatures, each
// with its documentation, or the documentation at the caret.
type docAnswer struct {
	help *lsp.SignatureHelp
	docs []docText // a signature's: docs[i] is Signatures[i]'s
}

// empty reports an answer that says nothing: no signature, or no
// documentation (null, or a text with nothing in it).
func (a docAnswer) empty(kind docInfoKind) bool {
	if kind == docSignature {
		return a.help == nil || len(a.help.Signatures) == 0
	}
	return len(a.docs) == 0 || len(a.docs[0].doc.Blocks) == 0
}

// docText is documentation parsed to draw (plain text as paragraphs),
// with its longest source line, which the panel's width follows.
type docText struct {
	doc   markdown.Doc
	width int
}

// askDocInfo shows the signature of the call the caret is in, or the
// documentation under it; shown already, it closes.
func (s *State) askDocInfo(kind docInfoKind, fx flatte.Effects[State]) {
	if s.docInfo.open && s.docInfo.kind == kind {
		s.closeDocInfo()
		return
	}
	s.askInfo(kind, false, fx)
}

// askInfo is askDocInfo; quiet shows the answer alone, no wait for it and
// no word when there is none (nobody asked).
func (s *State) askInfo(kind docInfoKind, quiet bool, fx flatte.Effects[State]) {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	svc := s.servingService(f.openFile)
	if svc == nil {
		s.notice = s.needsServer(kind.name())
		return
	}
	s.syncLanguageText(svc, f.openFile)
	seq := s.docInfo.seq + 1
	pane, path, caret := s.pane, f.path, f.doc.Cursor()
	s.docInfo = docInfo{kind: kind, open: true, pending: true, quiet: quiet, seq: seq, path: path, pane: pane, caret: caret}
	query := lsp.PositionQuery{URI: s.fileURI(path), Version: f.lspVersion, At: lsp.TextPosition(f.doc.Text(), caret)}
	service, unsupported := svc.service, lsp.ErrSignatureHelpUnsupported
	if kind == docDocumentation {
		unsupported = lsp.ErrHoverUnsupported
	}
	flatte.Latest(fx, "edit.docinfo", func(ctx context.Context) (docAnswer, error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		if kind == docSignature {
			help, err := service.SignatureHelp(ctx, query)
			var docs []docText
			if help != nil {
				for _, signature := range help.Signatures {
					docs = append(docs, docTextOf(signature.Documentation, true))
				}
			}
			return docAnswer{help: help, docs: docs}, err
		}
		return hoverAnswer(ctx, service, query)
	}, func(s *State, res docAnswer, err error) {
		d := &s.docInfo
		if !d.open || d.seq != seq || s.pane != pane || s.currentFile().path != path || s.currentFile().doc.Cursor() != caret {
			return
		}
		if err != nil {
			d.open = false
			switch {
			case quiet:
			case errors.Is(err, unsupported), errors.Is(err, lsp.ErrStopped):
				s.notice = kind.name() + " needs a language server that offers it"
			default:
				s.notice = kind.name() + " failed: " + err.Error()
			}
			return
		}
		d.pending, d.docAnswer = false, res
		if res.empty(kind) {
			d.open = false
			if quiet {
				return
			}
			s.notice = "No " + strings.ToLower(kind.name()) + " here"
		}
	})
}

// hoverAnswer is the documentation service has at query's place; empty when
// it has none.
func hoverAnswer(ctx context.Context, service *lsp.Service, query lsp.PositionQuery) (docAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
	defer cancel()
	hover, err := service.Hover(ctx, query)
	if hover == nil {
		return docAnswer{}, err
	}
	return docAnswer{docs: []docText{docTextOf(hover.Value, hover.Kind != "plaintext")}}, err
}

// infoWidth is how wide a panel is for documentation of so many columns,
// with its border and inset, within a code view of view columns.
func infoWidth(content, view int) int {
	return min(max(content+4, infoMin), infoColumns, max(view-1, infoMin))
}

func (s *State) closeDocInfo() { s.docInfo = docInfo{seq: s.docInfo.seq} }

// docInfoMouse scrolls the answer by the wheel over it and reports that
// it took the event; any other press closes it.
func (s *State) docInfoMouse(m flatte.MouseEvent) bool {
	d := &s.docInfo
	if !d.open || m.Action != flatte.MousePress {
		return false
	}
	over := m.Target == idInfo || strings.HasPrefix(m.Target, idInfo+".")
	if over && isWheel(m.Button) {
		s.glideBy(&d.scroll, m, idInfoScroll, idInfoContent)
		return true
	}
	if !over {
		s.closeDocInfo()
	}
	return false
}

// docTextOf is a server's documentation ready to draw: Markdown parsed,
// plain text as its paragraphs.
func docTextOf(text string, isMarkdown bool) docText {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return docText{}
	}
	width := 0
	for line := range strings.SplitSeq(text, "\n") {
		width = max(width, utf8.RuneCountInString(line))
	}
	if isMarkdown {
		return docText{doc: markdown.Parse(text), width: width}
	}
	var d markdown.Doc
	for para := range strings.SplitSeq(text, "\n\n") {
		if para = strings.TrimSpace(para); para != "" {
			d.Blocks = append(d.Blocks, markdown.Block{Kind: markdown.Paragraph, Text: markdown.Inline{Spans: []markdown.Span{{Text: strings.Join(strings.Fields(para), " ")}}}})
		}
	}
	return docText{doc: d, width: width}
}

// docInfoView is the answer at the caret: the call's signature with its
// active parameter set off and its documentation, or the documentation
// under the caret; nothing once the caret has moved. It is as wide as
// what it says, within the code view, and taller than the room beside
// the caret it scrolls.
func (s *State) docInfoView(g bool) []layout.Node {
	d := &s.docInfo
	if !d.open || d.pending && d.quiet {
		return nil
	}
	f := s.currentFile()
	if !f.ready() || f.path != d.path || f.doc.Cursor() != d.caret || s.pane != d.pane {
		return nil
	}
	v := s.paneView(d.pane)
	x, y, lineH, ok := v.caretPoint(g)
	if !ok {
		return nil
	}
	var header, body []layout.Node
	var content int // the widest line, in columns
	switch {
	case d.pending:
		body = []layout.Node{infoLine(d.kind.name() + "…")}
		content = len(d.kind.name()) + 1
	case d.kind == docSignature:
		active := max(d.help.ActiveSignature, 0)
		signature := d.help.Signatures[active]
		body = []layout.Node{signatureLine(signature, d.help.ActiveParameter)}
		content = utf8.RuneCountInString(signature.Label)
		if doc := d.docs[active]; len(doc.doc.Blocks) > 0 {
			body = append(body, layout.Rule{Hairline: true}, s.docBlocks(doc.doc, g, idInfoDoc))
			content = max(content, doc.width)
		}
		if len(d.help.Signatures) > 1 {
			header = infoHeader(d.kind, strconv.Itoa(active+1)+" of "+strconv.Itoa(len(d.help.Signatures)))
		}
	default:
		header = infoHeader(d.kind, "")
		body = []layout.Node{s.docBlocks(d.docs[0].doc, g, idInfoDoc)}
		content = d.docs[0].width
	}
	// Its border and inset, within the code view: the panel's left edge
	// moves left of the caret rather than past the view's right edge.
	width := infoWidth(content, v.body.W)
	x = max(min(x, float64(v.body.W-width)), 0)
	room := max(int(max(y, float64(v.rows)-y-lineH))-2, 3)
	if len(header) > 0 {
		room--
	}
	scroll := s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: idInfoScroll, W: layout.Grow(1)}, MaxH: layout.Fixed(room),
		Child: layout.Col{NodeBase: layout.NodeBase{ID: idInfoContent}, Children: body},
	}, d.scroll)
	panel := kit.Popover{ID: idInfo, Anchor: idInfoCaret, Width: layout.Fixed(width), Header: header, Children: []layout.Node{scroll}}
	return []layout.Node{v.pointAnchor(idInfoCaret, x, y), panel.Layout()}
}

// infoHeader is the panel's quiet caption: what it shows, and a count.
func infoHeader(kind docInfoKind, count string) []layout.Node {
	out := []layout.Node{layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: kind.name(), Style: layout.TextStyle{Role: layout.TextCaption}, Truncate: true}}
	if count != "" {
		out = append(out, layout.Label{Text: count, Style: layout.TextStyle{Role: layout.TextMeta}})
	}
	return out
}

// docBlocks is documentation drawn as the Markdown pages draw it, in the
// panel's inset; id prefixes its blocks' IDs.
func (s *State) docBlocks(doc markdown.Doc, g bool, id string) layout.Node {
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1, PadTop: 1, PadBottom: 1}, Children: s.docNodes(doc, g, id)}
}

// docNodes is docBlocks without the inset.
func (s *State) docNodes(doc markdown.Doc, g bool, id string) []layout.Node {
	p := s.termPalette()
	o := markdown.Options{Graphical: g, Palette: &p, LinePoints: s.line, ID: id}
	if th := s.settings.frameTheme(g); th != nil {
		o.MonoFont = th.MonoFont
	}
	return markdown.Blocks(doc, o)
}

// signatureLine is the signature as the server shows it, in the code
// face, its active parameter in the accent.
func signatureLine(signature lsp.Signature, active int) layout.Node {
	style := layout.TextStyle{Role: layout.TextCode}
	runs := []layout.Run{{Text: signature.Label, Style: style}}
	if active >= 0 && active < len(signature.Parameters) {
		if p := signature.Parameters[active]; p.End > p.Start && p.End <= len(signature.Label) {
			hl := style
			hl.Color = layout.ColorAccent
			runs = []layout.Run{{Text: signature.Label[:p.Start], Style: style}, {Text: signature.Label[p.Start:p.End], Style: hl}, {Text: signature.Label[p.End:], Style: style}}
		}
	}
	return layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1, PadTop: 1, PadBottom: 1}, Runs: runs, Wrap: true}
}

func infoLine(text string) layout.Node {
	return layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1, PadTop: 1, PadBottom: 1}, Text: text, Style: subtle, Wrap: true}
}
