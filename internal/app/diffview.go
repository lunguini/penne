package app

import (
	"cmp"
	"context"
	"errors"
	"image/color"
	"io/fs"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/anchor"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/codestyle"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// A diff tab shows a file's changes since a revision — its last commit
// (HEAD), or where an agent session's branch began — on the left, and the
// working copy on the right: the editor's buffer when it has unsaved edits
// (the bar says so) or the text the disk has, else the file on disk. A
// clean buffer behind the disk never hides what is there (diffSource).
const diffPrefix = "\x00diff:"

// diffContext is how many unchanged lines show around each change.
const diffContext = 3

// sideBySideMin is the narrowest view (cells) shown side by side.
const sideBySideMin = 90

// Layout IDs of the diff bar's controls.
const (
	idDiffBar            = "diff.bar"
	idDiffPrev           = "diff.prev"
	idDiffNext           = "diff.next"
	idDiffMode           = "diff.mode"
	idDiffText           = "diff.text"
	idDiffAll            = "diff.all"
	idDiffHideFormatting = "diff.hideFormatting"
	idDiffSymbols        = "diff.symbols"
	idDiffOverflow       = "diff.overflow"
	idDiffOverflowPanel  = "diff.overflow.panel"
)

// diffKey names a diff: its file (root-relative, or absolute outside the
// workspace) and, unless HEAD, the revision it compares against.
func diffKey(path, rev string) string {
	if rev == "HEAD" {
		return path
	}
	return path + "\x00" + rev
}

// splitDiffKey is a diff's file and revision.
func splitDiffKey(key string) (path, rev string) {
	path, rev, ok := strings.Cut(key, "\x00")
	if !ok {
		rev = "HEAD"
	}
	return path, rev
}

func diffTab(key string) string { return diffPrefix + key }

// diffOf is the key of the diff a tab shows.
func diffOf(tab string) (string, bool) { return strings.CutPrefix(tab, diffPrefix) }

// isPage reports a tab that is no file (Settings, a diff).
func isPage(path string) bool { return strings.HasPrefix(path, "\x00") }

// pageOf is the page a tab named prefix+key shows, from m (nil for another
// tab, or a page m no longer has): a diff, changes, history or merge tab.
func pageOf[T any](m map[string]*T, prefix, tab string) *T {
	if key, ok := strings.CutPrefix(tab, prefix); ok {
		return m[key]
	}
	return nil
}

// closedPage is the key of a page tab (prefix+key) that no pane has any
// more, its page to forget.
func (s *State) closedPage(prefix, tab string) (string, bool) {
	key, ok := strings.CutPrefix(tab, prefix)
	return key, ok && !s.tabbed(tab)
}

// diffView is one file's diff tab.
type diffView struct {
	treeGone    bool   // the worktree it is in was removed (trees.go): nothing to judge
	left        int    // first visible column of its lines
	path        string // the file, relative to the root (absolute outside it)
	rev         string // the revision compared against
	loading     bool
	err         error
	base        vcs.Base
	style       codestyle.Style   // what the project says of the file (diffTabs)
	unsure      string            // why its changes may not all be the session's ("": they are; baseline.go)
	later       bool              // the file also changed outside the session's edits, not through git (othersText)
	kept        uint64            // the version Reject left the open buffer at
	committed   bool              // HEAD has some of a session's changes (sessionCommitted)
	disk        []string          // the last read of the file on disk (nil: deleted)
	diskEndings workspace.Endings // and how its lines end
	diskVer     workspace.Version // and its version, for the disk watch
	diskSeen    workspace.Version // the open buffer's version when that read began (zero: none)
	diskLook    bool              // a look at the disk is under way
	gone        bool              // the file is not on disk
	origin      vcs.Origin
	// Of two files compared, the left one's: the buffer with unsaved edits
	// it was read from (nil: the disk) and its version, then the disk's.
	leftFrom *openFile
	leftVer  uint64
	leftDisk workspace.Version
	leftLook bool
	// colors are HEAD's (0) and the disk side's (1, used while no buffer
	// has the file), chunked and colored near the view as the editor does.
	colors   [2]*syntax.Colors
	coloring [2]bool

	// The comparison, recomputed when its source changes.
	work     []string // the right side's lines
	ops      []diff.Op
	endings  string    // how the working side's line endings differ from the base's ("" when they do not)
	from     *openFile // the buffer work came from; nil: disk
	ver      uint64    // and its version then
	keys     []string  // its changes' keys (hunkKey), in order
	under    []string  // a review's: those of the text on disk under the buffer's unsaved text (underKeys)
	computed bool
	pending  *diffRequest
	pairs    map[int]int       // removed line → the added line in its place (word marks)
	rpairs   map[int]int       // and back
	cols     [2]editor.Columns // its sides' long lines' columns (editor.Columns)

	semantic             *semdiff.Result
	configChanges        []configChange
	configOK             bool
	semanticLang         string
	semanticGen          uint64
	removed              int
	added                int
	semanticSummary      string
	formatCount          int
	opsVersion           uint64
	resultVersion        uint64
	rows                 [2][]diff.Row // unified, side by side
	rowsKey              [2]diffRowsCacheKey
	rowsCached           [2]bool
	foldVersion          uint64
	semanticOpen         map[int]bool
	hideFormatting       bool
	symbols              symbolPicker
	diffOverflow         bool
	overflowCursor       int
	openSymbolsWhenReady bool
	hoverNote            int
	noteHovered          bool

	// pickA and pickB are a staging diff's lines picked to stage or
	// unstage, or an agent review's changes picked (stagediff.go), by line
	// on each side.
	pickA, pickB map[int]bool

	// The current change (diffstep.go).
	at      int    // which of its changes, counted from 1 (0: none yet)
	atKey   string // that change's key
	edge    int    // the step past the last (1) or first (-1) change that named the next file
	land    int    // once compared, go to its first change (1) or its last (-1)
	ahead   bool   // it stands where that one was: a step on lands on it
	stepped bool   // what is picked is what a step picked, not the user

	// review is the agent session whose changes the diff reviews ("":
	// none), opened from its changes list (agentreview.go).
	review string

	open map[int]bool // folds opened, by their first line on the HEAD side
	all  bool         // every line shows (no folds)
	// part is the lines the diff is shown for, on each side, those of a
	// history of some lines (nil: the whole file).
	part *[2]lineRun

	pos float64 // the first visible row, fractional when scrolled smoothly

	jump *diffJump // a line to show once compared

	next *string // the key of a change to review once compared (reviewwalk.go)

	// A review's comments (comments.go).
	texts   [2]*anchor.Text // its sides, read to find the comments in
	remarks []remark        // the comments on it, where they are in it
	chosen  *chosenLines    // the lines picked to comment on or send
	remark  string          // the comment stepped to ("": none)
	landing *commentLanding // a comment to show once compared
	noted   uint64          // changes with remarks and what they say

	needles []diffNeedle   // what there is to look at, by the page's order (reviewneedles.go)
	needle  *needleLanding // one to show once compared
}

// shownDiff is the diff the editor shows, or nil.
func (s *State) shownDiff() *diffView {
	return pageOf(s.diffs, diffPrefix, s.currentPath())
}

// showChanges opens the diff of the file in the editor (or, from the
// files pane, the selected file); on a diff, it goes back to the file.
func (s *State) showChanges(fx flatte.Effects[State]) {
	if key, ok := diffOf(s.currentFile().path); ok {
		p, _ := splitDiffKey(key)
		s.openTab(p, true, fx)
		return
	}
	path := ""
	switch {
	case s.focused() == PaneTree:
		if row, ok := s.cursorRow(); ok && !s.dirs[row.ID] && !strings.HasSuffix(row.ID, placeholderSuffix) {
			path = row.ID
		}
	case s.currentFile().ready():
		path = s.currentFile().path
	}
	if path == "" {
		s.notice = "Open a file to see its changes"
		return
	}
	s.openDiff(path, "HEAD", false, fx)
}

// openDiff shows path's diff against rev in its tab, loading rev's version
// first: when the tab is new or failed, or fresh asks (the disk side may
// have changed under it).
func (s *State) openDiff(path, rev string, fresh bool, fx flatte.Effects[State]) {
	s.openDiffTab(path, rev, fresh, true, fx)
}

// openDiffTab is openDiff in a tab that stays (keep) or a preview's.
func (s *State) openDiffTab(path, rev string, fresh, keep bool, fx flatte.Effects[State]) {
	key := diffKey(path, rev)
	if dv, ok := s.diffs[key]; !ok || dv.err != nil || fresh && !dv.loading {
		s.loadDiff(path, rev, fx)
	}
	s.openTab(diffTab(key), keep, fx)
}

// diffLoad is what a diff tab reads off the loop.
type diffLoad struct {
	diffSide
	committed bool
	baseColor *syntax.Colors
	disk      diffDisk
	origin    vcs.Origin
	style     codestyle.Style
}

type diffDisk struct {
	lines   []string
	gone    bool
	colors  *syntax.Colors
	endings workspace.Endings
	ver     workspace.Version
}

func readDiffDisk(root, path, lang string) (diffDisk, error) {
	f, err := readIn(root, path)
	switch {
	case err == nil:
		return diffDisk{lines: f.Lines, colors: firstColors(path, f.Lines, lang), endings: f.Endings, ver: f.Version}, nil
	case errors.Is(err, fs.ErrNotExist):
		return diffDisk{gone: true, ver: workspace.Version{Gone: true}}, nil
	default:
		return diffDisk{}, err
	}
}

// baseReader is the read, off the loop, of path at rev as a diff's left
// side.
func (s *State) baseReader(path, rev string) func(context.Context) (diffSide, error) {
	root, store := s.root, s.localStore()
	old := s.renamedFrom(path, rev)
	was, _, _ := namesOf(rev)
	_, rev, _ = branchRevOf(rev)
	id, fallback, session := sessionOf(rev)
	var firstTool time.Time
	var files []string
	sess := s.agents.sessions[id]
	if sess != nil {
		firstTool, files = sess.FirstTool, sess.Files // it only grows: what is there stays
	}
	readLeft := s.readLeft(rev)
	clip, held := s.clipOf(rev)
	return func(ctx context.Context) (diffSide, error) {
		var base vcs.Base
		var err error
		from, _, pair := revPair(rev)
		_, _, twoFiles := filesOf(rev)
		file := onDisk(root, cmp.Or(was, old, path)) // as rev calls it
		switch {
		case session && old != "":
			return renamedBase(ctx, store, root, path, old, id, fallback, firstTool, toolChanged(root, path, files) || toolChanged(root, old, files))
		case session && sess != nil && !toolChanged(root, path, files):
			return moreBase(ctx, store, root, path, id, fallback, firstTool)
		case session:
			return sessionBase(ctx, store, root, path, id, fallback, firstTool)
		case rev == diskRev:
			base, err = diskBase(root, path)
		case twoFiles:
			return readLeft()
		case strings.HasPrefix(rev, clipRevPrefix):
			if !held {
				return diffSide{}, goneRevision("What was compared")
			}
			base = clip.base(rev)
		case strings.HasPrefix(rev, localRevPrefix):
			base, err = localBase(store, path, rev)
		case pair:
			base, err = vcs.Show(ctx, file, from)
		default:
			base, err = vcs.Show(ctx, file, rev)
		}
		return diffSide{base: base, later: penneWrote(store, nameIn(root, onDisk(root, path)))}, err
	}
}

func (s *State) loadDiff(path, rev string, fx flatte.Effects[State]) {
	key := diffKey(path, rev)
	s.cancelDiffWork(key, fx)
	dv := &diffView{path: path, rev: rev, loading: true, treeGone: s.removedUnder(path) != ""}
	if old := s.diffs[key]; old != nil {
		dv.review = old.review // read again, still the session's review
	}
	s.diffs[key] = dv
	dv.leftFrom, dv.leftVer = s.leftFile(rev)
	dv.diskSeen = s.bufferVersion(path)
	root := s.root
	lang, _ := s.languageFor(path)
	readBase := s.baseReader(path, rev)
	flatte.Latest(fx, "diff.load:"+key,
		func(ctx context.Context) (diffLoad, error) {
			var l diffLoad
			file := onDisk(root, path)
			side, err := readBase(ctx)
			if err == nil && side.base.New {
				err = checkRevision(ctx, file, gitRev(rev))
			}
			if err != nil {
				return l, err
			}
			l.diffSide, l.committed, l.origin = side, sessionCommitted(ctx, root, path, rev, side.base), originIn(ctx, root, path)
			if _, gone, ok := filesOf(rev); ok && gone {
				l.disk = diffDisk{gone: true}
			} else if _, to, pair := revPair(rev); pair { // the right side is a revision too: what is staged, a commit
				_, now, _ := namesOf(rev)
				l.disk, err = revSide(ctx, onDisk(root, cmp.Or(now, path)), path, lang, to)
			} else {
				l.disk, err = readDiffDisk(root, path, lang)
			}
			if err != nil {
				return l, err
			}
			l.baseColor, l.style = firstColors(path, l.base.Lines, lang), codestyle.NewReader().For(file)
			return l, nil
		},
		func(s *State, l diffLoad, err error) {
			if s.root != root || s.diffs[key] != dv {
				return // the workspace changed, or the view was reopened
			}
			if current, _ := s.languageFor(path); current != lang {
				l.baseColor = colorsFor(path, buffer.New(l.base.Lines), current)
				l.disk.colors = colorsFor(path, buffer.New(l.disk.lines), current)
			}
			dv.loading, dv.err = false, err
			if err != nil || l.disk.gone {
				s.lookAtTrees(fx) // the worktree it is in may be gone
			}
			dv.style = l.style
			dv.base, dv.unsure, dv.later, dv.committed = l.base, l.unsure, l.later, l.committed
			dv.disk, dv.gone, dv.origin, dv.leftDisk = l.disk.lines, l.disk.gone, l.origin, l.ver
			dv.diskEndings, dv.diskVer = l.disk.endings, l.disk.ver
			dv.colors = [2]*syntax.Colors{l.baseColor, l.disk.colors}
			if s.skipGoneDiff(dv, fx) {
				return
			}
			s.refreshDiffs(fx)
			s.colorizeDiff(fx)
		})
}

// diffTabs is the tab stops dv's lines are drawn at.
func (s *State) diffTabs(dv *diffView) editor.Tabs { return s.tabsAt(dv.path, dv.style) }

func (s *State) reloadDiffDisk(key string, dv *diffView, lang string, fx flatte.Effects[State]) {
	root, path, version, seen := s.root, dv.path, dv.opsVersion, s.bufferVersion(dv.path)
	readBase := s.baseReader(path, dv.rev)
	_, _, session := sessionOf(dv.rev)
	session = session || dv.reviewing()
	var side diffSide
	asked := false
	flatte.Go(fx, "diff.disk",
		func(ctx context.Context) (diffDisk, error) {
			if session { // what is there now may be someone else's
				var err error
				side, err = readBase(ctx)
				asked = err == nil
			}
			return readDiffDisk(root, path, lang)
		},
		func(s *State, disk diffDisk, err error) {
			if s.root != root || s.diffs[key] != dv || dv.opsVersion != version {
				return
			}
			if current, _ := s.languageFor(path); current != lang {
				disk.colors = colorsFor(path, buffer.New(disk.lines), current)
			}
			dv.disk, dv.gone, dv.err = disk.lines, disk.gone, err
			if disk.gone {
				s.lookAtTrees(fx)
			}
			if asked && baseKnown(side.unsure) == baseKnown(dv.unsure) {
				dv.unsure, dv.later = side.unsure, side.later
			}
			dv.colors[1], dv.coloring[1] = disk.colors, false
			if dv.from == nil || dv.reviewing() && (dv.under != nil || dv.from.doc.Dirty()) {
				dv.computed = false
			}
			dv.diskEndings, dv.diskVer, dv.diskSeen = disk.endings, disk.ver, seen
			s.refreshDiffs(fx)
			s.colorizeDiff(fx)
		})
}

// checkDiffDisks looks again at the disk side of the diffs, and reads it
// again when it changed: an agent may still be writing it, whether or not
// a buffer has the file too.
func (s *State) checkDiffDisks(fx flatte.Effects[State]) {
	s.lookAtTrees(fx)
	s.lookAtReviews(fx)
	s.lookAtLefts(fx)
	root := s.root
	for key, dv := range s.diffs {
		if _, _, pair := revPair(dv.rev); pair || dv.loading || dv.diskLook || !dv.diskVer.Known() {
			continue
		}
		dv.diskLook = true
		file, was := onDisk(root, dv.path), dv.diskVer
		flatte.Go(fx, "diff.look:"+key,
			func(context.Context) (workspace.Version, error) { return workspace.Current(file, was) },
			func(s *State, now workspace.Version, err error) {
				dv.diskLook = false
				if err != nil || s.root != root || s.diffs[key] != dv || dv.loading || dv.diskVer != was || now.Same(was) {
					return
				}
				lang, _ := s.languageFor(dv.path)
				s.reloadDiffDisk(key, dv, lang, fx)
			})
	}
}

// reloadDiffBases reads afresh the base of the diffs against HEAD, and what
// is known of those reviewing a session, in the repository at top, which moved (a commit, a checkout made outside
// Penne). A diff keeps its place.
func (s *State) reloadDiffBases(top string, fx flatte.Effects[State]) {
	s.reloadBases(func(dv *diffView) bool {
		_, _, session := sessionOf(dv.rev)
		return (session || dv.rev == "HEAD") && inTree(onDisk(s.root, dv.path), top)
	}, fx)
}

// reloadBases reads afresh the base of the diffs that of picks, and what is
// known of those reviewing a session.
func (s *State) reloadBases(of func(*diffView) bool, fx flatte.Effects[State]) {
	root := s.root
	for key, dv := range s.diffs {
		if dv.loading || !of(dv) {
			continue
		}
		path, rev := dv.path, dv.rev
		lang, _ := s.languageFor(path)
		type read struct {
			diffSide
			committed bool
			colors    *syntax.Colors
		}
		readBase := s.baseReader(path, dv.rev)
		dv.leftFrom, dv.leftVer = s.leftFile(rev)
		flatte.Latest(fx, "diff.base:"+key,
			func(ctx context.Context) (read, error) {
				side, err := readBase(ctx)
				if err != nil {
					return read{}, err
				}
				return read{side, sessionCommitted(ctx, root, path, rev, side.base), firstColors(path, side.base.Lines, lang)}, nil
			},
			func(s *State, r read, err error) {
				if err != nil || s.root != root || s.diffs[key] != dv || dv.loading {
					return
				}
				dv.unsure, dv.later, dv.committed, dv.leftDisk = r.unsure, r.later, r.committed, r.ver
				s.noteReview(dv)
				if r.base.New == dv.base.New && slices.Equal(r.base.Lines, dv.base.Lines) && sameEndings(r.base.Endings, dv.base.Endings) {
					return
				}
				if current, _ := s.languageFor(path); current != lang {
					r.colors = colorsFor(path, buffer.New(r.base.Lines), current)
				}
				dv.base, dv.colors[0], dv.coloring[0], dv.computed = r.base, r.colors, false, false
				s.cancelDiffWork(key, fx) // a comparison under way has the old base
				s.refreshDiffs(fx)
				s.colorizeDiff(fx)
			})
	}
}

func sameEndings(a, b workspace.Endings) bool {
	return a.CRLF == b.CRLF && a.FinalNewline == b.FinalNewline && slices.Equal(a.AlternateEndings, b.AlternateEndings)
}

type diffRequest struct {
	from   *openFile
	ver    uint64
	lang   string
	cancel context.CancelFunc
}

type lineComparison struct {
	work           []string
	ops            []diff.Op
	keys           []string
	endings        string
	pairs, rpairs  map[int]int
	removed, added int
	configChanges  []configChange
	configOK       bool
	texts          [2]*anchor.Text
	under          []string
}

// textEndings is how text's lines end, as a file read's Endings.
func textEndings(text buffer.Text) workspace.Endings {
	return workspace.Endings{CRLF: text.CRLF(), FinalNewline: text.Final(), AlternateEndings: text.AlternateEndings()}
}

// endingStyle names how a text's lines end.
func endingStyle(e workspace.Endings) string {
	switch {
	case len(e.AlternateEndings) > 0:
		return "mixed line endings"
	case e.CRLF:
		return "CRLF"
	}
	return "LF"
}

// endingChange says how right's line endings differ from left's ("" when
// they do not). The lines are compared with their endings stripped, so a
// file rewritten with other endings alone shows nothing else.
func endingChange(left, right workspace.Endings) string {
	var changes []string
	if ls, rs := endingStyle(left), endingStyle(right); ls != rs {
		changes = append(changes, ls+" → "+rs)
	} else if !slices.Equal(left.AlternateEndings, right.AlternateEndings) {
		changes = append(changes, "mixed line endings changed")
	}
	switch {
	case left.FinalNewline && !right.FinalNewline:
		changes = append(changes, "final newline removed")
	case !left.FinalNewline && right.FinalNewline:
		changes = append(changes, "final newline added")
	}
	return strings.Join(changes, "; ")
}

// revSide is a file at rev, as a diff's right side: gone when rev has no
// such file (deleted there, or a deletion staged).
func revSide(ctx context.Context, file, path, lang, rev string) (diffDisk, error) {
	at, err := vcs.Show(ctx, file, rev)
	if err != nil {
		return diffDisk{}, err
	}
	if at.New {
		return diffDisk{gone: true}, nil
	}
	return diffDisk{lines: at.Lines, colors: firstColors(path, at.Lines, lang), endings: at.Endings}, nil
}

// diffSourceOf is the buffer dv's right side comes from, and its version;
// nil when it is the disk or a revision.
func (s *State) diffSourceOf(dv *diffView) (*openFile, uint64) {
	_, _, pair := revPair(dv.rev)
	if _, gone, _ := filesOf(dv.rev); pair || gone {
		return nil, 0
	}
	return s.diffSource(dv)
}

// diffSource is the buffer that is dv's working side: one with unsaved
// edits, or one that has what the disk has. A clean buffer behind the disk
// (another program wrote the file, and no tab reloads by itself) is not:
// the disk is, so a review shows what is really there.
func (s *State) diffSource(dv *diffView) (*openFile, uint64) {
	f := s.files[dv.path]
	if f == nil || !f.ready() {
		return nil, 0
	}
	if dv.rev != diskRev && !f.doc.Dirty() {
		// The disk's text is newer when the disk watch says so, or when dv
		// read another text while the buffer already was as it is.
		behind := f.disk != nil && !f.disk.ver.Same(f.ver)
		if behind || dv.diskVer.Known() && dv.diskSeen.Same(f.ver) && !dv.diskVer.Same(f.ver) {
			return nil, 0
		}
	}
	return f, f.doc.Version()
}

// bufferVersion is the disk version path's open buffer is of (zero: none
// open).
func (s *State) bufferVersion(path string) workspace.Version {
	if f := s.files[path]; f != nil && f.ready() {
		return f.ver
	}
	return workspace.Version{}
}

// refreshDiffs starts any comparison whose working side changed. A diff
// in a background tab catches up when shown.
func (s *State) refreshDiffs(fx flatte.Effects[State]) {
	for _, view := range s.visibleDiffSpecs() {
		key, ok := diffOf(view.tab)
		dv := s.diffs[key]
		if !ok || dv == nil || dv.loading || dv.err != nil {
			continue
		}
		s.followLeft(dv, fx)
		from, ver := s.diffSourceOf(dv)
		lang, _ := s.languageFor(dv.path)
		if pending := dv.pending; pending != nil {
			if from != pending.from || ver != pending.ver || lang != pending.lang {
				s.compareLines(dv, from, ver, lang, fx)
			}
		} else if !dv.computed || from != dv.from || ver != dv.ver {
			s.compareLines(dv, from, ver, lang, fx)
		} else if dv.semanticLang != lang {
			dv.resetDiffSemantic(lang)
			s.compareDiff(dv, lang, fx)
		}
		s.clampDiffAt(dv, view.sideBySide, view.height)
	}
}

func (s *State) compareLines(dv *diffView, from *openFile, ver uint64, lang string, fx flatte.Effects[State]) {
	key, root := diffKey(dv.path, dv.rev), s.root
	closed := dv.from
	if pending := dv.pending; pending != nil && pending.from != nil {
		closed = pending.from
	}
	s.cancelDiffWork(key, fx)
	ctx, cancel := context.WithCancel(fx.Ctx())
	req := &diffRequest{from: from, ver: ver, lang: lang, cancel: cancel}
	dv.pending = req
	dv.resetDiffSemantic(lang)
	dv.configChanges, dv.configOK = nil, false

	path, base, disk, review := dv.path, dv.base.Lines, dv.disk, dv.review != ""
	keysOf := markKeys(dv.rev)
	var text buffer.Text
	var workEndings workspace.Endings
	if from != nil {
		text = from.doc.Text()
		workEndings = textEndings(text)
	} else if !dv.gone {
		workEndings = dv.diskEndings
	}
	detached := from == nil && closed != nil
	unsaved, gone, diskEnds := review && from != nil && from.doc.Dirty(), dv.gone, dv.diskEndings
	var ending string
	if !dv.base.New && !dv.clip() && (from != nil || !dv.gone) {
		ending = endingChange(dv.base.Endings, workEndings)
	}

	flatte.Go(fx, "diff.lines:"+key, func(context.Context) (lineComparison, error) {
		defer cancel()
		var result lineComparison
		work := disk
		if from != nil {
			work = make([]string, 0, text.Lines())
			for i := 0; i < text.Lines(); i += 1024 {
				if err := ctx.Err(); err != nil {
					return result, err
				}
				work = text.LinesRange(work, i, i+1024)
			}
		}
		ops := diff.LinesContext(ctx, base, work)
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.work, result.ops = work, diff.Tidy(base, ops)
		result.keys = keysOf(base, work, result.ops)
		result.endings = ending
		if review {
			result.texts = [2]*anchor.Text{anchor.Read(base), anchor.Read(work)}
		}
		if unsaved {
			result.under = underKeys(ctx, keysOf, base, work, disk, workEndings, diskEnds, gone)
		}
		result.removed, result.added = diffStats(result.ops)
		result.pairs, result.rpairs = diff.Pairs(result.ops), map[int]int{}
		if isConfigPath(path) {
			result.configChanges, result.configOK = configDiff(path, base, work)
		}
		for a, b := range result.pairs {
			result.rpairs[b] = a
		}
		return result, ctx.Err()
	}, func(s *State, result lineComparison, err error) {
		if s.root != root || s.diffs[key] != dv || dv.pending != req {
			return
		}
		current, version := s.diffSourceOf(dv)
		currentLang, _ := s.languageFor(path)
		if err != nil {
			dv.pending = nil
			return
		}
		if current != from || version != ver || currentLang != lang {
			s.refreshDiffs(fx)
			return
		}
		first := !dv.computed
		dv.pending, dv.from, dv.ver, dv.computed = nil, from, ver, true
		dv.work, dv.ops, dv.keys, dv.under = result.work, result.ops, result.keys, result.under
		dv.keepCurrent()
		dv.texts, dv.chosen = result.texts, nil
		dv.endings = result.endings
		dv.removed, dv.added = result.removed, result.added
		dv.pairs, dv.rpairs = result.pairs, result.rpairs
		dv.configChanges, dv.configOK = result.configChanges, result.configOK
		dv.opsVersion++
		s.followLook(dv)
		s.placeComments(dv)
		s.placeNeedles(dv)
		if detached { // the disk may have what was saved, or not what was discarded
			s.reloadDiffDisk(key, dv, lang, fx)
		}
		for i, view := range s.diffViewSpecs(dv) {
			rows := s.diffRowsAt(dv, view.sideBySide)
			if first && i == 0 && dv.pos == 0 { // one read again keeps its place
				for row, r := range rows {
					if r.Kind != diff.Same && r.Kind != diff.Fold && r.Kind != diff.Remark {
						dv.pos = float64(max(row-diffContext, 0))
						break
					}
				}
			}
			s.clampDiffAt(dv, view.sideBySide, view.height)
		}
		if j := dv.jump; j != nil {
			dv.jump = nil
			s.jumpToDiffLine(dv, j.line, j.sideB)
		}
		s.landDiff(dv)
		s.noteReview(dv)
		s.landReview(dv, fx)
		s.landComment(dv)
		s.landNeedle(dv)
		s.compareDiff(dv, lang, fx)
		s.colorizeDiff(fx)
	})
}

func (dv *diffView) resetDiffSemantic(lang string) {
	if dv.semantic != nil {
		dv.resultVersion++
	}
	dv.semantic = nil
	dv.semanticSummary, dv.formatCount = "", 0
	dv.semanticGen++
	dv.semanticLang = lang
	dv.semanticOpen = nil
	dv.symbols = symbolPicker{}
}

func (s *State) cancelDiffWork(key string, fx flatte.Effects[State]) {
	if dv := s.diffs[key]; dv != nil && dv.pending != nil {
		dv.pending.cancel()
		dv.pending = nil
	}
	flatte.Cancel(fx, "diff.semantic:"+key)
}

// dropDiff forgets path's diff once no pane has its tab.
func (s *State) dropDiff(tab string, fx flatte.Effects[State]) {
	if key, ok := s.closedPage(diffPrefix, tab); ok {
		s.cancelDiffWork(key, fx)
		if dv := s.diffs[key]; dv != nil {
			s.endLook(dv)
		}
		delete(s.diffs, key)
		delete(s.jumps, tab)
	}
}

// sideBySide reports whether diffs show side by side: unless the user
// chose unified, when the view is wide enough.
func (s *State) sideBySide() bool { return s.sideBySideAt(s.editorBody.W) }

func (s *State) sideBySideAt(width int) bool { return !s.diffUnified && width >= sideBySideMin }

func (s *State) diffRows(dv *diffView) []diff.Row {
	return s.diffRowsAt(dv, s.sideBySide())
}

func (s *State) diffRowsAt(dv *diffView, sideBySide bool) []diff.Row {
	return s.cachedDiffRows(dv, sideBySide)
}

// firstColors chunks lines for coloring and colors the first screen, off
// the loop; the rest follows near the view (colorizeDiff).
func firstColors(path string, lines []string, lang string) *syntax.Colors {
	c := colorsFor(path, buffer.New(lines), lang)
	if c == nil {
		return nil
	}
	jobs := c.Want(0, passLines)
	c.Apply(jobs, syntax.RunJobsForLanguage(path, lang, jobs, nil))
	return c
}

// colorizeDiff colors the shown diff near its view: HEAD's side from its
// own colors, the working side from the buffer's (when open) or its own.
func (s *State) colorizeDiff(fx flatte.Effects[State]) {
	dv := s.shownDiff()
	if dv == nil || dv.loading || dv.err != nil {
		return
	}
	near := [2]int{-1, -1}
	if rows := s.diffRows(dv); len(rows) > 0 {
		mid := min(int(dv.pos)+max(s.editorRows, 1)/2, len(rows)-1)
		for k := mid; k >= 0 && (near[0] < 0 || near[1] < 0); k-- { // the nearest line on each side
			if near[0] < 0 && rows[k].A >= 0 {
				near[0] = rows[k].A
			}
			if near[1] < 0 && rows[k].B >= 0 {
				near[1] = rows[k].B
			}
		}
	}
	near[0], near[1] = max(near[0], 0), max(near[1], 0)
	if dv.from != nil {
		s.colorizeAt(dv.from, near[1], fx)
	}
	for side, c := range dv.colors {
		if c == nil || dv.coloring[side] || side == 1 && dv.from != nil {
			continue
		}
		c.Forget(near[side])
		jobs := c.Want(near[side], passLines)
		if len(jobs) == 0 {
			continue
		}
		dv.coloring[side] = true
		path := dv.path
		lang := c.Language()
		flatte.Go(fx, "diff.highlight",
			func(context.Context) (map[uint64][][]syntax.Span, error) {
				return syntax.RunJobsForLanguage(path, lang, jobs, nil), nil
			},
			func(s *State, res map[uint64][][]syntax.Span, _ error) {
				if dv.colors[side] != c {
					return // replaced meanwhile (its jobs are void)
				}
				dv.coloring[side] = false
				c.Apply(jobs, res)
				s.colorizeDiff(fx)
			})
	}
}

func (s *State) clampDiff(dv *diffView) {
	s.clampDiffAt(dv, s.sideBySide())
}

func (s *State) clampDiffAt(dv *diffView, sideBySide bool, visibleRows ...int) {
	visible := s.editorRows
	if len(visibleRows) > 0 {
		visible = visibleRows[0]
	}
	limit := float64(max(len(s.diffRowsAt(dv, sideBySide))-max(visible, 1), 0))
	dv.pos = clampScrollOffset(dv.pos, limit)
}

func (s *State) scrollDiff(dv *diffView, rows float64) {
	s.scrollDiffAt(dv, rows, s.sideBySide(), s.editorRows)
}

func (s *State) scrollDiffAt(dv *diffView, rows float64, sideBySide bool, visibleRows int) {
	dv.pos += rows
	s.clampDiffAt(dv, sideBySide, visibleRows)
}

// diffKey handles keys over a diff: arrows and pages scroll; F7 / ⇧F7
// and ⌥⌘] / ⌥⌘[ step between changes.
func (s *State) diffKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	dv := s.shownDiff()
	if dv == nil {
		return false
	}
	if dv.treeGone {
		return s.removedKey(s.removedUnder(dv.path), k, fx)
	}
	if s.chosenKey(dv, k) || s.diffShortcut(k, fx) {
		return true
	}
	page := float64(max(s.editorRows-1, 1))
	switch k.Key {
	case flatte.KeyUp, flatte.KeyDown:
		switch {
		case k.Mod.Contains(flatte.ModSuper) && k.Key == flatte.KeyUp:
			s.scrollDiff(dv, -dv.pos)
		case k.Mod.Contains(flatte.ModSuper):
			s.scrollDiff(dv, math.Inf(1))
		case k.Key == flatte.KeyUp:
			s.scrollDiff(dv, -1)
		default:
			s.scrollDiff(dv, 1)
		}
	case flatte.KeyCharacter:
		if k.Rune != ' ' || k.Mod != 0 || !dv.computed || !dv.picking() && !dv.reviewing() {
			return false
		}
		s.togglePick(dv)
	// Next and Previous Change are the keymap's (editorShortcut), not keys
	// of the diff's own.
	case flatte.KeyPageUp:
		s.scrollDiff(dv, -page)
	case flatte.KeyPageDown:
		s.scrollDiff(dv, page)
	case flatte.KeyHome:
		s.scrollDiff(dv, -dv.pos)
	case flatte.KeyEnd:
		s.scrollDiff(dv, math.Inf(1))
	default:
		return false
	}
	return true
}

