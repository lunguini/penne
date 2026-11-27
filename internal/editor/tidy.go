package editor

import (
	"strings"
	"sync/atomic"

	"github.com/lunguini/penne/internal/buffer"
)

// DefaultTabWidth is the tab stops' distance unless SetTabWidth changes it.
const DefaultTabWidth = 4

// tabWidth is the distance between tab stops, in display cells.
var tabWidth atomic.Int32

func init() { tabWidth.Store(DefaultTabWidth) }

// TabWidth is the distance between tab stops, in display cells.
func TabWidth() int { return int(tabWidth.Load()) }

// SetTabWidth sets the distance between tab stops for every document (1
// to 16; anything else is DefaultTabWidth). Views drawn after it use it.
func SetTabWidth(n int) {
	if n < 1 || n > 16 {
		n = DefaultTabWidth
	}
	tabWidth.Store(int32(n))
}

// TidyForSave readies the text for saving as one undoable edit: trim
// drops spaces and tabs at line ends, final ends the file with a line
// break. Selections stay where they were, clamped to their lines. ok is
// false when nothing changed; e covers the lines whose text changed (Lines
// 0 when only the final line break did).
func (d *Doc) TidyForSave(trim, final bool) (e Edit, ok bool) {
	before := d.snapshot()
	e = Edit{From: -1}
	if trim {
		for i := d.text.Lines() - 1; i >= 0; i-- {
			line := d.text.Line(i)
			kept := strings.TrimRight(line, " \t")
			if len(kept) == len(line) {
				continue
			}
			d.text, _ = d.text.Replace(buffer.Pos{Line: i, Col: len(kept)}, buffer.Pos{Line: i, Col: len(line)}, "")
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
	d.undo = append(d.undo, before)
	d.redo = nil
	d.group = groupNone
	d.version, d.nextID = d.nextID, d.nextID+1
	d.normalize()
	return e, true
}
