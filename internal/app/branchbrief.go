package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/vcs"
)

// The brief of a branch's review: what it is compared with and how it stands
// against that, what is new since the last look, and its commits in their
// authors' words, each of which narrows the page to its files. What git does
// not say is said to be unknown, and a message that says little is shown as
// it is. Its pull request is asked about only when the user presses for it:
// that is the one thing here that uses the network.

// Layout IDs of the brief's controls, each with briefMore after it.
const (
	idBriefBase    = idBrief + ".base"
	idBriefWork    = idBrief + ".work"
	idBriefNew     = idBrief + ".new"
	idBriefCommit  = idBrief + ".commit:" // and its hash
	idBriefCommits = idBrief + ".commits"
	idBriefList    = idBrief + ".list" // the commits
	idBriefPull    = idBrief + ".pull"
	idBriefPullAll = idBrief + ".pullBody"

	idReviewGroup = "changes.group" // the first divider between the page's groups

	briefCommitsMax = 5
	briefNamesMax   = 3 // how many authors, files or checks a line names
)

// pullState is a branch's pull request, as far as the user asked for it.
type pullState struct {
	loading bool
	loaded  bool
	err     error
	got     vcs.PullInfo

	whole, short docText
	cut          bool
}

// branchControls are the brief's controls, top to bottom.
func (s *State) branchControls(cl *changeList) []string {
	br := cl.branch
	ids := []string{idBriefBase}
	if !cl.loaded {
		if br.asked != nil && br.asked.failed {
			ids[0] = idBriefPull
		}
		return ids
	}
	if br.got.Current && br.got.Dirty > 0 {
		ids = append(ids, idBriefWork)
	}
	if br.news() > 0 {
		ids = append(ids, idBriefNew)
	}
	for _, c := range cl.briefCommits() {
		ids = append(ids, idBriefCommit+c.Hash)
	}
	if len(br.got.Commits) > briefCommitsMax {
		ids = append(ids, idBriefCommits)
	}
	if (br.asked != nil && !br.pull.loaded || br.asked == nil && s.canAskPull()) && !br.pull.loading {
		ids = append(ids, idBriefPull)
	}
	if br.pull.loaded && br.pull.cut {
		ids = append(ids, idBriefPullAll)
	}
	return ids
}

// briefCommits are the commits shown: the first few, the chosen one too, or
// all.
func (cl *changeList) briefCommits() []vcs.RangeCommit {
	commits := cl.branch.got.Commits
	if cl.brief.open[idBriefCommits] || len(commits) <= briefCommitsMax {
		return commits
	}
	shown := commits[:briefCommitsMax]
	if i := slices.IndexFunc(commits, func(c vcs.RangeCommit) bool { return c.Hash == cl.branch.only }); i >= briefCommitsMax {
		shown = append(slices.Clip(shown), commits[i])
	}
	return shown
}

// canAskPull reports a repository that may have pull requests: it has a
// remote.
func (s *State) canAskPull() bool { return len(s.branches.info.Remotes) > 0 }

// branchPress does what the control id is for. False: it shows more or less
// of its part.
func (s *State) branchPress(cl *changeList, id string, fx flatte.Effects[State]) bool {
	switch id {
	case idBriefBase:
		s.openRefPick(cl.key())
	case idBriefWork:
		cl.branch.work = !cl.branch.inWork
		s.loadChanges(cl, fx)
	case idBriefNew:
		s.narrowReview(cl, onlyNew)
	case idBriefPull:
		s.askPull(cl, fx)
	default:
		hash, ok := strings.CutPrefix(id, idBriefCommit)
		if ok {
			s.narrowReview(cl, hash)
		}
		return ok
	}
	return true
}

// askPull asks GitHub about the branch's pull request.
func (s *State) askPull(cl *changeList, fx flatte.Effects[State]) {
	br := cl.branch
	if br.asked != nil {
		s.fetchPull(cl, fx)
		return
	}
	br.pull = pullState{loading: true}
	ask, top, name, ref := s.deps.pullRequest, br.got.Top, s.pushedName(br.ref), br.ref
	flatte.Latest(fx, "review.pull:"+cl.key(),
		func(ctx context.Context) (vcs.PullInfo, error) { return ask(ctx, top, name) },
		func(_ *State, got vcs.PullInfo, err error) {
			if br.ref != ref {
				br.pull = pullState{}
				return
			}
			br.setPull(got, err)
		})
}

