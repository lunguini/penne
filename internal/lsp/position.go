package lsp

import (
	"unicode/utf16"
	"unicode/utf8"

	"github.com/lunguini/penne/internal/buffer"
)

// Position and Range use LSP's zero-based coordinates: a line, and a
// character offset in UTF-16 code units within it (the encoding Penne asks
// for in its client capabilities). Byte columns stay on the app side.
type Position struct {
	Line      uint32
	Character uint32
}

type Range struct {
	Start Position
	End   Position
}

// UTF16Column converts a byte column in a UTF-8 line to an LSP character.
// A column inside a multi-byte rune rounds down to the rune's start.
func UTF16Column(line string, byteColumn int) uint32 {
	byteColumn = clampRuneBoundary(line, byteColumn)
	return uint32(len(utf16.Encode([]rune(line[:byteColumn]))))
}

// ByteColumn converts an LSP UTF-16 character to a UTF-8 byte column. An
// offset between the two halves of a surrogate pair rounds down to the
// character's first byte.
func ByteColumn(line string, character uint32) int {
	var units uint32
	for i, r := range line {
		width := uint32(1)
		if r > 0xffff {
			width = 2
		}
		if units+width > character {
			return i
		}
		units += width
		if units == character {
			return i + utf8.RuneLen(r)
		}
	}
	return len(line)
}

// PositionIn is the position of byteColumn on line lines[line] (a byte
// column past the line is its end).
func PositionIn(lines []string, line, byteColumn int) Position {
	if len(lines) == 0 {
		return Position{}
	}
	line = min(max(line, 0), len(lines)-1)
	return Position{Line: uint32(line), Character: UTF16Column(lines[line], byteColumn)}
}

// ByteColumnIn is the byte column of p in lines (a position past the text is
// its end).
func ByteColumnIn(lines []string, p Position) int {
	if len(lines) == 0 {
		return 0
	}
	line := min(int(p.Line), len(lines)-1)
	return ByteColumn(lines[line], p.Character)
}

// TextPosition is the LSP position of a byte position in text (a line past
// the text is its last).
func TextPosition(text buffer.Text, p buffer.Pos) Position {
	if text.Lines() == 0 {
		return Position{}
	}
	line := min(max(p.Line, 0), text.Lines()-1)
	return Position{Line: uint32(line), Character: UTF16Column(text.Line(line), p.Col)}
}

// TextPos is the byte position of p in text (a position past the text is
// its end).
func TextPos(text buffer.Text, p Position) buffer.Pos {
	if text.Lines() == 0 {
		return buffer.Pos{}
	}
	if int(p.Line) >= text.Lines() {
		last := text.Lines() - 1
		return buffer.Pos{Line: last, Col: len(text.Line(last))}
	}
	return buffer.Pos{Line: int(p.Line), Col: ByteColumn(text.Line(int(p.Line)), p.Character)}
}

// clampRuneBoundary moves at onto the first byte of the rune it is in.
func clampRuneBoundary(text string, at int) int {
	at = min(max(at, 0), len(text))
	for at > 0 && at < len(text) && !utf8.RuneStart(text[at]) {
		at--
	}
	return at
}
