package syntax

import "testing"

// A window asks for a file's language on every event, and a project's files
// are named by the thousand: a name builds no grammar (tens of
// milliseconds each) and waits for none that is being built.
func TestNamingALanguageBuildsNothing(t *testing.T) {
	built := func() (n int) {
		highlighters.Range(func(any, any) bool { n++; return true })
		return n
	}
	before := built()
	for path, want := range map[string]string{"a.zig": "zig", "b.swift": "swift", "c.ex": "elixir"} {
		if got, ok := Language(path); !ok || got != want {
			t.Errorf("%s is %q, %v", path, got, ok)
		}
		if got, ok := ResolveLanguage(want); !ok || got != want {
			t.Errorf("%s resolves to %q, %v", want, got, ok)
		}
		NewColors(path, lineSlice{"x"})
	}
	if n := built(); n != before {
		t.Errorf("%d grammars were built for names", n-before)
	}
}

// Naming goes by a grammar having a highlighting query, so each that has
// one has to build.
func TestEveryLanguageOfferedHighlights(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("builds two hundred grammars")
	}
	for _, l := range Languages() {
		if _, _, ok := highlighterForName(l.Name); !ok {
			t.Errorf("%s does not", l.Name)
		}
	}
}
