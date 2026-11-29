package editor

import (
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

func TestTidyForSaveTrimsLineEnds(t *testing.T) {
	d := New(buffer.FromString("a  \nb\n\tc\t \n  "))
	v := d.View(UnshownView)
	v.SetCursor(at(2, 4), false) // past what stays of its line
	e, ok := d.TidyForSave(true, false)
	if !ok || d.Text().String() != "a\nb\n\tc\n" {
		t.Fatalf("ok %v text %q", ok, d.Text().String())
	}
	if e.From != 0 || e.To != 3 || e.Lines != 4 {
		t.Fatalf("edit %+v", e)
	}
	if v.Cursor() != at(2, 2) {
		t.Fatalf("cursor %v, want clamped to its line", v.Cursor())
	}
	if !v.Undo() || d.Text().String() != "a  \nb\n\tc\t \n  " {
		t.Fatalf("undo: %q", d.Text().String())
	}
}

func TestTidyForSaveFinalNewline(t *testing.T) {
	d := New(buffer.NewFile([]string{"x", "y"}, false, false, nil))
	v := d.Version()
	e, ok := d.TidyForSave(false, true)
	if !ok || e.Lines != 0 || d.Text().FileString() != "x\ny\n" || d.Version() == v {
		t.Fatalf("ok %v edit %+v file %q", ok, e, d.Text().FileString())
	}
	if _, ok := d.TidyForSave(true, true); ok {
		t.Fatal("tidy text changed again")
	}
	if !d.View(UnshownView).Undo() || d.Text().FileString() != "x\ny" {
		t.Fatalf("undo: %q", d.Text().FileString())
	}
	empty := New(buffer.NewFile([]string{""}, false, false, nil))
	if _, ok := empty.TidyForSave(true, true); ok || empty.Text().FileString() != "" {
		t.Fatalf("an empty file got %q", empty.Text().FileString())
	}
	crlf := New(buffer.NewFile([]string{"a "}, true, false, nil))
	crlf.TidyForSave(true, true)
	if got := crlf.Text().FileString(); got != "a\r\n" {
		t.Fatalf("crlf: %q", got)
	}
}

func TestTidyForSaveOff(t *testing.T) {
	d := New(buffer.FromString("a  "))
	if _, ok := d.TidyForSave(false, false); ok || d.Dirty() || d.CanUndo() {
		t.Fatal("tidy with nothing on changed the doc")
	}
}

// Tab stops are a document's: another document, and the default, are
// left alone.
func TestTabs(t *testing.T) {
	if Tabs(8).DisplayCol("\tx", 1) != 8 || Tabs(8).ColAt("\tx", 8) != 1 || DefaultTabs.DisplayCol("\tx", 1) != 4 {
		t.Fatal("columns do not follow the stops")
	}
	d, other := doc("ab"), doc("ab")
	d.SetTabs(8)
	d.SetCursor(at(0, 2), false)
	d.InsertSpacesToTab()
	other.SetCursor(at(0, 2), false)
	other.InsertSpacesToTab()
	if d.Text().String() != "ab      " || other.Text().String() != "ab  " {
		t.Fatalf("soft tabs %q and %q", d.Text().String(), other.Text().String())
	}
	for _, bad := range []Tabs{0, -1, 17} {
		if bad.Width() != int(DefaultTabs) {
			t.Fatalf("Tabs(%d).Width() = %d", bad, bad.Width())
		}
	}
}
