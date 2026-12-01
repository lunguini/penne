package app

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
)

// An agent selected in the Agents pane is followed in Files: the files it
// changed are marked there in every folder (those another agent changed
// too, with a warning), and Files and Changed Files can be narrowed to
// them. Selecting never re-roots the tree: the window keeps its folders.

// Layout IDs of the narrowing in Files.
const (
	idTreeNarrow  = "tree.narrow"  // the header's toggle: only the selected agent's files
	idTreeShowAll = "tree.showall" // the note's way back
)

// selectedSession is the session selected in Agents, or nil.
func (s *State) selectedSession() *agent.Session {
	if s.agents.selected == "" {
		return nil
	}
	return s.agents.sessions[s.agents.selected]
}

// selectAgent selects session id ("": none). The narrowing follows it.
func (s *State) selectAgent(id string) {
	if s.agents.selected == id {
		return
	}
	s.agents.selected = id
	if s.agents.narrow {
		if id == "" {
			s.agents.narrow = false
		}
		s.narrowTree()
	}
}

// setNarrow shows only the selected agent's files in Files, or all again.
func (s *State) setNarrow(on bool) {
	if s.selectedSession() == nil {
		on = false
	}
	if s.agents.narrow == on {
		return
	}
	s.agents.narrow = on
	s.narrowTree()
}

// narrowTree lists the tree again for the narrowing, unfolding the folders
// that lead to the agent's files.
func (s *State) narrowTree() {
	s.refreshTouches()
	s.rebuildTree()
	if !s.narrowed() {
		return
	}
	marks := s.touchMarks()
	var dirs []string
	for id := range marks.mine {
		if s.dirs[id] {
			dirs = append(dirs, id)
		}
	}
	slices.SortFunc(dirs, func(a, b string) int { return len(a) - len(b) }) // outer folders first
	for _, id := range dirs {
		s.expand(id)
	}
}

// followTouches keeps the marks and a narrowed tree in step with the
// selected agent's files.
func (s *State) followTouches() {
	if s.agents.selected != "" && s.selectedSession() == nil {
		s.selectAgent("") // forgotten, or gone with its folder
	}
	key := s.agents.touched.key
	s.refreshTouches()
	if s.narrowed() && s.agents.touched.key != key {
		s.narrowTree()
	}
}

// narrowed reports Files showing only the selected agent's files.
func (s *State) narrowed() bool { return s.agents.narrow && s.selectedSession() != nil }

// narrowNodes keeps of nodes those the selected agent's files are, or
// lead to.
func (s *State) narrowNodes(nodes []flatui.TreeNode) []flatui.TreeNode {
	if !s.narrowed() {
		return nodes
	}
	mine := s.touchMarks().mine
	var prune func([]flatui.TreeNode) []flatui.TreeNode
	prune = func(ns []flatui.TreeNode) []flatui.TreeNode {
		var out []flatui.TreeNode
		for _, n := range ns {
			if mine[n.ID] {
				n.Children = prune(n.Children)
				out = append(out, n)
			}
		}
		return out
	}
	return prune(nodes)
}

// touches is what the agents' changed files are to the tree, by tree ID:
// the selected agent's files and the folders holding them (mine), and of
// those files the ones other agents changed too, with who did (overlap).
type touches struct {
	key     string
	kind    agent.Kind
	mine    map[string]bool
	overlap map[string][]string
}

// touchMarks is the tree's touches as last read (refreshTouches).
func (s *State) touchMarks() touches {
	if s.selectedSession() == nil {
		return touches{}
	}
	return s.agents.touched
}

// refreshTouches reads the tree's touches again when a session's files,
// the selection or the folders changed since: after each event and each
// agent report, so the view only reads them.
func (s *State) refreshTouches() {
	sel := s.selectedSession()
	if sel == nil {
		s.agents.touched = touches{}
		return
	}
	var key strings.Builder
	key.WriteString(sel.ID + "\x00" + s.root)
	for _, f := range s.folders {
		key.WriteString("\x00" + f.path)
	}
	for _, sess := range s.agents.sessions {
		key.WriteString("\x00" + sess.ID + ":" + strconv.Itoa(len(sess.Files)))
	}
	if s.agents.touched.key == key.String() {
		return
	}
	t := touches{key: key.String(), kind: sel.Agent, mine: map[string]bool{}, overlap: map[string][]string{}}
	files := map[string]bool{}
	for _, f := range sel.Files {
		id := s.treeIDOf(f)
		files[id] = true
		for p := id; p != ""; p = s.treeParent(p) {
			t.mine[p] = true
		}
	}
	for _, sess := range s.agents.sessions.Ordered() {
		if sess.ID == sel.ID {
			continue
		}
		for _, f := range sess.Files {
			if id := s.treeIDOf(f); files[id] && !slices.Contains(t.overlap[id], sess.Title()) {
				t.overlap[id] = append(t.overlap[id], sess.Title())
			}
		}
	}
	s.agents.touched = t
}