// diffClick handles the diff bar's buttons.
func (s *State) diffClick(target string, fx flatte.Effects[State]) bool {
	dv := s.shownDiff()
	if dv == nil {
		return false
	}
	if target != idDiffOverflow {
		dv.diffOverflow = false
	}
	switch target {
	case idDiffPrev:
		s.stepChange(-1, fx)
	case idDiffNext:
		s.stepChange(1, fx)
	case idDiffMode:
		s.diffUnified = !s.diffUnified
		s.clampDiff(s.shownDiff())
	case idDiffText:
		s.toggleDiffText()
	case idDiffAll:
		dv := s.shownDiff()
		dv.all, dv.open, dv.part = !dv.all, nil, nil
		dv.foldVersion++
		s.clampDiff(dv)
	case idDiffHideFormatting:
		dv := s.shownDiff()
		dv.hideFormatting = !dv.hideFormatting
		dv.foldVersion++
		s.clampDiff(dv)
	case idDiffSymbols:
		s.openDiffSymbols(dv)
	case idDiffOverflow:
		dv.diffOverflow = !dv.diffOverflow
		dv.overflowCursor = 0
	default:
		if !s.overviewClick(target) {
			return false
		}
	}
	s.focus.Select(int(PaneEditor))
	return true
}

func (s *State) toggleDiffText() {
	s.diffText = !s.diffText
	if dv := s.shownDiff(); dv != nil {
		s.closeDiffSymbols(dv)
		s.clampDiff(dv)
	}
}

