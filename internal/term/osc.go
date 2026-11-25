package term

import (
	"bytes"
	"unicode/utf8"
)

// maxTitle is how much of an OSC string is kept for a title.
const maxTitle = 4096

const maxDirectory = 4 << 20 // the emulator's OSC limit

// oscFilter reads titles and directories from the original OSC strings.
// The emulator takes any 0x9C byte as the string's end, even within UTF-8.
type oscFilter struct {
	state      oscState
	need       int    // continuation bytes left of a UTF-8 character
	data       []byte // the OSC string so far
	title, dir string
	linkURL    bool
	linkRune   []byte
}

type oscState int

const (
	oscNone   oscState = iota
	oscEscape          // after ESC
	oscString          // in an OSC string
	oscOther           // in another string (DCS, SOS, PM, APC)
)

// filter protects UTF-8 from the emulator's OSC terminator. A string may
// go on in the next call.
func (f *oscFilter) filter(p []byte) []byte {
	var out []byte
	start := 0
	for i, b := range p {
		switch f.state {
		case oscNone:
			switch {
			case f.need > 0 && b&0xc0 == 0x80:
				f.need--
			case b == 0x1b:
				f.state = oscEscape
			case b == 0x9d:
				f.begin()
			case b == 0x90, b == 0x98, b == 0x9e, b == 0x9f:
				f.state = oscOther
			default:
				f.need = continuationBytes(b)
			}
		case oscEscape:
			switch b {
			case ']':
				f.begin()
			case 'P', 'X', '^', '_':
				f.state = oscOther
			case 0x1b:
			default:
				f.state = oscNone
				f.need = continuationBytes(b)
			}
		case oscOther:
			switch b {
			case 0x1b:
				f.state = oscEscape
			case 0x9c, 0x18, 0x1a:
				f.state, f.need = oscNone, 0
			}
		case oscString:
			continuation := f.need > 0 && b&0xc0 == 0x80
			if len(f.linkRune) > 0 && !continuation {
				out = f.appendLinkRune(append(out, p[start:i]...))
				start = i
			}
			switch {
			case continuation:
				f.need--
			case b == 0x1b:
				f.end()
				f.state = oscEscape
				continue
			case b == 0x07, b == 0x9c:
				f.end()
				f.state, f.need = oscNone, 0
				continue
			case b == 0x18, b == 0x1a: // cancelled
				f.state, f.need = oscNone, 0
				continue
			default:
				f.need = continuationBytes(b)
			}
			if f.linkURL && (continuation || f.need > 0) {
				out = append(out, p[start:i]...)
				start = i + 1
				f.linkRune = append(f.linkRune, b)
				if f.need == 0 {
					out = f.appendLinkRune(out)
				}
			} else if continuation && b == 0x9c {
				out = append(append(out, p[start:i]...), 0x9d)
				start = i + 1
			}
			f.keep(b)
		}
	}
	if start == 0 && len(out) == 0 {
		return p
	}
	return append(out, p[start:]...)
}

func continuationBytes(b byte) int {
	switch {
	case b >= 0xf0 && b <= 0xf4:
		return 3
	case b >= 0xe0 && b < 0xf0:
		return 2
	case b >= 0xc2 && b < 0xe0:
		return 1
	default:
		return 0
	}
}

func (f *oscFilter) begin() {
	if cap(f.data) > maxTitle {
		f.data = nil
	}
	f.state, f.need, f.data, f.linkURL = oscString, 0, f.data[:0], false
}

// A hyperlink can carry the same character as escaped URL bytes.
func (f *oscFilter) appendLinkRune(out []byte) []byte {
	if bytes.IndexByte(f.linkRune, 0x9c) < 0 {
		out = append(out, f.linkRune...)
	} else {
		const hex = "0123456789ABCDEF"
		for _, b := range f.linkRune {
			out = append(out, '%', hex[b>>4], hex[b&15])
		}
	}
	f.linkRune = f.linkRune[:0]
	return out
}

func (f *oscFilter) keep(b byte) {
	if b == ';' && bytes.HasPrefix(f.data, []byte("8;")) {
		f.linkURL = true
	}
	limit := maxTitle
	if bytes.HasPrefix(f.data, []byte("7;")) {
		limit = maxDirectory + 1
	}
	if len(f.data) < limit {
		f.data = append(f.data, b)
	}
}

// Only titles strip control characters and broken UTF-8.
func (f *oscFilter) end() {
	if d, ok := bytes.CutPrefix(f.data, []byte("7;")); ok {
		if len(f.data) <= maxDirectory {
			f.dir = string(d)
		}
		return
	}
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
		f.title = string(clean)
	}
}