// treeIDOf is the tree's ID of the file at path (absolute, as agents
// report it).
func (s *State) treeIDOf(path string) string {
	if !filepath.IsAbs(path) {
		return path
	}
	return nameIn(s.rootAbs(), path)
}

// treeParent is the row holding tree row id: up to its section (the
// workspace's own once folders were added), "" above the tree.
func (s *State) treeParent(id string) string {
	if filepath.IsAbs(id) {
		f := s.folderOf(id)
		if f == nil || id == f.path {
			return ""
		}
		return filepath.Dir(id)
	}
	if id == rootID {
		return ""
	}
	if p := parentID(id); p != "" {
		return p
	}
	if len(s.folders) > 0 {
		return rootID
	}
	return ""
}

// touchMark is what a tree row shows of the selected agent: its mark on
// the files it changed and on a folded folder holding some (an open one's
// rows show them), or a warning on a file another agent changed too. A
// window draws it in the row's icon's place, a terminal after the name.
func (s *State) touchMark(row flatui.TreeRow, marks touches) []layout.Node {
	if !marks.mine[row.ID] || row.Expanded {
		return nil
	}
	if others := marks.overlap[row.ID]; len(others) > 0 {
		return []layout.Node{layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(16), Tooltip: "Changed by " + quoteTitle(s.selectedSession()) + " and by " + strings.Join(others, ", ")},
			Name: layout.IconWarning, Text: "⚠", Style: layout.TextStyle{Color: layout.ColorWarning}}}
	}
	m := agentMarks[marks.kind]
	return []layout.Node{layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(16), Tooltip: "Changed by " + quoteTitle(s.selectedSession())}, Name: m.icon, Text: m.glyph, Style: subtle}}
}

// narrowAction is Files' header toggle for the selected agent (nil while
// none is selected).
func (s *State) narrowAction() layout.Node {
	sel := s.selectedSession()
	if sel == nil {
		return nil
	}
	m := agentMarks[sel.Agent]
	a := kit.Action{ID: idTreeNarrow, Icon: m.icon, Glyph: m.glyph, Tooltip: "Show only the files " + quoteTitle(sel) + " changed"}
	if s.agents.narrow {
		a.Tooltip, a.Color = "Show all files", layout.ColorPrimary
	}
	return a.Layout()
}

// narrowNote heads a narrowed tree: whose files it shows, and the way back.
func (s *State) narrowNote() layout.Node {
	sel := s.selectedSession()
	// The name in full, wrapping over the pane's width; the way back
	// under it, where a long name cannot push it out.
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1, PadBottom: 1}, Children: []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: "Changed by " + quoteTitle(sel), Style: subtle, Wrap: true},
		linkRow(idTreeShowAll, "Show All", "Show every file again"),
	}}
}

// quoteTitle is how a session is named in a sentence.
func quoteTitle(sess *agent.Session) string {
	if t := sess.Title(); t != "" {
		return "“" + t + "”"
	}
	return agent.AdapterOf(sess.Agent).Name
}

// placeName names a working tree an agent works in as Files does: its
// folder's section (with the way down to a repository inside it), else
// its own folder's name.
func (s *State) placeName(top string) string {
	if realPath(top) == realPath(s.rootAbs()) {
		return baseName(s.rootAbs())
	}
	id := s.treeIDOf(realPath(top))
	var section, rest string
	switch {
	case filepath.IsAbs(id):
		f := s.folderOf(id)
		if f == nil {
			return filepath.Base(top)
		}
		section, rest = f.name, strings.TrimPrefix(strings.TrimPrefix(id, f.path), "/")
	default:
		section, rest = baseName(s.rootAbs()), id
	}
	if rest == "" || rest == rootID {
		return section
	}
	return section + "/" + rest
}
