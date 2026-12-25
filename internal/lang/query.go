package lang

import (
	"fmt"
	"strings"
)

// A query file replaces what a language has without it: the query that comes
// with its grammar, for the user's file Penne's. One whose first line is
// "; extends" adds to that instead (a later pattern wins); with a name,
// "; extends <base>", <base>'s own lines come before its own. A base adds
// only its own lines (and its bases'), never its grammar's query.
const extendsLine = "; extends"

// Query is id's tree-sitter query of a kind, the name of its file:
// "highlights", "folds". bundled is what comes with the grammar ("" for a
// kind that grammars have none of). It fails where a base is missing.
func (s *Set) Query(id, kind, bundled string) (string, error) {
	c := composer{s: s, kind: kind, bundled: bundled}
	own, whole, err := c.lines(id, len(s.folders)-1, nil)
	if err != nil {
		return "", err
	}
	if whole || own == "" {
		if own == "" {
			return bundled, nil
		}
		return own, nil
	}
	return bundled + "\n" + own, nil
}

// QueryFrom are the languages whose files id's query of a kind is made from:
// its own, and those it extends.
func (s *Set) QueryFrom(id, kind string) []string {
	var from []string
	c := composer{s: s, kind: kind, from: &from}
	_, _, _ = c.lines(id, len(s.folders)-1, nil)
	return from
}

type composer struct {
	from          *[]string // set: takes the languages read
	s             *Set
	kind, bundled string
}

// lines are id's own from the folder at layer and those under it, after its
// bases'; whole says that they stand without the grammar's query.
func (c composer) lines(id string, layer int, under []string) (own string, whole bool, err error) {
	if layer < 0 {
		return "", false, nil
	}
	q, ok := c.s.folders[layer][id].queries[c.kind]
	if !ok {
		return c.lines(id, layer-1, under)
	}
	if c.from != nil {
		*c.from = append(*c.from, id)
	}
	first, rest, _ := strings.Cut(q, "\n")
	first = strings.TrimSuffix(first, "\r")
	if first != extendsLine && !strings.HasPrefix(first, extendsLine+" ") {
		return q, true, nil
	}
	base := strings.TrimSpace(strings.TrimPrefix(first, extendsLine))
	if base == "" {
		own, whole, err = c.lines(id, layer-1, under)
		if own != "" && !strings.HasSuffix(own, "\n") {
			own += "\n"
		}
		return own + rest, whole, err
	}
	step := fmt.Sprint(layer, id)
	for _, u := range under {
		if u == step {
			return "", false, fmt.Errorf("the query of %s extends itself", id)
		}
	}
	if !c.has(base) {
		return "", false, fmt.Errorf("there is no %s%s of %s to extend", c.kind, queryExt, base)
	}
	own, _, err = c.lines(base, len(c.s.folders)-1, append(under, step))
	return own + rest, false, err
}

func (c composer) has(id string) bool {
	for _, layer := range c.s.folders {
		if _, ok := layer[id].queries[c.kind]; ok {
			return true
		}
	}
	return false
}
