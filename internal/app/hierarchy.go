package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
)

// Call and type hierarchies (Navigate ▸ Call Hierarchy, ⌃⌥H; Type
// Hierarchy, ⌃H): the language server's items for the name at the caret,
// as a tree in a popover at the caret, drawn as the definition picker's
// rows are. Callers or callees (supertypes or subtypes; Tab or the header
// switches) are asked for when a node opens, off the loop; Enter or a
// double click goes to the row's place (a caller's call, else the
// definition's name).

const (
	mCallHierarchy = "navigate.callHierarchy"
	mTypeHierarchy = "navigate.typeHierarchy"

	idHierarchyAnchor = "hierarchy.anchor"
	idHierarchyPanel  = "hierarchy.panel"
	idHierarchyMode   = "hierarchy.mode"
	idHierarchyRow    = "hierarchy.row:"
	hierarchyRows     = 12 // the rows shown; more scroll
)

// hierarchyKind is which hierarchy a popup shows.
type hierarchyKind int

const (
	hierarchyCalls hierarchyKind = iota
	hierarchyTypes
)

// hierarchyModes are the header's two directions, by kind: up (callers,
// supertypes) first.
var hierarchyModes = [...][2]string{hierarchyCalls: {"Callers", "Callees"}, hierarchyTypes: {"Supertypes", "Subtypes"}}

// hierarchyNode is an item in the tree: its children are asked for the
// first time it opens.
type hierarchyNode struct {
	item     lsp.HierarchyItem
	at       []lsp.Range // a caller's calls, in its file (callers only)
	depth    int
	open     bool
	loaded   bool // its children were answered
	loading  bool
	children []*hierarchyNode
}

// hierarchyPopup is the open hierarchy: the one write site is this file.
type hierarchyPopup struct {
	kind   hierarchyKind
	down   bool // callees or subtypes
	pane   int
	anchor buffer.Pos
	svc    *languageService
	roots  []lsp.HierarchyItem // what the server prepared at the caret
	nodes  []*hierarchyNode
	listScroll
}

// rows are the nodes shown: each open node's children under it.
func (h *hierarchyPopup) rows() []*hierarchyNode {
	var out []*hierarchyNode
	var walk func([]*hierarchyNode)
	walk = func(ns []*hierarchyNode) {
		for _, n := range ns {
			out = append(out, n)
			if n.open {
				walk(n.children)
			}
		}
	}
	walk(h.nodes)
	return out
}

// showHierarchy asks the server for the hierarchy of kind at the caret.
func (s *State) showHierarchy(kind hierarchyKind, fx flatte.Effects[State]) {
	f := s.currentFile().openFile
	if f == nil || !f.ready() {
		return
	}
	title := map[hierarchyKind]string{hierarchyCalls: "Call Hierarchy", hierarchyTypes: "Type Hierarchy"}[kind]
	svc := s.servingService(f)
	if svc == nil || f.lspVersion == 0 {
		s.notice = s.needsServer(title)
		return
	}
	s.syncLanguageText(svc, f)
	s.closeHierarchy()
	at := s.currentFile().doc.Cursor()
	q := lsp.PositionQuery{URI: s.fileURI(f.path), Version: f.lspVersion, At: lsp.TextPosition(f.doc.Text(), at)}
	pane, service := s.pane, svc.service
	flatte.Latest(fx, "hierarchy.prepare", func(ctx context.Context) ([]lsp.HierarchyItem, error) {
		ctx, cancel := context.WithTimeout(ctx, navigationTimeout)
		defer cancel()
		if kind == hierarchyTypes {
			return service.PrepareTypeHierarchy(ctx, q)
		}
		return service.PrepareCallHierarchy(ctx, q)
	}, func(s *State, items []lsp.HierarchyItem, err error) {
		if s.pane != pane || s.currentFile().openFile != f {
			return
		}
		switch {
		case errors.Is(err, lsp.ErrCallHierarchyUnsupported), errors.Is(err, lsp.ErrTypeHierarchyUnsupported):
			s.notice = "The language server has no " + strings.ToLower(title)
			return
		case err != nil:
			s.notice = title + " failed: " + err.Error()
			return
		case len(items) == 0:
			s.notice = "No " + strings.ToLower(title) + " here: place the caret on a name"
			return
		}
		s.closeNavigation()
		s.hierarchy = &hierarchyPopup{kind: kind, pane: pane, anchor: at, svc: svc, roots: items}
		s.hierarchyRoots(fx)
	})
}