// diffStats counts a diff's removed and added lines.
func diffStats(ops []diff.Op) (del, ins int) {
	for _, op := range ops {
		switch op.Kind {
		case diff.Delete:
			del += op.A1 - op.A0
		case diff.Insert:
			ins += op.B1 - op.B0
		}
	}
	return del, ins
}

// diffBar is the strip over a diff: what it compares, how much changed,
// and its controls.
func (s *State) diffBarAt(v paneView, dv *diffView, g bool, p *theme.Palette) layout.Node {
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	actions := s.diffBarActions(dv)
	counts := 0 // they stay, whatever else has no room
	for _, r := range s.diffCounts(dv, p) {
		counts += ansi.StringWidth(r.Text)
	}
	fit := diffBarFitFor(v.diffBarWidth()-counts, g, actions)
	kids := []layout.Node{s.diffBarLabel(dv, p)}
	prev := diffBarAction{idDiffPrev, "Previous change", s.tip("Previous change", mPrevChange), "↑"}
	next := diffBarAction{idDiffNext, "Next change", s.tip("Next change", mNextChange), "↓"}
	if fit != diffBarTiny {
		kids = append(kids, diffBarIconButton(v.id(prev.id), prev.glyph, prev.tip), diffBarIconButton(v.id(next.id), next.glyph, next.tip))
	}
	switch fit {
	case diffBarText:
		for _, action := range actions {
			kids = append(kids, diffBarTextButton(v.id(action.id), action, g))
		}
	case diffBarIcons:
		for _, action := range actions {
			kids = append(kids, diffBarIconButton(v.id(action.id), action.glyph, action.tip))
		}
	case diffBarOverflow, diffBarTiny:
		kids = append(kids, kit.Action{ID: v.id(idDiffOverflow), Icon: layout.IconEllipsis, Glyph: "⋯", Tooltip: "More diff actions"}.Layout())
	}
	return layout.Row{NodeBase: layout.NodeBase{ID: v.id(idDiffBar), H: h, PadLeft: 1, PadRight: 1, Gap: 1}, Align: layout.AlignCenter, Children: kids}
}

