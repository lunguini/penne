package app

import (
	"fmt"
	"slices"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

// editorOnly are commands whose chords are the editor's alone.
var editorOnly = []string{mGoToDefinition, mFindUsages}

// offButActs are commands whose items can be off that do something all the
// same: they open the pane that says why, or act on another thing.
var offButActs = []string{mCommit}

// An item that is off, whose command says why, gives up its chord to say it:
// the menu bar would swallow it without a word.
func TestTheChordOfAnItemThatIsOffSaysWhatItsCommandDoes(t *testing.T) {
	t.Parallel()
	for _, preset := range []string{"", "intellij"} {
		for where, arrange := range map[string]func(t *testing.T, d *flatest.Driver[State]){
			"no file": func(*testing.T, *flatest.Driver[State]) {},
			"a file":  func(t *testing.T, d *flatest.Driver[State]) { openAll(t, d, "main.go") },
			"the tree": func(t *testing.T, d *flatest.Driver[State]) {
				openAll(t, d, "main.go")
				d.State().focus.Select(int(PaneTree))
			},
			"settings": func(_ *testing.T, d *flatest.Driver[State]) { d.Send(flatte.MenuEvent{ID: mSettings}) },
		} {
			t.Run(preset+" "+where, func(t *testing.T) {
				t.Parallel()
				var d *flatest.Driver[State]
				var s *State
				start := func() {
					d = launch(t, languageFixture(t))
					d.Resize(160, 40)
					s = d.State()
					s.settings.cfg.Keymap.Preset = preset
					s.resolveKeys()
					arrange(t, d)
					d.Settle()
				}
				start()
				state := func() string {
					f, version := s.currentFile(), uint64(0)
					if f.ready() {
						version = f.doc.Version()
					}
					return fmt.Sprint(f.path, version, s.activeOverlay(), len(s.panes), len(s.activeTabs()), len(s.terms.list), s.focused(), s.find.open)
				}
				type offItem struct {
					id    string
					chord flatte.KeyEvent
					freed bool
				}
				var off []offItem
				var walk func([]flatte.MenuItem)
				walk = func(items []flatte.MenuItem) {
					for _, it := range items {
						walk(it.Items)
						if k, ok := s.menuKey(it.ID); it.Disabled && ok && !s.leavesKey(it.ID, k) && !s.otherPanes(it.ID, k) {
							off = append(off, offItem{it.ID, k, len(it.Keys) == 0})
						}
					}
				}
				s.line = 16 // the chords of a window
				for _, m := range Menus(s) {
					walk(m.Items)
				}
				if len(off) == 0 {
					t.Fatal("nothing is off")
				}
				before := state()
				freed := 0
				for _, it := range off {
					s.line, s.notice = 16, ""
					d.Send(flatte.MenuEvent{ID: it.id})
					said := s.notice
					switch now := state(); {
					case now != before && it.freed:
						t.Fatalf("%s is off and changed %s to %s", it.id, before, now)
					case now != before:
						if !slices.Contains(offButActs, it.id) {
							t.Errorf("%s is off and changed %s to %s", it.id, before, now)
						}
						start() // the rest are tried where this one was
						if again := state(); again != before {
							t.Fatalf("starts as %s, then as %s", before, again)
						}
						continue
					case it.freed:
						freed++
					case said != "" && !slices.Contains(editorOnly, it.id):
						t.Errorf("%s says %q and its chord nothing", it.id, said)
					}
					if !it.freed {
						continue
					}
					s.line, s.notice = 16, ""
					d.Send(it.chord)
					if s.notice != said || state() != before {
						t.Errorf("%s: its chord %+v says %q, the command %q; %s, was %s", it.id, it.chord, s.notice, said, state(), before)
					}
				}
				if freed < 4 {
					t.Errorf("only %d chords were tried", freed)
				}
			})
		}
	}
}