// pushedName is what the branch at ref is called on its remote.
func (s *State) pushedName(ref string) string {
	name, remote := strings.CutPrefix(ref, refsRemote)
	if !remote {
		name = shortRef(ref)
		i := slices.IndexFunc(s.branches.info.Local, func(b vcs.Branch) bool { return b.Name == name })
		if i < 0 || s.branches.info.Local[i].Upstream == "" {
			return name
		}
		name = s.branches.info.Local[i].Upstream
	}
	for _, r := range s.branches.info.Remotes {
		if rest, ok := strings.CutPrefix(name, r+"/"); ok {
			return rest
		}
	}
	return name
}

// branchSummary is a branch review's heading.
func (cl *changeList) branchSummary() string {
	n := len(cl.rows)
	if n == 0 {
		return "No changes"
	}
	if cl.branch.only != "" {
		shown := 0
		for i := range cl.rows {
			if cl.shows(i) {
				shown++
			}
		}
		return strconv.Itoa(shown) + " of " + strconv.Itoa(n) + " " + pluralWord(n, "file", "files")
	}
	return strconv.Itoa(n) + " " + pluralWord(n, "file changed", "files changed")
}

// branchNothing says why a branch review lists no file.
func (cl *changeList) branchNothing() string {
	br := cl.branch
	switch {
	case len(cl.rows) > 0: // narrowed to a commit
		if c := br.commit(br.only); c != nil && c.Merge {
			return "A merge: what it brought in is not the branch's own."
		}
		return "The branch no longer changes any file this commit did."
	case br.got.Total == 0:
		return "It has nothing that " + br.refName(br.got.Base) + " does not."
	}
	return "Its commits leave every file as it was."
}

// branchFailed is the page of a branch that could not be read.
func (s *State) branchFailed(v paneView, cl *changeList) layout.Node {
	title, hint := "Could not read "+branchReviewName(cl.branch.id), cl.err.Error()
	switch {
	case cl.branch.asked != nil && cl.branch.asked.failed:
		return emptyState("Could not open "+branchReviewName(cl.branch.id), sentence(cl.err.Error())+".", false,
			layout.Button{NodeBase: layout.NodeBase{ID: v.id(idBriefPull) + briefMore}, Label: "Try Again", Focused: cl.brief.at == idBriefPull && v.focused()})
	case errors.Is(cl.err, vcs.ErrShallow):
		title, hint = "Nothing to compare", sentence(cl.err.Error())+". git fetch --unshallow brings the rest."
	case errors.Is(cl.err, vcs.ErrNoTrunk):
		title, hint = "No main branch to compare with", "Choose the branch "+branchReviewName(cl.branch.id)+" is meant for."
	case errors.Is(cl.err, vcs.ErrUnrelated):
		title, hint = "Nothing to compare", "The two branches have no commit in common."
	}
	id := idBriefBase
	return emptyState(title, hint, false, layout.Button{NodeBase: layout.NodeBase{ID: v.id(id) + briefMore}, Label: "Compare With…", Focused: cl.brief.at == id && v.focused()})
}