// diffColors are a diff's line backgrounds and sign colors in a palette.
type diffColors struct {
	del, add, empty, fold color.Color
	delQuiet, addQuiet    color.Color
	moved                 color.Color
	delWord, addWord      color.Color // a changed word inside a changed line
	delSign, addSign      lipgloss.Style
	foldText              color.Color // a fold's "N unchanged lines" label
}

func diffColorsOf(p *theme.Palette) diffColors {
	d := p.Diff
	return diffColors{
		del: d.Del, add: d.Add, empty: d.Blank, fold: d.Fold,
		delQuiet: theme.Mix(p.Field, d.Del, 0.28), addQuiet: theme.Mix(p.Field, d.Add, 0.28), moved: p.InfoTint,
		delWord: d.DelWord, addWord: d.AddWord,
		delSign: fg(p.Danger), addSign: fg(p.Success),
		foldText: p.TextSecondary,
	}
}

// diffBody is the diff's visible rows as text.
func (s *State) diffBodyAt(v paneView, dv *diffView, p *theme.Palette) layout.Node {
	if dv.loading {
		return note("Loading…")
	}
	if dv.err != nil {
		return note(dv.err.Error())
	}
	if !dv.computed && dv.pending != nil {
		return note("Comparing…")
	}
	rows := s.viewDiffRows(dv)
	if len(rows) == 0 {
		if dv.endings != "" {
			return note("Only line endings changed: " + dv.endings)
		}
		return note("No changes")
	}
	n := v.rows
	if n <= 0 {
		n = maxRenderedLines
	}
	top := int(dv.pos)
	frac := dv.pos - float64(top)
	if frac > 0 {
		n++
	}
	end := min(top+n, len(rows))
	gw := max(len(strconv.Itoa(max(len(dv.base.Lines), len(dv.work)))), 3)
	d := diffRows{s: s, dv: dv, p: p, pal: codePaletteOf(p), dc: diffColorsOf(p), w: max(v.body.W, 20), gw: gw, accepted: dv.changeLines(rows[top:end], s.reviewAccepted(dv), false), fresh: dv.changeLines(rows[top:end], s.newChanges(dv), true), current: dv.currentLines(), needles: dv.needleLines()}
	side := s.sideBySideAt(v.body.W)
	out := make([]string, 0, end-top)
	for i, r := range rows[top:end] {
		switch {
		case r.Outside:
			out = append(out, d.fold(r))
		case r.Kind == diff.Note:
			out = append(out, d.note(r, top+i))
		case r.Kind == diff.Remark:
			out = append(out, d.remark(r, side))
		case r.Kind == diff.Fold || r.Kind == diff.FormattingFold:
			out = append(out, d.fold(r))
		case side:
			out = append(out, d.sideBySide(r))
		default:
			out = append(out, d.unified(r))
		}
	}
	return s.diffNode(dv, rows[top:end], out, frac)
}