// hierarchyRoots starts the tree over from the prepared items, each open
// with its children on their way.
func (s *State) hierarchyRoots(fx flatte.Effects[State]) {
	h := s.hierarchy
	h.nodes = h.nodes[:0]
	for _, item := range h.roots {
		h.nodes = append(h.nodes, &hierarchyNode{item: item})
	}
	h.cursor, h.top = 0, 0
	for _, n := range h.nodes {
		s.openHierarchyNode(n, fx)
	}
}

// openHierarchyNode opens n, asking for its children the first time.
func (s *State) openHierarchyNode(n *hierarchyNode, fx flatte.Effects[State]) {
	h := s.hierarchy
	n.open = true
	if n.loaded || n.loading {
		return
	}
	n.loading = true
	kind, down, service, item := h.kind, h.down, h.svc.service, n.item
	flatte.Go(fx, "hierarchy.children", func(ctx context.Context) ([]*hierarchyNode, error) {
		ctx, cancel := context.WithTimeout(ctx, navigationTimeout)
		defer cancel()
		return hierarchyChildren(ctx, service, kind, down, item)
	}, func(s *State, children []*hierarchyNode, err error) {
		if s.hierarchy != h || h.down != down {
			return // closed, or switched direction: a new tree
		}
		n.loading, n.loaded = false, true
		if err != nil {
			s.notice = "The language server did not answer: " + err.Error()
			n.loaded = false
			return
		}
		for _, c := range children {
			c.depth = n.depth + 1
		}
		n.children = children
	})
}

// hierarchyChildren asks for item's children in the direction asked.
func hierarchyChildren(ctx context.Context, service *lsp.Service, kind hierarchyKind, down bool, item lsp.HierarchyItem) ([]*hierarchyNode, error) {
	var out []*hierarchyNode
	if kind == hierarchyTypes {
		ask := service.Supertypes
		if down {
			ask = service.Subtypes
		}
		items, err := ask(ctx, item)
		for _, it := range items {
			out = append(out, &hierarchyNode{item: it})
		}
		return out, err
	}
	ask := service.IncomingCalls
	if down {
		ask = service.OutgoingCalls
	}
	calls, err := ask(ctx, item)
	for _, c := range calls {
		n := &hierarchyNode{item: c.Item}
		if !down {
			n.at = c.Ranges
		}
		out = append(out, n)
	}
	return out, err
}

func (s *State) closeHierarchy() { s.hierarchy = nil }

// switchHierarchy turns the tree the other way (callers ⇄ callees).
func (s *State) switchHierarchy(down bool, fx flatte.Effects[State]) {
	if h := s.hierarchy; h != nil && h.down != down {
		h.down = down
		s.hierarchyRoots(fx)
	}
}

func (s *State) hierarchyKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	h := s.hierarchy
	rows := h.rows()
	if k.Mod != 0 && (k.Key != flatte.KeyTab || k.Mod != flatte.ModShift) { // ⇧Tab switches as Tab does
		s.closeHierarchy()
		return
	}
	switch k.Key {
	case flatte.KeyEscape:
		s.closeHierarchy()
	case flatte.KeyUp:
		s.moveHierarchy(-1)
	case flatte.KeyDown:
		s.moveHierarchy(1)
	case flatte.KeyPageUp, flatte.KeyHome:
		s.moveHierarchy(-len(rows))
	case flatte.KeyPageDown, flatte.KeyEnd:
		s.moveHierarchy(len(rows))
	case flatte.KeyRight:
		if n := hierarchyAt(rows, h.cursor); n != nil {
			if n.open && len(n.children) > 0 {
				s.moveHierarchy(1)
			} else {
				s.openHierarchyNode(n, fx)
			}
		}
	case flatte.KeyLeft:
		if n := hierarchyAt(rows, h.cursor); n != nil {
			if n.open {
				n.open = false
			} else {
				for i := h.cursor - 1; i >= 0; i-- { // its parent
					if rows[i].depth < n.depth {
						h.cursor = i
						h.reveal(i, hierarchyRows)
						break
					}
				}
			}
		}
	case flatte.KeyTab:
		s.switchHierarchy(!h.down, fx)
	case flatte.KeyEnter:
		s.openHierarchyRow(h.cursor, fx)
	default:
		s.closeHierarchy() // no text field: typing closes it, the key not reaching the editor
	}
}

func hierarchyAt(rows []*hierarchyNode, i int) *hierarchyNode {
	if i < 0 || i >= len(rows) {
		return nil
	}
	return rows[i]
}

func (s *State) moveHierarchy(n int) {
	h := s.hierarchy
	count := len(h.rows())
	h.move(n, count)
	h.reveal(h.cursor, hierarchyRows)
}

