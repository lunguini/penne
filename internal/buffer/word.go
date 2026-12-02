package buffer

import "unicode"

// WordRune reports whether r is a character of a word, as an identifier
// has them: a letter, a digit or '_'. The editor's word moves, completion,
// navigation and the diff's word tokens all use it.
func WordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
