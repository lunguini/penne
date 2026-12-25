// Package restore keeps what Penne looked like so it reopens as it was.
// Each workspace — a folder's own, a named set of folders, or one saved
// as a .penne-workspace file — keeps its own tabs, unsaved edits, added
// folders, terminals and where they sit, sizes, history and languages, by
// its ID in one workspaces file (store.go), and what the user wrote in
// reviews in another (written.go). Two running Penne share it
// through a lock and a merge (Checkpoint). The session file and per-root
// files of older versions are read once to migrate.
package restore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"time"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/anchor"
)

// version is the format of a workspace's state (and of the per-root files
// written before the session file); another version is not restored.
const version = 1

// Tree is how a workspace's file tree was left: the folders open in it, the
// row at the top of the view and the selected one, by their paths.
type Tree struct {
	Open     []string `json:"open,omitempty"`
	First    string   `json:"first,omitempty"`
	Selected string   `json:"selected,omitempty"`
}

// Workspace is one workspace's state as the app sees it: the shared
// session joined with the workspace's own. Paths inside the workspace are
// relative, with slash separators; others are absolute.
type Workspace struct {
	Version int    `json:"version"`
	Root    string `json:"root"`
	// Name is the workspace's ("" for a folder's own, called by its
	// folder); File the workspace file it was saved as; Settings the
	// settings it changes over the user's, a JSON object.
	Name     string          `json:"name,omitempty"`
	File     string          `json:"file,omitempty"`
	Settings json.RawMessage `json:"settings,omitempty"`

	Tabs []Tab  `json:"tabs,omitempty"` // legacy active editor pane tabs
	Path string `json:"path,omitempty"` // legacy shown file
	// Panes are every workspace pane, the active one included; Pane is active.
	Panes []Pane `json:"panes,omitempty"`
	Pane  int    `json:"pane,omitempty"`
	// Layout is the pane tree. Term leaves are read for migration.
	Layout *Split `json:"layout,omitempty"`
	// Splits is the legacy editor-only tree, kept for migration.
	Splits *Split `json:"splits,omitempty"`

	Views   map[string]View   `json:"views,omitempty"`   // where each open file was
	Unsaved map[string]string `json:"unsaved,omitempty"` // unsaved files' text
	Bases   map[string]string `json:"bases,omitempty"`   // and the SHA-256 of the file each edits

	Folders           []string `json:"folders,omitempty"`           // other folders in the file tree
	CollapsedProjects []string `json:"collapsedProjects,omitempty"` // section IDs, including "." for the workspace
	Tree              *Tree    `json:"fileTree,omitempty"`          // how the file tree was left

	// Sizes are the panes' sizes in a terminal, Window theirs in a window
	// (none: the terminal's serve both).
	Sizes
	Window                 *Sizes `json:"window,omitempty"`
	HideTree, HideSessions bool   `json:",omitempty"`
	ShowSessions           bool   `json:",omitempty"` // opened, by hand or by a first session; neither: it waits for one
	OutlineOpen            bool   `json:",omitempty"`
	ProblemsOpen           bool   `json:",omitempty"`
	// Rails are the tool buttons' groups ("left", "left.bottom", "right",
	// "right.bottom"), each its tool IDs in order; none: the tools' own.
	Rails map[string][]string `json:"rails,omitempty"`
	// Sides, from saves before Rails, are the side panes moved to the
	// other side: "left" or "right", by tool ID ("files", "agents"). Read
	// only when Rails is absent.
	Sides    map[string]string `json:"sides,omitempty"`
	TermOpen bool              `json:",omitempty"`
	Terms    []Term            `json:"terms,omitempty"`
	Term     int               `json:"term,omitempty"` // the current terminal
	// TermSplits is a legacy terminal-only tree. TermShown remains to keep
	// the selected terminal in each pane.
	TermSplits *Split `json:"termSplits,omitempty"`
	TermShown  []int  `json:"termShown,omitempty"`

	Recent []string `json:"recent,omitempty"`
	// Closed are the files' tabs closed, the last one last.
	Closed []ClosedTab `json:"closed,omitempty"`
	// Launched is what the launcher ran or opened besides files (its
	// entries' keys), most recent first, repeats kept: how often counts.
	Launched []string `json:"launched,omitempty"`
	// Accepted is the completion suggestions chosen (their labels), by
	// language, most recent first, repeats kept: how often counts.
	Accepted map[string][]string `json:"accepted,omitempty"`

	Languages map[string]string `json:"languages,omitempty"` // explicit language choices by file path
	Indents   map[string]int    `json:"indents,omitempty"`   // a level's spaces chosen by file path, 0 a tab

	Bookmarks []Bookmark      `json:"bookmarks,omitempty"`
	Sessions  []agent.Session `json:"sessions,omitempty"` // agent sessions seen here
	// Reviewed is the changes accepted in each session's review of a file
	// (the session's ID, NUL, the file's path), by key, sorted.
	Reviewed map[string][]string `json:"reviewed,omitempty"`
	// Looked is what the user saw of each file in a session's review when last
	// there, by the same keys: the beginnings of its changes' marks.
	Looked map[string]string `json:"looked,omitempty"`
	// Rounds are the sessions' reviews in a later round, by session: what
	// Looked has not was not there when it began.
	Rounds   map[string]Round `json:"rounds,omitempty"`
	Branches []BranchReview   `json:"branches,omitempty"` // the branches reviewed, by ID
	// Comments are the user's on sessions' changes, kept apart (written.go).
	Comments []Comment `json:"comments,omitempty"`
	Messages []Message `json:"messages,omitempty"` // and the messages of them the user reworded and did not send
	// Opinions are what agents the user asked said of reviews, kept with the
	// comments: they cost the user's quota.
	Opinions []Opinion `json:"opinions,omitempty"`
	Log      *Log      `json:"log,omitempty"` // the Git Log's branches (nil: as they start)
}

