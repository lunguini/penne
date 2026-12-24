package app

import (
	"time"

	"github.com/lunguini/flatte"
)

// nameTyping follows a name typed to select a row of a flatui.List, whose
// own prefix is private, for a pane where a character is also a command:
// inside a name the character is the name's.
type nameTyping struct {
	at time.Time // the last character's
}

// namePause is how long a name goes on after each character, as
// flatui.List's does.
const namePause = time.Second

// takes reports whether key k is part of a name: any printable character,
// but command only while a name is being typed. Another key ends the name.
func (n *nameTyping) takes(k flatte.KeyEvent, command rune, now time.Time) bool {
	typing := now.Sub(n.at) < namePause
	if !printableTreeQuery(k) || k.Rune == command && !typing {
		*n = nameTyping{}
		return false
	}
	n.at = now
	return true
}

// listScroll is a list popup's selection and its first shown row, and how
// both move: completion, quick fixes and the definition and reference
// picker and the Find window share it. Rows may outnumber items (a picker's group captions);
// the caller maps an item to its row.
type listScroll struct {
	cursor int // the selected item
	top    int // the first row shown
}

// listStep is how far a picker's step key moves its selection, page rows
// at a time: ↑ or ⌃K and ↓ or ⌃J a row, Page Up and Page Down a page. ok
// is false for another key; Home and End stay the query field's.
func listStep(k flatte.KeyEvent, page int) (n int, ok bool) {
	ctrl := func(r rune) bool { return k.Key == flatte.KeyCharacter && k.Mod == flatte.ModCtrl && k.Rune == r }
	switch {
	case k.Key == flatte.KeyUp || ctrl('k'):
		return -1, true
	case k.Key == flatte.KeyDown || ctrl('j'):
		return 1, true
	case k.Key == flatte.KeyPageUp:
		return -page, true
	case k.Key == flatte.KeyPageDown:
		return page, true
	}
	return 0, false
}

// move selects the item n away from the selection, within count items.
func (l *listScroll) move(n, count int) {
	if count == 0 {
		return
	}
	l.cursor = min(max(l.cursor+n, 0), count-1)
}

// reveal scrolls the least that shows row among visible rows.
func (l *listScroll) reveal(row, visible int) {
	switch {
	case row < l.top:
		l.top = row
	case row >= l.top+visible:
		l.top = row - visible + 1
	}
}

// wheel scrolls rows rows shown visible at a time by a wheel event (the
// selection stays) and reports whether m was one.
func (l *listScroll) wheel(m flatte.MouseEvent, rows, visible int) bool {
	switch m.Button {
	case flatte.MouseWheelUp:
		l.scrollRows(-wheelLines, rows, visible)
	case flatte.MouseWheelDown:
		l.scrollRows(wheelLines, rows, visible)
	default:
		return false
	}
	return true
}

// scrollRows scrolls rows rows shown visible at a time by n.
func (l *listScroll) scrollRows(n, rows, visible int) {
	l.top = max(min(l.top+n, rows-visible), 0)
}