// branchBrief is the brief above a branch's files.
func (s *State) branchBrief(v paneView, cl *changeList, g bool) layout.Node {
	br, at := cl.branch, cl.brief.at
	link := func(id, label, tip string) layout.Node {
		b := textAction(v.id(id)+briefMore, label, tip, layout.TextStyle{Color: layout.ColorAccent}, false)
		b.Focused = at == id && v.focused()
		return b
	}
	// A line of text and what can be done about it.
	line := func(text string, controls ...layout.Node) layout.Node {
		base := layout.NodeBase{W: layout.Grow(1)}
		if g { // a terminal's button brings its own space
			base.Gap = 1
		}
		one := layout.Row{NodeBase: base, Align: layout.AlignCenter, Children: append([]layout.Node{layout.Label{Text: text, Truncate: true}}, append(controls, layout.NewSpacer())...)}
		under := []layout.Node{layout.Label{Text: text, Wrap: true}}
		for _, c := range controls {
			under = append(under, layout.Row{Children: []layout.Node{c, layout.NewSpacer()}})
		}
		return layout.Fit{Preferred: one, Measure: layout.Row{NodeBase: layout.NodeBase{Gap: base.Gap}, Children: append([]layout.Node{layout.Label{Text: text}}, controls...)},
			Fallback: layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: under}}
	}
	base := br.refName(br.got.Base)
	about := []layout.Node{line(br.refName(br.ref)+" compared with", link(idBriefBase, base, "Compare with another branch"))}
	about = append(about, briefSpeaker(s.whoAndWhen(cl)), briefSpeaker(br.stands(base)))
	if br.asked != nil && br.asked.gone && br.got.Base == br.asked.base {
		about = append(about, briefSpeaker(base+" is gone from the remote: compared with where it was"))
	}
	if br.got.Current && br.got.Dirty > 0 {
		text, label := "What is not committed in ", "Leave Out"
		text += strconv.Itoa(br.got.Dirty) + " " + pluralWord(br.got.Dirty, "file", "files")
		if br.inWork {
			text += " is included"
		} else {
			text, label = text+" is left out", "Include"
		}
		about = append(about, line(text, link(idBriefWork, label, "")))
	}
	if n := br.news(); n > 0 {
		label := "Show Only Their Files"
		if br.only == onlyNew {
			label = "Show All Files"
		}
		about = append(about, line(strconv.Itoa(n)+" "+pluralWord(n, "change", "changes")+" since you last looked", link(idBriefNew, label, "")))
	} else if br.before != nil && br.before.Tip != br.got.Tip && cl.reviews != nil && s.notReviewed(cl, false).unread == 0 {
		about = append(about, briefSpeaker("Nothing new since you last looked"))
	}
	part := func(kids ...layout.Node) layout.Node {
		return inset(layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: kids})
	}
	parts := []layout.Node{part(about...)}

	var commits []layout.Node
	shown := cl.briefCommits()
	top, bottom, _ := s.briefSpan(idBriefList)
	win := s.windowAt(cl, len(shown), top)
	for i := range shown {
		h := br.row
		if shown[i].Hash == br.only { // with its message
			h = max(bottom-top-br.row*float64(len(shown)-1), br.row)
		}
		if !win.passes(h) {
			commits = append(append(commits, win.gap()...), s.briefCommit(v, cl, &shown[i])...)
		}
	}
	commits = append(commits, win.gap()...)
	if len(commits) > 0 {
		commits = []layout.Node{layout.Col{NodeBase: layout.NodeBase{ID: v.id(idBriefList), W: layout.Grow(1)}, Children: commits}}
	}
	if more := len(br.got.Commits) - briefCommitsMax; more > 0 {
		label := "Show " + strconv.Itoa(more) + " earlier " + pluralWord(more, "commit", "commits")
		if cl.brief.open[idBriefCommits] {
			label = "Show less"
		}
		commits = append(commits, layout.Row{Children: []layout.Node{link(idBriefCommits, label, ""), layout.NewSpacer()}})
	}
	if left := br.got.Total - len(br.got.Commits); left > 0 && (cl.brief.open[idBriefCommits]) {
		commits = append(commits, briefSpeaker(strconv.Itoa(left)+" older "+pluralWord(left, "commit is", "commits are")+" not listed"))
	}
	if len(commits) > 0 {
		parts = append(parts, part(commits...))
	}
	if pull := s.briefPull(v, cl, g, link); len(pull) > 0 {
		parts = append(parts, part(pull...))
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: v.id(idBrief), W: layout.Grow(1), Gap: 1}, Children: append(parts, layout.Rule{})}
}

