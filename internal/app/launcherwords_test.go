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
	for query, want := range map[string]string{"gtf": "Go to File", "soft wr": "Soft Wrap", "wrap": "Soft Wrap", "codex": "Connect Codex", "dens": "Density"} {
		if got := labels(query); !got[want] {
			t.Errorf("%q does not find %q: %v", query, want, got)
		}
	}
	if hits := rankQuick([]quickCandidate{{path: "handler.go", label: "handler.go"}}, "hdlr"); len(hits) != 1 {
		t.Error("a file's scattered letters no longer match")
	}
}
