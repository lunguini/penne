package syntax

import "testing"

// The languages that share a query build with it.
func TestSharedQueriesCompile(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"tsx", "typescript", "javascript", "cpp", "c", "vue", "svelte", "astro"} {
		if _, _, ok := highlighterForName(lang); !ok {
			t.Errorf("%s's composed query does not compile", lang)
		}
	}
}
