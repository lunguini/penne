package buffer

import "testing"

func TestWordRune(t *testing.T) {
	t.Parallel()
	for _, r := range "aZ_9éж" {
		if !WordRune(r) {
			t.Errorf("%q is not a word character", r)
		}
	}
	for _, r := range " -.(\t" {
		if WordRune(r) {
			t.Errorf("%q is a word character", r)
		}
	}
}