// whoAndWhen says how many commits the branch has, whose, and of when.
func (s *State) whoAndWhen(cl *changeList) string {
	got := &cl.branch.got
	if got.Total == 0 {
		return "No commits of its own"
	}
	var names []string
	for _, c := range got.Commits {
		if name := agent.PlainText(c.Author, 60); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	text := strconv.Itoa(got.Total) + " " + pluralWord(got.Total, "commit", "commits")
	if len(names) > 0 {
		text += " by " + nameSome(names)
	}
	if t := ago(s.agents.clock.Sub(got.Commits[0].When)); t != "" && !s.agents.clock.IsZero() {
		text += ", the last " + t + " ago"
	}
	return text
}

// nameSome is a few names, and how many more there are.
func nameSome(names []string) string {
	if n := len(names) - briefNamesMax; n > 0 {
		return strings.Join(names[:briefNamesMax], ", ") + " and " + strconv.Itoa(n) + " more"
	}
	if n := len(names); n > 1 {
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
	return strings.Join(names, "")
}

// stands says how the branch stands against base, by its commits alone.
func (br *branchReview) stands(base string) string {
	st := br.standing
	if br.merged() && br.got.Base == br.asked.base {
		return "Merged already: compared with " + base + " as it was before"
	}
	if st == nil {
		return "Checking whether it merges…"
	}
	var text string
	switch {
	case st.Behind < 0:
		return "Git could not tell how it stands against " + base
	case st.Behind == 0:
		return "Up to date with " + base
	default:
		text = strconv.Itoa(st.Behind) + " " + pluralWord(st.Behind, "commit", "commits") + " behind " + base
	}
	switch st.Merge {
	case vcs.MergeClean:
		return text + ", merges cleanly"
	case vcs.MergeConflicts:
		return text + ", conflicts in " + nameSome(st.Conflicts)
	}
	return text + "; whether it merges is not known (git 2.38 or later can tell)"
}

// briefCommit is a commit's row; the chosen one is open, its whole message
// under it.
func (s *State) briefCommit(v paneView, cl *changeList, c *vcs.RangeCommit) []layout.Node {
	br, id := cl.branch, idBriefCommit+c.Hash
	chosen := br.only == c.Hash
	title := agent.PlainText(c.Summary, 0)
	if title == "" {
		title = "(no message)"
	}
	row := kit.ListRow{ID: v.id(id) + briefMore, Title: title, Disclosure: kit.DisclosureClosed, Bleed: true,
		Selected: chosen || cl.brief.at == id, Active: cl.brief.at == id && v.focused(), Tooltip: title}
	meta := agent.PlainText(c.Author, 24)
	if t := ago(s.agents.clock.Sub(c.When)); t != "" && !s.agents.clock.IsZero() {
		meta += " · " + t
	}
	if !chosen {
		row.Trailing = []layout.Node{layout.Label{Text: meta, Style: subtle}}
		return []layout.Node{row.Layout()}
	}
	row.Disclosure = kit.DisclosureOpen
	row.Trailing = []layout.Node{layout.Label{Text: meta + " · " + c.Short(), Style: subtle}}
	kids := []layout.Node{}
	if body := agent.PlainText(c.Body, 0); body != "" {
		kids = append(kids, briefText(body))
	}
	if n := br.undone(cl, c); n > 0 && n < len(c.Files) {
		kids = append(kids, briefSpeaker(strconv.Itoa(n)+" "+pluralWord(n, "file it changed is", "files it changed are")+" as "+pluralWord(n, "it was", "they were")+" before the branch"))
	}
	out := []layout.Node{row.Layout()}
	if len(kids) > 0 {
		out = append(out, layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 2, PadBottom: 1}, Children: kids})
	}
	return out
}

// undone is how many of c's files the branch leaves as they were.
func (br *branchReview) undone(cl *changeList, c *vcs.RangeCommit) int {
	n := len(c.Files)
	for _, r := range cl.rows {
		for _, name := range []string{r.Path, r.From} {
			if name != "" && br.files[name] {
				n--
			}
		}
	}
	return n
}

