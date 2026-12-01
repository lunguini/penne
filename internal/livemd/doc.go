// Package livemd is the editing model of a Markdown file shown as it
// renders: the file stays the source of truth, the editor draws each line
// with its Markdown markers hidden or drawn as glyphs, and the caret,
// selections, clicks and wrapping map through what is hidden. It builds on
// the parse and source map of internal/markdown and knows no colors, no
// keys and no Flatte: the app draws what it describes.
//
// # Design
//
// Reveal granularity follows Obsidian's live preview: the primary caret's
// line shows every marker as written (`# `, `**`, `[..](..)`, a fence
// line, a bullet), and every other line hides them — except the markers of
// a span an extra cursor touches (an emphasis's two delimiters, a link's
// brackets), so each cursor sees what it edits. Typora's finer rule (only
// the span under the caret) would leave a line's markers appearing and
// disappearing as the caret crosses words; the line is the unit a person
// reads and edits, and one frame of reveal per move is what Obsidian users
// expect. Selections, find matches and carets map through the hidden
// bytes, so every edit lands on the source.
//
// A line's display (Display) is its source with each hidden marker removed
// or replaced by a glyph (a bullet `•`, a task box, a quote bar `│`), with a
// byte table back to the source. Source → display is a position minus the
// hidden bytes before it (a position inside a marker maps to its start, and
// its end to after the glyph); display → source is exact, and the glyph's
// bytes map to the marker's end, so a click exactly at a hidden marker's
// edge lands after it: clicking the start of a bold word puts the caret
// inside its markers, as in Obsidian. The caret's own cell never moves
// through a hidden marker, since its line reveals all of them. Soft wrap
// wraps the display text; a row's start maps back through the table.
//
// Headings are drawn larger in a window: Flatte's layout.Text.Scale zooms
// lines of a cell grid, so a heading line is taller and set in a bigger
// font within the same editable grid, carets included. Terminals ignore
// Scale and show headings bold instead. Links are ⌘-clickable runs; a task
// box toggles its `[ ]`/`[x]` in the source as an undoable edit. Images,
// tables and HTML stay as written in this increment.
package livemd
