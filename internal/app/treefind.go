package app

import (
	"context"
	"iter"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"
)

const (
	idTreeFindQuery = "tree.find.query"
	// The temporary Tree holds one page so its VisibleRows stays bounded even
	// when a short query matches tens of thousands of files.
	treeFindPageSize = 200
)

// treeFindState is a temporary view of the Files tree. Keeping its Tree
// separate leaves the user's expansion, selection and scroll untouched.
type treeFindState struct {
	active     bool
	pending    bool
	dirty      bool
	generation uint64
	query      flatui.TextField
	tree       flatui.Tree
	matches    []treeFindMatch // all matching files, in tree order
	cursor     int             // index in matches

	restoreWheel, restoreFrac, restoreRowPts float64
}

type treeFindMatch struct {
	id, label string
	parents   []flatui.TreeNode // folder IDs and labels from the tree root
}

type treeFindSnapshot struct {
	source        []flatui.TreeNode
	dirs, ignored map[string]bool
	allowed       map[string]bool
}

// files are the files the tree lists in its section i of n (a tree of one
// has no node for it), in order, those git ignores too.
func (t treeFindSnapshot) files(i, n int) iter.Seq[string] {
	nodes := t.source
	if n > 1 {
		nodes = nil
		if i < len(t.source) {
			nodes = t.source[i].Children
		}
	}
	return func(yield func(string) bool) {
		var walk func([]flatui.TreeNode) bool
		walk = func(nodes []flatui.TreeNode) bool {
			for _, node := range nodes {
				switch {
				case strings.HasSuffix(node.ID, placeholderSuffix):
				case t.dirs[node.ID]:
					if !walk(node.Children) {
						return false
					}
				case !yield(node.ID):
					return false
				}
			}
			return true
		}
		walk(nodes)
	}
}

type treeFindBranch struct {
	node     flatui.TreeNode
	children []*treeFindBranch
	byID     map[string]*treeFindBranch
}

// filesTree is the tree the Files pane currently shows.
func (s *State) filesTree() *flatui.Tree {
	if s.treeFind.active && s.treeFind.query.Value != "" {
		return &s.treeFind.tree
	}
	return &s.tree
}

func (s *State) beginTreeFind() {
	t := &s.treeFind
	t.active = true
	t.restoreWheel, t.restoreFrac, t.restoreRowPts = s.treeWheel, s.treeFrac, s.treeRowPts
	s.treeWheel, s.treeFrac = 0, 0
}

func printableTreeQuery(k flatte.KeyEvent) bool {
	return k.Key == flatte.KeyCharacter && k.Rune != 0 && unicode.IsPrint(k.Rune) &&
		k.Mod&(flatte.ModCtrl|flatte.ModAlt|flatte.ModSuper) == 0
}

// treeFindKey gives the Files query its editing keys and moves only between
// matching files (in the tree, before anything is typed). Other text-field commands still go through TextField.
func (s *State) treeFindKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	switch k.Key {
	case flatte.KeyEscape:
		s.endTreeFind()
		return true
	case flatte.KeyUp, flatte.KeyDown:
		switch {
		case s.treeFind.query.Value == "": // the whole tree still shows
			s.tree.Handle(idTreeRows, k)
		case k.Key == flatte.KeyUp:
			s.moveTreeFind(-1)
		default:
			s.moveTreeFind(1)
		}
		return true
	case flatte.KeyEnter:
		if id := s.filesTree().CursorID(); id != "" {
			s.activate(id, true, fx)
			s.focus.Select(int(PaneTree))
		}
		return true
	default:
		return s.inputEvent(k, fx)
	}
}

func (s *State) endTreeFind() {
	t := &s.treeFind
	if !t.active {
		return
	}
	s.cancelFieldPaste(&t.query)
	generation := t.generation + 1
	s.treeWheel, s.treeFrac, s.treeRowPts = t.restoreWheel, t.restoreFrac, t.restoreRowPts
	s.treeFind = treeFindState{generation: generation}
}

