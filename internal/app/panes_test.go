package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
)

func TestSplitEditorViewsTheFileTwice(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey('\\'))
	d.Settle()
	if len(s.panes) != 2 || s.pane != 1 || s.file.path != "long.txt" {
		t.Fatalf("split: %d panes, active %d, file %q", len(s.panes), s.pane, s.file.path)
	}
	// Each pane keeps its own place: move in the right pane, then the left.
	for range 20 {
		d.Send(key(flatte.KeyDown))
	}
	right := s.file.doc.Cursor()
	d.Send(cmdKey('1'))
	if s.pane != 0 || s.file.doc.Cursor() == right {
		t.Fatalf("⌘1: pane %d cursor %v (right pane's %v)", s.pane, s.file.doc.Cursor(), right)
	}
	// An edit in one pane shows in the other (one buffer).
	typeText(d, "Z")
	d.Send(cmdKey('2'))
	if s.pane != 1 || s.file.doc.Cursor() != right || !strings.HasPrefix(s.file.doc.Line(0), "Z") {
		t.Fatalf("⌘2: pane %d cursor %v line0 %q", s.pane, s.file.doc.Cursor(), s.file.doc.Line(0))
	}
	frame := frameText(d.Frame())
	if strings.Count(frame, "long.txt") < 2 {
		t.Fatalf("both panes not drawn:\n%s", frame)
	}
}

// A press in the inactive pane makes it active and lands where it was
// pressed; the wheel over it scrolls it without making it active.
func TestInactivePanePointer(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey('\\'))
	d.Settle()
	// The left pane (inactive) is drawn with prefixed IDs; find its body
	// by pressing at the frame's left half, below the tabs.
	body := s.editorBody // the right (active) pane's body
	leftX := body.X - body.W/2
	d.Send(flatte.MouseEvent{X: leftX, Y: body.Y + 2, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	if s.pane != 1 || s.panes[0].scroll != wheelLines {
		t.Fatalf("wheel over the left pane: active %d, its scroll %d", s.pane, s.panes[0].scroll)
	}
	d.Send(flatte.MouseEvent{X: leftX, Y: body.Y + 2, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
	d.Send(flatte.MouseEvent{X: leftX, Y: body.Y + 2, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	if s.pane != 0 {
		t.Fatalf("press did not activate the left pane: %d", s.pane)
	}
	if c := s.file.doc.Cursor(); c.Line != wheelLines+2 {
		t.Fatalf("press landed on line %d, want %d", c.Line, wheelLines+2)
	}
}

// Closing a pane's last tab closes the pane; one pane left is no split.
func TestClosingAPanesLastTabClosesIt(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey('\\'))
	d.Send(cmdKey('w'))
	d.Settle()
	if s.split() || len(s.tabs) != 1 || s.file.path != "long.txt" {
		t.Fatalf("after closing the right pane: split %v tabs %q file %q", s.split(), tabPaths(s), s.file.path)
	}
	if _, ok := s.files["long.txt"]; !ok {
		t.Fatal("the other pane's buffer was dropped")
	}
	// The buffer survives while any pane has it.
	d.Send(cmdKey('\\'))
	d.Send(cmdKey('1'))
	d.Send(cmdKey('w'))
	if _, ok := s.files["long.txt"]; !ok || s.split() {
		t.Fatal("closing the left pane dropped the buffer the right one shows")
	}
}

func TestPaneOf(t *testing.T) {
	if i, base, ok := paneOf("pane2:editor.body"); !ok || i != 2 || base != idEditorBody {
		t.Fatalf("paneOf = %d %q %v", i, base, ok)
	}
	if _, base, ok := paneOf(idEditorBody); ok || base != idEditorBody {
		t.Fatal("plain ID read as a pane's")
	}
	if _, _, ok := paneOf("paneX:y"); ok {
		t.Fatal("bad prefix accepted")
	}
}

// A page (Settings) in an inactive pane draws as that page, not as the
// empty editor's welcome.
func TestInactivePaneShowsItsPage(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey('\\'))
	d.Send(cmdKey(','))
	d.Settle()
	if s.pane != 1 || !s.settingsShown() {
		t.Fatalf("pane %d shows %q", s.pane, s.file.path)
	}
	d.Send(cmdKey('1'))
	if s.pane != 0 || s.settingsShown() {
		t.Fatalf("⌘1: pane %d shows %q", s.pane, s.file.path)
	}
	text := frameText(d.Frame())
	if !strings.Contains(text, "Insert spaces for") { // wraps in the narrow pane
		t.Fatalf("the inactive pane does not show Settings:\n%s", text)
	}
}