// hierarchyMouse: the wheel scrolls the rows; a press on a row selects it
// and opens or closes it, a double press goes there; a press on the
// header's directions switches; one outside closes the popup.
func (s *State) hierarchyMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	h := s.hierarchy
	rows := h.rows()
	if h.wheel(m, len(rows), hierarchyRows) || m.Action != flatte.MousePress || m.Button != flatte.MouseLeft {
		return
	}
	for i := range hierarchyModes[h.kind] {
		if m.Target == kit.OptionID(idHierarchyMode, i) {
			s.switchHierarchy(i == 1, fx)
			return
		}
	}
	if i, ok := listRowOf(m.Target, idHierarchyRow); ok {
		n := hierarchyAt(rows, i)
		if n == nil {
			return
		}
		h.cursor = i
		switch {
		case m.Clicks >= 2:
			s.openHierarchyRow(i, fx)
		case n.open:
			n.open = false
		default:
			s.openHierarchyNode(n, fx)
		}
		return
	}
	if strings.HasPrefix(m.Target, idHierarchyPanel) || strings.HasPrefix(m.Target, idHierarchyMode) {
		return
	}
	s.closeHierarchy()
}

// openHierarchyRow goes to row i's place: a caller's first call, else the
// item's name. Its column is read in the file's own bytes off the loop.
func (s *State) openHierarchyRow(i int, fx flatte.Effects[State]) {
	h := s.hierarchy
	n := hierarchyAt(h.rows(), i)
	if n == nil {
		return
	}
	loc := lsp.Location{URI: n.item.URI, Range: n.item.Selection}
	if len(n.at) > 0 {
		loc.Range = n.at[0]
	}
	rootAbs, sources := s.rootAbs(), s.navigationSources()
	s.closeHierarchy()
	flatte.Go(fx, "hierarchy.open", func(ctx context.Context) (navigationTarget, error) {
		return locateTargets(ctx, rootAbs, []lsp.Location{loc}, sources)[0], nil
	}, func(s *State, t navigationTarget, _ error) {
		if t.path != "" {
			s.openNavigationTarget(t, fx)
		}
	})
}

// hierarchyView is the popup at the caret it was asked at: the header's
// directions over the tree's rows shown.
func (s *State) hierarchyView(g bool) []layout.Node {
	h := s.hierarchy
	if h == nil {
		return nil
	}
	v := s.paneView(h.pane)
	var nodes []layout.Node
	anchor := ""
	if x, y, _, ok := v.positionPoint(h.anchor, g); ok {
		nodes = append(nodes, v.pointAnchor(idHierarchyAnchor, x, y))
		anchor = idHierarchyAnchor
	}
	rows := h.rows()
	selected := 0
	if h.down {
		selected = 1
	}
	header := []layout.Node{kit.Segmented{ID: idHierarchyMode, Options: hierarchyModes[h.kind][:], Selected: selected, Tooltip: "Tab switches"}.Layout()}
	end := min(h.top+hierarchyRows, len(rows))
	shown := make([]kit.ListRow, 0, end-h.top)
	for i := h.top; i < end; i++ {
		shown = append(shown, s.hierarchyRow(rows[i], i, i == h.cursor))
	}
	return append(nodes, kit.Popover{
		ID: idHierarchyPanel, Anchor: anchor, Header: header, // as wide as its rows
		Rows: shown, ListRows: min(hierarchyRows, max(len(rows), 1)),
	}.Layout())
}

// hierarchyRow is node n's row: its kind's mark, name, detail and place.
func (s *State) hierarchyRow(n *hierarchyNode, i int, selected bool) kit.ListRow {
	disclosure := kit.DisclosureClosed
	switch {
	case n.open && n.loaded && len(n.children) == 0:
		disclosure = kit.DisclosureLeaf
	case n.open:
		disclosure = kit.DisclosureOpen
	}
	meta := fmt.Sprintf("%s:%d", filepath.Base(s.uriPath(n.item.URI)), n.item.Selection.Start.Line+1) // the file's name: the signature needs the room
	if n.loading {
		meta = "…  " + meta
	}
	// gopls ends the detail with the file, which the row has with its line.
	detail := strings.TrimSuffix(n.item.Detail, " • "+filepath.Base(s.uriPath(n.item.URI)))
	return kit.ListRow{
		ID: idHierarchyRow + strconv.Itoa(i), Glyph: symbolKindGlyph(serverSymbolKind(n.item.Kind)), Title: n.item.Name, Detail: detail, Meta: meta,
		Indent: n.depth, Disclosure: disclosure, Selected: selected, Active: true, Plain: true, Code: true,
	}
}