// refreshTreeFind snapshots app-owned tree data, then matches off the loop.
// The generation check drops results for an older query or workspace tree.
func (s *State) refreshTreeFind(fx flatte.Effects[State]) {
	t := &s.treeFind
	if !t.active || t.query.Value == "" {
		return
	}
	t.generation++
	generation := t.generation
	t.pending, t.dirty = true, false
	query := t.query.Value
	snapshot := s.treeFindData // immutable until rebuildTree replaces it
	selected := ""
	if t.cursor >= 0 && t.cursor < len(t.matches) {
		selected = t.matches[t.cursor].id
	}
	if selected == "" {
		selected = t.tree.CursorID()
	}
	flatte.Latest(fx, "tree.find",
		func(ctx context.Context) ([]treeFindMatch, error) {
			return findTreeMatches(ctx, snapshot.source, snapshot.dirs, snapshot.ignored, snapshot.allowed, query)
		},
		func(s *State, result []treeFindMatch, err error) {
			t := &s.treeFind
			if err != nil || !t.active || t.generation != generation || t.query.Value != query {
				return
			}
			t.pending = false
			t.matches = result
			t.cursor = findTreeMatch(t.matches, selected)
			if t.cursor < 0 {
				t.cursor = 0
			}
			s.buildTreeFindPage()
		})
}

func (s *State) refreshTreeFindIfDue(fx flatte.Effects[State]) {
	if s.treeFind.active && s.treeFind.dirty {
		s.refreshTreeFind(fx)
	}
}

func (s *State) buildTreeFindPage() {
	t := &s.treeFind
	if !t.active {
		return
	}
	if len(t.matches) == 0 {
		t.tree = flatui.NewTree(nil)
		s.treeWheel, s.treeFrac = 0, 0
		return
	}
	t.cursor = min(max(t.cursor, 0), len(t.matches)-1)
	page := t.cursor / treeFindPageSize
	start, end := page*treeFindPageSize, min((page+1)*treeFindPageSize, len(t.matches))
	nodes := treeFindPageNodes(t.matches[start:end])
	tree := flatui.NewTree(nodes)
	tree.SetSticky(true)
	tree.SetHeight(s.treeRows)
	expandTreePaths(&tree, nodes)
	for i, row := range tree.VisibleRows() {
		if row.ID == t.matches[t.cursor].id {
			tree.SelectVisible(i)
			break
		}
	}
	t.tree = tree
	s.treeWheel, s.treeFrac = 0, 0
}

func findTreeMatches(ctx context.Context, nodes []flatui.TreeNode, dirs, ignored, allowed map[string]bool, query string) ([]treeFindMatch, error) {
	matcher := newNameMatcher(query)
	var matches []treeFindMatch
	var parents []flatui.TreeNode
	visited := 0
	var walk func([]flatui.TreeNode) error
	walk = func(nodes []flatui.TreeNode) error {
		for _, n := range nodes {
			visited++
			if visited&1023 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			if allowed != nil && !allowed[n.ID] || ignored[n.ID] {
				continue
			}
			if dirs[n.ID] {
				parents = append(parents, flatui.TreeNode{ID: n.ID, Label: n.Label})
				if err := walk(n.Children); err != nil {
					return err
				}
				parents = parents[:len(parents)-1]
				continue
			}
			if strings.HasSuffix(n.ID, placeholderSuffix) {
				continue
			}
			if _, _, ok := matcher.find(n.Label); ok {
				matches = append(matches, treeFindMatch{id: n.ID, label: n.Label, parents: slices.Clone(parents)})
			}
		}
		return nil
	}
	if err := walk(nodes); err != nil {
		return nil, err
	}
	return matches, ctx.Err()
}

func treeFindPageNodes(matches []treeFindMatch) []flatui.TreeNode {
	root := &treeFindBranch{byID: map[string]*treeFindBranch{}}
	keep := make(map[string]bool, len(matches))
	for _, match := range matches {
		parent := root
		for _, part := range match.parents {
			parent = parent.child(part.ID, part.Label)
		}
		parent.child(match.id, match.label)
		keep[match.id] = true
	}
	return pruneTreeNodes(root.nodes(), keep, nil)
}

func (b *treeFindBranch) child(id, label string) *treeFindBranch {
	if child := b.byID[id]; child != nil {
		return child
	}
	child := &treeFindBranch{node: flatui.TreeNode{ID: id, Label: label}, byID: map[string]*treeFindBranch{}}
	b.byID[id] = child
	b.children = append(b.children, child)
	return child
}

