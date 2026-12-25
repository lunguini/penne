package workspace

import "testing"

func TestMatchUnder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pattern, path string
		want          bool
	}{
		{"api", "api/a.go", true},
		{"api", "pkg/api/a.go", true},
		{"./api", "api/a.go", true},
		{"./api", "api/v1/a.go", true},
		{"./api", "pkg/api/a.go", false},
		{"./pkg/api/", "pkg/api/a.go", true},
		{"./pkg/api", "x/pkg/api/a.go", false},
		{"./*.go", "a.go", true},
		{"./*.go", "pkg/a.go", false},
		{"./", "a.go", false},
	} {
		if got := MatchUnder([]string{tc.pattern}, tc.path); got != tc.want {
			t.Errorf("MatchUnder(%q, %q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
}