// Comment is the user's comment on an agent session's changes: on lines of
// a file's review, or (no Path) on all of it.
type Comment struct {
	ID      string `json:"id"`
	Session string `json:"session"`
	Path    string `json:"path,omitempty"`  // as the review's diff has it (Reviewed)
	Body    string `json:"body"`            // "": it was only begun (Draft)
	Draft   string `json:"draft,omitempty"` // what was typed and not kept, in place of Body
	// Old: the lines are the file's before the session, else as it is now.
	Old  bool         `json:"old,omitempty"`
	Code []string     `json:"code,omitempty"` // the lines, the first of many
	At   anchor.Place `json:"at,omitzero"`    // what finds them again
	Now  anchor.Span  `json:"now,omitzero"`   // where they were last seen
	Sent bool         `json:"sent,omitempty"` // it was given to an agent
	// SentGone: the lines were gone already when it was.
	SentGone bool `json:"sentGone,omitempty"`
	// Then is its place when it was sent, for a session's: the lines, or for
	// Old ones what stood in their stead. Fate is what became of it since.
	Then anchor.Trace `json:"then,omitzero"`
	Fate anchor.Fate  `json:"fate,omitempty"`
}

// Round is a session's review after the user answered its first changes.
type Round struct {
	At   time.Time `json:"at"`
	Sent bool      `json:"sent,omitempty"` // it began with comments sent, else with a request
	// Typed: the comments are in the agent's prompt, and it has not
	// reported them yet: the next request it reports is them.
	Typed bool `json:"typed,omitempty"`
}

// Message is a message of a session's comments that the user changed and has
// not sent.
type Message struct {
	ID      string `json:"id"`
	Session string `json:"session"`      // the comments' session
	To      string `json:"to,omitempty"` // the one it was written for
	Text    string `json:"text"`
}

// Opinion is what an agent the user asked to check a review said of it. A
// review has one of each agent, the last.
type Opinion struct {
	Review    string     `json:"review"` // as Comment.Session
	Agent     agent.Kind `json:"agent,omitempty"`
	At        time.Time  `json:"at"`
	Found     []Mistake  `json:"found,omitempty"`
	Elsewhere int        `json:"elsewhere,omitempty"` // how many more were about lines not in the review
}

// Mistake is one it named.
type Mistake struct {
	Path string       `json:"path"` // as the review's diff has it
	Says string       `json:"says"`
	Low  bool         `json:"low,omitempty"`  // the agent is not sure
	Code string       `json:"code,omitempty"` // the line it is about, or its beginning
	At   anchor.Place `json:"at"`             // what finds that again
}

// Log is the Git Log's branches as the user left them.
type Log struct {
	Tree  *bool    `json:"tree,omitempty"`  // shown or hidden (nil: by the room there is)
	Folds []string `json:"folds,omitempty"` // sections and folders not as they start, sorted
	Find  string   `json:"find,omitempty"`
	Shown []string `json:"shown,omitempty"` // the refs the log is of
	Own   bool     `json:"own,omitempty"`   // without the main branch's commits
}

// Bookmark is a workspace line and its optional mnemonic. Paths are
// workspace-relative when the file is in the workspace.
type Bookmark struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Key  string `json:"key,omitempty"`
}

