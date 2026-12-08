package app

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
)

// Parameter info (⌘P in IntelliJ's keymap) and Quick Documentation (F1)
// ask the language server what is at the caret and show the answer there,
// until the next key, click or caret move; the chord again closes it.
const (
	idInfo      = "info"
	idInfoCaret = "info.caret"
	infoColumns = 72 // the panel's width, at most
	infoPoints  = 520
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
	seq     uint64
	pane    int
	path    string
	caret   buffer.Pos
	help    *lsp.SignatureHelp // a signature: the call's signatures
	text    []string           // documentation: its lines
}

// docAnswer is what the server answered.
type docAnswer struct {
	help *lsp.SignatureHelp
	text []string
}

// askDocInfo shows the signature of the call the caret is in, or the
// documentation under it; shown already, it closes.
func (s *State) askDocInfo(kind docInfoKind, fx flatte.Effects[State]) {
	if s.docInfo.open && s.docInfo.kind == kind {
		s.closeDocInfo()
		return
	}
	f := s.currentFile()
	if !f.ready() {
		return
	}
	svc := s.servingService(f.openFile)
	if svc == nil {
		s.notice = kind.name() + " needs an active language server"
		return
	}
	s.syncLanguageText(svc, f.openFile)
	s.docInfo.seq++
	seq := s.docInfo.seq
	s.docInfo = docInfo{kind: kind, open: true, pending: true, seq: seq, path: f.path, pane: s.pane, caret: f.doc.Cursor()}
	query := lsp.PositionQuery{URI: s.fileURI(f.path), Version: f.lspVersion, At: lsp.TextPosition(f.doc.Text(), f.doc.Cursor())}
	pane, path, caret := s.pane, f.path, f.doc.Cursor()
	service, unsupported := svc.service, lsp.ErrSignatureHelpUnsupported
	if kind == docDocumentation {
		unsupported = lsp.ErrHoverUnsupported
	}
	flatte.Latest(fx, "edit.docinfo", func(ctx context.Context) (docAnswer, error) {
		ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		defer cancel()
		if kind == docSignature {
			help, err := service.SignatureHelp(ctx, query)
			return docAnswer{help: help}, err
		}
		hover, err := service.Hover(ctx, query)
		if hover != nil {
			return docAnswer{text: docLines(hover.Value)}, err
		}
		return docAnswer{}, err
	}, func(s *State, res docAnswer, err error) {
		d := &s.docInfo
		if !d.open || d.seq != seq || s.pane != pane || s.currentFile().path != path || s.currentFile().doc.Cursor() != caret {
			return
		}
		if err != nil {
			d.open = false
			switch {
			case errors.Is(err, unsupported), errors.Is(err, lsp.ErrStopped):
				s.notice = kind.name() + " needs a language server that offers it"
			default:
				s.notice = kind.name() + " failed: " + err.Error()
			}
			return
		}
		d.pending, d.help, d.text = false, res.help, res.text
		if kind == docSignature && (d.help == nil || len(d.help.Signatures) == 0) || kind == docDocumentation && len(d.text) == 0 {
			d.open = false
			s.notice = "No " + strings.ToLower(kind.name()) + " here"
		}
	})
}

func (s *State) closeDocInfo() { s.docInfo = docInfo{} }

// docLines is a server's documentation as lines: its Markdown as it came,
// trailing blanks off, a run of blank lines one.
func docLines(text string) []string {
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		line = strings.TrimRight(line, " \t\r")
		if line == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, line)
	}
	return out
}

// docInfoView is the answer at the caret: the call's signature with its
// active parameter set off, the documentation under the caret, or
// nothing once the caret has moved.
func (s *State) docInfoView(frameW int, g bool) []layout.Node {
	d := &s.docInfo
	if !d.open {
		return nil
	}
	f := s.currentFile()
	if !f.ready() || f.path != d.path || f.doc.Cursor() != d.caret || s.pane != d.pane {
		return nil
	}
	v := s.paneView(d.pane)
	x, y, _, ok := v.caretPoint(g)
	if !ok {
		return nil
	}
	mark := v.pointAnchor(idInfoCaret, x, y)
	panel := kit.Popover{ID: idInfo, Anchor: idInfoCaret, Width: panelWidth(frameW, g, infoColumns, infoPoints)}
	if d.pending {
		panel.Children = []layout.Node{infoLine(d.kind.name()+"…", subtle)}
		return []layout.Node{mark, panel.Layout()}
	}
	if d.kind == docSignature {
		active := max(d.help.ActiveSignature, 0)
		signature := d.help.Signatures[active]
		panel.Children = []layout.Node{signatureLine(signature, d.help.ActiveParameter)}
		if doc := docLines(signature.Documentation); len(doc) > 0 {
			panel.Children = append(panel.Children, layout.Rule{Hairline: true})
			panel.Children = append(panel.Children, docRows(doc)...)
		}
		if len(d.help.Signatures) > 1 {
			panel.Header = []layout.Node{
				layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: d.kind.name(), Style: layout.TextStyle{Role: layout.TextCaption}},
				layout.Label{Text: strconv.Itoa(active+1) + " of " + strconv.Itoa(len(d.help.Signatures)), Style: layout.TextStyle{Role: layout.TextMeta}},
			}
		}
		return []layout.Node{mark, panel.Layout()}
	}
	panel.Children = docRows(d.text)
	return []layout.Node{mark, panel.Layout()}
}

// docRows is documentation as wrapping lines, each inset from the panel's
// edge (a blank line between paragraphs is one row).
func docRows(lines []string) []layout.Node {
	out := make([]layout.Node, len(lines))
	for i, line := range lines {
		if line == "" {
			out[i] = layout.Col{NodeBase: layout.NodeBase{H: layout.Points(0).Cells(1), NoPadding: true}}
			continue
		}
		out[i] = infoLine(line, body)
	}
	return out
}

// signatureLine is the signature as the server shows it, in the code
// face, its active parameter in the accent.
func signatureLine(signature lsp.Signature, active int) layout.Node {
	style := layout.TextStyle{Role: layout.TextCode}
	runs := []layout.Run{{Text: signature.Label, Style: style}}
	if active >= 0 && active < len(signature.Parameters) {
		if label := signature.Parameters[active].Label; label != "" {
			if i := strings.Index(signature.Label, label); i >= 0 {
				hl := style
				hl.Bold, hl.Color = true, layout.ColorAccent
				runs = []layout.Run{{Text: signature.Label[:i], Style: style}, {Text: label, Style: hl}, {Text: signature.Label[i+len(label):], Style: style}}
			}
		}
	}
	return layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1, PadTop: 1}, Runs: runs, Wrap: true}
}

func infoLine(text string, style layout.TextStyle) layout.Node {
	return layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1}, Text: text, Style: style, Wrap: true}
}
