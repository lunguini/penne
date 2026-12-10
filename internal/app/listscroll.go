package app

import "github.com/lunguini/flatte"

// listScroll is a list popup's selection and its first shown row, and how
// both move: completion, quick fixes and the definition and reference
// picker and the Find window share it. Rows may outnumber items (a picker's group captions);
// the caller maps an item to its row.
type listScroll struct {
	cursor int // the selected item
	top    int // the first row shown
}

// listKeyMove is the selection a page list's movement key leaves among
// count rows: ↑ ↓ a row, Home and End the ends, Page Up and Page Down page
// rows when page > 0. ok is false for another key.
func listKeyMove(key flatte.Key, sel, count, page int) (int, bool) {
	switch {
	case key == flatte.KeyUp:
		sel--
	case key == flatte.KeyDown:
		sel++
	case key == flatte.KeyPageUp && page > 0:
		sel -= page
	case key == flatte.KeyPageDown && page > 0:
		sel += page
	case key == flatte.KeyHome:
		sel = 0
	case key == flatte.KeyEnd:
		sel = count - 1
	default:
		return sel, false
	}
	return max(min(sel, count-1), 0), true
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
		l.top = max(l.top-wheelLines, 0)
	case flatte.MouseWheelDown:
		l.top = max(min(l.top+wheelLines, rows-visible), 0)
	default:
		return false
	}
	return true
}
