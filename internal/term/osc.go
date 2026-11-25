package term

import (
	"bytes"
	"unicode/utf8"
)

// maxTitle is how much of an OSC string is kept for a title.
const maxTitle = 4096

// oscFilter reads the titles programs set and makes OSC strings safe for
// the emulator, whose parser takes any 0x9C byte as the string's end: in
// UTF-8 it is also part of characters (the ✳ that begins Claude Code's
// title), which would cut the string there and print the rest of it.
type oscFilter struct {
	state oscState
	need  int    // continuation bytes left of a UTF-8 character
	data  []byte // the OSC string so far
	title func(string)
}

type oscState int

const (
	oscNone   oscState = iota
	oscEscape          // after ESC
	oscString          // in an OSC string
)

// filter is p with the 0x9C of characters inside OSC strings replaced (p
// itself is left alone). A string may go on in the next call.
func (f *oscFilter) filter(p []byte) []byte {
	out, copied := p, false
	for i, b := range p {
		switch f.state {
		case oscNone:
			if b == 0x1b {
				f.state = oscEscape
			}
		case oscEscape:
			switch b {
			case ']':
				f.state, f.need, f.data = oscString, 0, f.data[:0]
			case 0x1b:
			default:
				f.state = oscNone
			}
		case oscString:
			switch {
			case f.need > 0 && b&0xc0 == 0x80: // within a character
				f.need--
				f.keep(b)
				if b == 0x9c {
					if !copied {
						out, copied = bytes.Clone(p), true
					}
					out[i] = 0x9d
				}
			case b == 0x1b:
				f.end()
				f.state = oscEscape
			case b == 0x07, b == 0x9c:
				f.end()
				f.state = oscNone
			case b == 0x18, b == 0x1a: // cancelled
				f.state = oscNone
			default:
				f.need = 0
				switch {
				case b >= 0xf0 && b <= 0xf4:
					f.need = 3
				case b >= 0xe0 && b < 0xf0:
					f.need = 2
				case b >= 0xc2 && b < 0xe0:
					f.need = 1
				}
				f.keep(b)
			}
		}
	}
	return out
}

func (f *oscFilter) keep(b byte) {
	if len(f.data) < maxTitle {
		f.data = append(f.data, b)
	}
}

// end reports a finished string that sets the title (OSC 0 and 2), without
// control characters or broken ones.
func (f *oscFilter) end() {
	for _, prefix := range []string{"0;", "2;"} {
		t, ok := bytes.CutPrefix(f.data, []byte(prefix))
		if !ok {
			continue
		}
		var clean []rune
		for _, r := range string(t) {
			if r >= 0x20 && r != 0x7f && r != utf8.RuneError && (r < 0x80 || r > 0x9f) {
				clean = append(clean, r)
			}
		}
		f.title(string(clean))
	}
}
