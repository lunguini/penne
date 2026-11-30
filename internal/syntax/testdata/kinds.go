// Package shapes is a highlighting fixture: one of each Go construct a
// reader tells apart.
package shapes

import (
	"fmt"
	str "strings"
)

// Size is how big a shape is.
type Size int

const (
	Small Size = iota
	Large
	limit = 10
)

var registry = map[string]Shape{}

// Shape is anything with an area.
type Shape interface {
	Area() float64
	fmt.Stringer
}

// Box is a rectangle.
type Box struct {
	Width, Height float64 `json:"width"`
	Label         string
}

// Area is Width times Height.
func (b *Box) Area() float64 {
	return b.Width * b.Height
}

func (b Box) String() string { return b.Label }

// Map applies f to each element.
func Map[T any, U comparable](xs []T, f func(T) U) []U {
	out := make([]U, 0, len(xs))
	for _, x := range xs {
		out = append(out, f(x))
	}
	return out
}

func describe(s Shape, n int) (string, error) {
	box := &Box{Width: 2, Height: 3, Label: "box"}
	if s == nil || n > limit {
		return "", fmt.Errorf("bad shape %q: %v\n", box.Label, nil)
	}
	var err error
	ok := true && !false
outer:
	for i := 0; i < n; i++ {
		if i == 2 {
			continue outer
		}
	}
	r := 'x'
	raw := `raw\n %d`
	// TODO: handle large shapes
	fmt.Println(r, raw, ok, box.Area(), str.ToUpper(s.String()), any(n), Small)
	return fmt.Sprintf("%5.2f%%", s.Area()), err
}

// FIXME: add a triangle fixture.
