package editor

import (
	"strings"

	"github.com/lunguini/penne/internal/buffer"
)

// Tabs is the distance between tab stops, in display cells: a document's
// (Doc.Tabs), so one setting reaches the documents it is given to and no
// others. Outside 1 to 16 (the zero Tabs included) it is DefaultTabs.
type Tabs int

// DefaultTabs is the tab stops' distance unless a document is given another.
const DefaultTabs Tabs = 4

// Width is the distance in cells, DefaultTabs for an unset or invalid t.
func (t Tabs) Width() int {
	if t < 1 || t > 16 {
		return int(DefaultTabs)
	}
	return int(t)
}

// TidyForSave readies the text for saving as one undoable edit: trim
// drops spaces and tabs at line ends, final ends the file with a line
// break. Selections stay where they were, clamped to their lines. ok is
// false when nothing changed; e covers the lines whose text changed (Lines
// 0 when only the final line break did).
func (d *Doc) TidyForSave(trim, final bool) (e Edit, ok bool) {
	before := d.snapshot(UnshownView)
	beforeViews := d.viewSnapshot()
	var edits []editTransform
	e = Edit{From: -1}
	if trim {
		for i := d.text.Lines() - 1; i >= 0; i-- {
			line := d.text.Line(i)
			kept := strings.TrimRight(line, " \t")
			if len(kept) == len(line) {
				continue
			}
			from, to := buffer.Pos{Line: i, Col: len(kept)}, buffer.Pos{Line: i, Col: len(line)}
			var end buffer.Pos
			d.text, end = d.text.Replace(from, to, "")
			edits = append(edits, editTransform{from: from, to: to, end: end})
			if e.From < 0 {
				e.To = i
			}
			e.From = i
		}
	}
	if e.From >= 0 {
		e.Lines = e.To - e.From + 1
	} else {
		e = Edit{}
	}
	changed := e.Lines > 0
	if final && !d.text.Final() && d.text.Len() > 0 {
		d.text, changed = d.text.WithFinal(true), true
	}
	if !changed {
		return Edit{}, false
	}
	d.redo = nil
	d.group = groupNone
	d.version, d.nextID = d.nextID, d.nextID+1
	d.adjustViews(edits, -1)
	hunks := hunksOf(edits, before.text, d.text)
	d.changed(before.text, before.version, hunks)
	d.undo = append(d.undo, history{
		before: before, after: d.snapshot(UnshownView), beforeViews: beforeViews, afterViews: d.viewSnapshot(), edits: edits, hunks: hunks,
	})
	return e, true
}
