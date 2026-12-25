package lang

import "testing"

func TestValidTemplate(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		key, body string
		ok        bool
	}{
		{"fori", "for $1 {}", true},
		{"x_1", "${1:a} \\${ ${2:b}", true},
		{"", "x", false},
		{"9x", "x", false},
		{"a-b", "x", false},
		{"ok", "  ", false},
		{"ok", "${1:open", false},
	} {
		if err := ValidTemplate(c.key, c.body); (err == nil) != c.ok {
			t.Errorf("ValidTemplate(%q, %q) = %v", c.key, c.body, err)
		}
	}
}
