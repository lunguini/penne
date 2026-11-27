// Package fonts holds the fonts Penne ships with, so its default look is
// the same on every Mac whether or not they are installed.
//
// Fira Code 6.2 (https://github.com/tonsky/FiraCode), under the SIL Open
// Font License 1.1 (OFL.txt, which must travel with the fonts). It carries
// the Powerline glyphs (U+E0A0–E0B3) shell prompts draw, so it serves the
// terminal as well as the editor.
package fonts

import _ "embed"

// Mono is the family of the shipped monospaced font: the default code and
// terminal font.
const Mono = "Fira Code"

//go:embed FiraCode-Regular.ttf
var regular []byte

//go:embed FiraCode-Bold.ttf
var bold []byte

// License is the fonts' license, the SIL Open Font License 1.1.
//
//go:embed OFL.txt
var License string

// Files are the shipped font files, for a window to register (only for
// Penne: nothing is installed).
func Files() [][]byte { return [][]byte{regular, bold} }