// Tab is a file tab or a terminal reference in Workspace.Terms.
type Tab struct {
	Path     string `json:"path,omitempty"`
	Preview  bool   `json:"preview,omitempty"`
	Source   bool   `json:"source,omitempty"` // a Markdown file shown as plain source, not live
	View     View   `json:"view,omitempty"`
	Terminal int    `json:"terminal,omitempty"` // 1-based index in Workspace.Terms
}

// ClosedTab is a file's tab that was closed, for Reopen Closed Tab: where it
// was in its pane, and that pane (1-based in Workspace.Panes; 0: it is gone).
type ClosedTab struct {
	Path   string `json:"path"`
	Source bool   `json:"source,omitempty"` // as Tab.Source
	At     int    `json:"at,omitempty"`
	Pane   int    `json:"pane,omitempty"`
}

// Pane is a workspace pane: its tabs, the one shown, and editor view state.
type Pane struct {
	Tabs  []Tab `json:"tabs"`
	Shown int   `json:"shown,omitempty"`
	// Hidden is the terminal (1-based in Workspace.Terms) a pane of files
	// and terminals showed when the terminals were hidden; it shows it
	// again when they are shown.
	Hidden int    `json:"hidden,omitempty"`
	Path   string `json:"path,omitempty"` // legacy shown file
	View   View   `json:"view"`
}

// Split is a pane of the layout, or Kids side by side or, Down, stacked,
// each with its share. Term is read only for old layouts.
type Split struct {
	Down   bool    `json:"down,omitempty"`
	Kids   []Split `json:"kids,omitempty"`
	Pane   int     `json:"pane,omitempty"`
	Weight Share   `json:"weight,omitempty"`
	Term   bool    `json:"term,omitempty"`
}

// Sizes are the sizes the user dragged the panes to, in cells. TermRows is
// kept for reading workspaces written before Layout.
type Sizes struct {
	TreeW, SessionsW, TermRows Cells `json:",omitempty"`
	// StackL and StackR are a side's lower pane's rows when two stack.
	StackL, StackR Cells `json:",omitempty"`
	SettingsW      Cells `json:",omitempty"` // the settings page's group list
	LogTreeW       Cells `json:",omitempty"` // the Git Log's branches
}

// Cells is a pane size in cells. A value that is not a whole number from 0
// to maxCells reads as 0, the default, rather than damaging the file.
type Cells int

const maxCells = 10000

func (c *Cells) UnmarshalJSON(b []byte) error {
	var f float64
	if json.Unmarshal(b, &f) != nil || f != math.Trunc(f) || f < 0 || f > maxCells {
		f = 0
	}
	*c = Cells(f)
	return nil
}

// Share is a split box's share of the room among its siblings. A value
// that is not a positive number reads as 0 (an even share) rather than
// damaging the file.
type Share float64

func (s *Share) UnmarshalJSON(b []byte) error {
	var f float64
	if json.Unmarshal(b, &f) != nil || !(f > 0) || math.IsInf(f, 0) {
		f = 0
	}
	*s = Share(f)
	return nil
}

// View is where a file was: its primary cursor and selection anchor, and
// its first visible line. Folds are its folded ranges' first and last lines.
type View struct {
	Line, Col             int `json:",omitempty"`
	AnchorLine, AnchorCol int `json:",omitempty"`
	Scroll                int `json:",omitempty"`

	Folds [][2]int `json:"folds,omitempty"`

	// Closed orders the views of files with no tab, the last closed the
	// highest (0: the file has a tab).
	Closed int `json:"closed,omitempty"`
}

// Term is a terminal, reopened as a fresh shell in Dir.
type Term struct {
	Dir     string `json:"dir"`
	Label   string `json:"label,omitempty"`
	History string `json:"history,omitempty"` // its shell history's name
	Session string `json:"session,omitempty"` // its zmx session ("": a plain shell)
	Hidden  bool   `json:"hidden,omitempty"`  // it has no tab (no pane lists it)
	Pane    int    `json:"pane,omitempty"`    // legacy terminal pane index
}

// File is where root's state lived, in its own file, before the session
// file. It is read to migrate and never written.
func File(dir, root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+".json")
}

// Save writes w as root's own workspace (FolderID) in dir, replacing what
// another window wrote.
func Save(dir, root string, w Workspace) error {
	return (*Checkpoint)(nil).Save(dir, FolderID(root), root, w)
}

// Load reads root's own workspace; ok is false when there is none. A
// damaged file, or another format's, is ErrDamaged.
func Load(dir, root string) (Workspace, bool, error) {
	return (*Checkpoint)(nil).Load(dir, FolderID(root), root)
}

// ErrDamaged is a state file that cannot be understood.
var ErrDamaged = errors.New("the session state is damaged")
