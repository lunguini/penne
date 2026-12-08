package app

import "testing"

func TestPluralWord(t *testing.T) {
	tests := []struct {
		name      string
		n         int
		one, many string
		word      string
		suffix    string
	}{
		{name: "singular", n: 1, one: "file", many: "files", word: "file", suffix: ""},
		{name: "plural", n: 2, one: "file", many: "files", word: "files", suffix: "s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pluralWord(tt.n, tt.one, tt.many); got != tt.word {
				t.Fatalf("pluralWord(%d, %q, %q) = %q, want %q", tt.n, tt.one, tt.many, got, tt.word)
			}
			if got := plural(tt.n); got != tt.suffix {
				t.Fatalf("plural(%d) = %q, want %q", tt.n, got, tt.suffix)
			}
		})
	}
}
