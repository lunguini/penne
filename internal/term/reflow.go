package term

import (
	"fmt"
	"math"
	"slices"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Reflow maps the positions a resize was asked to follow (Resize's track)
// from the screen before it to the rows after it.
type Reflow struct{ moved map[Pos]Pos }

// Map returns p's position after the resize, when p was tracked and its
// row was retained.
func (r Reflow) Map(p Pos) (Pos, bool) {
	q, ok := r.moved[p]
	return q, ok
}

// Resize changes the screen size and reflows the main screen and
// scrollback, following the positions in track (a selection's ends, say:
// Reflow.Map gives where they went). Only they are recorded, not every
// cell's: a resize is per frame while a window's edge is dragged, over up
// to the whole scrollback. The alternate screen is left for its program
// to redraw after SIGWINCH.
func (s *Screen) Resize(cols, rows int, track ...Pos) Reflow {
	if cols <= 0 || rows <= 0 || cols == s.emu.Width() && rows == s.emu.Height() {
		return Reflow{}
	}
	if s.alt {
		s.emu.Resize(cols, rows)
		return Reflow{}
	}

	oldWidth, oldHeight := s.emu.Width(), s.emu.Height()
	oldScroll := s.emu.ScrollbackLen()
	oldFirst := s.firstLine
	oldTotal := oldScroll + oldHeight
	oldCursor := s.emu.CursorPosition()
	oldCursorPos := Pos{Line: oldFirst + oldScroll + oldCursor.Y, Col: oldCursor.X}
	if !s.noWrap && oldCursor.X == oldWidth-1 {
		row := s.lineAt(oldCursorPos.Line)
		if oldCursor.X >= 0 && oldCursor.X < len(row) && !blank(row[oldCursor.X].Content) {
			oldCursorPos.Col++
		}
	}
	oldHard := s.hardBreaks

	// The rows are read in place (the emulator is written only after), a
	// short one padded.
	oldRows := make([]uv.Line, oldTotal)
	for i := range oldRows {
		line := s.lineAt(oldFirst + i)
		if len(line) < oldWidth {
			padded := uv.NewLine(oldWidth)
			copy(padded, line)
			line = padded
		}
		oldRows[i] = line
	}

	// The positions to follow, by row: the cursor, the screen's top, and
	// the caller's.
	oldTop := Pos{Line: oldFirst + oldScroll, Col: 0}
	follow := map[int]bool{oldCursorPos.Line: true, oldTop.Line: true}
	for _, p := range slices.Concat(track, s.commandPositions()) {
		follow[p.Line] = true
	}
	moved := map[Pos]Pos{}

	out := make([]uv.Line, 0, oldTotal+rows)
	outHard := make(map[int]bool)
	putLine := func() int {
		out = append(out, uv.NewLine(cols))
		return len(out) - 1
	}
	putPosition := func(oldLine, oldCol, newLine, newCol int) {
		if follow[oldLine] {
			moved[Pos{Line: oldLine, Col: oldCol}] = Pos{Line: newLine, Col: newCol}
		}
	}

	for first := 0; first < oldTotal; {
		last := first
		for last+1 < oldTotal && s.softWrappedLine(oldFirst+last) {
			last++
		}
		line := putLine()
		col := 0
		for oldRow := first; oldRow <= last; oldRow++ {
			oldLine := oldFirst + oldRow
			source := oldRows[oldRow]
			end := oldWidth
			if oldRow == last {
				end = usedCells(source)
			}
			if oldLine == oldCursorPos.Line {
				end = max(end, min(oldCursorPos.Col, oldWidth))
			}
			for x := 0; x < end; {
				cell := source[x]
				if cell.Width == 0 && x > 0 && source[x-1].Width > 1 {
					putPosition(oldLine, x, line, col+1)
					x++
					continue
				}
				if cell.Width == 0 {
					cell = uv.EmptyCell
				}
				width := max(cell.Width, 1)
				if width > cols {
					cell.Content, cell.Width = "�", 1
					width = 1
				}
				if col+width > cols {
					line = putLine()
					col = 0
				}
				putPosition(oldLine, x, line, col)
				out[line][col] = cell
				if width == 2 {
					if x+1 < oldWidth && source[x+1].Width == 0 {
						out[line][col+1] = source[x+1]
					} else {
						out[line][col+1] = uv.Cell{Style: cell.Style, Link: cell.Link}
					}
					putPosition(oldLine, x+1, line, col+1)
				}
				col += width
				x += width
			}
			for x := end; x <= oldWidth; x++ {
				putPosition(oldLine, x, line, col)
			}
		}
		if oldHard[oldFirst+last] {
			outHard[line] = true
		}
		first = last + 1
	}

	result := Reflow{moved: moved}
	cursor, ok := result.Map(oldCursorPos)
	if !ok {
		cursor = Pos{Line: len(out), Col: 0}
	}
	if cursor.Col >= cols {
		cursor.Line++
		cursor.Col = 0
	}
	screenTop, ok := result.Map(oldTop)
	if !ok {
		screenTop.Line = 0
	}
	screenStart := max(screenTop.Line, 0)
	if cursor.Line < screenStart {
		screenStart = cursor.Line
	}
	if cursor.Line >= screenStart+rows {
		screenStart = cursor.Line - rows + 1
	}
	screenEnd := screenStart + rows
	for len(out) < screenEnd {
		putLine()
	}
	if len(out) > screenEnd {
		out = out[:screenEnd]
	}
	for line := range outHard {
		if line >= screenEnd {
			delete(outHard, line)
		}
	}

	limit := s.emu.Scrollback().MaxLines()
	firstLine := max(screenStart-max(limit, 0), 0)
	scroll := s.emu.Scrollback()
	scroll.SetMaxLines(math.MaxInt)
	scroll.Clear()
	for i := firstLine; i < screenStart; i++ {
		scroll.Push(out[i])
	}
	scroll.SetMaxLines(limit)

	s.emu.Resize(cols, rows)
	s.firstLine = firstLine
	s.reflowCommands(result)
	s.hardBreaks = make(map[int]bool, len(outHard))
	for line := range outHard {
		if line >= firstLine {
			s.hardBreaks[line] = true
		}
	}
	for y := range rows {
		line := out[screenStart+y]
		for x := range cols {
			s.emu.SetCell(x, y, &uv.EmptyCell)
		}
		for x := range cols {
			if line[x].Width == 0 {
				continue
			}
			cell := line[x]
			if !cell.Equal(&uv.EmptyCell) {
				s.emu.SetCell(x, y, &cell)
			}
		}
	}

	line := cursor.Line
	if line < firstLine {
		line = firstLine
	}
	if line < screenStart {
		line = screenStart
	}
	if line >= screenStart+rows {
		line = screenStart + rows - 1
	}
	x := min(max(cursor.Col, 0), cols-1)
	y := line - screenStart
	origin := s.modes[ansi.ModeOrigin]
	sequence := fmt.Sprintf("\x1b[?6l\x1b[%d;%dH", y+1, x+1)
	if origin {
		sequence += "\x1b[?6h"
	}
	_, _ = s.emu.WriteString(sequence)

	return result
}

func usedCells(line uv.Line) int {
	for i := len(line) - 1; i >= 0; i-- {
		cell := line[i]
		if cell.Content != "" && cell.Content != " " || !cell.Style.IsZero() || !cell.Link.IsZero() {
			return i + 1
		}
	}
	return 0
}
