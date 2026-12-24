package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/vcs"
)

// Choosing a branch by name: the one to review (Review Branch…), or the one
// a review compares with; or a pull request (Review Pull Request…,
// pullreview.go).

const (
	idRefPick       = "refpick.panel"
	idRefPickQuery  = "refpick.query"
	idRefPickAnchor = "refpick.anchor"
	refPickPrefix   = "refpick.row:"
	refPickRows     = 12
)

type refPicker struct {
	open  bool
	of    string // the review whose base is chosen, by its key ("": the branch to review is)
	query flatui.TextField
	refs  []string // full refs
	names []string // and as they are shown
	hits  []fuzzy.Hit

	pulls   bool // it is a pull request that is chosen
	loading bool
	err     error
	found   []vcs.PullInfo // the open ones, as names
	typed   vcs.PullRef    // the one whose number or URL is the query (a hit's Index is -1)
	listScroll
}

// openRefPick lists the project's branches: the current one first, or
// (of) the main one and the others the review of with that key can be
// compared with.
func (s *State) openRefPick(of string) {
	info := &s.branches.info
	if info.Top == "" {
		s.notice = "Not in a git repository"
		return
	}
	s.closeOverlay()
	p := refPicker{open: true, of: of}
	add := func(ref string) {
		if !slices.Contains(p.refs, ref) {
			p.refs, p.names = append(p.refs, ref), append(p.names, shortRef(ref))
		}
	}
	reviewed := ""
	if cl := s.changes[of]; cl != nil {
		reviewed = cl.branch.ref
		if a := cl.branch.asked; a != nil && a.base != "" {
			p.refs, p.names = append(p.refs, a.base), append(p.names, a.into)
		}
		for _, ref := range info.Trunk {
			add(ref)
		}
	} else if !info.Detached && info.Branch != "" {
		add(refsLocal + info.Branch)
	}
	seen := make(map[string]bool, len(info.Local)) // a repository may have thousands
	for _, ref := range p.refs {
		seen[ref] = true
	}
	list := func(prefix, name string) {
		if ref := prefix + name; !seen[ref] {
			p.refs, p.names = append(p.refs, ref), append(p.names, name)
		}
	}
	for _, b := range info.Local {
		list(refsLocal, b.Name)
	}
	for _, b := range slices.Concat(info.Remote, info.Followed) {
		list(refsRemote, b.Name)
	}
	if i := slices.Index(p.refs, reviewed); i >= 0 {
		p.refs, p.names = slices.Delete(p.refs, i, i+1), slices.Delete(p.names, i, i+1)
	}
	p.rank()
	s.refPick = p
}

func (s *State) closeRefPick() {
	s.cancelFieldPaste(&s.refPick.query)
	s.refPick = refPicker{}
}

func (p *refPicker) rank() {
	p.hits = fuzzy.Rank(p.query.Value, p.names, 0)
	if p.cursor, p.top = 0, 0; p.pulls {
		p.rankPulls()
	}
}

func (s *State) refPickKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	p := &s.refPick
	switch k.Key {
	case flatte.KeyEscape:
		s.closeRefPick()
	case flatte.KeyEnter:
		s.chooseRef(fx)
	default:
		if n, ok := listStep(k, s.popoverRows(refPickRows, 2)); ok {
			p.move(n, len(p.hits))
			p.reveal(p.cursor, s.popoverRows(refPickRows, 2))
			return
		}
		s.inputEvent(k, fx)
	}
}

func (s *State) chooseRef(fx flatte.Effects[State]) {
	p := s.refPick
	if p.cursor < 0 || p.cursor >= len(p.hits) {
		return
	}
	at := p.hits[p.cursor].Index
	s.closeRefPick()
	if p.pulls {
		pull := p.typed
		if at >= 0 && (pull.Number != p.found[at].Number || pull.URL == "") {
			pull, _ = vcs.ParsePull(cmp.Or(p.found[at].URL, strconv.Itoa(p.found[at].Number)))
		}
		s.openPullTab(pull, fx)
		return
	}
	ref := p.refs[at]
	if p.of == "" {
		s.reviewRef(ref, fx)
	} else if cl := s.changes[p.of]; cl != nil {
		s.setReviewBase(cl, ref, fx)
	}
}

func (s *State) refPickMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	p := &s.refPick
	switch {
	case p.wheel(m, len(p.hits), s.popoverRows(refPickRows, 2)):
	case m.Target == idRefPickQuery:
		s.inputEvent(m, fx)
	case m.Action != flatte.MousePress || m.Button != flatte.MouseLeft:
	case m.Target == idRefPick:
	case strings.HasPrefix(m.Target, refPickPrefix):
		if i, ok := listRowOf(m.Target, refPickPrefix); ok && i >= 0 && i < len(p.hits) {
			p.cursor = i
			s.chooseRef(fx)
		}
	default:
		s.closeRefPick()
	}
}

func (s *State) refPickPanel(frameW int, g bool, _ *theme.Palette) layout.Node {
	p := &s.refPick
	in := p.query.Layout(idRefPickQuery, true)
	in.Placeholder, in.W = "Review which branch?", layout.Grow(1)
	now := ""
	if cl := s.changes[p.of]; cl != nil {
		in.Placeholder, now = "Compare "+branchReviewName(cl.branch.id)+" with", cl.branch.got.Base
	}
	if p.pulls {
		return s.pullPickPanel(frameW, g, in)
	}
	var rows []kit.ListRow
	for i := p.top; i < min(p.top+s.popoverRows(refPickRows, 2), len(p.hits)); i++ {
		at := p.hits[i].Index
		row := kit.ListRow{ID: refPickPrefix + strconv.Itoa(i), Icon: layout.IconBranch, Title: p.names[at], Selected: i == p.cursor, Active: true}
		if strings.HasPrefix(p.refs[at], refsRemote) {
			row.TitleColor = layout.ColorSecondary
		}
		if p.refs[at] == now || p.of == "" && p.refs[at] == refsLocal+s.branches.info.Branch {
			row.Icon, row.Glyph = layout.IconCheck, "✓"
		}
		rows = append(rows, row)
	}
	return kit.Popover{ID: idRefPick, Anchor: idRefPickAnchor, Width: pickerWidth(frameW, g), Field: in, FieldIcon: layout.IconSearch,
		Rows: rows, Empty: "No matching branches"}.Layout()
}

// pullPickPanel is the picker over the open pull requests.
func (s *State) pullPickPanel(frameW int, g bool, in layout.Input) layout.Node {
	p := &s.refPick
	in.Placeholder = "Pull request number, URL or title"
	var rows []kit.ListRow
	for i := p.top; i < min(p.top+refPickRows, len(p.hits)); i++ {
		row := kit.ListRow{ID: refPickPrefix + strconv.Itoa(i), Icon: layout.IconBranch, Selected: i == p.cursor, Active: true}
		if at := p.hits[i].Index; at < 0 {
			row.Title = "Review " + pullName(p.typed.Number)
		} else {
			by := agent.PlainText(p.found[at].Author, 24)
			if p.found[at].Draft {
				by += " · draft"
			}
			row.Title, row.Trailing = p.names[at], []layout.Node{layout.Label{Text: by, Style: subtle}}
		}
		rows = append(rows, row)
	}
	return kit.Popover{ID: idRefPick, Anchor: idRefPickAnchor, Width: pickerWidth(frameW, g), Field: in, FieldIcon: layout.IconSearch,
		Rows: rows, Empty: p.noPulls()}.Layout()
}
