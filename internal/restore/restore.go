// Package restore keeps what a workspace looked like — tabs, panes, where
// each file was scrolled, unsaved edits, pane sizes, terminals — so Penne
// reopens it as it was. Each workspace has one file, named by a hash of
// its root, written whole and atomically.
package restore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"

	"github.com/lunguini/penne/internal/agent"
)

// version is the file format; a file of another version is not restored.
const version = 1

// Workspace is one workspace's state.
type Workspace struct {
	Version int    `json:"version"`
	Root    string `json:"root"`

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

	// Sizes are the panes' sizes in a terminal, Window theirs in a window
	// (none: the terminal's serve both).
	Sizes
	Window                 *Sizes `json:"window,omitempty"`
	HideTree, HideSessions bool   `json:",omitempty"`
	OutlineOpen            bool   `json:",omitempty"`
	// Sides are the side panes moved to the other side: "left" or
	// "right", by tool ID ("files", "agents").
	Sides    map[string]string `json:"sides,omitempty"`
	TermOpen bool              `json:",omitempty"`
	Terms    []Term            `json:"terms,omitempty"`
	Term     int               `json:"term,omitempty"` // the current terminal
	// TermSplits is a legacy terminal-only tree. TermShown remains to keep
	// the selected terminal in each pane.
	TermSplits *Split `json:"termSplits,omitempty"`
	TermShown  []int  `json:"termShown,omitempty"`

	Recent []string `json:"recent,omitempty"`

	Languages map[string]string `json:"languages,omitempty"` // explicit language choices by file path

	Sessions []agent.Session `json:"sessions,omitempty"` // agent sessions seen here
}

// Tab is a file tab or a terminal reference in Workspace.Terms.
type Tab struct {
	Path     string `json:"path,omitempty"`
	Preview  bool   `json:"preview,omitempty"`
	Source   bool   `json:"source,omitempty"`   // a Markdown file shown as plain source, not live
	Terminal int    `json:"terminal,omitempty"` // 1-based index in Workspace.Terms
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
// its first visible line.
type View struct {
	Line, Col             int `json:",omitempty"`
	AnchorLine, AnchorCol int `json:",omitempty"`
	Scroll                int `json:",omitempty"`
}

// Term is a terminal, reopened as a fresh shell in Dir.
type Term struct {
	Dir     string `json:"dir"`
	Label   string `json:"label,omitempty"`
	History string `json:"history,omitempty"` // its shell history's name
	Session string `json:"session,omitempty"` // its zmx session ("": a plain shell)
	Pane    int    `json:"pane,omitempty"`    // legacy terminal pane index
}

// File is where root's state lives in dir.
func File(dir, root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+".json")
}

// Save writes root's state to dir, replacing the old file only once the
// new one is whole.
func Save(dir, root string, w Workspace) error {
	w.Version, w.Root = version, root
	data, err := json.Marshal(w)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), File(dir, root)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// Load reads root's state; ok is false when there is none (or it belongs
// to another root). A damaged file, or another format's, is ErrDamaged.
func Load(dir, root string) (w Workspace, ok bool, err error) {
	data, err := os.ReadFile(File(dir, root))
	if errors.Is(err, fs.ErrNotExist) {
		return Workspace{}, false, nil
	}
	if err != nil {
		return Workspace{}, false, err
	}
	if err := json.Unmarshal(data, &w); err != nil {
		return Workspace{}, false, fmt.Errorf("%w: %w", ErrDamaged, err)
	}
	if w.Root != root {
		return Workspace{}, false, nil
	}
	if w.Version != version {
		return Workspace{}, false, fmt.Errorf("%w: version %d", ErrDamaged, w.Version)
	}
	return w, true, nil
}

// ErrDamaged is a state file that cannot be understood.
var ErrDamaged = errors.New("the workspace state is damaged")

// SetAside renames root's state file to a name of its own, returned, for a
// person to recover what it holds.
func SetAside(dir, root string) (string, error) {
	f, err := os.CreateTemp(dir, filepath.Base(File(dir, root))+".damaged-*")
	if err != nil {
		return "", err
	}
	f.Close()
	if err := os.Rename(File(dir, root), f.Name()); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