// fitCells makes a rendered line exactly w cells: cut, or padded on bg
// (plain spaces without one), so columns after it line up.
func fitCells(rendered string, bg color.Color, w int) string {
	rendered = ansi.Truncate(rendered, w, "")
	pad := w - ansi.StringWidth(rendered)
	if pad <= 0 {
		return rendered
	}
	if bg == nil {
		return rendered + strings.Repeat(" ", pad)
	}
	return rendered + lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", pad))
}

// diffBodyClick opens the fold under a click at y (fractional, from the
// view's top).
func (s *State) diffBodyClick(dv *diffView, y float64) {
	rows := s.diffRows(dv)
	i := int(math.Floor(dv.pos + y))
	if i < 0 || i >= len(rows) {
		return
	}
	row := rows[i]
	switch row.Kind {
	case diff.Remark:
		s.editComment(dv.remarks[row.Mark].id)
	case diff.Note:
		if row.Outside {
			s.showWhole(dv, i)
		} else if row.HasJump {
			s.jumpToDiffLine(dv, row.JumpTo, row.JumpB)
		}
	case diff.FormattingFold:
		if dv.semanticOpen == nil {
			dv.semanticOpen = map[int]bool{}
		}
		dv.semanticOpen[row.Change] = true
		dv.foldVersion++
		s.clampDiff(dv)
	case diff.Fold:
		s.openFold(dv, row)
		s.clampDiff(dv)
	}
}

