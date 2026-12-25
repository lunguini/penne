package app

import "testing"

// Letters scattered through a command's or a setting's words are no match;
// in a file's name they are.
func TestLauncherMatchesWordsOfCommandsAndSettings(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	catalog := s.quickCatalog()
	labels := func(query string) map[string]bool {
		out := map[string]bool{}
		for _, entries := range [][]quickEntry{rankQuickCommands(catalog.commands, query, "Commands", nil), rankQuickSettings(catalog.settings, query, nil)} {
			for _, e := range entries {
				out[e.label] = true
			}
		}
		return out
	}
	for query, wrong := range map[string][]string{
		"hand":  {"Hide files and folders", "Preview rename changes", "Theme", "Shell server", "Accept Change and Go to Next"},
		"dead":  {"Density"},
		"codex": {"Code text size"},
	} {
		got := labels(query)
		for _, label := range wrong {
			if got[label] {
				t.Errorf("%q finds %q", query, label)
			}
		}
	}
	for query, want := range map[string]string{"gtf": "Go to File", "soft wr": "Soft Wrap", "wrap": "Soft Wrap", "codex": "Connect Codex", "dens": "Density",
		"structure": "Outline", "collapse": "Fold All", "fold": "Fold All", "expand": "Unfold All", "tree": "Files"} {
		if got := labels(query); !got[want] {
			t.Errorf("%q does not find %q: %v", query, want, got)
		}
	}
	if hits := rankQuick([]quickCandidate{{path: "handler.go", label: "handler.go"}}, "hdlr"); len(hits) != 1 {
		t.Error("a file's scattered letters no longer match")
	}
}

// Go to File lists files before symbols when a file's name matches too; a
// symbol of just the name typed stays first.
func TestLauncherListsMatchingFilesBeforeSymbols(t *testing.T) {
	t.Parallel()
	entry := func(kind quickEntryKind, label string, score int, pos ...int) []quickEntry {
		return []quickEntry{{kind: kind, label: label, score: score, pos: pos}}
	}
	for _, tc := range []struct {
		query, symbol, file string
		pos                 []int
		first               quickEntryKind
	}{
		{"contxt", "Context", "src/context.ts", []int{4, 5, 6, 7, 9, 10}, quickEntryFile},
		{"src", "Source", "src/context.ts", []int{0, 1, 2}, quickEntrySymbol}, // only its folder matches
		{"cors", "cors", "src/colorNames.ts", []int{4, 5, 8, 13}, quickEntrySymbol},
		{"cors", "cors", "src/cors.ts", []int{4, 5, 6, 7}, quickEntryFile},
	} {
		groups := [][]quickEntry{entry(quickEntryCommand, "Copy", 30), entry(quickEntrySymbol, tc.symbol, 20), entry(quickEntrySetting, "Color", 15), entry(quickEntryFile, tc.file, 10, tc.pos...)}
		filesFirst(groups, tc.query)
		if got := groups[1][0].kind; got != tc.first || groups[0][0].kind != quickEntryCommand || len(groups) != 4 {
			t.Errorf("%s: %q with %s and %s: %v second, want %v", tc.query, tc.query, tc.symbol, tc.file, got, tc.first)
		}
	}
}