func (b *treeFindBranch) nodes() []flatui.TreeNode {
	nodes := make([]flatui.TreeNode, 0, len(b.children))
	for _, child := range b.children {
		n := child.node
		n.Children = child.nodes()
		nodes = append(nodes, n)
	}
	return nodes
}

func expandTreePaths(tree *flatui.Tree, nodes []flatui.TreeNode) {
	for _, n := range nodes {
		if len(n.Children) > 0 {
			tree.Toggle(n.ID)
			expandTreePaths(tree, n.Children)
		}
	}
}

func findTreeMatch(matches []treeFindMatch, id string) int {
	return slices.IndexFunc(matches, func(match treeFindMatch) bool { return match.id == id })
}

func (s *State) moveTreeFind(dir int) {
	t := &s.treeFind
	if t.pending || len(t.matches) == 0 {
		return
	}
	t.cursor = min(max(t.cursor+dir, 0), len(t.matches)-1)
	s.buildTreeFindPage()
}

func (s *State) advanceTreeFindPage(dir int) {
	t := &s.treeFind
	if t.pending || len(t.matches) == 0 {
		return
	}
	page := t.cursor / treeFindPageSize
	page = min(max(page+dir, 0), (len(t.matches)-1)/treeFindPageSize)
	t.cursor = page * treeFindPageSize
	s.buildTreeFindPage()
}

// pruneTreeNodes keeps IDs in keep and their leading folders. When allowed
// is set, it intersects that view with an existing tree narrowing.
func pruneTreeNodes(nodes []flatui.TreeNode, keep, allowed map[string]bool) []flatui.TreeNode {
	var out []flatui.TreeNode
	for _, n := range nodes {
		if allowed != nil && !allowed[n.ID] {
			continue
		}
		children := pruneTreeNodes(n.Children, keep, allowed)
		if keep[n.ID] || len(children) > 0 {
			n.Children = children
			out = append(out, n)
		}
	}
	return out
}

func treeFindRange(name, query string) (from, to int, ok bool) {
	return newNameMatcher(query).find(name)
}

type nameMatcher []rune

func newNameMatcher(query string) nameMatcher {
	folded := []rune(query)
	for i := range folded {
		folded[i] = unicode.ToLower(folded[i])
	}
	return nameMatcher(folded)
}

func (m nameMatcher) find(name string) (from, to int, ok bool) {
	if len(m) == 0 || len(m) > len(name) {
		return 0, 0, false
	}
	for byteAt, runeAt := 0, 0; byteAt < len(name); runeAt++ {
		matched, next := true, byteAt
		for _, want := range m {
			if next >= len(name) {
				matched = false
				break
			}
			r, size := utf8.DecodeRuneInString(name[next:])
			if unicode.ToLower(r) != want {
				matched = false
				break
			}
			next += size
		}
		if matched {
			return runeAt, runeAt + len(m), true
		}
		_, size := utf8.DecodeRuneInString(name[byteAt:])
		byteAt += size
	}
	return 0, 0, false
}

func treeFindRuns(name string, from, to int) []layout.Run {
	runes := []rune(name)
	return []layout.Run{
		{Text: string(runes[:from])},
		{Text: string(runes[from:to]), Style: matchStyle()},
		{Text: string(runes[to:])},
	}
}

func (s *State) treeFindField(g bool) layout.Node {
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	field := s.treeFind.query.Layout(idTreeFindQuery, s.focused() == PaneTree)
	field.Placeholder, field.W, field.H = "Filter files", layout.Grow(1), h
	count := formatTreeFindCount(len(s.treeFind.matches))
	if s.treeFind.query.Value == "" {
		count = ""
	} else if s.treeFind.pending {
		count = "Searching…"
	}
	return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: h, Gap: 1, PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		field,
		layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1}, Text: count, Style: layout.TextStyle{Role: layout.TextMeta}, Truncate: true},
	}}
}

func formatTreeFindCount(count int) string {
	return strconv.Itoa(count) + " " + pluralWord(count, "match", "matches")
}

func (s *State) mouseTreeFind(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if !s.treeFind.active || m.Target != idTreeFindQuery {
		return false
	}
	if m.Button == flatte.MouseLeft {
		s.focus.Select(int(PaneTree))
		s.inputEvent(m, fx)
	}
	return true
}