func (s *State) jumpToDiffLine(dv *diffView, line int, sideB bool) {
	dv.showLine(line, sideB)
	if i := diffRowAt(s.diffRows(dv), line, sideB); i >= 0 {
		s.navigationWatch.jump = true // Go Back returns from it, when far
		dv.pos = float64(max(i-diffContext, 0))
		s.clampDiff(dv)
	}
}

// showWhole shows the changes outside dv's part, which its row at stands
// for; the lines in view stay where they are.
func (s *State) showWhole(dv *diffView, at int) {
	rows := s.diffRows(dv)
	step, line, sideB, off := 1, -1, true, 0.0
	if at > 0 {
		step = -1
	}
	for k := at + step; k >= 0 && k < len(rows); k += step { // the part's nearest line
		if r := rows[k]; r.Kind != diff.Note && (r.A >= 0 || r.B >= 0) {
			line, sideB, off = r.B, r.B >= 0, dv.pos-float64(k)
			if !sideB {
				line = r.A
			}
			break
		}
	}
	dv.dropPart()
	if k := diffRowAt(s.diffRows(dv), line, sideB); k >= 0 {
		dv.pos = float64(k) + off
	}
	s.clampDiff(dv)
}

// dropPart has dv show the whole file.
func (dv *diffView) dropPart() {
	if dv.part != nil {
		dv.part = nil
		dv.foldVersion++
	}
}

