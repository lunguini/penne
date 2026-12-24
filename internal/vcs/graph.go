package vcs

import (
	"slices"
	"strings"
)

// Graph lays out a commit graph a row at a time, as a log lists it
// (children before their parents): each commit on a lane, the lines
// between a commit and its parents running down the lanes. A lane freed
// by a line that ended is taken by the next one that needs a lane, so
// lines never move sideways between rows; a merge's or a fork's line
// turns into its lane on the row where it starts or ends.
type Graph struct {
	lanes  []string // the commit each lane's line runs down to ("": free)
	colors []int    // each lane's line's color
	next   int      // the color the next new line takes
}

// LaneCell is a lane's part of a row: its line from the row's top
// (Up) and to its bottom (Down) in Color, and a line across the row's
// middle to its left or right edge (Left, Right) in Across's color, from
// a line joining or leaving the commit's lane.
type LaneCell struct {
	Up, Down, Left, Right bool
	Color, Across         int
}

// GraphRow is a commit's row of the graph: its lane (Node), its color
// and every lane's part.
type GraphRow struct {
	Node  int
	Color int
	Cells []LaneCell
}

// Add lays out the next commit's row, given its parents.
func (g *Graph) Add(hash string, parents []string) GraphRow {
	before := len(g.lanes)
	node := -1
	var joins []int // other lanes whose lines end at this commit
	for i, h := range g.lanes {
		if h != hash {
			continue
		}
		if node < 0 {
			node = i
		} else {
			joins = append(joins, i)
		}
	}
	up := node >= 0
	if !up {
		node = g.free()
		g.colors[node] = g.color()
	}
	row := GraphRow{Node: node, Color: g.colors[node]}
	// Room for every lane the row can have: those after it too (a parent
	// starting one), trimmed at the end.
	cells := make([]LaneCell, max(before, node+1)+len(parents))
	for i := range cells {
		if i < before && g.lanes[i] != "" {
			cells[i].Up = true
			cells[i].Color = g.colors[i]
		}
	}
	cells[node].Up, cells[node].Color = up, row.Color
	// The first parent goes on down the commit's lane; the others join a
	// lane already running down to them, or start one (not in a lane whose
	// line ends here, which would read as going on).
	var leaves []int
	if len(parents) > 0 {
		g.lanes[node] = parents[0]
		for _, p := range parents[1:] {
			k := g.lane(p, node)
			if k < 0 {
				k = g.free()
				g.lanes[k], g.colors[k] = p, g.color()
			}
			leaves = append(leaves, k)
		}
	} else {
		g.lanes[node] = ""
	}
	for _, j := range joins {
		g.lanes[j] = ""
	}
	for i, h := range g.lanes {
		if h != "" {
			cells[i].Down = true
			cells[i].Color = g.colors[i]
		}
	}
	for _, j := range joins {
		cells[j].Down = false
		across(cells, node, j, cells[j].Color)
	}
	for _, k := range leaves {
		across(cells, node, k, g.colors[k])
	}
	for len(g.lanes) > 0 && g.lanes[len(g.lanes)-1] == "" {
		g.lanes, g.colors = g.lanes[:len(g.lanes)-1], g.colors[:len(g.colors)-1]
	}
	for len(cells) > node+1 && cells[len(cells)-1] == (LaneCell{}) {
		cells = cells[:len(cells)-1]
	}
	if len(cells) > maxLanes { // hundreds of open branches: the rest share the last lane
		cells = slices.Clone(cells[:maxLanes])
		row.Node = min(row.Node, maxLanes-1)
	}
	row.Cells = cells
	return row
}

// maxLanes is how many lanes a row keeps: more leave no room for the
// commit beside them, and a repository can have thousands of open lines.
const maxLanes = 16

// lane is the lane other than skip whose line runs down to hash, or -1.
func (g *Graph) lane(hash string, skip int) int {
	for i, h := range g.lanes {
		if i != skip && h == hash {
			return i
		}
	}
	return -1
}

// free is the first free lane, a new one when none is.
func (g *Graph) free() int {
	for i, h := range g.lanes {
		if h == "" {
			return i
		}
	}
	g.lanes, g.colors = append(g.lanes, ""), append(g.colors, 0)
	return len(g.lanes) - 1
}

func (g *Graph) color() int {
	c := g.next
	g.next++
	return c
}

// across draws a line in color across the row from lane a to lane b.
func across(cells []LaneCell, a, b, color int) {
	lo, hi := min(a, b), max(a, b)
	for i := lo; i <= hi; i++ {
		if i > lo {
			cells[i].Left = true
		}
		if i < hi {
			cells[i].Right = true
		}
		cells[i].Across = color
	}
}

// Text is the row drawn in box-drawing characters, two columns a lane
// (the lane's, then the room before the next one), as a terminal shows
// it.
func (r GraphRow) Text() string {
	var b strings.Builder
	for i, c := range r.Cells {
		if i == r.Node {
			b.WriteString("●")
		} else {
			b.WriteString(c.Glyph())
		}
		if i < len(r.Cells)-1 {
			if c.Right {
				b.WriteString("─")
			} else {
				b.WriteString(" ")
			}
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// Glyph is the box-drawing character for the cell's lines.
func (c LaneCell) Glyph() string {
	key := 0
	for i, on := range []bool{c.Up, c.Down, c.Left, c.Right} {
		if on {
			key |= 1 << i
		}
	}
	return glyphs[key]
}

// glyphs by lines: up 1, down 2, left 4, right 8.
var glyphs = [16]string{
	" ", "│", "│", "│",
	"─", "╯", "╮", "┤",
	"─", "╰", "╭", "├",
	"─", "┴", "┬", "┼",
}