// briefPull is the branch's pull request, or the way to it.
func (s *State) briefPull(v paneView, cl *changeList, g bool, link func(id, label, tip string) layout.Node) []layout.Node {
	p := &cl.branch.pull
	row := func(n layout.Node) layout.Node {
		return layout.Row{Children: []layout.Node{n, layout.NewSpacer()}}
	}
	const tip = "Ask GitHub, through the gh command line tool"
	switch {
	case cl.branch.asked == nil && !s.canAskPull():
		return nil
	case p.loading:
		return []layout.Node{briefSpeaker("Asking GitHub…")}
	case p.err != nil:
		said := sentence(p.err.Error())
		switch missing := errors.Is(p.err, vcs.ErrNoGH) || errors.Is(p.err, vcs.ErrSignedOut); {
		case missing && cl.branch.asked != nil:
			said += " (only its title, checks and base need it)"
		case missing:
			said += " (only the pull request needs it)"
		}
		return []layout.Node{briefSpeaker(said), row(link(idBriefPull, "Try Again", tip))}
	case !p.loaded:
		return []layout.Node{row(link(idBriefPull, "Show Pull Request", tip))}
	}
	got := &p.got
	kids := []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: "#" + strconv.Itoa(got.Number) + " " + agent.PlainText(got.Title, 0), Style: strong, Wrap: true, Selectable: true},
		briefSpeaker(cl.branch.pullState()),
	}
	if got.Head != "" && got.Head != cl.branch.got.Tip && !cl.listing {
		how := "fetch, pull or push to compare the same"
		if cl.branch.asked != nil {
			how = "refresh to compare the same"
		}
		kids = append(kids, layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: "GitHub has it at " + shortRev(got.Head) + ", shown here is " + shortRev(cl.branch.got.Tip) + ": " + how, Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorWarning}, Wrap: true})
	}
	doc := p.short
	if cl.brief.open[idBriefPullAll] {
		doc = p.whole
	}
	if got.Body == "" {
		kids = append(kids, briefSpeaker("No description"))
	}
	kids = append(kids, s.docNodes(doc.doc, g, v.id(idBriefPull)+".doc:")...)
	var controls []layout.Node
	if cl.branch.asked == nil { // else the page's own Refresh asks
		controls = append(controls, link(idBriefPull, "Refresh Pull Request", tip))
	}
	if p.cut {
		label := "Show all"
		if cl.brief.open[idBriefPullAll] {
			label = "Show less"
		}
		controls = append(controls, link(idBriefPullAll, label, ""))
	}
	if len(controls) == 0 {
		return kids
	}
	return append(kids, layout.Row{NodeBase: layout.NodeBase{Gap: 2}, Children: append(controls, layout.NewSpacer())})
}

// pullState is what there is to know of the pull request besides its words.
func (br *branchReview) pullState() string {
	got := &br.pull.got
	state := map[string]string{"OPEN": "Open", "CLOSED": "Closed", "MERGED": "Merged"}[got.State]
	if state == "" {
		state = "State unknown"
	}
	if got.Draft && got.State == "OPEN" {
		state = "Draft"
	}
	if state == "Merged" || state == "Closed" {
		state += ", opened"
	}
	parts := []string{state + " by " + agent.PlainText(got.Author, 60)}
	if got.Base != "" && got.Base != strings.TrimPrefix(br.refName(br.got.Base), "origin/") {
		parts = append(parts, "for "+agent.PlainText(got.Base, 60))
	}
	var failed []string
	passed, pending := 0, 0
	for _, c := range got.Checks {
		switch c.Outcome {
		case vcs.CheckPassed:
			passed++
		case vcs.CheckFailed:
			failed = append(failed, agent.PlainText(c.Name, 60))
		case vcs.CheckPending:
			pending++
		}
	}
	if len(got.Checks) == 0 {
		parts = append(parts, "no checks")
	}
	if len(failed) > 0 {
		parts = append(parts, "failed: "+nameSome(failed))
	}
	if passed > 0 {
		parts = append(parts, strconv.Itoa(passed)+" "+pluralWord(passed, "check", "checks")+" passed")
	}
	if pending > 0 {
		parts = append(parts, strconv.Itoa(pending)+" not done")
	}
	count := func(n int, one, many string) {
		if n > 0 {
			parts = append(parts, strconv.Itoa(n)+" "+pluralWord(n, one, many))
		}
	}
	count(got.Comments, "comment", "comments")
	count(got.Reviews, "review", "reviews")
	return strings.Join(parts, " · ")
}