// showLine is dropPart when line is not in dv's part.
func (dv *diffView) showLine(line int, sideB bool) {
	side := 0
	if sideB {
		side = 1
	}
	if dv.part != nil && !dv.part[side].has(line) {
		dv.dropPart()
	}
}

// diffScrollBar is the diff's scroll bar.
func (s *State) diffScrollBar(dv *diffView) layout.ScrollBar {
	return s.diffScrollBarAt(s.paneView(s.pane), dv)
}

func (s *State) diffScrollBarAt(v paneView, dv *diffView) layout.ScrollBar {
	rows := s.viewDiffRows(dv)
	return layout.ScrollBar{
		NodeBase: layout.NodeBase{ID: v.id(idEditorBar)},
		Offset:   int(dv.pos), Visible: max(v.rows, 1), Total: max(len(rows), 1),
	}
}

// diffToBar scrolls the diff to where the pointer points on its bar.
func (s *State) diffToBar(dv *diffView, m flatte.MouseEvent) {
	r, ok := s.rects[idEditorBar]
	if !ok || r.H <= 0 {
		return
	}
	if !m.HasPrecise {
		dv.pos = float64(s.diffScrollBar(dv).OffsetAt(m.Y-r.Y, r.H))
	} else {
		_, py := m.Point()
		at := (py - float64(r.Y)) / float64(r.H)
		dv.pos = math.Round(at*float64(len(s.diffRows(dv))) - float64(max(s.editorRows, 1))/2)
	}
	s.clampDiff(dv)
}
